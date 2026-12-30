/*
Copyright 2021. The Kubernetes Authors.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package v1

import (
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// NodeFeatureDiscoverySpec defines the desired state of NodeFeatureDiscovery
// +k8s:openapi-gen=true
type NodeFeatureDiscoverySpec struct {
	// +optional
	Operand OperandSpec `json:"operand"`

	// Deploy the NFD-Topology-Updater
	// NFD-Topology-Updater is a daemon responsible for examining allocated
	// resources on a worker node to account for resources available to be
	// allocated to new pod on a per-zone basis
	// https://kubernetes-sigs.github.io/node-feature-discovery/master/get-started/introduction.html#nfd-topology-updater
	// +optional
	TopologyUpdater bool `json:"topologyUpdater"`

	// Instance name. Used to separate annotation namespaces for
	// multiple parallel deployments.
	// +optional
	Instance string `json:"instance"`

	// ExtraLabelNs defines the list of allowed extra label namespaces
	// By default, only allow labels in the default `feature.node.kubernetes.io` label namespace
	// +nullable
	// +kubebuilder:validation:Optional
	ExtraLabelNs []string `json:"extraLabelNs,omitempty"`

	// ResourceLabels is ignored. nfd-master removed its -resource-labels
	// flag in NFD v0.17.0; publish extended resources with a
	// NodeFeatureRule (extendedResources) instead.
	// +nullable
	// +kubebuilder:validation:Optional
	ResourceLabels []string `json:"resourceLabels,omitempty"`

	// LabelWhiteList defines a regular expression
	// for filtering feature labels based on their name.
	// Each label must match against the given regular expression in order to be published.
	// +nullable
	// +kubebuilder:validation:Optional
	LabelWhiteList string `json:"labelWhiteList,omitempty"`

	// WorkerConfig describes configuration options for the NFD
	// worker.
	// +optional
	WorkerConfig ConfigMap `json:"workerConfig"`

	// PruneOnDelete defines whether the NFD-master prune should be
	// enabled or not. If enabled, the Operator will deploy an NFD-Master prune
	// job that will remove all NFD labels (and other NFD-managed assets such
	// as annotations, extended resources and taints) from the cluster nodes.
	// +optional
	PruneOnDelete bool `json:"prunerOnDelete"`

	// EnableTaints enables the experimental tainting feature
	// This allows keeping nodes with specialized hardware away from running general workloads
	// and instead leave them for workloads that need the specialized hardware.
	// +optional
	EnableTaints bool `json:"enableTaints"`
}

// OperandSpec describes configuration options for the operand
type OperandSpec struct {
	// Image defines the image to pull for the
	// NFD operand. The operator deploys NFD v0.18.0 or newer:
	// v0.17.x rejects its nfd-master -port flag, and older
	// releases read -port as the gRPC port.
	// [defaults to registry.k8s.io/nfd/node-feature-discovery]
	// +kubebuilder:validation:Pattern=[a-zA-Z0-9\-]+
	Image string `json:"image,omitempty"`

	// ImagePullPolicy defines Image pull policy for the
	// NFD operand image [defaults to Always]
	// +kubebuilder:validation:Optional
	ImagePullPolicy string `json:"imagePullPolicy,omitempty"`

	// ServicePort specifies the TCP port that nfd-master
	// listens for incoming requests.
	// +kubebuilder:validation:Optional
	ServicePort int `json:"servicePort"`

	// WorkerTolerations defines tolerations to be applied to the worker Daemonset
	WorkerTolerations []corev1.Toleration `json:"workerTolerations,omitempty"`

	// MasterTolerations defines tolerations to be applied to the master deployment
	MasterTolerations []corev1.Toleration `json:"masterTolerations,omitempty"`

	// WorkerEnv defines environment variables to be added to the worker Daemonset
	WorkerEnvs []corev1.EnvVar `json:"workerEnvs,omitempty"`

	// MasterEnv defines environment variables to be added to the master deployment
	MasterEnvs []corev1.EnvVar `json:"masterEnvs,omitempty"`

	// WorkerPriorityClassName allows setting a specific priority class for the worker pods
	WorkerPriorityClassName string `json:"workerPriorityClassName,omitempty"`

	// WorkerSecurityContext sets the AppArmor profile and SELinux options of
	// the nfd-worker container, for nodes that confine it with a custom
	// AppArmor profile or SELinux policy. The operator always applies its own
	// worker security context (non-root, read-only root filesystem, no
	// privilege escalation, all capabilities dropped, RuntimeDefault seccomp)
	// and adds only the fields set here; no other securityContext field can
	// be set. Values that can turn confinement off, listed on each
	// field, are rejected by API admission validation. The operator
	// also checks these values during reconciliation: it logs an error
	// and does not create or update the worker DaemonSet until the
	// value changes.
	// +optional
	WorkerSecurityContext *WorkerSecurityContext `json:"workerSecurityContext,omitempty"`

	// TLS makes every operand serve its metrics and health endpoints over
	// HTTPS. It needs an operand image from master or from a release after
	// the v0.20 series. v0.20.x and older releases exit on the unknown TLS
	// flags.
	// +optional
	TLS *OperandTLS `json:"tls,omitempty"`
}

// OperandTLS names the Secret with the certificate that the operands use
// for their metrics and health endpoints.
type OperandTLS struct {
	// SecretName is the name of a Secret in the namespace of the
	// NodeFeatureDiscovery. The Secret holds the certificate in the tls.crt
	// key and the private key in the tls.key key, as a kubernetes.io/tls
	// Secret from cert-manager does. The operands reload the files when the
	// Secret changes, so a renewed certificate needs no restart.
	// +required
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=253
	SecretName string `json:"secretName"`
}

// WorkerSecurityContext holds the nfd-worker container securityContext
// fields that a NodeFeatureDiscovery may set.
// +kubebuilder:validation:XValidation:rule="!has(self.appArmorProfile) || self.appArmorProfile.type != 'Unconfined'",message="AppArmor type Unconfined is not allowed",fieldPath=".appArmorProfile.type"
// +kubebuilder:validation:XValidation:rule="!has(self.seLinuxOptions) || !has(self.seLinuxOptions.type) || !(self.seLinuxOptions.type in ['spc_t', 'unconfined_t'])",message="Unconfined SELinux types are not allowed",fieldPath=".seLinuxOptions.type"
// +kubebuilder:validation:XValidation:rule="!has(self.seLinuxOptions) || !has(self.seLinuxOptions.user) || !self.seLinuxOptions.user.contains(':')",message="SELinux user must not contain a colon",fieldPath=".seLinuxOptions.user"
// +kubebuilder:validation:XValidation:rule="!has(self.seLinuxOptions) || !has(self.seLinuxOptions.role) || !self.seLinuxOptions.role.contains(':')",message="SELinux role must not contain a colon",fieldPath=".seLinuxOptions.role"
// +kubebuilder:validation:XValidation:rule="!has(self.seLinuxOptions) || !has(self.seLinuxOptions.type) || !self.seLinuxOptions.type.contains(':')",message="SELinux type must not contain a colon",fieldPath=".seLinuxOptions.type"
// +kubebuilder:validation:XValidation:rule="!has(self.appArmorProfile) || !has(self.appArmorProfile.localhostProfile) || [(self.appArmorProfile.localhostProfile.startsWith('localhost/') ? self.appArmorProfile.localhostProfile.substring(10) : self.appArmorProfile.localhostProfile).split('\\u0000', 2)[0].trim()].all(profile, !'unconfined'.startsWith(profile) && !profile.startsWith('&') && !profile.startsWith(':') && !profile.contains('//&'))",message="AppArmor localhost profile must not disable confinement",fieldPath=".appArmorProfile.localhostProfile"
type WorkerSecurityContext struct {
	// AppArmorProfile is the AppArmor profile of the nfd-worker container,
	// e.g. type Localhost with the name of a profile loaded on every node
	// the worker runs on. It needs Kubernetes 1.30 or later. The operator
	// refuses type Unconfined and Localhost profile names that the kernel
	// can resolve to its built-in unconfined profile: a prefix of
	// "unconfined" such as "u", and a name that starts with "&" or ":" or
	// contains "//&", after one leading "localhost/" is removed. It does
	// not detect a loaded profile in unconfined or complain mode.
	// +optional
	AppArmorProfile *corev1.AppArmorProfile `json:"appArmorProfile,omitempty"`

	// SELinuxOptions is the SELinux context of the nfd-worker container.
	// The operator refuses the types spc_t and unconfined_t, and a ":" in
	// user, role or type.
	// +optional
	SELinuxOptions *corev1.SELinuxOptions `json:"seLinuxOptions,omitempty"`
}

// ConfigMap describes configuration options for the NFD worker
type ConfigMap struct {
	// ConfigData holds the NFD configuration file
	ConfigData string `json:"configData"`
}

// NodeFeatureDiscoveryStatus defines the observed state of NodeFeatureDiscovery
// +k8s:openapi-gen=true
type NodeFeatureDiscoveryStatus struct {
	// Conditions represents the latest available observations of current state.
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:path=nodefeaturediscoveries,scope=Namespaced

// NodeFeatureDiscovery is the Schema for the nodefeaturediscoveries API
type NodeFeatureDiscovery struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec   NodeFeatureDiscoverySpec   `json:"spec,omitempty"`
	Status NodeFeatureDiscoveryStatus `json:"status,omitempty"`
}

// +kubebuilder:object:root=true
// +k8s:deepcopy-gen:interfaces=k8s.io/apimachinery/pkg/runtime.Object

// NodeFeatureDiscoveryList contains a list of NodeFeatureDiscovery
type NodeFeatureDiscoveryList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []NodeFeatureDiscovery `json:"items"`
}

// ImagePath returns a compiled full valid image string
func (o *OperandSpec) ImagePath() string {
	return o.Image
}

// ImagePolicy returns a valid corev1.PullPolicy from the string in the CR
func (o *OperandSpec) ImagePolicy(pullPolicy string) corev1.PullPolicy {
	switch corev1.PullPolicy(pullPolicy) {
	case corev1.PullAlways:
		return corev1.PullAlways
	case corev1.PullNever:
		return corev1.PullNever
	}
	return corev1.PullIfNotPresent
}

// Data returns a valid ConfigMap name
func (c *ConfigMap) Data() string {
	return c.ConfigData
}
