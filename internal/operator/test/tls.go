/*
Copyright 2026 The Kubernetes Authors.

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

package test

import (
	corev1 "k8s.io/api/core/v1"
	nfdv1 "sigs.k8s.io/node-feature-discovery/api/operator/v1"
)

// TLSNodeFeatureDiscovery returns a NodeFeatureDiscovery with
// spec.operand.tls set to the Secret nfd-metrics-tls.
func TLSNodeFeatureDiscovery() *nfdv1.NodeFeatureDiscovery {
	return &nfdv1.NodeFeatureDiscovery{
		Spec: nfdv1.NodeFeatureDiscoverySpec{
			Operand: nfdv1.OperandSpec{
				Image: "test-image",
				TLS:   &nfdv1.OperandTLS{SecretName: "nfd-metrics-tls"},
			},
		},
	}
}

// TLSArgs, TLSVolumeMount and TLSVolume are the flags, mount and volume that
// the Helm chart renders for TLS. The operator must render the same.
var (
	TLSArgs = []string{
		"-tls-cert-file=/etc/kubernetes/node-feature-discovery/certs/tls.crt",
		"-tls-private-key-file=/etc/kubernetes/node-feature-discovery/certs/tls.key",
	}
	TLSVolumeMount = corev1.VolumeMount{
		Name:      "tls-certs",
		MountPath: "/etc/kubernetes/node-feature-discovery/certs",
		ReadOnly:  true,
	}
	TLSVolume = corev1.Volume{
		Name: "tls-certs",
		VolumeSource: corev1.VolumeSource{
			Secret: &corev1.SecretVolumeSource{
				SecretName: "nfd-metrics-tls",
				Items: []corev1.KeyToPath{
					{Key: "tls.crt", Path: "tls.crt"},
					{Key: "tls.key", Path: "tls.key"},
				},
			},
		},
	}
)
