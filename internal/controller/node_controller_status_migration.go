package controller

import (
	"context"
	"fmt"

	talosv1alpha1 "github.com/RTLDeutschland/talos-operator/api/v1alpha1"
	"k8s.io/apimachinery/pkg/api/meta"
	ctrl "sigs.k8s.io/controller-runtime"
)

// reconcileStatusMigrations handles the migration of Node status by removing deprecated conditions.
func (r *NodeReconciler) reconcileStatusMigrations(
	ctx context.Context,
	node *talosv1alpha1.Node,
	_ *talosv1alpha1.Cluster,
) (*ctrl.Result, error) {
	// migration logic: remove deprecated conditions
	if meta.FindStatusCondition(node.Status.Conditions, "KubernetesNeedsUpdates") != nil {
		err := r.updateNodeStatus(ctx, func(n *talosv1alpha1.Node) {
			meta.RemoveStatusCondition(&n.Status.Conditions, "KubernetesNeedsUpdates")
		})
		if err != nil {
			return nil, fmt.Errorf("error removing deprecated status conditions: %w", err)
		}
	}
	return nil, nil
}
