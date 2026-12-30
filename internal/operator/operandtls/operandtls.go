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

// Package operandtls turns spec.operand.tls into the pod spec parts that
// make an operand serve its metrics and health endpoints over HTTPS. Each
// function returns nil, or the HTTP default, when TLS is not set, so callers
// use the result without a condition. The names and paths match the Helm
// chart.
package operandtls

import (
	corev1 "k8s.io/api/core/v1"

	nfdv1 "sigs.k8s.io/node-feature-discovery/api/operator/v1"
)

const (
	volumeName = "tls-certs"
	mountPath  = "/etc/kubernetes/node-feature-discovery/certs"
)

// Args returns the operand flags that point at the certificate and key.
func Args(nfdInstance *nfdv1.NodeFeatureDiscovery) []string {
	if nfdInstance.Spec.Operand.TLS == nil {
		return nil
	}
	return []string{
		"-tls-cert-file=" + mountPath + "/" + corev1.TLSCertKey,
		"-tls-private-key-file=" + mountPath + "/" + corev1.TLSPrivateKeyKey,
	}
}

// ProbeScheme returns the scheme of the httpGet probes on the metrics port.
// The empty scheme means HTTP.
func ProbeScheme(nfdInstance *nfdv1.NodeFeatureDiscovery) corev1.URIScheme {
	if nfdInstance.Spec.Operand.TLS == nil {
		return ""
	}
	return corev1.URISchemeHTTPS
}

// VolumeMounts returns the mount of the TLS Secret volume.
func VolumeMounts(nfdInstance *nfdv1.NodeFeatureDiscovery) []corev1.VolumeMount {
	if nfdInstance.Spec.Operand.TLS == nil {
		return nil
	}
	return []corev1.VolumeMount{
		{
			Name:      volumeName,
			MountPath: mountPath,
			ReadOnly:  true,
		},
	}
}

// Volumes returns the volume of the TLS Secret with only the tls.crt and
// tls.key keys. The mount uses no subPath, so the kubelet updates both files
// on renewal.
func Volumes(nfdInstance *nfdv1.NodeFeatureDiscovery) []corev1.Volume {
	if nfdInstance.Spec.Operand.TLS == nil {
		return nil
	}
	return []corev1.Volume{
		{
			Name: volumeName,
			VolumeSource: corev1.VolumeSource{
				Secret: &corev1.SecretVolumeSource{
					SecretName: nfdInstance.Spec.Operand.TLS.SecretName,
					Items: []corev1.KeyToPath{
						{Key: corev1.TLSCertKey, Path: corev1.TLSCertKey},
						{Key: corev1.TLSPrivateKeyKey, Path: corev1.TLSPrivateKeyKey},
					},
				},
			},
		},
	}
}
