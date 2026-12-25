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
	"context"
	"fmt"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"

	nfdv1 "sigs.k8s.io/node-feature-discovery/api/operator/v1"
)

//go:generate go tool mockgen -source=daemonset.go -package=daemonset -destination=mock_daemonset.go DaemonsetAPI

type DaemonsetAPI interface {
	SetTopologyDaemonsetAsDesired(ctx context.Context, nfdInstance *nfdv1.NodeFeatureDiscovery, topologyDS *appsv1.DaemonSet) error
	SetWorkerDaemonsetAsDesired(ctx context.Context, nfdInstance *nfdv1.NodeFeatureDiscovery, workerDS *appsv1.DaemonSet) error
	DeleteDaemonSet(ctx context.Context, nfdInstance *nfdv1.NodeFeatureDiscovery, name string) error
	GetDaemonSet(ctx context.Context, namespace, name string) (*appsv1.DaemonSet, error)
}

type daemonset struct {
	client client.Client
	scheme *runtime.Scheme
}

func NewDaemonsetAPI(client client.Client, scheme *runtime.Scheme) DaemonsetAPI {
	return &daemonset{
		client: client,
		scheme: scheme,
	}
}

func (d *daemonset) SetTopologyDaemonsetAsDesired(ctx context.Context, nfdInstance *nfdv1.NodeFeatureDiscovery, topologyDS *appsv1.DaemonSet) error {
	topologyDS.Labels = map[string]string{"app": "nfd"}

	podLabels := map[string]string{"app": "nfd-topology-updater"}
	topologyDS.Spec = appsv1.DaemonSetSpec{
		Selector: &metav1.LabelSelector{
			MatchLabels: podLabels,
		},
		Template: corev1.PodTemplateSpec{
			ObjectMeta: metav1.ObjectMeta{
				Labels: podLabels,
			},
			Spec: corev1.PodSpec{
				ServiceAccountName: "nfd-topology-updater",
				DNSPolicy:          corev1.DNSClusterFirstWithHostNet,
				Containers: []corev1.Container{
					{
						Name:            "nfd-topology-updater",
						Image:           nfdInstance.Spec.Operand.ImagePath(),
						ImagePullPolicy: getImagePullPolicy(nfdInstance),
						Command: []string{
							"nfd-topology-updater",
						},
						Args:            getArgs(nfdInstance),
						Env:             getTopologyEnvs(),
						SecurityContext: getSecurityContext(),
						VolumeMounts:    getVolumeMounts(),
					},
				},
				Volumes: getVolumes(),
			},
		},
	}
	return controllerutil.SetControllerReference(nfdInstance, topologyDS, d.scheme)
}

// DeleteDaemonSet deletes the daemonset if nfdInstance controls it. The
// preconditions bind the request to the object that was checked: if it changed
// or was replaced since, the call deletes nothing and returns a conflict error.
func (d *daemonset) DeleteDaemonSet(ctx context.Context, nfdInstance *nfdv1.NodeFeatureDiscovery, name string) error {
	ds, err := d.GetDaemonSet(ctx, nfdInstance.Namespace, name)
	if err == nil && metav1.IsControlledBy(ds, nfdInstance) {
		err = d.client.Delete(ctx, ds, client.Preconditions{UID: &ds.UID, ResourceVersion: &ds.ResourceVersion})
	}
	if client.IgnoreNotFound(err) != nil {
		return fmt.Errorf("failed to delete daemonset %s/%s: %w", nfdInstance.Namespace, name, err)
	}
	return nil
}

func (d *daemonset) GetDaemonSet(ctx context.Context, namespace, name string) (*appsv1.DaemonSet, error) {
	ds := &appsv1.DaemonSet{}
	err := d.client.Get(ctx, client.ObjectKey{Namespace: namespace, Name: name}, ds)
	return ds, err
}

func getImagePullPolicy(nfdInstance *nfdv1.NodeFeatureDiscovery) corev1.PullPolicy {
	if nfdInstance.Spec.Operand.ImagePullPolicy != "" {
		return corev1.PullPolicy(nfdInstance.Spec.Operand.ImagePullPolicy)
	}
	return corev1.PullAlways
}

func getArgs(nfdInstance *nfdv1.NodeFeatureDiscovery) []string {
	return []string{
		"-podresources-socket=/host-var/lib/kubelet/pod-resources/kubelet.sock",
		"-sleep-interval=3s",
	}
}

func getWorkerEnvs(nfdInstance *nfdv1.NodeFeatureDiscovery) []corev1.EnvVar {
	basicEnvVars := getBasicEnvs()
	return append(basicEnvVars, nfdInstance.Spec.Operand.WorkerEnvs...)
}

func getBasicEnvs() []corev1.EnvVar {
	return []corev1.EnvVar{
		{
			Name: "NODE_NAME",
			ValueFrom: &corev1.EnvVarSource{
				FieldRef: &corev1.ObjectFieldSelector{
					FieldPath: "spec.nodeName",
				},
			},
		},
		{
			Name: "POD_NAME",
			ValueFrom: &corev1.EnvVarSource{
				FieldRef: &corev1.ObjectFieldSelector{
					FieldPath: "metadata.name",
				},
			},
		},
		{
			Name: "POD_UID",
			ValueFrom: &corev1.EnvVarSource{
				FieldRef: &corev1.ObjectFieldSelector{
					FieldPath: "metadata.uid",
				},
			},
		},
	}

}

func getTopologyEnvs() []corev1.EnvVar {
	nodeAddressEnv := corev1.EnvVar{
		Name: "NODE_ADDRESS",
		ValueFrom: &corev1.EnvVarSource{
			FieldRef: &corev1.ObjectFieldSelector{
				FieldPath: "status.hostIP",
			},
		},
	}
	return append(getBasicEnvs(), nodeAddressEnv)
}

func getSecurityContext() *corev1.SecurityContext {
	return &corev1.SecurityContext{
		RunAsUser: ptr.To[int64](0),
		SELinuxOptions: &corev1.SELinuxOptions{
			Type: "container_runtime_t",
		},
		ReadOnlyRootFilesystem: ptr.To(true),
		Capabilities: &corev1.Capabilities{
			Drop: []corev1.Capability{"ALL"},
		},
		AllowPrivilegeEscalation: ptr.To(true),
	}
}

func getVolumeMounts() []corev1.VolumeMount {
	return []corev1.VolumeMount{
		{
			Name:      "kubelet-podresources-sock",
			MountPath: "/host-var/lib/kubelet/pod-resources/kubelet.sock",
		},
		{
			Name:      "host-sys",
			MountPath: "/host-sys",
		},
		{
			Name:      "kubelet-state-files",
			MountPath: "/host-var/lib/kubelet",
			ReadOnly:  true,
		},
	}
}

func getVolumes() []corev1.Volume {
	return []corev1.Volume{
		{
			Name: "kubelet-podresources-sock",
			VolumeSource: corev1.VolumeSource{
				HostPath: &corev1.HostPathVolumeSource{
					Path: "/var/lib/kubelet/pod-resources/kubelet.sock",
					Type: ptr.To[corev1.HostPathType](corev1.HostPathSocket),
				},
			},
		},
		{
			Name: "host-sys",
			VolumeSource: corev1.VolumeSource{
				HostPath: &corev1.HostPathVolumeSource{
					Path: "/sys",
					Type: ptr.To[corev1.HostPathType](corev1.HostPathDirectory),
				},
			},
		},
		{
			Name: "kubelet-state-files",
			VolumeSource: corev1.VolumeSource{
				HostPath: &corev1.HostPathVolumeSource{
					Path: "/var/lib/kubelet",
					Type: ptr.To[corev1.HostPathType](corev1.HostPathDirectory),
				},
			},
		},
	}
}

func (d *daemonset) SetWorkerDaemonsetAsDesired(ctx context.Context, nfdInstance *nfdv1.NodeFeatureDiscovery, workerDS *appsv1.DaemonSet) error {
	securityContext, err := getWorkerSecurityContext(nfdInstance)
	if err != nil {
		return err
	}

	workerDS.Labels = map[string]string{"app": "nfd"}

	workerDS.Spec = appsv1.DaemonSetSpec{
		Selector: &metav1.LabelSelector{
			MatchLabels: getWorkerLabelsAForApp("nfd-worker"),
		},
		Template: corev1.PodTemplateSpec{
			ObjectMeta: metav1.ObjectMeta{
				Labels: getWorkerLabelsAForApp("nfd-worker"),
			},
			Spec: corev1.PodSpec{
				Tolerations: getWorkerTolerations(nfdInstance),
				Affinity:    getWorkerAffinity(),

				ServiceAccountName: "nfd-worker",
				DNSPolicy:          corev1.DNSClusterFirstWithHostNet,
				Containers: []corev1.Container{
					{
						Env:             getWorkerEnvs(nfdInstance),
						Image:           nfdInstance.Spec.Operand.ImagePath(),
						Name:            "nfd-worker",
						Command:         []string{"nfd-worker"},
						Args:            []string{},
						VolumeMounts:    *getWorkerVolumeMounts(),
						ImagePullPolicy: getImagePullPolicy(nfdInstance),
						SecurityContext: securityContext,
					},
				},
				Volumes:           getWorkerVolumes(),
				PriorityClassName: nfdInstance.Spec.Operand.WorkerPriorityClassName,
			},
		},
	}
	return controllerutil.SetControllerReference(nfdInstance, workerDS, d.scheme)
}
