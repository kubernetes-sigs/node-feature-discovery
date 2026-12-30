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

package deployment

import (
	"context"
	"fmt"
	"strings"

	"k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"

	nfdv1 "sigs.k8s.io/node-feature-discovery/api/operator/v1"
	"sigs.k8s.io/node-feature-discovery/internal/operator/operandtls"
)

const (
	// defaultPort is the single HTTP port (metrics and /healthz) that every
	// NFD component serves on since v0.18.
	defaultPort int = 8080
)

//go:generate go tool mockgen -source=deployment.go -package=deployment -destination=mock_deployment.go DeploymentAPI

type DeploymentAPI interface {
	SetMasterDeploymentAsDesired(nfdInstance *nfdv1.NodeFeatureDiscovery, masterDep *v1.Deployment) error
	SetGCDeploymentAsDesired(nfdInstance *nfdv1.NodeFeatureDiscovery, gcDep *v1.Deployment) error
	DeleteDeployment(ctx context.Context, namespace, name string) error
	GetDeployment(ctx context.Context, namespace, name string) (*v1.Deployment, error)
}

type deployment struct {
	client client.Client
	scheme *runtime.Scheme
}

func NewDeploymentAPI(client client.Client, scheme *runtime.Scheme) DeploymentAPI {
	return &deployment{
		client: client,
		scheme: scheme,
	}
}

func (d *deployment) SetMasterDeploymentAsDesired(nfdInstance *nfdv1.NodeFeatureDiscovery, masterDep *v1.Deployment) error {
	standartLabels := map[string]string{"app": "nfd-master"}
	masterDep.Labels = standartLabels

	masterDep.Spec = v1.DeploymentSpec{
		Replicas: ptr.To[int32](1),
		Selector: &metav1.LabelSelector{
			MatchLabels: standartLabels,
		},
		Template: corev1.PodTemplateSpec{
			ObjectMeta: metav1.ObjectMeta{
				Labels: standartLabels,
			},
			Spec: corev1.PodSpec{
				ServiceAccountName: "nfd-master",
				DNSPolicy:          corev1.DNSClusterFirstWithHostNet,
				RestartPolicy:      corev1.RestartPolicyAlways,
				Tolerations:        getPodsTolerations(nfdInstance),
				Affinity:           getPodsAffinity(),
				Containers: []corev1.Container{
					{
						Name:            "nfd-master",
						Image:           nfdInstance.Spec.Operand.ImagePath(),
						ImagePullPolicy: getImagePullPolicy(nfdInstance),
						Command: []string{
							"nfd-master",
						},
						Args:            append(getArgs(nfdInstance), operandtls.Args(nfdInstance)...),
						Env:             getMasterEnvs(nfdInstance),
						SecurityContext: getMasterSecurityContext(),
						LivenessProbe:   getLivenessProbe(nfdInstance),
						ReadinessProbe:  getReadinessProbe(nfdInstance),
						Ports:           getPorts(getMasterPort(nfdInstance)),
						VolumeMounts:    operandtls.VolumeMounts(nfdInstance),
					},
				},
				Volumes: operandtls.Volumes(nfdInstance),
			},
		},
	}
	return controllerutil.SetControllerReference(nfdInstance, masterDep, d.scheme)
}

func (d *deployment) SetGCDeploymentAsDesired(nfdInstance *nfdv1.NodeFeatureDiscovery, gcDep *v1.Deployment) error {
	gcDep.Labels = map[string]string{"app": "nfd"}
	matchLabels := map[string]string{"app": "nfd-gc"}
	gcDep.Spec = v1.DeploymentSpec{
		Replicas: ptr.To[int32](1),
		Selector: &metav1.LabelSelector{
			MatchLabels: matchLabels,
		},
		Template: corev1.PodTemplateSpec{
			ObjectMeta: metav1.ObjectMeta{
				Labels: matchLabels,
			},
			Spec: corev1.PodSpec{
				ServiceAccountName: "nfd-gc",
				DNSPolicy:          corev1.DNSClusterFirstWithHostNet,
				RestartPolicy:      corev1.RestartPolicyAlways,
				Containers: []corev1.Container{
					{
						Name:            "nfd-gc",
						Image:           nfdInstance.Spec.Operand.ImagePath(),
						ImagePullPolicy: getImagePullPolicy(nfdInstance),
						Command: []string{
							"nfd-gc",
						},
						Args:            operandtls.Args(nfdInstance),
						Env:             getEnvs(),
						SecurityContext: getGCSecurityContext(),
						LivenessProbe:   getLivenessProbe(nfdInstance),
						ReadinessProbe:  getReadinessProbe(nfdInstance),
						Ports:           getPorts(defaultPort),
						VolumeMounts:    operandtls.VolumeMounts(nfdInstance),
					},
				},
				Volumes: operandtls.Volumes(nfdInstance),
			},
		},
	}
	return controllerutil.SetControllerReference(nfdInstance, gcDep, d.scheme)
}

func (d *deployment) DeleteDeployment(ctx context.Context, namespace, name string) error {
	dep := v1.Deployment{
		ObjectMeta: metav1.ObjectMeta{
			Namespace: namespace,
			Name:      name,
		},
	}
	err := d.client.Delete(ctx, &dep)
	if err != nil && client.IgnoreNotFound(err) != nil {
		return fmt.Errorf("failed to delete deployment %s/%s: %w", namespace, name, err)
	}
	return nil
}

func (d *deployment) GetDeployment(ctx context.Context, namespace, name string) (*v1.Deployment, error) {
	dep := &v1.Deployment{}
	err := d.client.Get(ctx, client.ObjectKey{Namespace: namespace, Name: name}, dep)
	return dep, err
}

func getPodsTolerations(nfdInstance *nfdv1.NodeFeatureDiscovery) []corev1.Toleration {
	basicTolerations := []corev1.Toleration{
		{
			Key:      "node-role.kubernetes.io/master",
			Operator: corev1.TolerationOpEqual,
			Effect:   corev1.TaintEffectNoSchedule,
		},
		{
			Key:      "node-role.kubernetes.io/control-plane",
			Operator: corev1.TolerationOpEqual,
			Effect:   corev1.TaintEffectNoSchedule,
		},
	}

	return append(basicTolerations, nfdInstance.Spec.Operand.MasterTolerations...)
}

func getPodsAffinity() *corev1.Affinity {
	return &corev1.Affinity{
		NodeAffinity: &corev1.NodeAffinity{
			PreferredDuringSchedulingIgnoredDuringExecution: []corev1.PreferredSchedulingTerm{
				{
					Preference: corev1.NodeSelectorTerm{
						MatchExpressions: []corev1.NodeSelectorRequirement{
							{
								Key:      "node-role.kubernetes.io/master",
								Operator: corev1.NodeSelectorOpIn,
								Values:   []string{""},
							},
						},
					},
					Weight: 1,
				},
				{
					Preference: corev1.NodeSelectorTerm{
						MatchExpressions: []corev1.NodeSelectorRequirement{
							{
								Key:      "node-role.kubernetes.io/control-plane",
								Operator: corev1.NodeSelectorOpIn,
								Values:   []string{""},
							},
						},
					},
					Weight: 1,
				},
			},
		},
	}
}

func getImagePullPolicy(nfdInstance *nfdv1.NodeFeatureDiscovery) corev1.PullPolicy {
	if nfdInstance.Spec.Operand.ImagePullPolicy != "" {
		return corev1.PullPolicy(nfdInstance.Spec.Operand.ImagePullPolicy)
	}
	return corev1.PullAlways
}

// getMasterPort returns the nfd-master HTTP port: spec.operand.servicePort
// when set, otherwise the NFD default.
func getMasterPort(nfdInstance *nfdv1.NodeFeatureDiscovery) int {
	if nfdInstance.Spec.Operand.ServicePort != 0 {
		return nfdInstance.Spec.Operand.ServicePort
	}
	return defaultPort
}

// getArgs does not pass spec.resourceLabels: nfd-master dropped the
// -resource-labels flag in NFD v0.17.0 and exits on unknown flags. Extended
// resources are managed with NodeFeatureRule objects instead.
func getArgs(nfdInstance *nfdv1.NodeFeatureDiscovery) []string {
	args := make([]string, 0, 4)
	args = append(args, fmt.Sprintf("--port=%d", getMasterPort(nfdInstance)))
	if len(nfdInstance.Spec.ExtraLabelNs) != 0 {
		args = append(args, fmt.Sprintf("--extra-label-ns=%s", strings.Join(nfdInstance.Spec.ExtraLabelNs, ",")))
	}

	if strings.TrimSpace(nfdInstance.Spec.LabelWhiteList) != "" {
		args = append(args, fmt.Sprintf("--label-whitelist=%s", nfdInstance.Spec.LabelWhiteList))
	}

	if nfdInstance.Spec.EnableTaints {
		args = append(args, "--enable-taints")
	}

	return args
}

func getEnvs() []corev1.EnvVar {
	return []corev1.EnvVar{
		{
			Name: "NODE_NAME",
			ValueFrom: &corev1.EnvVarSource{
				FieldRef: &corev1.ObjectFieldSelector{
					FieldPath: "spec.nodeName",
				},
			},
		},
	}
}

func getMasterEnvs(nfdInstance *nfdv1.NodeFeatureDiscovery) []corev1.EnvVar {
	return append(getEnvs(), nfdInstance.Spec.Operand.MasterEnvs...)
}

func getMasterSecurityContext() *corev1.SecurityContext {
	return &corev1.SecurityContext{
		RunAsNonRoot: ptr.To(true),
		SeccompProfile: &corev1.SeccompProfile{
			Type: corev1.SeccompProfileTypeRuntimeDefault,
		},
		ReadOnlyRootFilesystem: ptr.To(true),
		Capabilities: &corev1.Capabilities{
			Drop: []corev1.Capability{"ALL"},
		},
		AllowPrivilegeEscalation: ptr.To(false),
	}
}

func getGCSecurityContext() *corev1.SecurityContext {
	return &corev1.SecurityContext{
		RunAsNonRoot:           ptr.To(true),
		ReadOnlyRootFilesystem: ptr.To(true),
		Capabilities: &corev1.Capabilities{
			Drop: []corev1.Capability{"ALL"},
		},
		AllowPrivilegeEscalation: ptr.To(false),
	}
}

func getLivenessProbe(nfdInstance *nfdv1.NodeFeatureDiscovery) *corev1.Probe {
	return &corev1.Probe{
		InitialDelaySeconds: 10,
		ProbeHandler:        getHealthzProbeHandler(nfdInstance),
	}
}

func getReadinessProbe(nfdInstance *nfdv1.NodeFeatureDiscovery) *corev1.Probe {
	return &corev1.Probe{
		InitialDelaySeconds: 5,
		FailureThreshold:    10,
		ProbeHandler:        getHealthzProbeHandler(nfdInstance),
	}
}

func getHealthzProbeHandler(nfdInstance *nfdv1.NodeFeatureDiscovery) corev1.ProbeHandler {
	return corev1.ProbeHandler{
		HTTPGet: &corev1.HTTPGetAction{
			Path: "/healthz",
			Port: intstr.IntOrString{
				Type:   intstr.String,
				StrVal: "http",
			},
			Scheme: operandtls.ProbeScheme(nfdInstance),
		},
	}
}

func getPorts(port int) []corev1.ContainerPort {
	return []corev1.ContainerPort{
		{
			ContainerPort: int32(port),
			Name:          "http",
		},
	}
}
