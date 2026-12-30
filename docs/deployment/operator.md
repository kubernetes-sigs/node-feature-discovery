---
title: "NFD Operator"
layout: default
sort: 4
---

# Deployment with NFD Operator
{: .no_toc}

## Table of contents
{: .no_toc .text-delta}

1. TOC
{:toc}

---

The [Node Feature Discovery Operator][nfd-operator] automates installation,
configuration and updates of NFD using a specific NodeFeatureDiscovery custom
resource. This also provides good support for managing NFD as a dependency of
other operators.

See the [NFD Operator API Reference](../reference/generated-operator-api-reference.md)
for the complete NodeFeatureDiscovery API field reference.

## Deployment

Deployment using the
[Node Feature Discovery Operator][nfd-operator]
is recommended to be done via
[operatorhub.io](https://operatorhub.io/operator/nfd-operator).

> **NOTE:** The latest NFD Operator release on operatorhub.io (v0.6.0, 2023)
> does not work with current NFD versions. It starts nfd-worker with the
> `-server` flag (removed in NFD v0.17), probes nfd-master with
> `grpc_health_probe` (not shipped since NFD v0.15), and does not install the
> `nfd.k8s-sigs.io` NodeFeature CRDs or RBAC that current NFD requires. Its own
> deployment also references the sidecar image
> `gcr.io/kubebuilder/kube-rbac-proxy:v0.8.0`, which is no longer available, so
> the operator pod never becomes ready. Until a new operator release is
> published, deploy NFD with [Helm](helm.md) or [Kustomize](kustomize.md).
> With the v0.6.0 operator, set `spec.operand.image` to an NFD release it
> supports, e.g. `registry.k8s.io/nfd/node-feature-discovery:v0.12.1-minimal`.

1. You need to have
   [OLM][OLM]
   installed. If you don't, take a look at the
   [latest release](https://github.com/operator-framework/operator-lifecycle-manager/releases/latest)
   for detailed instructions.
1. Install the operator:

   ```bash
   kubectl create -f https://operatorhub.io/install/nfd-operator.yaml
   ```

1. Create `NodeFeatureDiscovery` object (in `nfd` namespace here):

   ```bash
   cat << EOF | kubectl apply -f -
   apiVersion: v1
   kind: Namespace
   metadata:
     name: nfd
   ---
   apiVersion: nfd.kubernetes.io/v1
   kind: NodeFeatureDiscovery
   metadata:
     name: my-nfd-deployment
     namespace: nfd
   spec:
     operand:
       image: {{ site.container_image }}
       imagePullPolicy: IfNotPresent
   EOF
   ```

## Worker AppArmor profile and SELinux options

On nodes that confine nfd-worker with a custom AppArmor profile or SELinux
policy, set `spec.operand.workerSecurityContext`, for example:

```yaml
spec:
  operand:
    workerSecurityContext:
      appArmorProfile:
        type: Localhost
        localhostProfile: nfd-worker
```

Only `appArmorProfile` and `seLinuxOptions` can be set. The operator keeps
its own worker security context (non-root, read-only root filesystem, no
privilege escalation, all capabilities dropped, `RuntimeDefault` seccomp)
and adds these two fields to it. The profile or policy must be loaded on
every node the worker runs on. `appArmorProfile` needs Kubernetes 1.30 or
later: an older API server drops the field, and nfd-worker runs without the
profile.

The operator refuses values that can turn confinement off:

- AppArmor type `Unconfined`.
- A `Localhost` AppArmor profile name that the kernel can resolve to its
  built-in unconfined profile. The operator drops one leading `localhost/`,
  everything from the first NUL byte and surrounding whitespace, as the
  container runtime and the kernel do. It then refuses a prefix of
  `unconfined` such as `u`, a name that starts with `&` or `:`, and a name
  that contains `//&`.
- The SELinux types `spc_t` and `unconfined_t`, and a `:` in the SELinux
  `user`, `role` or `type`. The container runtime joins the SELinux fields
  with `:` into one label, so a `:` there can set the fields after it.

CEL validation rules in the NodeFeatureDiscovery CRD reject these values
at API admission. The operator also retains its reconciliation-time checks
as a second line of defense: it logs an error that names the field and
does not create or update the nfd-worker DaemonSet until the value changes.

The list is not exhaustive. The operator cannot see which AppArmor profiles a
node has loaded: a loaded profile in unconfined or complain mode, such as
`runc` or `crun` on Ubuntu 26.04, passes the check and enforces nothing. RBAC
on NodeFeatureDiscovery objects remains the security boundary.

## Metrics over HTTPS

To serve the metrics and health endpoints of every NFD daemon over HTTPS,
set `spec.operand.tls.secretName` to a Secret in the namespace of the
NodeFeatureDiscovery, for example:

```yaml
spec:
  operand:
    tls:
      secretName: nfd-metrics-tls
```

The Secret must hold the certificate in the `tls.crt` key and the private key
in the `tls.key` key, as a `kubernetes.io/tls` Secret does. The
[cert-manager example](metrics.md#enabling-https-with-helm) creates one. In
that `Certificate`, set `metadata.namespace` to the namespace of the
NodeFeatureDiscovery.

The daemons reload the files when the Secret changes, so a renewed certificate
needs no restart. Until the Secret exists, the pods wait in `ContainerCreating`
and the NodeFeatureDiscovery reports `Progressing`.

The operand image must come from master or from a release after the v0.20
series. v0.20.x and older releases exit on the unknown TLS flags, so the pods
restart in a loop.

## Uninstallation

If you followed the deployment instructions above you can uninstall NFD with:

```bash
kubectl -n nfd delete NodeFeatureDiscovery my-nfd-deployment
```

Optionally, you can also remove the namespace:

```bash
kubectl delete ns nfd
```

See the [node-feature-discovery-operator][nfd-operator] and [OLM][OLM] project
documentation for instructions for uninstalling the operator and operator
lifecycle manager, respectively.

<!-- Links -->
[nfd-operator]: https://github.com/kubernetes-sigs/node-feature-discovery-operator
[OLM]: https://github.com/operator-framework/operator-lifecycle-manager
