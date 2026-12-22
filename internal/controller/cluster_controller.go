// Package controller implements the Talos operator reconciliation logic for Cluster and Node resources.
package controller

import (
	"context"
	"fmt"
	"reflect"
	"runtime"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/tools/events"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	talosv1alpha1 "github.com/RTLDeutschland/talos-operator/api/v1alpha1"
	. "github.com/RTLDeutschland/talos-operator/api/v1alpha1/constants"
	iapi "github.com/RTLDeutschland/talos-operator/internal/api"
	. "github.com/RTLDeutschland/talos-operator/internal/constants"
	"github.com/RTLDeutschland/talos-operator/internal/handler"
	"github.com/RTLDeutschland/talos-operator/internal/keyedmutex"
	"github.com/RTLDeutschland/talos-operator/internal/logz"
)

// ClusterReconciler reconciles a Cluster object by managing its state and coordinating
// cluster-wide operations such as rolling reboots, rolling applies, and Kubernetes upgrades.
// It also manages maintenance windows and automatically triggers operations when appropriate.
type ClusterReconciler struct {
	client.Client
	APIReader    client.Reader
	Recorder     events.EventRecorderLogger
	Mutexes      *keyedmutex.MutexMap
	FeatureFlags iapi.FeatureFlags
}

// +kubebuilder:rbac:groups=talos.rtl.de,resources=clusters,verbs=get;list;watch;create;update;patch
// +kubebuilder:rbac:groups=talos.rtl.de,resources=clusters/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=talos.rtl.de,resources=nodes,verbs=get;list;watch
// +kubebuilder:rbac:groups=talos.rtl.de,resources=nodes/status,verbs=get;watch
// +kubebuilder:rbac:groups="",resources=secrets,verbs=create;update;patch;get;list;watch;delete
// +kubebuilder:rbac:groups="",resources=configmaps,verbs=get;list;watch
// +kubebuilder:rbac:groups="events.k8s.io",resources=events,verbs=create;patch

// Reconcile compares the state of the cluster resource with the real physical
// Talos cluster, identifies changes that need to be made, and makes those
// changes, usually* with user approval.
//
// *:
//   - Sane defaults: the Cluster reconciler will automatically fill
//     spec.secretsRef and spec.kubernetesVersion if left empty.
//     If spec.secretsRef references a non-existent secret, it will generate a
//     new secrets bundle for the cluster.
//   - Auto-Bootstrap: We identify clusters that have all Ready = True nodes with
//     last ClusterOperationTypeRollingApply type = Provision, and we automatically Bootstrap the first
//     control plane.
//   - MaintenanceWindow: If the cluster is inside a maintenance window (requires
//     prior feature enablement), then we autonomously start RollingApply or
//     KubernetesUpgrades where applicable, if the last cluster operation isn't
//     in a failed state.
//
// For more details, check Reconcile and its Result here:
// - https://pkg.go.dev/sigs.k8s.io/controller-runtime@v0.22.1/pkg/reconcile
func (r *ClusterReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	ctx = context.WithValue(ctx, CtxKeyRequest, &req)
	log := logz.New(ctx, "cluster.root")
	log.Info().Msg("Reconciling Cluster")

	cluster := &talosv1alpha1.Cluster{}
	if err := r.APIReader.Get(ctx, req.NamespacedName, cluster); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}

	ctx = context.WithValue(ctx, CtxKeyCluster, cluster)

	handlers := []func(context.Context, *talosv1alpha1.Cluster) (*ctrl.Result, error){
		r.reconcileDefaultVersions,
		r.reconcileSecretsBundle,
		r.reconcileStatus,
		r.reconcileDownstreamSecrets,
		r.reconcileAutoBootstrap,
		r.reconcileEtcdBackups,
		r.reconcileAutoMaintenance,
		r.reconcileOperationInit,
	}
	for _, handler := range handlers {
		handlerName := runtime.FuncForPC(reflect.ValueOf(handler).Pointer()).Name()
		result, err := handler(ctx, cluster)
		if err != nil {
			return ctrl.Result{}, fmt.Errorf("error running handler %s: %w", handlerName, err)
		}
		if result != nil {
			log.Trace().
				Str("handler", handlerName).
				Dur("requeue_after", result.RequeueAfter).
				Msg("Handler requested requeue")
			return *result, nil
		}

		if ctx.Err() != nil {
			log.Trace().
				Str("handler", handlerName).
				Err(ctx.Err()).
				Msg("Context cancelled during handler execution")
			return ctrl.Result{RequeueAfter: Requeue1s}, nil
		}
	}

	if r.isOperationComplete(cluster) {
		// operation is done, exit early
		return ctrl.Result{RequeueAfter: Requeue60s()}, nil
	}

	// run cluster operations
	var res *ctrl.Result
	var err error
	switch cluster.Status.Operation.Type {
	case ClusterOperationTypeRollingReboot:
		res, err = r.handleRollingRebootOperation(ctx, cluster)
	case ClusterOperationTypeRollingApply:
		res, err = r.handleRollingApplyOperation(ctx, cluster)
	case ClusterOperationTypeKubernetesUpgrade:
		res, err = r.handleKubernetesUpgrade(ctx, cluster)
	case ClusterOperationTypeBootstrap:
		res, err = r.handleBootstrapOperation(ctx, cluster)
	}
	if err != nil {
		return ctrl.Result{}, fmt.Errorf(
			"error performing %s operation: %w",
			cluster.Status.Operation.Type,
			err,
		)
	}
	if res != nil {
		log.Debug().
			Dur("requeue_after", res.RequeueAfter).
			Msgf("%s operation requeued", cluster.Status.Operation.Type)
		return *res, nil
	}

	return ctrl.Result{RequeueAfter: Requeue60s()}, nil
}

// SetupWithManager sets up the controller with the Manager.
func (r *ClusterReconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		For(&talosv1alpha1.Cluster{}).
		Watches(
			&talosv1alpha1.Node{},
			&handler.DebounceClusterHandler{
				Client:           r.Client,
				DebounceDuration: 2 * time.Second,
			},
		).
		Named("cluster").
		Complete(r)
}

// reconcileOperationInit detects if operation was set and moves it to status, and initializes various state fields.
func (r *ClusterReconciler) reconcileOperationInit(
	ctx context.Context,
	cluster *talosv1alpha1.Cluster,
) (*ctrl.Result, error) {
	if cluster.Operation != nil {
		// copy operation to status
		err := r.updateClusterStatus(ctx, func(c *talosv1alpha1.Cluster) {
			c.Status.Operation = &talosv1alpha1.ClusterOperationStatus{
				ClusterOperation:   *cluster.Operation,
				Phase:              ClusterOperationPhasePending,
				Reason:             OperationReasonInitialized,
				Message:            "Cluster operation has been initialized",
				LastTransitionTime: metav1.Now(),
			}
		})
		if err != nil {
			return nil, fmt.Errorf(
				"failed to initialize Cluster Operation status: %w",
				err,
			)
		}

		// zero out operation
		err = r.updateCluster(ctx, func(c *talosv1alpha1.Cluster) {
			c.Operation = nil
		})
		if err != nil {
			return nil, fmt.Errorf("failed to clear Cluster Operation: %w", err)
		}

		return &ctrl.Result{RequeueAfter: Requeue1s}, nil
	}
	return nil, nil
}
