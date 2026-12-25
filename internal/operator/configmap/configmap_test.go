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
	"os"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"go.uber.org/mock/gomock"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	ctrlclient "sigs.k8s.io/controller-runtime/pkg/client"
	nfdv1 "sigs.k8s.io/node-feature-discovery/api/operator/v1"
	"sigs.k8s.io/node-feature-discovery/internal/operator/client"
	"sigs.k8s.io/yaml"
)

var _ = Describe("SetWorkerDaemonsetAsDesired", func() {
	var (
		configmapAPI ConfigMapAPI
	)

	BeforeEach(func() {
		configmapAPI = NewConfigMapAPI(nil, scheme)
	})

	ctx := context.Background()

	It("worker config populated with correct values", func() {
		discoveryYAML, err := os.ReadFile("testdata/nfd.kubernetes.io_v1_nodefeaturediscovery.yaml")
		Expect(err).To(BeNil())
		discoveryJSON, err := yaml.YAMLToJSON(discoveryYAML)
		Expect(err).To(BeNil())
		actualNfdCR := nfdv1.NodeFeatureDiscovery{}
		err = yaml.Unmarshal(discoveryJSON, &actualNfdCR)
		Expect(err).To(BeNil())

		actualWorkerCM := corev1.ConfigMap{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "nfd-worker",
				Namespace: "test-namespace",
			},
			TypeMeta: metav1.TypeMeta{
				Kind:       "ConfigMap",
				APIVersion: "v1",
			},
		}

		err = configmapAPI.SetWorkerConfigMapAsDesired(ctx, &actualNfdCR, &actualWorkerCM)
		Expect(err).To(BeNil())
		expectedYAMLFile, err := os.ReadFile("testdata/test_worker_configmap.yaml")
		Expect(err).To(BeNil())
		expectedJSON, err := yaml.YAMLToJSON(expectedYAMLFile)
		Expect(err).To(BeNil())
		expectedWorkerCM := corev1.ConfigMap{}
		err = yaml.Unmarshal(expectedJSON, &expectedWorkerCM)
		Expect(err).To(BeNil())
		Expect(&expectedWorkerCM).To(BeComparableTo(&actualWorkerCM))
	})
})

var _ = Describe("DeleteConfigMap", func() {
	var (
		ctrl  *gomock.Controller
		clnt  *client.MockClient
		cmAPI ConfigMapAPI
	)

	BeforeEach(func() {
		ctrl = gomock.NewController(GinkgoT())
		clnt = client.NewMockClient(ctrl)
		cmAPI = NewConfigMapAPI(clnt, scheme)
	})

	ctx := context.Background()
	name := "cm-name"
	namespace := "cm-namespace"
	nfdCR := &nfdv1.NodeFeatureDiscovery{
		ObjectMeta: metav1.ObjectMeta{Namespace: namespace, Name: "nfd", UID: "nfd-uid"},
	}
	owner := func(uid types.UID, controller bool) metav1.OwnerReference {
		return metav1.OwnerReference{Kind: "NodeFeatureDiscovery", Name: "nfd", UID: uid, Controller: &controller}
	}
	// existing makes the client return a configmap with these owners.
	existing := func(owners ...metav1.OwnerReference) *corev1.ConfigMap {
		cm := &corev1.ConfigMap{
			ObjectMeta: metav1.ObjectMeta{
				Namespace:       namespace,
				Name:            name,
				UID:             "cm-uid",
				ResourceVersion: "42",
				OwnerReferences: owners,
			},
		}
		clnt.EXPECT().Get(ctx, ctrlclient.ObjectKey{Namespace: namespace, Name: name}, gomock.Any()).DoAndReturn(
			func(_ interface{}, _ interface{}, obj *corev1.ConfigMap, _ ...ctrlclient.GetOption) error {
				cm.DeepCopyInto(obj)
				return nil
			},
		)
		return cm
	}
	uid, resourceVersion := types.UID("cm-uid"), "42"
	preconditions := ctrlclient.Preconditions{UID: &uid, ResourceVersion: &resourceVersion}

	It("deletes a configmap that the NFD CR controls, bound to its UID and resource version", func() {
		clnt.EXPECT().Delete(ctx, existing(owner("nfd-uid", true)), preconditions).Return(nil)

		Expect(cmAPI.DeleteConfigMap(ctx, nfdCR, name)).To(Succeed())
	})

	// The mock client fails the test on a delete that is not expected.
	DescribeTable("leaves a configmap alone that the NFD CR does not control", func(owners ...metav1.OwnerReference) {
		existing(owners...)

		Expect(cmAPI.DeleteConfigMap(ctx, nfdCR, name)).To(Succeed())
	},
		Entry("no owner"),
		Entry("controlled by another NFD CR", owner("other-uid", true)),
		Entry("owned but not controlled by the NFD CR", owner("nfd-uid", false)),
	)

	It("configmap is not present in the cluster", func() {
		clnt.EXPECT().Get(ctx, gomock.Any(), gomock.Any()).Return(apierrors.NewNotFound(schema.GroupResource{}, "whatever"))

		Expect(cmAPI.DeleteConfigMap(ctx, nfdCR, name)).To(Succeed())
	})

	It("configmap is gone before it can be deleted", func() {
		clnt.EXPECT().Delete(ctx, existing(owner("nfd-uid", true)), preconditions).
			Return(apierrors.NewNotFound(schema.GroupResource{}, "whatever"))

		Expect(cmAPI.DeleteConfigMap(ctx, nfdCR, name)).To(Succeed())
	})

	It("failure to get the configmap", func() {
		clnt.EXPECT().Get(ctx, gomock.Any(), gomock.Any()).Return(fmt.Errorf("some error"))

		Expect(cmAPI.DeleteConfigMap(ctx, nfdCR, name)).To(MatchError(ContainSubstring("some error")))
	})

	It("configmap changed or was replaced before it can be deleted", func() {
		clnt.EXPECT().Delete(ctx, existing(owner("nfd-uid", true)), preconditions).
			Return(apierrors.NewConflict(schema.GroupResource{}, name, fmt.Errorf("some error")))

		Expect(apierrors.IsConflict(cmAPI.DeleteConfigMap(ctx, nfdCR, name))).To(BeTrue())
	})
})
