---
title: "Image Compatibility API Reference"
layout: default
sort: 9
---

# API Reference

## Packages
- [image-compatibility.nfd.k8s-sigs.io/v1alpha1](#image-compatibilitynfdk8s-sigsiov1alpha1)


## image-compatibility.nfd.k8s-sigs.io/v1alpha1

Package v1alpha1 defines image compatibility metadata stored in OCI artifacts.

### Resource Types
- [Spec](#spec)



#### Compatibility



Compatibility represents image compatibility metadata
that describe the image requirements for the host and OS.



_Appears in:_
- [Spec](#spec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `rules` _[GroupRule](./generated-nfd-api-reference.md#grouprule) array_ | Rules defines the rules evaluated against discovered node features,<br />using the same rule format as NodeFeatureGroup. |  |  |
| `weight` _integer_ | Weight specifies the node affinity weight of the compatibility set. |  |  |
| `tag` _string_ | Tag enables grouping or distinguishing between compatibility sets. |  |  |
| `description` _string_ | Description of the compatibility set. |  |  |


#### Spec



Spec represents image compatibility metadata associated with a container
image through an OCI artifact. It is not a Kubernetes resource and does
not contain apiVersion or kind fields.





| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `version` _string_ | Version specifies the version of the compatibility specification (v1alpha1). |  |  |
| `compatibilities` _[Compatibility](#compatibility) array_ | List of compatibility sets. |  |  |
