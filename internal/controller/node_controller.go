package controller

import (
	"context"
	"fmt"
	"reflect"
	"runtime"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/fields"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/tools/events"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	talosv1alpha1 "github.com/RTLDeutschland/talos-operator/api/v1alpha1"
	. "github.com/RTLDeutschland/talos-operator/api/v1alpha1/constants"
	iapi "github.com/RTLDeutschland/talos-operator/internal/api"
	. "github.com/RTLDeutschland/talos-operator/internal/constants"
	"github.com/RTLDeutschland/talos-operator/internal/keyedmutex"
	"github.com/RTLDeutschland/talos-operator/internal/logz"
	"github.com/samber/lo"
)

// NodeReconciler reconciles a Node object by managing its lifecycle and operations.
// It handles provisioning, bootstrapping, configuration application, and various
// node operations such as reboot, shutdown, reset, and Kubernetes component upgrades.
type NodeReconciler struct {
	client.Client
	APIReader    client.Reader
	Recorder     events.EventRecorderLogger
	Mutexes      *keyedmutex.MutexMap
	FeatureFlags iapi.FeatureFlags
}

// +kubebuilder:rbac:groups=talos.rtl.de,resources=nodes,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=talos.rtl.de,resources=nodes/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=talos.rtl.de,resources=clusters,verbs=get;list;watch
// +kubebuilder:rbac:groups="",resources=configmaps;secrets,verbs=get;list;watch
// +kubebuilder:rbac:groups="events.k8s.io",resources=events,verbs=create;patch

// Reconcile compares the Node state defined in the cluster to the real state
// of the Talos node and makes the necessary adjustments, if authorized by
// the user using `operation`.
//
// For more details, check Reconcile and its Result here:
// - https://pkg.go.dev/sigs.k8s.io/controller-runtime@v0.22.1/pkg/reconcile
func (r *NodeReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	ctx = context.WithValue(ctx, CtxKeyRequest, &req) // attach request to context for logging
	log := logz.New(ctx, "node.root")
	log.Info().Msg("Reconciling Node")

	// fetch Node
	node := &talosv1alpha1.Node{}
	err := r.APIReader.Get(ctx, req.NamespacedName, node)
	if err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}
	if node.Name == "" {
		return ctrl.Result{}, nil
	}

	// attach node to context
	ctx = context.WithValue(ctx, CtxKeyNode, node)

	// fetch Cluster and update Node status if cluster ref doesn't exist.
	// we also have a validating webhook to check this, but don't assume it exists.
	cluster := &talosv1alpha1.Cluster{}
	err = r.APIReader.Get(ctx, client.ObjectKey{
		Name:      node.Spec.ClusterRef,
		Namespace: req.Namespace,
	}, cluster)
	if err != nil && !apierrors.IsNotFound(err) {
		return ctrl.Result{}, fmt.Errorf(
			"failed to get referenced Cluster %s: %w",
			node.Spec.ClusterRef,
			err,
		)
	}
	if apierrors.IsNotFound(err) || cluster.Name == "" {
		// set Ready false on Node because Cluster not found
		err := r.updateNodeStatus(ctx, func(n *talosv1alpha1.Node) {
			meta.SetStatusCondition(&n.Status.Conditions, metav1.Condition{
				Type:    "Ready",
				Status:  metav1.ConditionFalse,
				Reason:  NodeConditionReasonClusterNotFound,
				Message: "Referenced Cluster not found",
			})
		})
		if err != nil {
			return ctrl.Result{}, err
		}
		return ctrl.Result{}, nil
	}

	// attach cluster to context
	ctx = context.WithValue(ctx, CtxKeyCluster, cluster)

	// re-init logger with new info
	log = logz.New(ctx, "node.root")

	handlers := []func(context.Context, *talosv1alpha1.Node, *talosv1alpha1.Cluster) (*ctrl.Result, error){
		r.reconcileStatusMigrations,
		r.reconcileKubernetesVersions,
		r.reconcileEffectiveConfig,
		r.reconcileOperationInit,
		r.handleNodeProvisioning,
		r.abortIfNotProvisioned,
		r.reconcileNodeStatusSafe,
		r.reconcileNodeFinalizer,
	}
	for _, handler := range handlers {
		handlerName := runtime.FuncForPC(reflect.ValueOf(handler).Pointer()).Name()
		result, err := handler(ctx, node, cluster)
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

	var res *ctrl.Result
	if r.isOperationComplete(node) {
		// operation is done, exit early
		log.Trace().Msg("No ongoing operation, requeueing at default polling interval")
		return ctrl.Result{RequeueAfter: Requeue60s()}, nil
	}
	switch node.Status.Operation.Type {
	case NodeOperationTypeProvision: // no-op, just in case
	case NodeOperationTypeBootstrap:
		res, err = r.handleNodeBootstrap(ctx, node, cluster)
	case NodeOperationTypeApply:
		res, err = r.handleNodeApply(ctx, node, cluster)
	case NodeOperationTypeUpgrade:
		res, err = r.handleNodeUpgrade(ctx, node, cluster)
	case NodeOperationTypeKubernetesComponentUpgrade:
		res, err = r.handleKubernetesComponentUpgrade(ctx, node, cluster)
	case NodeOperationTypeReboot, NodeOperationTypeShutdown:
		res, err = r.handleNodePower(ctx, node, cluster)
	case NodeOperationTypeReset:
		res, err = r.handleNodeReset(ctx, node, cluster)
	default:
		err = r.updateOpStatus(
			ctx,
			NodeOperationPhaseFailed,
			NodeOperationReasonProgramError,
			fmt.Sprintf("Unknown operation type %q", node.Status.Operation.Type),
		)
		if err != nil {
			return ctrl.Result{}, fmt.Errorf(
				"failed to update Node Operation status for unknown operation type: %w",
				err,
			)
		}
	}
	log = log.With().
		Str("operation.type", node.Status.Operation.Type).
		Str("operation.phase", node.Status.Operation.Phase).
		Logger()
	if err != nil {
		log.Err(err).Msg("Error during node operation, requeueing")
		return ctrl.Result{RequeueAfter: Requeue5s}, nil
	}
	if res != nil {
		log.Trace().
			Dur("requeue_after", res.RequeueAfter).
			Msgf("%s operation requeued", node.Status.Operation.Type)
		return *res, nil
	}

	log.Info().Msg("Node reconciliation successful after operation, requeuing at polling interval")
	return ctrl.Result{RequeueAfter: Requeue60s()}, nil
}

// SetupWithManager sets up the controller with the Manager.
func (r *NodeReconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		For(&talosv1alpha1.Node{}).
		// set a watch on Clusters to reconcile Nodes when Cluster changes (for example, KubernetesVersion)
		Watches(&talosv1alpha1.Cluster{},
			handler.EnqueueRequestsFromMapFunc(func(ctx context.Context, obj client.Object) []reconcile.Request {
				nodeList := &talosv1alpha1.NodeList{}
				err := r.List(
					ctx,
					nodeList,
					&client.ListOptions{
						FieldSelector: fields.SelectorFromSet(
							fields.Set{"spec.clusterRef": obj.GetName()},
						),
					},
				)
				if err != nil {
					return []reconcile.Request{}
				}
				requests := make([]reconcile.Request, 0, len(nodeList.Items))
				for _, node := range nodeList.Items {
					requests = append(requests, reconcile.Request{
						NamespacedName: types.NamespacedName{
							Name:      node.Name,
							Namespace: node.Namespace,
						},
					})
				}
				return requests
			}),
		).
		Watches(&corev1.ConfigMap{},
			handler.EnqueueRequestsFromMapFunc(func(ctx context.Context, obj client.Object) []reconcile.Request {
				// when a ConfigMap in the same namespace changes, reconcile all Nodes in the same namespace
				nodeList := &talosv1alpha1.NodeList{}
				err := r.List(ctx, nodeList, &client.ListOptions{Namespace: obj.GetNamespace()})
				if err != nil {
					return []reconcile.Request{}
				}
				requests := make([]reconcile.Request, 0, len(nodeList.Items))
				for _, node := range nodeList.Items {
					requests = append(requests, reconcile.Request{
						NamespacedName: types.NamespacedName{
							Name:      node.Name,
							Namespace: node.Namespace,
						},
					})
				}
				return requests
			}),
		).

		// ARCHITECTURAL DECISION:
		// *not* setting a watch for secrets, because if those are updated the entire cluster is
		// 	probably about to have a bad day.
		// give people the opportunity to fix their mistakes.
		// alternatively, they can bump whatever object they want to trigger a reconcile if they
		// 	insist on shooting themselves in the foot.
		Named("node").
		Complete(r)
}

// reconcileOperationInit moves Node.Operation to Node.Status.Operation if it is set, and initializes its status.
//
// Historical artifact follows:
//
// > NEW logic for operations:
// > copy node.Operation to node.Status.Operation immediately, and then immediately clear node.Operation.
// > this allows us to interrupt running operations of the same type by setting node.Operation again,
// > instead of having to worry about node.Status.Operation equalling node.Operation and ignoring it accidentally.
func (r *NodeReconciler) reconcileOperationInit(
	ctx context.Context,
	node *talosv1alpha1.Node,
	cluster *talosv1alpha1.Cluster,
) (*ctrl.Result, error) {
	if node.Operation != nil {
		log := logz.New(ctx, "node.root")

		log.Debug().Str("operation.type", node.Operation.Type).Msg("Processing new Operation...")
		err := r.updateNodeStatus(ctx, func(n *talosv1alpha1.Node) {
			n.Status.Operation = &talosv1alpha1.NodeOperationStatus{
				NodeOperation:      *node.Operation,
				Phase:              NodeOperationPhasePending,
				Reason:             OperationReasonInitialized,
				Message:            "Node operation initialized",
				LastTransitionTime: metav1.Now(),
			}
		})
		if err != nil {
			return nil, fmt.Errorf("failed to update Node Operation status: %w", err)
		}
		log.Trace().Msg("Copied to node.Status.Operation")

		node.Operation = nil
		err = r.Patch(
			ctx,
			node,
			client.RawPatch("application/merge-patch+json", []byte(`{"operation":null}`)),
		)
		if err != nil {
			return nil, fmt.Errorf("failed to clear Node Operation: %w", err)
		}
		log.Trace().Msg("Cleared node.Operation, requeueing immediately")

		// requeue immediately to update Node object
		return &ctrl.Result{RequeueAfter: 1 * time.Second}, nil
	}
	return nil, nil
}

// abortIfNotProvisioned checks if the node is provisioned, otherwise it sets Ready = False and
// exits early by requeueing with no interval specified.
func (r *NodeReconciler) abortIfNotProvisioned(
	ctx context.Context,
	node *talosv1alpha1.Node,
	cluster *talosv1alpha1.Cluster,
) (*ctrl.Result, error) {
	log := logz.New(ctx, "node.root")

	if !meta.IsStatusConditionTrue(node.Status.Conditions, NodeConditionProvisioned) {
		err := r.updateNodeStatus(ctx, func(n *talosv1alpha1.Node) {
			hasProvisioned := lo.ContainsBy(n.Status.Conditions, func(c metav1.Condition) bool {
				return c.Type == NodeConditionProvisioned
			})
			if !hasProvisioned {
				meta.SetStatusCondition(&n.Status.Conditions, metav1.Condition{
					Type:    NodeConditionProvisioned,
					Status:  metav1.ConditionFalse,
					Reason:  NodeConditionReasonNodeNotProvisioned,
					Message: "Node is not yet provisioned",
				})
			}
			meta.SetStatusCondition(&n.Status.Conditions, metav1.Condition{
				Type:    NodeConditionReady,
				Status:  metav1.ConditionFalse,
				Reason:  NodeConditionReasonNodeNotProvisioned,
				Message: "Node is not yet provisioned",
			})
		})
		if err != nil {
			return nil, err
		}
		log.Info().Msg("Node is not provisioned, not requeueing")
		return &ctrl.Result{}, nil
	}
	return nil, nil
}
