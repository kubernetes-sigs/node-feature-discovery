# nfd-operator

![Version: 0.1.0](https://img.shields.io/badge/Version-0.1.0-informational?style=flat-square) ![Type: application](https://img.shields.io/badge/Type-application-informational?style=flat-square) ![AppVersion: master](https://img.shields.io/badge/AppVersion-master-informational?style=flat-square)

The Node Feature Discovery Operator is a Kubernetes operator that deploys and
manages the Node Feature Discovery (NFD) lifecycle.

**Homepage:** <https://github.com/kubernetes-sigs/node-feature-discovery>

## Source Code

* <https://github.com/kubernetes-sigs/node-feature-discovery>

## Values

| Key | Type | Default | Description |
|-----|------|---------|-------------|
| namespace | string | `"node-feature-discovery-operator"` |  |
| image.repository | string | `"gcr.io/k8s-staging-nfd/node-feature-discovery-operator"` |  |
| image.pullPolicy | string | `"Always"` |  |
| imagePullSecrets | list | `[]` |  |
| nameOverride | string | `""` |  |
| fullnameOverride | string | `""` |  |
| namespaceOverride | string | `""` |  |
| enableNodeFeatureApi | bool | `false` |  |
| nfd.image.repository | string | `"registry.k8s.io/nfd/node-feature-discovery"` |  |
| nfd.image.tag | string | `"v0.19.0"` |  |

