package controller

import (
	"context"
	"fmt"

	tconfig "github.com/siderolabs/talos/pkg/machinery/config"
	talossecrets "github.com/siderolabs/talos/pkg/machinery/config/generate/secrets"
	"go.yaml.in/yaml/v4"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	talosv1alpha1 "github.com/RTLDeutschland/talos-operator/api/v1alpha1"
	. "github.com/RTLDeutschland/talos-operator/api/v1alpha1/constants"
)

// verifyOrGenerateSecretsBundle checks if the cluster either has a secrets bundle, or generates one if it doesn't exist.
func (r *ClusterReconciler) verifyOrGenerateSecretsBundle(
	ctx context.Context,
	cluster *talosv1alpha1.Cluster,
) (*ctrl.Result, error) {
	// set secretsRef if empty
	if cluster.Spec.SecretsRef == "" {
		err := r.updateCluster(ctx, func(c *talosv1alpha1.Cluster) {
			c.Spec.SecretsRef = c.Name + "-secrets"
		})
		if err != nil {
			return nil, fmt.Errorf("error setting default secretsRef: %w", err)
		}
		return &ctrl.Result{RequeueAfter: Requeue1s}, nil
	}

	// generate a secret if secretsRef points to a secret that doesn't exist
	clusterSecret := &corev1.Secret{}
	clusterSecret.Name = cluster.Spec.SecretsRef
	clusterSecret.Namespace = cluster.Namespace
	err := r.Get(ctx, client.ObjectKeyFromObject(clusterSecret), clusterSecret)
	if apierrors.IsNotFound(err) {
		// parse the Talos version contract from the cluster spec
		contract, err := tconfig.ParseContractFromVersion(cluster.Spec.TalosVersionContract)
		if err != nil {
			r.Recorder.Eventf(
				cluster,
				nil,
				corev1.EventTypeWarning,
				EventReasonFailed,
				EventActionSecretReconcile,
				"Error parsing Talos version contract for cluster %s/%s: %v",
				cluster.Namespace,
				cluster.Name,
				err,
			)
			return &ctrl.Result{RequeueAfter: Requeue60s()}, nil
		}

		// TODO: cluster option to disable secrets auto-gen?
		bundle, err := talossecrets.NewBundle(talossecrets.NewClock(), contract)
		if err != nil {
			return nil, fmt.Errorf("error generating new secrets bundle: %w", err)
		}
		secretsYaml, err := yaml.Marshal(bundle)
		if err != nil {
			return nil, fmt.Errorf("error marshalling generated secrets bundle: %w", err)
		}
		clusterSecret.Immutable = new(true)
		clusterSecret.Data = map[string][]byte{"secrets.yaml": secretsYaml}
		err = r.Create(ctx, clusterSecret)
		if err != nil {
			return nil, fmt.Errorf("error saving generated talos secrets bundle: %w", err)
		}
		r.Recorder.Eventf(
			cluster,
			clusterSecret,
			corev1.EventTypeNormal,
			EventReasonCreated,
			EventActionSecretReconcile,
			"Talos secrets bundle generated successfully for cluster %s/%s",
			cluster.Namespace,
			cluster.Name,
		)
	} else if err != nil {
		return nil, fmt.Errorf("error fetching cluster secrets bundle: %w", err)
	}

	// validate the cluster secrets bundle
	_, err = getSecrets(ctx, r.Client, cluster)
	if err != nil {
		r.Recorder.Eventf(
			cluster,
			nil,
			corev1.EventTypeWarning,
			EventReasonFailed,
			EventActionSecretReconcile,
			"Error validating cluster secrets bundle for cluster %s/%s: %v",
			cluster.Namespace,
			cluster.Name,
			err,
		)
		return &ctrl.Result{RequeueAfter: Requeue60s()}, nil
	}

	return nil, nil
}
