package controller

import (
	"context"
	"fmt"
	"slices"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	ctrl "sigs.k8s.io/controller-runtime"

	talosv1alpha1 "github.com/RTLDeutschland/talos-operator/api/v1alpha1"
	. "github.com/RTLDeutschland/talos-operator/api/v1alpha1/constants"
	"github.com/RTLDeutschland/talos-operator/internal/logz"
	"github.com/samber/lo"
)

// reconcileNodeFinalizer runs the finalizer logic for a Node.
func (r *NodeReconciler) reconcileNodeFinalizer(
	ctx context.Context,
	node *talosv1alpha1.Node,
	cluster *talosv1alpha1.Cluster,
) (*ctrl.Result, error) {
	log := logz.New(ctx, "node.finalizer")

	if slices.Contains(node.Finalizers, Finalizer) && node.DeletionTimestamp != nil &&
		r.isOperationComplete(node) {
		// give it ten seconds to allow for sync with other deleted resources,
		// so that we reset nodes in the correct order
		if time.Since(node.DeletionTimestamp.Time) < 10*time.Second {
			log.Info().Msg("Node deletion requested, delaying for sync with other resources")
			return &ctrl.Result{RequeueAfter: Requeue5s}, nil
		}

		allNodes, err := listEligibleNodes(r, ctx, cluster)
		if err != nil {
			return nil, fmt.Errorf("failed to list nodes for deletion sync: %w", err)
		}
		allNodes = lo.Filter(allNodes, func(n talosv1alpha1.Node, _ int) bool {
			return n.DeletionTimestamp != nil
		})
		// find our index in the above slice
		idx := -1
		for i, n := range allNodes {
			if n.Name == node.Name {
				idx = i
				break
			}
		}
		if idx == -1 {
			return nil, fmt.Errorf("node %q not found in deletion queue?", node.Name)
		}

		// if there are nodes after us in the slice, wait for them to be deleted first
		// (listEligibleNodes will only return nodes that are provisioned)
		if len(allNodes) > idx+1 {
			log.Info().Msg("Waiting our turn in the deletion queue...")
			return &ctrl.Result{RequeueAfter: Requeue5s}, nil
		}

		// okay, we are go to reset this node
		log.Info().Msg("Node deletion detected, starting reset operation and cleanup")
		err = r.updateNodeStatus(ctx, func(n *talosv1alpha1.Node) {
			n.Status.Operation = &talosv1alpha1.NodeOperationStatus{
				NodeOperation: talosv1alpha1.NodeOperation{
					Type: NodeOperationTypeReset,
					// let the reset handler auto-detect graceful mode
				},
				Phase:              NodeOperationPhasePending,
				Reason:             NodeOperationReasonNodeDeletionCleanup,
				Message:            "Node deletion detected, performing cleanup operation",
				LastTransitionTime: metav1.Now(),
			}
		})
		if err != nil {
			return nil, fmt.Errorf(
				"failed to update Node Operation status for deletion cleanup: %w",
				err,
			)
		}
	}

	return nil, nil
}
