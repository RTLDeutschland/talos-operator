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

// reconcileAutoMaintenance decides whether to automatically trigger cluster operations,
// specifically RollingApply or KubernetesUpgrades, if we are inside a maintenance window
// and the last cluster operation completed successfully.
func (r *ClusterReconciler) reconcileAutoMaintenance(
	ctx context.Context,
	cluster *talosv1alpha1.Cluster,
) (*ctrl.Result, error) {
	// decide based on status and maintenance window, whether to automatically trigger operations
	//
	// NextMaintenanceWindow is set in updateMaintenanceStatus which handles enablement of the
	// maintenance window feature, so we can rely on IsZero here.
	inMaintenanceWindow := !cluster.Status.NextMaintenanceWindow.IsZero() &&
		cluster.Status.NextMaintenanceWindow.Before(new(metav1.Now()))
	didLastClusterOperationCompleteSuccessfully := cluster.Operation == nil &&
		(cluster.Status.Operation == nil || cluster.Status.Operation.Phase == ClusterOperationPhaseDone)
	isBootstrapped := meta.IsStatusConditionTrue(
		cluster.Status.Conditions,
		ClusterConditionBootstrapped,
	)
	if inMaintenanceWindow && didLastClusterOperationCompleteSuccessfully && isBootstrapped {
		var op *talosv1alpha1.ClusterOperation
		// if not all cluster nodes are in sync:
		if meta.IsStatusConditionFalse(cluster.Status.Conditions, ClusterConditionNodesInSync) {
			// trigger rolling apply
			op = &talosv1alpha1.ClusterOperation{
				Type: ClusterOperationTypeRollingApply,
			}
			r.Recorder.Eventf(
				cluster,
				nil,
				corev1.EventTypeNormal,
				EventReasonStarted,
				EventActionRollingApply,
				"Triggered automatic rolling apply due to some nodes needing config apply and in maintenance window",
			)

			// or if some cluster nodes need kubernetes updates:
		} else if meta.IsStatusConditionFalse(cluster.Status.Conditions, ClusterConditionNodesKubernetesUpToDate) {
			// trigger kubernetes upgrade
			op = &talosv1alpha1.ClusterOperation{
				Type: ClusterOperationTypeKubernetesUpgrade,
			}
			r.Recorder.Eventf(
				cluster,
				nil,
				corev1.EventTypeNormal,
				EventReasonStarted,
				EventActionKubernetesUpgrade,
				"Triggered automatic kubernetes upgrade due to some nodes needing kubernetes updates and in maintenance window",
			)
		}

		if op != nil {
			// set operation on cluster
			err := r.updateClusterStatus(ctx, func(c *talosv1alpha1.Cluster) {
				c.Status.Operation = &talosv1alpha1.ClusterOperationStatus{
					ClusterOperation:   *op,
					Phase:              ClusterOperationPhasePending,
					Reason:             OperationReasonAutomaticallyTriggered,
					Message:            "Triggered automatic operation due to maintenance window",
					LastTransitionTime: metav1.Now(),
				}
			})
			if err != nil {
				return nil, fmt.Errorf(
					"failed to set automatic Cluster Operation status: %w",
					err,
				)
			}
			return &ctrl.Result{RequeueAfter: Requeue1s}, nil
		}
	}
	return nil, nil
}
