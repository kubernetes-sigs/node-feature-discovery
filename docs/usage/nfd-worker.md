---
title: "NFD-Worker"
layout: default
sort: 4
---

# NFD-Worker
{: .no_toc}

---

NFD-Worker is preferably run as a Kubernetes DaemonSet. This assures
re-labeling on regular intervals capturing changes in the system configuration
and makes sure that new nodes are labeled as they are added to the cluster.
Worker advertises the discovered features by creating or updating a
[NodeFeature](custom-resources.md#nodefeature) object for its node, which
nfd-master processes into node labels.

When run as a daemonset, nodes are re-labeled at an default interval of 60s.
This can be changed by using the
[`core.sleepInterval`](../reference/worker-configuration-reference.md#coresleepinterval)
config option.

## Worker configuration

NFD-Worker supports configuration through a configuration file. The
default location is `/etc/kubernetes/node-feature-discovery/nfd-worker.conf`,
but, this can be changed by specifying the`-config` command line flag.
The configuration file is read only when nfd-worker starts; configuration
changes take effect after the nfd-worker pods are restarted (see the note
below).

Worker configuration file is read inside the container, and thus, Volumes and
VolumeMounts are needed to make your configuration available for NFD. The
preferred method is to use a ConfigMap which provides easy deployment and
re-configurability.

The provided deployment methods (Helm and Kustomize) create an empty configmap
and mount it inside the nfd-worker containers.

In Helm deployments,
[Worker pod parameter](../deployment/helm.md#nfd-worker)
`worker.config` can be used to edit the respective configuration.

In Kustomize deployments, modify the `nfd-worker-conf` ConfigMap with a custom
overlay.

> **NOTE:** dynamic run-time reconfiguration was dropped in NFD v0.17.
> Re-configuration is handled by pod restarts.

See
[nfd-worker configuration file reference](../reference/worker-configuration-reference)
for more details.
The (empty-by-default)
[example config](https://github.com/kubernetes-sigs/node-feature-discovery/blob/{{site.release}}/deployment/components/worker-config/nfd-worker.conf.example)
contains all available configuration options and can be used as a reference
for creating a configuration.

Configuration options can also be specified via the `-options` command line
flag, in which case no mounts need to be used. The same format as in the config
file must be used, i.e. JSON (or YAML). For example:

```bash
-options='{"sources": { "pci": { "deviceClassWhitelist": ["12"] } } }'
```

Configuration options specified from the command line will override those read
from the config file.

## NodeFeature write access

nfd-worker writes only one [NodeFeature](custom-resources.md#nodefeature)
object, the one of its own node. A
[ValidatingAdmissionPolicy][validating-admission-policy] enforces this: the
service account of nfd-worker can create, update or delete a NodeFeature object
only if both the name of the object and its `nfd.node.kubernetes.io/node-name`
label are the name of the node that the pod runs on. The API server reads the
name of the node from the service account token of the pod.

Whether the policy is deployed depends on the deployment method:

- **Helm:** the `worker.nodeFeaturePolicy.enable`
  [parameter](../deployment/helm.md#nfd-worker) controls the policy. The default,
  `auto`, deploys it on Kubernetes v1.32 and later. `true` also deploys it on
  v1.30 and v1.31. There, the `ServiceAccountTokenPodNodeInfo` feature gate of
  kube-apiserver must be enabled, which is the default. If it is disabled,
  nfd-worker cannot write any NodeFeature object. Helm only checks the
  Kubernetes version when it installs or upgrades the chart. `helm template` does
  not ask the cluster for its version, so set it with `--kube-version`.
- **Kustomize:** every overlay that deploys nfd-worker includes the policy and
  needs Kubernetes v1.32 or later. For older versions, see
  [Older Kubernetes versions](../deployment/kustomize.md#older-kubernetes-versions).
- **NFD Operator:** the policy is not deployed.

To deploy the policy, you need permission to manage ValidatingAdmissionPolicy and
ValidatingAdmissionPolicyBinding objects, which are cluster-scoped. Without that
permission, set `worker.nodeFeaturePolicy.enable` to `false`. Otherwise,
installing or upgrading the Helm chart fails.

Kubernetes versions before v1.30 do not support the policy. Without it,
nfd-worker can write all NodeFeature objects in its namespace.

> **NOTE:** Give other clients that write NodeFeature objects a service account
> of their own, see the
> [customization guide](customization-guide.md#nodefeature-custom-resource). The
> policy refuses their requests if they use the service account of nfd-worker.

It is recommended to keep the default, a separate service account for each
component. If nfd-worker shares one with another component, it also has the
permissions of that component. The policy does not limit those:

- With the service account of nfd-master, nfd-worker can change all nodes.
- With the service account of nfd-gc, nfd-worker can delete all NodeFeature
  objects. The Helm chart then leaves delete requests out of the policy, because
  nfd-gc deletes the NodeFeature objects of removed nodes.

<!-- Links -->
[validating-admission-policy]: https://kubernetes.io/docs/reference/access-authn-authz/validating-admission-policy/
