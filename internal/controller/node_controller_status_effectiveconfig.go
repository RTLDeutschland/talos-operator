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
	"github.com/RTLDeutschland/talos-operator/internal/logz"
)

// reconcileEffectiveConfig updates Node.Status.EffectiveConfig to match the generated machine
// config, to communicate the config that will be applied to the user.
func (r *NodeReconciler) reconcileEffectiveConfig(
	ctx context.Context,
	node *talosv1alpha1.Node,
	cluster *talosv1alpha1.Cluster,
) (*ctrl.Result, error) {
	log := logz.New(ctx, "node.status.effectiveConfig")

	opts := NewGenerateMachineConfigOptions(r.FeatureFlags)
	opts.WithoutSecrets = true
	cfg, patchHierarchy, err := GenerateMachineConfig(
		ctx,
		r.Client,
		node,
		opts,
	)
	if err != nil {
		r.Recorder.Eventf(
			node,
			nil,
			corev1.EventTypeWarning,
			EventReasonValidationError,
			EventActionStatusReconcile,
			"Failed to generate machine config: %v",
			err,
		)
		err := r.updateNodeStatus(ctx, func(n *talosv1alpha1.Node) {
			meta.SetStatusCondition(&n.Status.Conditions, metav1.Condition{
				Type:    NodeConditionReady,
				Status:  metav1.ConditionFalse,
				Reason:  NodeReasonConfigGenerationFailed,
				Message: "Failed to generate machine config: " + err.Error(),
			})
		})
		if err != nil {
			return nil, fmt.Errorf(
				"failed to update Node status after config generation failure: %w",
				err,
			)
		}
		return nil, nil
	}
	encodedCfg, err := EncodeMachineConfig(cfg, true)
	if err != nil {
		r.Recorder.Eventf(
			node,
			nil,
			corev1.EventTypeWarning,
			EventReasonValidationError,
			EventActionStatusReconcile,
			"Failed to encode machine config: %v",
			err,
		)
		err := r.updateNodeStatus(ctx, func(n *talosv1alpha1.Node) {
			meta.SetStatusCondition(&n.Status.Conditions, metav1.Condition{
				Type:    NodeConditionReady,
				Status:  metav1.ConditionFalse,
				Reason:  NodeReasonConfigSerializationFailed,
				Message: "Failed to encode machine config: " + err.Error(),
			})
		})
		if err != nil {
			return nil, fmt.Errorf(
				"failed to update Node status after config encoding failure: %w",
				err,
			)
		}
		return nil, nil
	}
	encodedCfgStr := string(encodedCfg)
	encodedCfgStr = RedactMachineConfig(encodedCfgStr)
	if node.Status.EffectiveConfig != encodedCfgStr {
		log.Debug().Msg("Updating effectiveConfig status")
		err := r.updateNodeStatus(ctx, func(n *talosv1alpha1.Node) {
			n.Status.EffectiveConfig = encodedCfgStr
			n.Status.PatchHierarchy = patchHierarchy
		})
		if err != nil {
			return nil, fmt.Errorf(
				"failed to update Node EffectiveConfig status: %w",
				err,
			)
		}
		return &ctrl.Result{RequeueAfter: Requeue1s}, nil
	}
	return nil, nil
}
