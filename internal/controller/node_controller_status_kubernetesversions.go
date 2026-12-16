package controller

import (
	"context"
	"fmt"

	talosv1alpha1 "github.com/RTLDeutschland/talos-operator/api/v1alpha1"
	"github.com/RTLDeutschland/talos-operator/internal/logz"
	ctrl "sigs.k8s.io/controller-runtime"
)

// reconcileKubernetesVersions initializes versions from cluster defaults and ensures the present fields match the role of the node.
func (r *NodeReconciler) reconcileKubernetesVersions(
	ctx context.Context,
	node *talosv1alpha1.Node,
	cluster *talosv1alpha1.Cluster,
) (*ctrl.Result, error) {
	log := logz.New(ctx, "node.status.kubernetesVersions")

	// ensure KubernetesVersions is initialized
	var kubernetesVersionsChanged bool
	kubernetesVersions := node.Status.KubernetesVersions
	if node.Status.KubernetesVersions == nil {
		kubernetesVersions = &talosv1alpha1.KubernetesVersions{}
	}
	defaultVersions := makeDefaultKubernetesVersions(node, cluster)
	if kubernetesVersions.Kubelet == "" {
		log.Trace().Msg("Setting default kubelet version from Cluster")
		kubernetesVersions.Kubelet = defaultVersions.Kubelet
		kubernetesVersionsChanged = true
	}
	if node.Spec.Role == Controlplane {
		if kubernetesVersions.APIServer == "" {
			log.Trace().Msg("Setting default API server version from Cluster")
			kubernetesVersions.APIServer = defaultVersions.APIServer
			kubernetesVersionsChanged = true
		}
		if kubernetesVersions.ControllerManager == "" {
			log.Trace().Msg("Setting default controller manager version from Cluster")
			kubernetesVersions.ControllerManager = defaultVersions.ControllerManager
			kubernetesVersionsChanged = true
		}
		if kubernetesVersions.Scheduler == "" {
			log.Trace().Msg("Setting default scheduler version from Cluster")
			kubernetesVersions.Scheduler = defaultVersions.Scheduler
			kubernetesVersionsChanged = true
		}
	} else {
		// zero out control plane versions for worker nodes
		if kubernetesVersions.APIServer != "" {
			log.Trace().Msg("Clearing API server version for worker node")
			kubernetesVersions.APIServer = ""
			kubernetesVersionsChanged = true
		}
		if kubernetesVersions.ControllerManager != "" {
			log.Trace().Msg("Clearing controller manager version for worker node")
			kubernetesVersions.ControllerManager = ""
			kubernetesVersionsChanged = true
		}
		if kubernetesVersions.Scheduler != "" {
			log.Trace().Msg("Clearing scheduler version for worker node")
			kubernetesVersions.Scheduler = ""
			kubernetesVersionsChanged = true
		}
	}
	if kubernetesVersionsChanged {
		log.Debug().
			Interface("kubernetes_versions", kubernetesVersions).
			Msg("Updating kubernetesVersions status")
		err := r.updateNodeStatus(ctx, func(n *talosv1alpha1.Node) {
			n.Status.KubernetesVersions = kubernetesVersions
		})
		if err != nil {
			return nil, fmt.Errorf(
				"failed to update Node KubernetesVersions status: %w",
				err,
			)
		} else {
			return &ctrl.Result{RequeueAfter: Requeue1s}, nil
		}
	}
	return nil, nil
}
