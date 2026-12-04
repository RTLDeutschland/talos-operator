# TL;DR / Quick Start

Hello and welcome to the documentation for the Talos operator! This guide is intended to help you quickly get up and running with the basic features of the operator.

## Installation

To install the operator:

```bash
helm upgrade --install --create-namespace -n talos-operator-system \
  --set image.repository=git.sapphiccode.net/sapphiccode/talos-operator \
  talos-operator oci://git.sapphiccode.net/sapphiccode/talos-operator/helm/talos-operator --version 1.1.2-dev
```

and to install kubectl-talos:

```bash
nix shell github:rtldeutschland/talos-operator/v1.1.2-dev#kubectl-talos # (will compile)
# OR
mise use -g 'gh:RTLDeutschland/talos-operator[bin=kubectl-talos]'
```

or, find the kubectl-talos binary here: https://github.com/RTLDeutschland/talos-operator/releases.

If all went well, you should see the operator pod running:

```bash
$ kubectl get pods -n talos-operator-system
NAME                              READY   STATUS    RESTARTS   AGE
talos-operator-7d9b47d496-5x6mm   1/1     Running   0          18s
```

## Creating a new cluster

Next, we're going to set up a new Talos cluster using the operator.

The following assumes you have completed the [Talos Getting Started guide](https://docs.siderolabs.com/talos/v1.14/getting-started/getting-started) up to "Step 5: Learn about your installation disks". We'll take it from there.

The base assumptions at this point are:

- You have `talosctl`, `kubectl` and `kubectl-talos` installed.
- You have one or more nodes in maintenance mode, and know their DHCP IP addresses.
- You have created an image using the [Talos Image Factory](https://factory.talos.dev/).
  - The image ID in question can be found under "Upgrading Talos Linux" in the final screen of the image factory. It looks like this: `factory.talos.dev/nocloud-installer/ce4c980550dd2ab1b17bbf2b08801c7eb59418eafe8f279833297925d67c7515:v1.14.7`
- You know which disks you want to install to.
- You have an IP address reserved for the control plane, or a load balancer in place.

With those in mind, let's create a bare-minimum Cluster resource.

```yaml
apiVersion: talos.rtl.de/v1alpha1
kind: Cluster
metadata:
  name: athena
spec:
  talosVersionContract: v1.14 # at time of writing, update this
  kubernetesVersion: v1.37.2 # again, update this
  domain: p1.internal # cluster FQDN becomes https://athena.p1.internal:6443, configure your load balancer / DNS & cluster VIP accordingly.
  controlPlanePatches:
    - |
      apiVersion: v1alpha1
      kind: Layer2VIPConfig
      name: 192.168.3.247
      link: eth0
  patches:
    - |
      apiVersion: v1alpha1
      kind: UnattendedInstallConfig
      installer:
        image: factory.talos.dev/nocloud-installer/ce4c980550dd2ab1b17bbf2b08801c7eb59418eafe8f279833297925d67c7515:v1.14.7
      provisioning:
        diskSelector:
          match: disk.dev_path == "/dev/sda"
        wipe: true
---
apiVersion: v1alpha1
kind: Node
metadata:
  name: athena-control-plane-1
spec:
  clusterRef: athena
  role: controlplane
---
apiVersion: v1alpha1
kind: Node
metadata:
  name: athena-worker-1
spec:
  clusterRef: athena
  role: worker
```

`kubectl apply -f resources.yaml` and it's in the cluster. Let's go over what we've done here:

We created a `Cluster` resource named `athena`, specifying the cluster's domain, our Talos version contract, desired Kubernetes version, and two patches.

We also defined two `Node` resources, one control plane and one worker. Of course, you can specify as many controlplanes and workers as you'd like, this is just for the sake of example.

**What are we patching against?** If you've used `talosctl` before, you've seen the base generated configuration when you run `talosctl gen config`, one `controlplane.yaml` and one `worker.yaml`. The operator internally uses the same mechanism to generate a "sane defaults" configuration, specifically `talosctl gen config --talos-version v1.14`, as per our example. This is what `talosVersionContract` really means. You can run clusters with `talosVersionContract: v1.13`, and still use an unattended install image of `v1.14.7`. This just means you are generating a v1.13 base configuration and patching against that instead, but you are still *running* v1.14.7.

In our example we have written two patches against a v1.14 base configuration: one for the `controlplane.yaml`, and one that applies to both `controlplane.yaml` and `worker.yaml`. These patches tell the controlplane to use a virtual IP of our choosing, and tell both VMs to use the specified install image and disk for installation and upgrades.

Of course, if your VMs are using NVMe storage, change this to `/dev/nvme0n1`. Because these are VMs, we also know the first interface will be `eth0`. If your machines are not VMs at all, adjust the disk and link selectors accordingly (see the Talos guide for more details). If your machines are not homogenous, move the install configuration to `Node.spec.patches` and adjust it for each node individually.

In the next step, we will provision these configurations against the Talos VMs, which will apply the patched configurations against the actual nodes in maintenance mode.

## Provisioning the nodes

To provision the nodes we will use `kubectl-talos`. This tool allows us to interact with the Talos operator and tell it to provision the nodes. This is where the DHCP IPs you've written down earlier becomes important.

```bash
kubectl talos provision athena-control-plane-1 192.168.3.97
kubectl talos provision athena-worker-1 192.168.3.184
```

What are we doing here? Each resource has a hidden `operation` field at the top-level that gives instructions to the Talos operator. By running `kubectl talos provision`, we are actually patching the respective Node resource with `{"operation": {"type": "Provision", "provision": {"address": "192.168.3.97"}}}` (for example). The operator will then move this field to the Node's `status`, and iterate on it until the request is complete.

`kubectl talos` will helpfully watch the operation until it is complete, but you can also see it progress from `kubectl get nodes.talos.rtl.de`. You should eventually see the `OPERATION PHASE` change to `Done`, and `PROVISIONED` change to `True`.

Sending an interrupt to `kubectl talos` will not stop the operation, it will continue in the background. You can also use `kubectl talos --watch=false` to start operations without watching them.

## Bootstrapping the cluster

If all went well, you should eventually see one of the control plane nodes' `OPERATION` change to `Bootstrap`. The operator has detected an unprovisioned cluster and has automatically bootstrapped it for you.

Watching the dashboard with `kubectl talos dashboard athena-control-plane-1`, you should see the node eventually become Ready with all the API components booting up.

Congratulations! You now have an operational Talos Kubernetes cluster.

In the process of doing this, the operator has created a few secrets for you:

```bash
$ kubectl get secrets
NAME                 TYPE     DATA   AGE
athena-kubeconfig    Opaque   1      28s
athena-secrets       Opaque   1      6m34s
athena-talosconfig   Opaque   1      28s
```

These are your admin `kubeconfig`, `talosctl gen secrets`, and the `talosconfig` for use with talosctl, respectively. In using `kubectl talos dashboard`, `kubectl talos` actually already used the `talosconfig` behind the scenes.

## What now?

At this point, your cluster is up and running. Have a look around the `kubectl talos` interface and [you'll find many useful features](./5.1-kubectl_plugin.md), like the `dashboard` command mentioned above.

You can also directly run `kubectl` against the new cluster: `kubectl talos kubectl athena -- kubectl get nodes -o wide`. This is fetching the `kubeconfig` secret on demand and running a new `kubectl` with that kubeconfig.

For more operator-side features, have a look at [cluster options](./4-cluster_resource.md#specoptions).
