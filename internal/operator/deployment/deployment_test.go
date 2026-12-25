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
	"os"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"go.uber.org/mock/gomock"
	appsv1 "k8s.io/api/apps/v1"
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

var _ = Describe("SetMasterDeploymentAsDesired", func() {
	var (
		deploymentAPI DeploymentAPI
	)

	BeforeEach(func() {
		deploymentAPI = NewDeploymentAPI(nil, scheme)
	})

	It("good flow, master deployment object populated with correct values", func() {
		nfdCR := nfdv1.NodeFeatureDiscovery{
			Spec: nfdv1.NodeFeatureDiscoverySpec{
				Operand: nfdv1.OperandSpec{
					Image: "test-image",
				},
			},
		}
		masterDep := appsv1.Deployment{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "nfd-master",
				Namespace: "test-namespace",
			},
			TypeMeta: metav1.TypeMeta{
				Kind:       "Deployment",
				APIVersion: "apps/v1",
			},
		}

		err := deploymentAPI.SetMasterDeploymentAsDesired(&nfdCR, &masterDep)

		Expect(err).To(BeNil())
		expectedYAMLFile, err := os.ReadFile("testdata/test_master_deployment.yaml")
		Expect(err).To(BeNil())
		expectedJSON, err := yaml.YAMLToJSON(expectedYAMLFile)
		Expect(err).To(BeNil())
		testMasterDep := appsv1.Deployment{}
		err = yaml.Unmarshal(expectedJSON, &testMasterDep)
		Expect(err).To(BeNil())
		Expect(masterDep).To(BeComparableTo(testMasterDep))
	})

	It("servicePort sets both the -port flag and the http container port", func() {
		nfdCR := nfdv1.NodeFeatureDiscovery{
			Spec: nfdv1.NodeFeatureDiscoverySpec{
				Operand: nfdv1.OperandSpec{
					Image:       "test-image",
					ServicePort: 12000,
				},
			},
		}
		masterDep := appsv1.Deployment{}

		err := deploymentAPI.SetMasterDeploymentAsDesired(&nfdCR, &masterDep)

		Expect(err).To(BeNil())
		container := masterDep.Spec.Template.Spec.Containers[0]
		Expect(container.Args).To(ContainElement("--port=12000"))
		Expect(container.Ports).To(Equal([]corev1.ContainerPort{{Name: "http", ContainerPort: 12000}}))
		Expect(container.LivenessProbe.HTTPGet.Port.StrVal).To(Equal("http"))
		Expect(container.ReadinessProbe.HTTPGet.Port.StrVal).To(Equal("http"))
	})

	It("resourceLabels is not passed, nfd-master v0.17+ exits on the unknown flag", func() {
		nfdCR := nfdv1.NodeFeatureDiscovery{
			Spec: nfdv1.NodeFeatureDiscoverySpec{
				Operand: nfdv1.OperandSpec{
					Image: "test-image",
				},
				ExtraLabelNs:   []string{"example.com"},
				ResourceLabels: []string{"example.com/resource"},
				LabelWhiteList: "foo",
				EnableTaints:   true,
			},
		}
		masterDep := appsv1.Deployment{}

		err := deploymentAPI.SetMasterDeploymentAsDesired(&nfdCR, &masterDep)

		Expect(err).To(BeNil())
		Expect(masterDep.Spec.Template.Spec.Containers[0].Args).To(Equal([]string{
			"--port=8080",
			"--extra-label-ns=example.com",
			"--label-whitelist=foo",
			"--enable-taints",
		}))
	})
})

var _ = Describe("SetGCDeploymentAsDesired", func() {
	var (
		deploymentAPI DeploymentAPI
	)

	BeforeEach(func() {
		deploymentAPI = NewDeploymentAPI(nil, scheme)
	})

	It("good flow, GC deployment object populated with correct values", func() {
		nfdCR := nfdv1.NodeFeatureDiscovery{
			Spec: nfdv1.NodeFeatureDiscoverySpec{
				Operand: nfdv1.OperandSpec{
					Image: "test-image",
				},
			},
		}
		masterDep := appsv1.Deployment{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "nfd-gc",
				Namespace: "test-namespace",
			},
			TypeMeta: metav1.TypeMeta{
				Kind:       "Deployment",
				APIVersion: "apps/v1",
			},
		}

		err := deploymentAPI.SetGCDeploymentAsDesired(&nfdCR, &masterDep)

		Expect(err).To(BeNil())
		expectedYAMLFile, err := os.ReadFile("testdata/test_gc_deployment.yaml")
		Expect(err).To(BeNil())
		expectedJSON, err := yaml.YAMLToJSON(expectedYAMLFile)
		Expect(err).To(BeNil())
		testMasterDep := appsv1.Deployment{}
		err = yaml.Unmarshal(expectedJSON, &testMasterDep)
		Expect(err).To(BeNil())
		Expect(masterDep).To(BeComparableTo(testMasterDep))
	})

	It("GC deployment uses the image pull policy from the NFD CR", func() {
		nfdCR := nfdv1.NodeFeatureDiscovery{
			Spec: nfdv1.NodeFeatureDiscoverySpec{
				Operand: nfdv1.OperandSpec{
					Image:           "test-image",
					ImagePullPolicy: "IfNotPresent",
				},
			},
		}
		gcDep := appsv1.Deployment{}

		err := deploymentAPI.SetGCDeploymentAsDesired(&nfdCR, &gcDep)

		Expect(err).To(BeNil())
		Expect(gcDep.Spec.Template.Spec.Containers[0].ImagePullPolicy).To(Equal(corev1.PullIfNotPresent))
	})
})

var _ = Describe("DeleteDeployment", func() {
	var (
		ctrl          *gomock.Controller
		clnt          *client.MockClient
		deploymentAPI DeploymentAPI
	)

	BeforeEach(func() {
		ctrl = gomock.NewController(GinkgoT())
		clnt = client.NewMockClient(ctrl)
		deploymentAPI = NewDeploymentAPI(clnt, scheme)
	})

	ctx := context.Background()
	name := "dep-name"
	namespace := "dep-namespace"
	nfdCR := &nfdv1.NodeFeatureDiscovery{
		ObjectMeta: metav1.ObjectMeta{Namespace: namespace, Name: "nfd", UID: "nfd-uid"},
	}
	owner := func(uid types.UID, controller bool) metav1.OwnerReference {
		return metav1.OwnerReference{Kind: "NodeFeatureDiscovery", Name: "nfd", UID: uid, Controller: &controller}
	}
	// existing makes the client return a deployment with these owners.
	existing := func(owners ...metav1.OwnerReference) *appsv1.Deployment {
		dep := &appsv1.Deployment{
			ObjectMeta: metav1.ObjectMeta{
				Namespace:       namespace,
				Name:            name,
				UID:             "dep-uid",
				ResourceVersion: "42",
				OwnerReferences: owners,
			},
		}
		clnt.EXPECT().Get(ctx, ctrlclient.ObjectKey{Namespace: namespace, Name: name}, gomock.Any()).DoAndReturn(
			func(_ interface{}, _ interface{}, obj *appsv1.Deployment, _ ...ctrlclient.GetOption) error {
				dep.DeepCopyInto(obj)
				return nil
			},
		)
		return dep
	}
	uid, resourceVersion := types.UID("dep-uid"), "42"
	preconditions := ctrlclient.Preconditions{UID: &uid, ResourceVersion: &resourceVersion}

	It("deletes a deployment that the NFD CR controls, bound to its UID and resource version", func() {
		clnt.EXPECT().Delete(ctx, existing(owner("nfd-uid", true)), preconditions).Return(nil)

		Expect(deploymentAPI.DeleteDeployment(ctx, nfdCR, name)).To(Succeed())
	})

	// The mock client fails the test on a delete that is not expected.
	DescribeTable("leaves a deployment alone that the NFD CR does not control", func(owners ...metav1.OwnerReference) {
		existing(owners...)

		Expect(deploymentAPI.DeleteDeployment(ctx, nfdCR, name)).To(Succeed())
	},
		Entry("no owner"),
		Entry("controlled by another NFD CR", owner("other-uid", true)),
		Entry("owned but not controlled by the NFD CR", owner("nfd-uid", false)),
	)

	It("deployment is not present in the cluster", func() {
		clnt.EXPECT().Get(ctx, gomock.Any(), gomock.Any()).Return(apierrors.NewNotFound(schema.GroupResource{}, "whatever"))

		Expect(deploymentAPI.DeleteDeployment(ctx, nfdCR, name)).To(Succeed())
	})

	It("deployment is gone before it can be deleted", func() {
		clnt.EXPECT().Delete(ctx, existing(owner("nfd-uid", true)), preconditions).
			Return(apierrors.NewNotFound(schema.GroupResource{}, "whatever"))

		Expect(deploymentAPI.DeleteDeployment(ctx, nfdCR, name)).To(Succeed())
	})

	It("failure to get the deployment", func() {
		clnt.EXPECT().Get(ctx, gomock.Any(), gomock.Any()).Return(fmt.Errorf("some error"))

		Expect(deploymentAPI.DeleteDeployment(ctx, nfdCR, name)).To(MatchError(ContainSubstring("some error")))
	})

	It("deployment changed or was replaced before it can be deleted", func() {
		clnt.EXPECT().Delete(ctx, existing(owner("nfd-uid", true)), preconditions).
			Return(apierrors.NewConflict(schema.GroupResource{}, name, fmt.Errorf("some error")))

		Expect(apierrors.IsConflict(deploymentAPI.DeleteDeployment(ctx, nfdCR, name))).To(BeTrue())
	})
})

var _ = Describe("GetDeployment", func() {
	var (
		ctrl          *gomock.Controller
		clnt          *client.MockClient
		deploymentAPI DeploymentAPI
	)

	BeforeEach(func() {
		ctrl = gomock.NewController(GinkgoT())
		clnt = client.NewMockClient(ctrl)
		deploymentAPI = NewDeploymentAPI(clnt, scheme)
	})

	ctx := context.Background()
	testName := "test-name"
	testNamespace := "test-namespace"

	It("good flow", func() {
		expectedDep := &appsv1.Deployment{
			ObjectMeta: metav1.ObjectMeta{Namespace: testNamespace, Name: testName},
		}
		clnt.EXPECT().Get(ctx, ctrlclient.ObjectKey{Namespace: testNamespace, Name: testName}, gomock.Any()).DoAndReturn(
			func(_ interface{}, _ interface{}, dep *appsv1.Deployment, _ ...ctrlclient.GetOption) error {
				dep.SetName(testName)
				dep.SetNamespace(testNamespace)
				return nil
			},
		)
		res, err := deploymentAPI.GetDeployment(ctx, testNamespace, testName)
		Expect(err).To(BeNil())
		Expect(res).To(Equal(expectedDep))
	})

	It("error flow", func() {
		clnt.EXPECT().Get(ctx, ctrlclient.ObjectKey{Namespace: testNamespace, Name: testName}, gomock.Any()).Return(fmt.Errorf("some error"))
		_, err := deploymentAPI.GetDeployment(ctx, testNamespace, testName)
		Expect(err).To(HaveOccurred())
	})
})

var _ = Describe("getPodsTolerations", func() {
	It("no tolerations defined in the NFD CR", func() {
		nfdCR := nfdv1.NodeFeatureDiscovery{
			Spec: nfdv1.NodeFeatureDiscoverySpec{
				Operand: nfdv1.OperandSpec{},
			},
		}
		expectedTolerations := []corev1.Toleration{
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

		res := getPodsTolerations(&nfdCR)
		Expect(res).To(Equal(expectedTolerations))
	})

	It("tolerations defined in the NFD CR", func() {
		masterTolerations := []corev1.Toleration{
			{
				Key:      "key1",
				Value:    "value1",
				Operator: corev1.TolerationOpEqual,
				Effect:   corev1.TaintEffectNoSchedule,
			},
			{
				Key:      "key1",
				Operator: corev1.TolerationOpEqual,
				Effect:   corev1.TaintEffectNoSchedule,
			},
		}
		nfdCR := nfdv1.NodeFeatureDiscovery{
			Spec: nfdv1.NodeFeatureDiscoverySpec{
				Operand: nfdv1.OperandSpec{
					MasterTolerations: masterTolerations,
				},
			},
		}
		expectedTolerations := []corev1.Toleration{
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
			{
				Key:      "key1",
				Value:    "value1",
				Operator: corev1.TolerationOpEqual,
				Effect:   corev1.TaintEffectNoSchedule,
			},
			{
				Key:      "key1",
				Operator: corev1.TolerationOpEqual,
				Effect:   corev1.TaintEffectNoSchedule,
			},
		}

		res := getPodsTolerations(&nfdCR)
		Expect(res).To(Equal(expectedTolerations))
	})
})

var _ = Describe("getMasterEnvs", func() {
	It("master envs not defined (nil)", func() {
		nfdCR := nfdv1.NodeFeatureDiscovery{
			Spec: nfdv1.NodeFeatureDiscoverySpec{
				Operand: nfdv1.OperandSpec{
					MasterEnvs: nil,
				},
			},
		}

		res := getMasterEnvs(&nfdCR)
		Expect(res).To(Equal(getEnvs()))
	})

	It("master envs is an empty slice", func() {
		nfdCR := nfdv1.NodeFeatureDiscovery{
			Spec: nfdv1.NodeFeatureDiscoverySpec{
				Operand: nfdv1.OperandSpec{
					MasterEnvs: []corev1.EnvVar{},
				},
			},
		}

		res := getMasterEnvs(&nfdCR)
		Expect(res).To(Equal(getEnvs()))
	})

	It("master envs contains value", func() {
		nfdCR := nfdv1.NodeFeatureDiscovery{
			Spec: nfdv1.NodeFeatureDiscoverySpec{
				Operand: nfdv1.OperandSpec{
					MasterEnvs: []corev1.EnvVar{
						{
							Name:  "name1",
							Value: "value1",
						},
						{
							Name:  "name2",
							Value: "value2",
						},
					},
				},
			},
		}
		expectedRes := append(getEnvs(), nfdCR.Spec.Operand.MasterEnvs[0], nfdCR.Spec.Operand.MasterEnvs[1])

		res := getMasterEnvs(&nfdCR)
		Expect(res).To(Equal(expectedRes))
	})
})
