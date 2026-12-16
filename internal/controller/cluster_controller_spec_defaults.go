package controller

import (
	"context"

	corev1 "k8s.io/api/core/v1"
	ctrl "sigs.k8s.io/controller-runtime"

	talosv1alpha1 "github.com/RTLDeutschland/talos-operator/api/v1alpha1"
	. "github.com/RTLDeutschland/talos-operator/api/v1alpha1/constants"
	"github.com/RTLDeutschland/talos-operator/internal/logz"
)

func (r *ClusterReconciler) reconcileDefaultVersions(
	ctx context.Context,
	cluster *talosv1alpha1.Cluster,
) (*ctrl.Result, error) {
	log := logz.New(ctx, "cluster.spec.defaults")

	// set a default Kubernetes version if not set
	if cluster.Spec.KubernetesVersion == "" {
		err := r.updateCluster(ctx, func(c *talosv1alpha1.Cluster) {
			c.Spec.KubernetesVersion = DefaultKubernetesVersion
		})
		if err != nil {
			return nil, err
		}
		log.Info().
			Str("kubernetes_version", DefaultKubernetesVersion).
			Msg("Set default Kubernetes version")
		r.Recorder.Eventf(
			cluster,
			nil,
			corev1.EventTypeWarning,
			EventReasonUpdated,
			EventActionClusterReconcile,
			"Set default Kubernetes version for cluster %s/%s to %s",
			cluster.Namespace,
			cluster.Name,
			DefaultKubernetesVersion,
		)
		return &ctrl.Result{RequeueAfter: Requeue1s}, nil
	}

	// set a default TalosVersionContract if not set
	if cluster.Spec.TalosVersionContract == "" {
		err := r.updateCluster(ctx, func(c *talosv1alpha1.Cluster) {
			c.Spec.TalosVersionContract = DefaultTalosVersionContract.String()
		})
		if err != nil {
			return nil, err
		}
		log.Info().
			Str("talos_version_contract", DefaultTalosVersionContract.String()).
			Msg("Set default Talos version contract")
		r.Recorder.Eventf(
			cluster,
			nil,
			corev1.EventTypeWarning,
			EventReasonUpdated,
			EventActionClusterReconcile,
			"Set default Talos version contract for cluster %s/%s to %s",
			cluster.Namespace,
			cluster.Name,
			DefaultTalosVersionContract.String(),
		)
		return &ctrl.Result{RequeueAfter: Requeue1s}, nil
	}

	return nil, nil
}
