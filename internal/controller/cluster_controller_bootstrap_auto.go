package controller

import (
	"context"
	"fmt"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	ctrl "sigs.k8s.io/controller-runtime"

	talosv1alpha1 "github.com/RTLDeutschland/talos-operator/api/v1alpha1"
	. "github.com/RTLDeutschland/talos-operator/api/v1alpha1/constants"
)

// reconcileAutoBootstrap looks at the state of all nodes and the bootstrap status to determine
// if we are go for automatic bootstrap, and triggers it.
func (r *ClusterReconciler) reconcileAutoBootstrap(
	ctx context.Context,
	cluster *talosv1alpha1.Cluster,
) (*ctrl.Result, error) {
	// automatically trigger bootstrap if cluster is not bootstrapped but ready for it
	autoBootstrapEnabled := cluster.Spec.Options.AutoBootstrap == nil ||
		*cluster.Spec.Options.AutoBootstrap
	if cluster.Operation == nil &&
		(cluster.Status.Operation == nil || cluster.Status.Operation.Phase == ClusterOperationPhaseDone) &&
		meta.IsStatusConditionFalse(cluster.Status.Conditions, ClusterConditionBootstrapped) &&
		autoBootstrapEnabled {
		// check if we have at least one provisioned controlplane node,
		// and verify all provisioned controlplanes have completed their Provision operation
		controlplaneNodes, err := listEligibleNodes(r, ctx, cluster, Controlplane)
		if err != nil {
			return nil, fmt.Errorf(
				"error listing controlplane nodes for cluster %s: %w",
				cluster.Name,
				err,
			)
		}

		readyForBootstrap := len(controlplaneNodes) > 0
		for _, node := range controlplaneNodes {
			// check that the node is Ready
			if !meta.IsStatusConditionTrue(node.Status.Conditions, NodeConditionReady) {
				readyForBootstrap = false
				break
			}
			// check that the provision operation is done
			if node.Status.Operation != nil &&
				node.Status.Operation.Phase != NodeOperationPhaseDone {
				readyForBootstrap = false
				break
			}
			// check that the last completed operation was Provision
			if node.Status.Operation != nil &&
				node.Status.Operation.Type != NodeOperationTypeProvision {
				readyForBootstrap = false
				break
			}
		}
		if readyForBootstrap {
			// trigger automatic bootstrap
			err = r.updateClusterStatus(ctx, func(c *talosv1alpha1.Cluster) {
				c.Status.Operation = &talosv1alpha1.ClusterOperationStatus{
					ClusterOperation: talosv1alpha1.ClusterOperation{
						Type: ClusterOperationTypeBootstrap,
					},
					Phase:              ClusterOperationPhasePending,
					Reason:             OperationReasonAutomaticallyTriggered,
					Message:            "Triggered automatic cluster bootstrap",
					LastTransitionTime: metav1.Now(),
				}
			})
			if err != nil {
				return nil, fmt.Errorf(
					"failed to set automatic bootstrap operation status: %w",
					err,
				)
			}
			r.Recorder.Eventf(
				cluster,
				nil,
				corev1.EventTypeNormal,
				EventReasonStarted,
				EventActionBootstrap,
				"Triggered automatic cluster bootstrap",
			)
			return &ctrl.Result{RequeueAfter: Requeue1s}, nil
		}
	}
	return nil, nil
}
