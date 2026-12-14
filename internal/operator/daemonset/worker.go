/*
Copyright 2024 The Kubernetes Authors.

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

package daemonset

import (
	"fmt"
	"strings"

	corev1 "k8s.io/api/core/v1"

	"k8s.io/utils/ptr"
	nfdv1 "sigs.k8s.io/node-feature-discovery/api/operator/v1"
)

func getWorkerAffinity() *corev1.Affinity {
	return &corev1.Affinity{
		NodeAffinity: &corev1.NodeAffinity{
			RequiredDuringSchedulingIgnoredDuringExecution: &corev1.NodeSelector{
				NodeSelectorTerms: []corev1.NodeSelectorTerm{
					{
						MatchExpressions: []corev1.NodeSelectorRequirement{
							{
								Key:      "node-role.kubernetes.io/master",
								Operator: "DoesNotExist",
							},
							{
								Key:      "kubernetes.io/os",
								Operator: corev1.NodeSelectorOpIn,
								Values:   []string{"linux"},
							},
						},
					},
					{
						MatchExpressions: []corev1.NodeSelectorRequirement{
							{
								Key:      "node-role.kubernetes.io/node",
								Operator: "Exists",
							},
							{
								Key:      "kubernetes.io/os",
								Operator: corev1.NodeSelectorOpIn,
								Values:   []string{"linux"},
							},
						},
					},
				},
			},
		},
	}
}

// getWorkerSecurityContext returns the nfd-worker container security
// context: the operator's hardened context plus the AppArmor profile and
// SELinux options from spec.operand.workerSecurityContext. The override
// cannot change the hardened fields, because WorkerSecurityContext does not
// carry them. An override with an AppArmor profile or SELinux type known to
// turn confinement off, or with a ":" in the SELinux user, role or type, is
// rejected. The lists are not exhaustive: RBAC on the NodeFeatureDiscovery
// object remains the boundary.
func getWorkerSecurityContext(nfdInstance *nfdv1.NodeFeatureDiscovery) (*corev1.SecurityContext, error) {
	sc := &corev1.SecurityContext{
		ReadOnlyRootFilesystem:   ptr.To(true),
		RunAsNonRoot:             ptr.To(true),
		AllowPrivilegeEscalation: ptr.To(false),
		SeccompProfile: &corev1.SeccompProfile{
			Type: "RuntimeDefault",
		},
		Capabilities: &corev1.Capabilities{
			Drop: []corev1.Capability{"ALL"},
		},
	}

	override := nfdInstance.Spec.Operand.WorkerSecurityContext
	if override == nil {
		return sc, nil
	}

	if p := override.AppArmorProfile; p != nil {
		if p.Type == corev1.AppArmorProfileTypeUnconfined {
			return nil, fmt.Errorf("spec.operand.workerSecurityContext.appArmorProfile.type %q is not allowed: nfd-worker must run confined", p.Type)
		}
		if p.LocalhostProfile != nil && refusedLocalhostProfile(*p.LocalhostProfile) {
			return nil, fmt.Errorf("spec.operand.workerSecurityContext.appArmorProfile.localhostProfile %q is not allowed: nfd-worker must run confined", *p.LocalhostProfile)
		}
		sc.AppArmorProfile = p.DeepCopy()
	}

	if o := override.SELinuxOptions; o != nil {
		// go-selinux, which CRI-O and containerd use, joins user, role, type
		// and level with ":" into the process label, so a ":" in user, role
		// or type can set the fields after it: type "spc_t:s0" with level
		// "c0" gives the label system_u:system_r:spc_t:s0:c0. A level
		// contains ":" by design.
		for _, f := range []struct{ name, value string }{
			{"user", o.User},
			{"role", o.Role},
			{"type", o.Type},
		} {
			if strings.Contains(f.value, ":") {
				return nil, fmt.Errorf("spec.operand.workerSecurityContext.seLinuxOptions.%s %q is not allowed: it must not contain \":\"", f.name, f.value)
			}
		}
		// Both types run a container without SELinux confinement.
		switch o.Type {
		case "spc_t", "unconfined_t":
			return nil, fmt.Errorf("spec.operand.workerSecurityContext.seLinuxOptions.type %q is not allowed: nfd-worker must run confined", o.Type)
		}
		sc.SELinuxOptions = o.DeepCopy()
	}

	return sc, nil
}

// refusedLocalhostProfile reports whether the operator refuses a Localhost
// AppArmor profile name that the kernel can resolve to its built-in
// unconfined profile. CRI-O hands the name to the OCI runtime after trimming
// one "localhost/" prefix. The kernel reads the name up to the first NUL
// byte and ignores surrounding whitespace. If no loaded profile has the
// name, the kernel uses the unconfined profile for any prefix of
// "unconfined", such as "u". A leading "&" stacks the profile on the
// runtime's own label and "//&" separates stacked profiles. A leading ":"
// names a policy namespace, which resolves to its unconfined profile when
// no profile name follows. The operator refuses all three forms. It cannot
// see which profiles a node has loaded, so a loaded profile in unconfined or
// complain mode, such as runc on Ubuntu, passes this check.
func refusedLocalhostProfile(name string) bool {
	name = strings.TrimPrefix(name, "localhost/")
	name, _, _ = strings.Cut(name, "\x00")
	name = strings.TrimSpace(name)
	if strings.HasPrefix(name, "&") || strings.HasPrefix(name, ":") || strings.Contains(name, "//&") {
		return true
	}
	return strings.HasPrefix("unconfined", name)
}

func getWorkerVolumeMounts() *[]corev1.VolumeMount {

	containerVolumeMounts := []corev1.VolumeMount{
		{
			Name:      "host-boot",
			MountPath: "/host-boot",
			ReadOnly:  true,
		},
		{
			Name:      "host-os-release",
			MountPath: "/host-etc/os-release",
			ReadOnly:  true,
		},
		{
			Name:      "host-sys",
			MountPath: "/host-sys",
			ReadOnly:  true,
		},
		{
			Name:      "nfd-worker-config",
			MountPath: "/etc/kubernetes/node-feature-discovery",
		},
		{
			Name:      "nfd-hooks",
			MountPath: "/etc/kubernetes/node-feature-discovery/source.d",
			ReadOnly:  true,
		},
		{
			Name:      "nfd-features",
			MountPath: "/etc/kubernetes/node-feature-discovery/features.d",
			ReadOnly:  true,
		},
		{
			Name:      "host-usr-lib",
			MountPath: "/host-usr/lib",
			ReadOnly:  true,
		},
		{
			Name:      "host-lib",
			MountPath: "/host-lib",
			ReadOnly:  true,
		},
		{
			Name:      "host-proc-swaps",
			MountPath: "/host-proc/swaps",
			ReadOnly:  true,
		},
	}

	return &containerVolumeMounts
}

func getWorkerVolumes() []corev1.Volume {
	containerVolume := []corev1.Volume{
		{
			Name: "host-boot",
			VolumeSource: corev1.VolumeSource{
				HostPath: &corev1.HostPathVolumeSource{
					Path: "/boot",
				},
			},
		},
		{
			Name: "host-os-release",
			VolumeSource: corev1.VolumeSource{
				HostPath: &corev1.HostPathVolumeSource{
					Path: "/etc/os-release",
				},
			},
		},
		{
			Name: "host-sys",
			VolumeSource: corev1.VolumeSource{
				HostPath: &corev1.HostPathVolumeSource{
					Path: "/sys",
				},
			},
		},
		{
			Name: "nfd-hooks",
			VolumeSource: corev1.VolumeSource{
				HostPath: &corev1.HostPathVolumeSource{
					Path: "/etc/kubernetes/node-feature-discovery/source.d",
				},
			},
		},
		{
			Name: "nfd-features",
			VolumeSource: corev1.VolumeSource{
				HostPath: &corev1.HostPathVolumeSource{
					Path: "/etc/kubernetes/node-feature-discovery/features.d",
				},
			},
		},
		{
			Name: "nfd-worker-config",
			VolumeSource: corev1.VolumeSource{
				ConfigMap: &corev1.ConfigMapVolumeSource{
					LocalObjectReference: corev1.LocalObjectReference{Name: "nfd-worker"},
					Items: []corev1.KeyToPath{
						{
							Key:  "nfd-worker-conf",
							Path: "nfd-worker.conf",
						},
					},
				},
			},
		},
		{
			Name: "host-usr-lib",
			VolumeSource: corev1.VolumeSource{
				HostPath: &corev1.HostPathVolumeSource{
					Path: "/usr/lib",
				},
			},
		},
		{
			Name: "host-lib",
			VolumeSource: corev1.VolumeSource{
				HostPath: &corev1.HostPathVolumeSource{
					Path: "/lib",
				},
			},
		},
		{
			Name: "host-proc-swaps",
			VolumeSource: corev1.VolumeSource{
				HostPath: &corev1.HostPathVolumeSource{
					Path: "/proc/swaps",
				},
			},
		},
	}
	return containerVolume
}

func getWorkerLabelsAForApp(name string) map[string]string {
	return map[string]string{"app": name}
}

func getWorkerTolerations(nfdInstance *nfdv1.NodeFeatureDiscovery) []corev1.Toleration {
	basicTolerations := []corev1.Toleration{
		{
			Operator: "Exists",
			Effect:   "NoSchedule",
		},
	}

	return append(basicTolerations, nfdInstance.Spec.Operand.WorkerTolerations...)
}
