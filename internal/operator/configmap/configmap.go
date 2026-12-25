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

package configmap

import (
	"context"
	"fmt"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	nfdv1 "sigs.k8s.io/node-feature-discovery/api/operator/v1"
)

//go:generate go tool mockgen -source=configmap.go -package=configmap -destination=mock_configmap.go ConfigMapAPI

type ConfigMapAPI interface {
	SetWorkerConfigMapAsDesired(ctx context.Context, nfdInstance *nfdv1.NodeFeatureDiscovery, workerCM *corev1.ConfigMap) error
	DeleteConfigMap(ctx context.Context, nfdInstance *nfdv1.NodeFeatureDiscovery, name string) error
}

type configMap struct {
	client client.Client
	scheme *runtime.Scheme
}

func NewConfigMapAPI(client client.Client, scheme *runtime.Scheme) ConfigMapAPI {
	return &configMap{
		client: client,
		scheme: scheme,
	}
}

func (c *configMap) SetWorkerConfigMapAsDesired(ctx context.Context, nfdInstance *nfdv1.NodeFeatureDiscovery, cm *corev1.ConfigMap) error {

	cm.Data = map[string]string{"nfd-worker-conf": nfdInstance.Spec.WorkerConfig.ConfigData}

	return controllerutil.SetControllerReference(nfdInstance, cm, c.scheme)
}

// DeleteConfigMap deletes the configmap if nfdInstance controls it. The
// preconditions bind the request to the object that was checked: if it changed
// or was replaced since, the call deletes nothing and returns a conflict error.
func (c *configMap) DeleteConfigMap(ctx context.Context, nfdInstance *nfdv1.NodeFeatureDiscovery, name string) error {
	cm := &corev1.ConfigMap{}
	err := c.client.Get(ctx, client.ObjectKey{Namespace: nfdInstance.Namespace, Name: name}, cm)
	if err == nil && metav1.IsControlledBy(cm, nfdInstance) {
		err = c.client.Delete(ctx, cm, client.Preconditions{UID: &cm.UID, ResourceVersion: &cm.ResourceVersion})
	}
	if client.IgnoreNotFound(err) != nil {
		return fmt.Errorf("failed to delete configmap %s/%s: %w", nfdInstance.Namespace, name, err)
	}
	return nil
}
