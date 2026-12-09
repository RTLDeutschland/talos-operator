package controller

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"

	talosv1alpha1 "github.com/RTLDeutschland/talos-operator/api/v1alpha1"
	"github.com/samber/lo"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/client-go/tools/clientcmd"
)

// mutateArgoCDSecret is a helper function that generates an Argo CD secret from the first controller node and updates the provided secret with the new data and annotations.
func (r *ClusterReconciler) mutateArgoCDSecret(
	ctx context.Context,
	cluster *talosv1alpha1.Cluster,
	secret *corev1.Secret,
) error {
	node, err := r.getFirstProvisionedControllerNode(ctx, cluster)
	if err != nil {
		return err
	}

	// generate Argo CD secret data from the first controller node
	tCtx, talosClient, err := getTalosClient(ctx, r.Client, node, cluster)
	if err != nil {
		return err
	}
	defer talosClient.Close()
	kubeconfigBytes, err := talosClient.Kubeconfig(tCtx)
	if err != nil {
		return fmt.Errorf("failed to generate kubeconfig: %w", err)
	}

	// parse kubeconfig:
	kubeconfig, err := clientcmd.Load(kubeconfigBytes)
	if err != nil {
		return fmt.Errorf("failed to parse kubeconfig: %w", err)
	}
	if kubeconfig.CurrentContext == "" {
		return fmt.Errorf("kubeconfig has no current context")
	}

	// assemble argo CD config data
	contextData, ok := kubeconfig.Contexts[kubeconfig.CurrentContext]
	if !ok {
		return fmt.Errorf("kubeconfig is missing expected context: %s", kubeconfig.CurrentContext)
	}
	clusterData, ok1 := kubeconfig.Clusters[contextData.Cluster]
	authInfoData, ok2 := kubeconfig.AuthInfos[contextData.AuthInfo]
	if !ok1 || !ok2 {
		return fmt.Errorf(
			"kubeconfig is missing expected data: cluster ok: %t, auth info ok: %t",
			ok1,
			ok2,
		)
	}

	// https://argo-cd.readthedocs.io/en/stable/operator-manual/declarative-setup/#clusters
	argoCDConfig := KV{
		"tlsClientConfig": KV{
			"caData":   clusterData.CertificateAuthorityData,
			"certData": authInfoData.ClientCertificateData,
			"keyData":  authInfoData.ClientKeyData,
			"insecure": false,
		},
	}
	serializedArgoCDConfig, err := json.Marshal(argoCDConfig)
	if err != nil {
		return fmt.Errorf("failed to serialize Argo CD config: %w", err)
	}

	featureOptions := cluster.Spec.Options.ArgoCDSecret

	if secret.Labels == nil {
		secret.Labels = make(map[string]string)
	}
	if len(featureOptions.ExtraLabels) > 0 {
		maps.Copy(secret.Labels, featureOptions.ExtraLabels)
	}
	secret.Labels["argocd.argoproj.io/secret-type"] = "cluster"
	secret.Data = map[string][]byte{
		"name": []byte(
			lo.CoalesceOrEmpty(featureOptions.ClusterNameOverride, cluster.Name),
		),
		"server": []byte(clusterData.Server),
		"config": serializedArgoCDConfig,
	}
	return nil
}
