---
title: "NFD Operator API Reference"
layout: default
sort: 10
---

# API Reference

## Packages
- [nfd.kubernetes.io/v1](#nfdkubernetesiov1)


## nfd.kubernetes.io/v1

Package v1 contains API Schema definitions for the nfd.kubernetes.io v1 API group

### Resource Types
- [NodeFeatureDiscovery](#nodefeaturediscovery)
- [NodeFeatureDiscoveryList](#nodefeaturediscoverylist)



#### ConfigMap



ConfigMap describes configuration options for the NFD worker



_Appears in:_
- [NodeFeatureDiscoverySpec](#nodefeaturediscoveryspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `configData` _string_ | ConfigData holds the NFD configuration file |  |  |


#### NodeFeatureDiscovery



NodeFeatureDiscovery is the Schema for the nodefeaturediscoveries API



_Appears in:_
- [NodeFeatureDiscoveryList](#nodefeaturediscoverylist)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `apiVersion` _string_ | `nfd.kubernetes.io/v1` | | |
| `kind` _string_ | `NodeFeatureDiscovery` | | |
| `metadata` _[ObjectMeta](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#objectmeta-v1-meta)_ | Refer to Kubernetes API documentation for fields of `metadata`. |  |  |
| `spec` _[NodeFeatureDiscoverySpec](#nodefeaturediscoveryspec)_ |  |  |  |
| `status` _[NodeFeatureDiscoveryStatus](#nodefeaturediscoverystatus)_ |  |  |  |


#### NodeFeatureDiscoveryList



NodeFeatureDiscoveryList contains a list of NodeFeatureDiscovery





| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `apiVersion` _string_ | `nfd.kubernetes.io/v1` | | |
| `kind` _string_ | `NodeFeatureDiscoveryList` | | |
| `metadata` _[ListMeta](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#listmeta-v1-meta)_ | Refer to Kubernetes API documentation for fields of `metadata`. |  |  |
| `items` _[NodeFeatureDiscovery](#nodefeaturediscovery) array_ |  |  |  |


#### NodeFeatureDiscoverySpec



NodeFeatureDiscoverySpec defines the desired state of NodeFeatureDiscovery



_Appears in:_
- [NodeFeatureDiscovery](#nodefeaturediscovery)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `operand` _[OperandSpec](#operandspec)_ |  |  | Optional: \{\} <br /> |
| `topologyUpdater` _boolean_ | Deploy the NFD-Topology-Updater<br />NFD-Topology-Updater is a daemon responsible for examining allocated<br />resources on a worker node to account for resources available to be<br />allocated to new pod on a per-zone basis<br />https://kubernetes-sigs.github.io/node-feature-discovery/master/get-started/introduction.html#nfd-topology-updater |  | Optional: \{\} <br /> |
| `instance` _string_ | Instance name. Used to separate annotation namespaces for<br />multiple parallel deployments. |  | Optional: \{\} <br /> |
| `extraLabelNs` _string array_ | ExtraLabelNs defines the list of allowed extra label namespaces<br />By default, only allow labels in the default `feature.node.kubernetes.io` label namespace |  | Optional: \{\} <br /> |
| `resourceLabels` _string array_ | ResourceLabels is ignored. nfd-master removed its -resource-labels<br />flag in NFD v0.17.0; publish extended resources with a<br />NodeFeatureRule (extendedResources) instead. |  | Optional: \{\} <br /> |
| `labelWhiteList` _string_ | LabelWhiteList defines a regular expression<br />for filtering feature labels based on their name.<br />Each label must match against the given regular expression in order to be published. |  | Optional: \{\} <br /> |
| `workerConfig` _[ConfigMap](#configmap)_ | WorkerConfig describes configuration options for the NFD<br />worker. |  | Optional: \{\} <br /> |
| `prunerOnDelete` _boolean_ | PruneOnDelete defines whether the NFD-master prune should be<br />enabled or not. If enabled, the Operator will deploy an NFD-Master prune<br />job that will remove all NFD labels (and other NFD-managed assets such<br />as annotations, extended resources and taints) from the cluster nodes. |  | Optional: \{\} <br /> |
| `enableTaints` _boolean_ | EnableTaints enables the experimental tainting feature<br />This allows keeping nodes with specialized hardware away from running general workloads<br />and instead leave them for workloads that need the specialized hardware. |  | Optional: \{\} <br /> |


#### NodeFeatureDiscoveryStatus



NodeFeatureDiscoveryStatus defines the observed state of NodeFeatureDiscovery



_Appears in:_
- [NodeFeatureDiscovery](#nodefeaturediscovery)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `conditions` _[Condition](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#condition-v1-meta) array_ | Conditions represents the latest available observations of current state. |  | Optional: \{\} <br /> |


#### OperandSpec



OperandSpec describes configuration options for the operand



_Appears in:_
- [NodeFeatureDiscoverySpec](#nodefeaturediscoveryspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `image` _string_ | Image defines the image to pull for the<br />NFD operand. The operator deploys NFD v0.18.0 or newer:<br />v0.17.x rejects its nfd-master -port flag, and older<br />releases read -port as the gRPC port.<br />[defaults to registry.k8s.io/nfd/node-feature-discovery] |  | Pattern: `[a-zA-Z0-9\-]+` <br /> |
| `imagePullPolicy` _string_ | ImagePullPolicy defines Image pull policy for the<br />NFD operand image [defaults to Always] |  | Optional: \{\} <br /> |
| `servicePort` _integer_ | ServicePort specifies the TCP port that nfd-master<br />listens for incoming requests. |  | Optional: \{\} <br /> |
| `workerTolerations` _[Toleration](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#toleration-v1-core) array_ | WorkerTolerations defines tolerations to be applied to the worker Daemonset |  |  |
| `masterTolerations` _[Toleration](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#toleration-v1-core) array_ | MasterTolerations defines tolerations to be applied to the master deployment |  |  |
| `workerEnvs` _[EnvVar](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#envvar-v1-core) array_ | WorkerEnv defines environment variables to be added to the worker Daemonset |  |  |
| `masterEnvs` _[EnvVar](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#envvar-v1-core) array_ | MasterEnv defines environment variables to be added to the master deployment |  |  |
| `workerPriorityClassName` _string_ | WorkerPriorityClassName allows setting a specific priority class for the worker pods |  |  |
| `workerSecurityContext` _[WorkerSecurityContext](#workersecuritycontext)_ | WorkerSecurityContext sets the AppArmor profile and SELinux options of<br />the nfd-worker container, for nodes that confine it with a custom<br />AppArmor profile or SELinux policy. The operator always applies its own<br />worker security context (non-root, read-only root filesystem, no<br />privilege escalation, all capabilities dropped, RuntimeDefault seccomp)<br />and adds only the fields set here; no other securityContext field can<br />be set. Values that can turn confinement off, listed on each<br />field, are rejected by API admission validation. The operator<br />also checks these values during reconciliation: it logs an error<br />and does not create or update the worker DaemonSet until the<br />value changes. |  | Optional: \{\} <br /> |
| `tls` _[OperandTLS](#operandtls)_ | TLS makes every operand serve its metrics and health endpoints over<br />HTTPS. It needs an operand image from master or from a release after<br />the v0.20 series. v0.20.x and older releases exit on the unknown TLS<br />flags. |  | Optional: \{\} <br /> |


#### OperandTLS



OperandTLS names the Secret with the certificate that the operands use
for their metrics and health endpoints.



_Appears in:_
- [OperandSpec](#operandspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `secretName` _string_ | SecretName is the name of a Secret in the namespace of the<br />NodeFeatureDiscovery. The Secret holds the certificate in the tls.crt<br />key and the private key in the tls.key key, as a kubernetes.io/tls<br />Secret from cert-manager does. The operands reload the files when the<br />Secret changes, so a renewed certificate needs no restart. |  | MaxLength: 253 <br />MinLength: 1 <br />Required: \{\} <br /> |


#### WorkerSecurityContext



WorkerSecurityContext holds the nfd-worker container securityContext
fields that a NodeFeatureDiscovery may set.



_Appears in:_
- [OperandSpec](#operandspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `appArmorProfile` _[AppArmorProfile](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#apparmorprofile-v1-core)_ | AppArmorProfile is the AppArmor profile of the nfd-worker container,<br />e.g. type Localhost with the name of a profile loaded on every node<br />the worker runs on. It needs Kubernetes 1.30 or later. The operator<br />refuses type Unconfined and Localhost profile names that the kernel<br />can resolve to its built-in unconfined profile: a prefix of<br />"unconfined" such as "u", and a name that starts with "&" or ":" or<br />contains "//&", after one leading "localhost/" is removed. It does<br />not detect a loaded profile in unconfined or complain mode. |  | Optional: \{\} <br /> |
| `seLinuxOptions` _[SELinuxOptions](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#selinuxoptions-v1-core)_ | SELinuxOptions is the SELinux context of the nfd-worker container.<br />The operator refuses the types spc_t and unconfined_t, and a ":" in<br />user, role or type. |  | Optional: \{\} <br /> |
