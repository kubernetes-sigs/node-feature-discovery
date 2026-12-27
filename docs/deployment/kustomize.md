---
title: "Kustomize"
layout: default
sort: 2
---

# Deployment with Kustomize
{: .no_toc}

## Table of contents
{: .no_toc .text-delta}

1. TOC
{:toc}

---

[Kustomize](https://github.com/kubernetes-sigs/kustomize) can be used to
deploy NFD. Customization of the deployment is done by maintaining
declarative overlays on top of the base overlays in NFD.

To follow the deployment instructions here,
[kubectl](https://kubernetes.io/docs/tasks/tools/install-kubectl) v1.24 or
later is required. The overlays that deploy nfd-worker need Kubernetes v1.32 or
later, see [Older Kubernetes versions](#older-kubernetes-versions).

The kustomize overlays provided in the repo can be used directly:

```bash
kubectl apply -k "https://github.com/kubernetes-sigs/node-feature-discovery/deployment/overlays/default?ref={{ site.release }}"
```

This will required RBAC rules and deploy nfd-master (as a deployment) and
nfd-worker (as daemonset) in the `node-feature-discovery` namespace.

> **NOTE:** nfd-topology-updater is not deployed as part of the `default`
> overlay. Refer to the [Master Worker Topologyupdater](#master-worker-topologyupdater)
> and [Topologyupdater](#topologyupdater) below.

Alternatively you can clone the repository and customize the deployment by
creating your own overlays. See [kustomize][kustomize] for more information
about managing deployment configurations.

## Overlays

The NFD repository hosts a set of overlays for different usages and deployment
scenarios under
[`deployment/overlays`](https://github.com/kubernetes-sigs/node-feature-discovery/blob/{{site.release}}/deployment/overlays)

- [`default`](https://github.com/kubernetes-sigs/node-feature-discovery/blob/{{site.release}}/deployment/overlays/default):
  default deployment of nfd-worker as a daemonset, described above
- [`default-job`](https://github.com/kubernetes-sigs/node-feature-discovery/blob/{{site.release}}/deployment/overlays/default-job):
  see [Worker one-shot](#worker-one-shot) below
- [`master-worker-topologyupdater`](https://github.com/kubernetes-sigs/node-feature-discovery/blob/{{site.release}}/deployment/overlays/master-worker-topologyupdater):
  see [Master Worker Topologyupdater](#master-worker-topologyupdater) below
- [`topologyupdater`](https://github.com/kubernetes-sigs/node-feature-discovery/blob/{{site.release}}/deployment/overlays/topologyupdater):
  see [Topology Updater](#topologyupdater) below
- [`prometheus`](https://github.com/kubernetes-sigs/node-feature-discovery/blob/{{site.release}}/deployment/overlays/prometheus):
  see [Metrics](#metrics) below
- [`default-tls`](https://github.com/kubernetes-sigs/node-feature-discovery/blob/{{site.release}}/deployment/overlays/default-tls):
  see [Metrics over HTTPS](#metrics-over-https) below
- [`prometheus-tls`](https://github.com/kubernetes-sigs/node-feature-discovery/blob/{{site.release}}/deployment/overlays/prometheus-tls):
  see [Metrics over HTTPS](#metrics-over-https) below
- [`prune`](https://github.com/kubernetes-sigs/node-feature-discovery/blob/{{site.release}}/deployment/overlays/prune):
  clean up the cluster after uninstallation, see
  [Removing feature labels](uninstallation.md#removing-feature-labels)
- [`samples/custom-rules`](https://github.com/kubernetes-sigs/node-feature-discovery/blob/{{site.release}}/deployment/overlays/samples/custom-rules):
  an example for spicing up the default deployment with a separately managed
  configmap of custom labeling rules, see
  [Custom feature source](../usage/features.md#custom) for more information about
  custom node labels

### Worker one-shot

Feature discovery can alternatively be configured as a one-shot job.
The `default-job` overlay may be used to achieve this:

```bash
NUM_NODES=$(kubectl get no -o jsonpath='{.items[*].metadata.name}' | wc -w)
kubectl kustomize "https://github.com/kubernetes-sigs/node-feature-discovery/deployment/overlays/default-job?ref={{ site.release }}" | \
    sed s"/NUM_NODES/$NUM_NODES/" | \
    kubectl apply -f -
```

The example above creates one Job that runs as many worker pods as there are
nodes in the cluster (including control-plane nodes, which only get a pod if
they are not tainted). Note that
this approach does not guarantee running once on every node. For example,
tainted, non-ready nodes or some other reasons in Job scheduling may cause some
node(s) will run extra job instance(s) to satisfy the request.

### Master Worker Topologyupdater

NFD-Master, nfd-worker and nfd-topology-updater can be configured to be
deployed as separate pods. The `master-worker-topologyupdater` overlay may be
used to achieve this:

```bash
kubectl apply -k "https://github.com/kubernetes-sigs/node-feature-discovery/deployment/overlays/master-worker-topologyupdater?ref={{ site.release }}"

```

### Topologyupdater

To deploy just nfd-topology-updater (without nfd-master and nfd-worker)
use the `topologyupdater` overlay:

```bash
kubectl apply -k "https://github.com/kubernetes-sigs/node-feature-discovery/deployment/overlays/topologyupdater?ref={{ site.release }}"

```

NFD-Topology-Updater can be configured along with the `default` overlay
(which deploys nfd-worker and nfd-master) where all the software components
are deployed as separate pods;

```bash

kubectl apply -k "https://github.com/kubernetes-sigs/node-feature-discovery/deployment/overlays/default?ref={{ site.release }}"
kubectl apply -k "https://github.com/kubernetes-sigs/node-feature-discovery/deployment/overlays/topologyupdater?ref={{ site.release }}"

```

### Metrics

To allow [prometheus operator][prometheus-operator]
to scrape metrics from node-feature-discovery,
run the following command:

```bash
kubectl apply -k "https://github.com/kubernetes-sigs/node-feature-discovery/deployment/overlays/default?ref={{ site.release }}"
kubectl apply -k "https://github.com/kubernetes-sigs/node-feature-discovery/deployment/overlays/prometheus?ref={{ site.release }}"
```

### Metrics over HTTPS

The `default-tls` overlay deploys the `default` overlay with the metrics and
health endpoints served over HTTPS. Every daemon reads the certificate and key
from the `tls.crt` and `tls.key` keys of a Secret named `nfd-metrics-tls` in
the `node-feature-discovery` namespace. That namespace does not exist until an
overlay creates it, so create the namespace first, then the Secret, then apply
the overlays. The [cert-manager example](metrics.md#enabling-https-with-helm)
creates the Secret.

The `prometheus-tls` overlay makes the PodMonitor scrape every NFD daemon over
HTTPS. Prometheus checks the certificate against `ca.crt` in the same Secret,
and the certificate must name `nfd-metrics.node-feature-discovery.svc`.

```bash
kubectl create namespace node-feature-discovery
# Create the nfd-metrics-tls Secret in it.
kubectl apply -k "https://github.com/kubernetes-sigs/node-feature-discovery/deployment/overlays/default-tls?ref={{ site.release }}"
kubectl apply -k "https://github.com/kubernetes-sigs/node-feature-discovery/deployment/overlays/prometheus-tls?ref={{ site.release }}"
```

To serve another overlay over HTTPS, create your own overlay that builds on it
and adds the `metrics-tls` component. For example, in a clone of the
repository:

```yaml
apiVersion: kustomize.config.k8s.io/v1beta1
kind: Kustomization

namespace: node-feature-discovery

resources:
- ../master-worker-topologyupdater

components:
- ../../components/metrics-tls
```

If your overlay lists the `metrics-tls` component together with the `common`
or `topology-updater` components, list `metrics-tls` last. Those components
create the volume lists that `metrics-tls` appends to.

### Older Kubernetes versions

The overlays that deploy nfd-worker include an admission policy that
[limits its write access](../usage/nfd-worker.md#nodefeature-write-access). The
policy is the only part of these overlays that needs Kubernetes v1.32 or later.
To deploy NFD on an older version, use [Helm](helm.md), or create your own
overlay that leaves the policy out:

```yaml
apiVersion: kustomize.config.k8s.io/v1beta1
kind: Kustomization

resources:
- https://github.com/kubernetes-sigs/node-feature-discovery/deployment/overlays/default?ref={{ site.release }}

patches:
- target:
    group: admissionregistration.k8s.io
  patch: |
    $patch: delete
    kind: ValidatingAdmissionPolicy
    metadata:
      name: nfd-worker-own-node
```

> **NOTE:** The policy applies to service accounts with the name `nfd-worker`. If
> your overlay renames the service account, for example with `namePrefix`, patch
> the match condition of the policy as well. Otherwise, the policy has no effect.

## Uninstallation

Simplest way is to invoke `kubectl delete` on the overlay that was used for
deployment.  Beware that this will also delete the namespace that NFD is
running in. For example, in case the default overlay from the repo was used:

```bash
kubectl delete -k "https://github.com/kubernetes-sigs/node-feature-discovery/deployment/overlays/default?ref={{ site.release }}"
```

Alternatively you can delete created objects one-by-one, depending on the type
of deployment, for example (default overlay):

```bash
NFD_NS=node-feature-discovery
kubectl -n $NFD_NS delete ds nfd-worker
kubectl -n $NFD_NS delete deploy nfd-master nfd-gc
kubectl -n $NFD_NS delete sa nfd-master nfd-worker nfd-gc
kubectl -n $NFD_NS delete role,rolebinding nfd-worker
kubectl delete clusterrole nfd-master nfd-gc
kubectl delete clusterrolebinding nfd-master nfd-gc
kubectl delete validatingadmissionpolicy,validatingadmissionpolicybinding nfd-worker-own-node
```

This leaves the nfd-master and nfd-worker ConfigMaps (their names have a hash
suffix), the NFD CRDs and the namespace in place.

<!-- Links -->
[kustomize]: https://github.com/kubernetes-sigs/kustomize
[prometheus-operator]: https://github.com/prometheus-operator/prometheus-operator
