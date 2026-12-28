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

package new_controllers

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/go-logr/logr"
	"github.com/go-logr/logr/funcr"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"go.uber.org/mock/gomock"
	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/utils/ptr"
	ctrlclient "sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
	nfdv1 "sigs.k8s.io/node-feature-discovery/api/operator/v1"

	"sigs.k8s.io/node-feature-discovery/internal/operator/client"
	"sigs.k8s.io/node-feature-discovery/internal/operator/configmap"
	"sigs.k8s.io/node-feature-discovery/internal/operator/daemonset"
	"sigs.k8s.io/node-feature-discovery/internal/operator/deployment"
	"sigs.k8s.io/node-feature-discovery/internal/operator/job"
	"sigs.k8s.io/node-feature-discovery/internal/operator/status"
)

var _ = Describe("Reconcile", func() {
	var (
		ctrl       *gomock.Controller
		mockHelper *MocknodeFeatureDiscoveryHelperAPI
		nfdr       *nodeFeatureDiscoveryReconciler
	)

	BeforeEach(func() {
		ctrl = gomock.NewController(GinkgoT())
		mockHelper = NewMocknodeFeatureDiscoveryHelperAPI(ctrl)

		nfdr = &nodeFeatureDiscoveryReconciler{
			helper: mockHelper,
		}
	})

	ctx := context.Background()

	It("good flow without finalization", func() {
		nfdCR := nfdv1.NodeFeatureDiscovery{}

		mockHelper.EXPECT().activeInstance(ctx, &nfdCR).Return(&nfdCR, nil)
		mockHelper.EXPECT().hasFinalizer(&nfdCR).Return(true)
		mockHelper.EXPECT().handleMaster(ctx, &nfdCR).Return(nil)
		mockHelper.EXPECT().handleWorker(ctx, &nfdCR).Return(nil)
		mockHelper.EXPECT().handleTopology(ctx, &nfdCR).Return(nil)
		mockHelper.EXPECT().handleGC(ctx, &nfdCR).Return(nil)
		mockHelper.EXPECT().handleStatus(ctx, &nfdCR, nil).Return(nil)

		res, err := nfdr.Reconcile(ctx, &nfdCR)
		Expect(res).To(Equal(reconcile.Result{}))
		Expect(err).To(BeNil())
	})

	DescribeTable("finalization flow", func(finalizeComponentsError, handlePruneError, pruneDone, removeFinalizerError bool) {
		nfdCR := nfdv1.NodeFeatureDiscovery{}
		timestamp := metav1.Now()
		nfdCR.SetDeletionTimestamp(&timestamp)
		metav1.SetMetaDataAnnotation(&nfdCR.ObjectMeta, "nfd.kubernetes.io/active-instance", "true")

		mockHelper.EXPECT().activeInstance(ctx, &nfdCR).Return(&nfdCR, nil)
		if finalizeComponentsError {
			mockHelper.EXPECT().finalizeComponents(ctx, &nfdCR).Return(fmt.Errorf("some error"))
			goto executeTestFunction
		}
		mockHelper.EXPECT().finalizeComponents(ctx, &nfdCR).Return(nil)
		if handlePruneError {
			mockHelper.EXPECT().handlePrune(ctx, &nfdCR).Return(false, fmt.Errorf("some error"))
			goto executeTestFunction
		}
		if !pruneDone {
			mockHelper.EXPECT().handlePrune(ctx, &nfdCR).Return(false, nil)
			goto executeTestFunction
		}
		mockHelper.EXPECT().handlePrune(ctx, &nfdCR).Return(true, nil)
		if removeFinalizerError {
			mockHelper.EXPECT().removeFinalizer(ctx, &nfdCR).Return(fmt.Errorf("some error"))
			goto executeTestFunction
		}
		mockHelper.EXPECT().removeFinalizer(ctx, &nfdCR).Return(nil)

	executeTestFunction:

		res, err := nfdr.Reconcile(ctx, &nfdCR)
		Expect(res).To(Equal(reconcile.Result{}))
		if finalizeComponentsError || handlePruneError || removeFinalizerError {
			Expect(err).To(HaveOccurred())
		} else {
			Expect(err).To(BeNil())
		}
	},
		Entry("finalizeComponents failed", true, false, false, false),
		Entry("handlePrune failed", false, true, false, false),
		Entry("handlePrune succeeded but not done yet", false, false, false, false),
		Entry("handlePrune succeeded and done, removeFinalizer failed", false, false, true, true),
		Entry("fully successfull flow", false, false, true, false),
	)

	DescribeTable("marks the active instance before it deletes anything", func(markActiveError error) {
		nfdCR := nfdv1.NodeFeatureDiscovery{ObjectMeta: metav1.ObjectMeta{DeletionTimestamp: ptr.To(metav1.Now())}}
		mockHelper.EXPECT().activeInstance(ctx, &nfdCR).Return(&nfdCR, nil)
		mockHelper.EXPECT().markActive(ctx, &nfdCR).Return(markActiveError)

		res, err := nfdr.Reconcile(ctx, &nfdCR)
		Expect(res).To(Equal(reconcile.Result{}))
		if markActiveError != nil {
			Expect(err).To(MatchError(markActiveError))
		} else {
			Expect(err).NotTo(HaveOccurred())
		}
	},
		Entry("and leaves the rest to the next pass", nil),
		Entry("and stops when that fails", fmt.Errorf("mark error")),
	)

	DescribeTable("deleting an instance that is not active neither marks it nor prunes", func(active *nfdv1.NodeFeatureDiscovery) {
		nfdCR := nfdv1.NodeFeatureDiscovery{
			ObjectMeta: metav1.ObjectMeta{Name: "waiting", UID: "waiting-uid", DeletionTimestamp: ptr.To(metav1.Now())},
			Spec:       nfdv1.NodeFeatureDiscoverySpec{PruneOnDelete: true},
		}
		gomock.InOrder(
			mockHelper.EXPECT().activeInstance(ctx, &nfdCR).Return(active, nil),
			mockHelper.EXPECT().finalizeComponents(ctx, &nfdCR).Return(nil),
			mockHelper.EXPECT().removeFinalizer(ctx, &nfdCR).Return(nil),
		)

		res, err := nfdr.Reconcile(ctx, &nfdCR)
		Expect(res).To(Equal(reconcile.Result{}))
		Expect(err).NotTo(HaveOccurred())
	},
		Entry("another one is", &nfdv1.NodeFeatureDiscovery{ObjectMeta: metav1.ObjectMeta{Name: "active", UID: "active-uid"}}),
		Entry("something else runs nfd-master", nil),
	)

	It("adds the finalizer once nfd-master is reconciled, and only then the other components", func() {
		nfdCR := nfdv1.NodeFeatureDiscovery{}
		gomock.InOrder(
			mockHelper.EXPECT().activeInstance(ctx, &nfdCR).Return(&nfdCR, nil),
			mockHelper.EXPECT().handleMaster(ctx, &nfdCR).Return(nil),
			mockHelper.EXPECT().hasFinalizer(&nfdCR).Return(false),
			mockHelper.EXPECT().setFinalizer(ctx, &nfdCR).Return(nil),
			mockHelper.EXPECT().handleWorker(ctx, &nfdCR).Return(nil),
			mockHelper.EXPECT().handleTopology(ctx, &nfdCR).Return(nil),
			mockHelper.EXPECT().handleGC(ctx, &nfdCR).Return(nil),
			mockHelper.EXPECT().handleStatus(ctx, &nfdCR, nil).Return(nil),
		)

		res, err := nfdr.Reconcile(ctx, &nfdCR)
		Expect(res).To(Equal(reconcile.Result{}))
		Expect(err).NotTo(HaveOccurred())
	})

	It("deploys nothing else when the finalizer cannot be added", func() {
		nfdCR := nfdv1.NodeFeatureDiscovery{}
		mockHelper.EXPECT().activeInstance(ctx, &nfdCR).Return(&nfdCR, nil)
		mockHelper.EXPECT().handleMaster(ctx, &nfdCR).Return(nil)
		mockHelper.EXPECT().hasFinalizer(&nfdCR).Return(false)
		mockHelper.EXPECT().setFinalizer(ctx, &nfdCR).Return(fmt.Errorf("set finalizer error"))

		_, err := nfdr.Reconcile(ctx, &nfdCR)
		Expect(err).To(MatchError(ContainSubstring("set finalizer error")))
	})

	It("without the finalizer, reports a failure of nfd-master and deploys nothing else", func() {
		nfdCR := nfdv1.NodeFeatureDiscovery{}
		masterError := fmt.Errorf("master error")
		mockHelper.EXPECT().activeInstance(ctx, &nfdCR).Return(&nfdCR, nil)
		mockHelper.EXPECT().handleMaster(ctx, &nfdCR).Return(masterError)
		mockHelper.EXPECT().hasFinalizer(&nfdCR).Return(false)
		mockHelper.EXPECT().handleStatus(ctx, &nfdCR, masterError).Return(fmt.Errorf("status error"))

		_, err := nfdr.Reconcile(ctx, &nfdCR)
		Expect(err).To(MatchError(And(ContainSubstring("master error"), ContainSubstring("status error"))))
	})

	DescribeTable("deploys nothing next to an nfd-master that belongs to something else, and reports it", func(cause error) {
		nfdCR := nfdv1.NodeFeatureDiscovery{}
		masterError := fmt.Errorf("master error: %w", cause)
		mockHelper.EXPECT().activeInstance(ctx, &nfdCR).Return(nil, nil)
		mockHelper.EXPECT().handleMaster(ctx, &nfdCR).Return(masterError)
		mockHelper.EXPECT().handleStatus(ctx, &nfdCR, masterError).Return(fmt.Errorf("status error"))

		_, err := nfdr.Reconcile(ctx, &nfdCR)
		Expect(err).To(MatchError(And(ContainSubstring(cause.Error()), ContainSubstring("status error"))))
	},
		Entry("when it is in the cache", &ownedByOtherError{"not ours"}),
		Entry("when it is not in the cache yet", apierrors.NewAlreadyExists(schema.GroupResource{Resource: "deployments"}, "nfd-master")),
	)

	DescribeTable("does nothing when the active instance cannot be found", func(deletionTimestamp *metav1.Time) {
		nfdCR := nfdv1.NodeFeatureDiscovery{ObjectMeta: metav1.ObjectMeta{DeletionTimestamp: deletionTimestamp}}
		mockHelper.EXPECT().activeInstance(ctx, &nfdCR).Return(nil, fmt.Errorf("list error"))

		_, err := nfdr.Reconcile(ctx, &nfdCR)
		Expect(err).To(MatchError(ContainSubstring("list error")))
	},
		Entry("for an instance that stays", nil),
		Entry("for an instance that is being deleted", ptr.To(metav1.Now())),
	)

	DescribeTable("another instance is active", func(removeFinalizerError, handleStatusError error) {
		nfdCR := nfdv1.NodeFeatureDiscovery{ObjectMeta: metav1.ObjectMeta{Name: "waiting", UID: "waiting-uid"}}
		active := nfdv1.NodeFeatureDiscovery{ObjectMeta: metav1.ObjectMeta{Name: "active", UID: "active-uid"}}
		mockHelper.EXPECT().activeInstance(ctx, &nfdCR).Return(&active, nil)
		mockHelper.EXPECT().removeFinalizer(ctx, &nfdCR).Return(removeFinalizerError)
		if removeFinalizerError == nil {
			mockHelper.EXPECT().handleStatus(ctx, &nfdCR, gomock.AssignableToTypeOf(&ownedByOtherError{})).Return(handleStatusError)
		}

		res, err := nfdr.Reconcile(ctx, &nfdCR)
		if failure := errors.Join(removeFinalizerError, handleStatusError); failure != nil {
			// The error alone requeues.
			Expect(res).To(Equal(reconcile.Result{}))
			Expect(err).To(MatchError(ContainSubstring(failure.Error())))
		} else {
			Expect(res).To(Equal(reconcile.Result{RequeueAfter: 30 * time.Second}))
			Expect(err).NotTo(HaveOccurred())
		}
	},
		Entry("checks again later", nil, nil),
		Entry("removeFinalizer failed", fmt.Errorf("remove finalizer error"), nil),
		Entry("handleStatus failed", nil, fmt.Errorf("status error")),
	)

	DescribeTable("check components error flows", func(handlerMasterError,
		handlerWorkerError,
		handleTopologyError,
		handlerGCError,
		handlePruneError,
		handleStatusError error) {
		nfdCR := nfdv1.NodeFeatureDiscovery{}

		mockHelper.EXPECT().activeInstance(ctx, &nfdCR).Return(&nfdCR, nil)
		mockHelper.EXPECT().hasFinalizer(&nfdCR).Return(true)
		mockHelper.EXPECT().handleMaster(ctx, &nfdCR).Return(handlerMasterError)
		mockHelper.EXPECT().handleWorker(ctx, &nfdCR).Return(handlerWorkerError)
		mockHelper.EXPECT().handleTopology(ctx, &nfdCR).Return(handleTopologyError)
		mockHelper.EXPECT().handleGC(ctx, &nfdCR).Return(handlerGCError)
		mockHelper.EXPECT().handleStatus(ctx, &nfdCR, errors.Join(handlerMasterError, handlerWorkerError, handleTopologyError, handlerGCError)).
			Return(handleStatusError)

		res, err := nfdr.Reconcile(ctx, &nfdCR)
		Expect(res).To(Equal(reconcile.Result{}))
		if handlerMasterError != nil || handlerWorkerError != nil || handleTopologyError != nil ||
			handlerGCError != nil || handlePruneError != nil || handleStatusError != nil {
			Expect(err).To(HaveOccurred())
		} else {
			Expect(err).To(BeNil())
		}
	},
		Entry("handleMaster failed", fmt.Errorf("master error"), nil, nil, nil, nil, nil),
		Entry("handleWorker failed", nil, fmt.Errorf("worker error"), nil, nil, nil, nil),
		Entry("handleTopology failed", nil, nil, fmt.Errorf("topology error"), nil, nil, nil),
		Entry("handleGC failed", nil, nil, nil, fmt.Errorf("gc error"), nil, nil),
		Entry("handleStatus failed", nil, nil, nil, nil, nil, fmt.Errorf("status error")),
		Entry("all components succeeded", nil, nil, nil, nil, nil, nil),
	)
})

var _ = Describe("handleMaster", func() {
	var (
		ctrl           *gomock.Controller
		clnt           *client.MockClient
		mockDeployment *deployment.MockDeploymentAPI
		nfdh           nodeFeatureDiscoveryHelperAPI
	)

	BeforeEach(func() {
		ctrl = gomock.NewController(GinkgoT())
		clnt = client.NewMockClient(ctrl)
		mockDeployment = deployment.NewMockDeploymentAPI(ctrl)

		nfdh = newNodeFeatureDiscoveryHelperAPI(clnt, mockDeployment, nil, nil, nil, nil, scheme)
	})

	ctx := context.Background()

	It("should create new nfd-master deployment if it does not exist", func() {
		nfdCR := nfdv1.NodeFeatureDiscovery{}
		gomock.InOrder(
			clnt.EXPECT().Get(ctx, gomock.Any(), gomock.Any()).Return(apierrors.NewNotFound(schema.GroupResource{}, "whatever")),
			mockDeployment.EXPECT().SetMasterDeploymentAsDesired(&nfdCR, gomock.Any()).Return(nil),
			clnt.EXPECT().Create(ctx, gomock.Any()).Return(nil),
		)

		err := nfdh.handleMaster(ctx, &nfdCR)
		Expect(err).To(BeNil())
	})

	It("deployment exists, no need to create it, update is not executed", func() {
		nfdCR := nfdv1.NodeFeatureDiscovery{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "nfd-cr",
				Namespace: "test-namespace",
			},
		}
		existingDeployment := appsv1.Deployment{
			ObjectMeta: metav1.ObjectMeta{Namespace: nfdCR.Namespace, Name: "nfd-master"},
		}
		gomock.InOrder(
			clnt.EXPECT().Get(ctx, gomock.Any(), gomock.Any()).DoAndReturn(
				func(_ interface{}, _ interface{}, dp *appsv1.Deployment, _ ...ctrlclient.GetOption) error {
					dp.SetName(existingDeployment.Name)
					dp.SetNamespace(existingDeployment.Namespace)
					return nil
				},
			),
			mockDeployment.EXPECT().SetMasterDeploymentAsDesired(&nfdCR, &existingDeployment).Return(nil),
		)

		err := nfdh.handleMaster(ctx, &nfdCR)
		Expect(err).To(BeNil())
	})

	It("error flow, failed to populate deployment object", func() {
		nfdCR := nfdv1.NodeFeatureDiscovery{}
		gomock.InOrder(
			clnt.EXPECT().Get(ctx, gomock.Any(), gomock.Any()).Return(apierrors.NewNotFound(schema.GroupResource{}, "whatever")),
			mockDeployment.EXPECT().SetMasterDeploymentAsDesired(&nfdCR, gomock.Any()).Return(fmt.Errorf("some error")),
		)

		err := nfdh.handleMaster(ctx, &nfdCR)
		Expect(err).To(HaveOccurred())
	})

	// nfd-master removed -resource-labels in NFD v0.17.0, so the operator no
	// longer passes spec.resourceLabels and has to say so.
	DescribeTable("spec.resourceLabels warning", func(resourceLabels []string, expectWarning bool) {
		var logged []string
		logCtx := logr.NewContext(ctx, funcr.New(func(_, args string) {
			logged = append(logged, args)
		}, funcr.Options{}))
		nfdCR := nfdv1.NodeFeatureDiscovery{
			Spec: nfdv1.NodeFeatureDiscoverySpec{ResourceLabels: resourceLabels},
		}
		gomock.InOrder(
			clnt.EXPECT().Get(logCtx, gomock.Any(), gomock.Any()).Return(apierrors.NewNotFound(schema.GroupResource{}, "whatever")),
			mockDeployment.EXPECT().SetMasterDeploymentAsDesired(&nfdCR, gomock.Any()).Return(nil),
			clnt.EXPECT().Create(logCtx, gomock.Any()).Return(nil),
		)

		Expect(nfdh.handleMaster(logCtx, &nfdCR)).To(Succeed())

		warning := ContainElement(ContainSubstring(`"msg"="spec.resourceLabels is ignored`))
		if expectWarning {
			Expect(logged).To(warning)
		} else {
			Expect(logged).NotTo(warning)
		}
	},
		Entry("set: warn", []string{"example.com/gpu"}, true),
		Entry("empty: no warning", nil, false),
	)
})

var _ = Describe("handleWorker", func() {
	var (
		ctrl   *gomock.Controller
		clnt   *client.MockClient
		mockDS *daemonset.MockDaemonsetAPI
		mockCM *configmap.MockConfigMapAPI
		nfdh   nodeFeatureDiscoveryHelperAPI
	)

	BeforeEach(func() {
		ctrl = gomock.NewController(GinkgoT())
		clnt = client.NewMockClient(ctrl)
		mockDS = daemonset.NewMockDaemonsetAPI(ctrl)
		mockCM = configmap.NewMockConfigMapAPI(ctrl)

		nfdh = newNodeFeatureDiscoveryHelperAPI(clnt, nil, mockDS, mockCM, nil, nil, scheme)
	})

	ctx := context.Background()
	nfdCR := nfdv1.NodeFeatureDiscovery{}

	It("both configmap and daemonset are missing, they should both be created", func() {
		gomock.InOrder(
			clnt.EXPECT().Get(ctx, gomock.Any(), gomock.Any()).Return(apierrors.NewNotFound(schema.GroupResource{}, "whatever")),
			mockCM.EXPECT().SetWorkerConfigMapAsDesired(ctx, &nfdCR, gomock.Any()).Return(nil),
			clnt.EXPECT().Create(ctx, gomock.Any()).Return(nil),
			clnt.EXPECT().Get(ctx, gomock.Any(), gomock.Any()).Return(apierrors.NewNotFound(schema.GroupResource{}, "whatever")),
			mockDS.EXPECT().SetWorkerDaemonsetAsDesired(ctx, &nfdCR, gomock.Any()).Return(nil),
			clnt.EXPECT().Create(ctx, gomock.Any()).Return(nil),
		)

		err := nfdh.handleWorker(ctx, &nfdCR)
		Expect(err).To(BeNil())
	})

	It("worker config and daemonset exist, no need to create them, update is not executed", func() {
		nfdCR := nfdv1.NodeFeatureDiscovery{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "nfd-cr",
				Namespace: "test-namespace",
			},
			Spec: nfdv1.NodeFeatureDiscoverySpec{
				TopologyUpdater: true,
			},
		}
		existingDS := appsv1.DaemonSet{
			ObjectMeta: metav1.ObjectMeta{Namespace: nfdCR.Namespace, Name: "nfd-worker"},
		}
		existingCM := corev1.ConfigMap{
			ObjectMeta: metav1.ObjectMeta{Namespace: nfdCR.Namespace, Name: "nfd-worker"},
		}
		gomock.InOrder(
			clnt.EXPECT().Get(ctx, gomock.Any(), gomock.Any()).DoAndReturn(
				func(_ interface{}, _ interface{}, cm *corev1.ConfigMap, _ ...ctrlclient.GetOption) error {
					cm.SetName(existingCM.Name)
					cm.SetNamespace(existingCM.Namespace)
					return nil
				},
			),
			mockCM.EXPECT().SetWorkerConfigMapAsDesired(ctx, &nfdCR, &existingCM).Return(nil),
			clnt.EXPECT().Get(ctx, gomock.Any(), gomock.Any()).DoAndReturn(
				func(_ interface{}, _ interface{}, ds *appsv1.DaemonSet, _ ...ctrlclient.GetOption) error {
					ds.SetName(existingDS.Name)
					ds.SetNamespace(existingDS.Namespace)
					return nil
				},
			),
			mockDS.EXPECT().SetWorkerDaemonsetAsDesired(ctx, &nfdCR, &existingDS).Return(nil),
		)

		err := nfdh.handleWorker(ctx, &nfdCR)
		Expect(err).To(BeNil())
	})

	It("error flow, failed to populate configmap object", func() {
		gomock.InOrder(
			clnt.EXPECT().Get(ctx, gomock.Any(), gomock.Any()).Return(apierrors.NewNotFound(schema.GroupResource{}, "whatever")),
			mockCM.EXPECT().SetWorkerConfigMapAsDesired(ctx, &nfdCR, gomock.Any()).Return(fmt.Errorf("some error")),
		)

		err := nfdh.handleWorker(ctx, &nfdCR)
		Expect(err).To(HaveOccurred())
	})

	It("error flow, failed to populate daemonset object", func() {
		gomock.InOrder(
			clnt.EXPECT().Get(ctx, gomock.Any(), gomock.Any()).Return(apierrors.NewNotFound(schema.GroupResource{}, "whatever")),
			mockCM.EXPECT().SetWorkerConfigMapAsDesired(ctx, &nfdCR, gomock.Any()).Return(nil),
			clnt.EXPECT().Create(ctx, gomock.Any()).Return(nil),
			clnt.EXPECT().Get(ctx, gomock.Any(), gomock.Any()).Return(apierrors.NewNotFound(schema.GroupResource{}, "whatever")),
			mockDS.EXPECT().SetWorkerDaemonsetAsDesired(ctx, &nfdCR, gomock.Any()).Return(fmt.Errorf("some error")),
		)

		err := nfdh.handleWorker(ctx, &nfdCR)
		Expect(err).To(HaveOccurred())
	})
})

var _ = Describe("handleTopology", func() {
	var (
		ctrl   *gomock.Controller
		clnt   *client.MockClient
		mockDS *daemonset.MockDaemonsetAPI
		nfdh   nodeFeatureDiscoveryHelperAPI
	)

	BeforeEach(func() {
		ctrl = gomock.NewController(GinkgoT())
		clnt = client.NewMockClient(ctrl)
		mockDS = daemonset.NewMockDaemonsetAPI(ctrl)

		nfdh = newNodeFeatureDiscoveryHelperAPI(clnt, nil, mockDS, nil, nil, nil, scheme)
	})

	ctx := context.Background()

	It("should create new nfd-topology daemonset if it does not exist", func() {
		nfdCR := nfdv1.NodeFeatureDiscovery{
			Spec: nfdv1.NodeFeatureDiscoverySpec{
				TopologyUpdater: true,
			},
		}
		gomock.InOrder(
			clnt.EXPECT().Get(ctx, gomock.Any(), gomock.Any()).Return(apierrors.NewNotFound(schema.GroupResource{}, "whatever")),
			mockDS.EXPECT().SetTopologyDaemonsetAsDesired(ctx, &nfdCR, gomock.Any()).Return(nil),
			clnt.EXPECT().Create(ctx, gomock.Any()).Return(nil),
		)

		err := nfdh.handleTopology(ctx, &nfdCR)
		Expect(err).To(BeNil())
	})

	It("topology daemonset exists, no need to create it, update is not executed", func() {
		nfdCR := nfdv1.NodeFeatureDiscovery{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "nfd-cr",
				Namespace: "test-namespace",
			},
			Spec: nfdv1.NodeFeatureDiscoverySpec{
				TopologyUpdater: true,
			},
		}
		existingDS := appsv1.DaemonSet{
			ObjectMeta: metav1.ObjectMeta{Namespace: nfdCR.Namespace, Name: "nfd-topology-updater"},
		}
		gomock.InOrder(
			clnt.EXPECT().Get(ctx, gomock.Any(), gomock.Any()).DoAndReturn(
				func(_ interface{}, _ interface{}, ds *appsv1.DaemonSet, _ ...ctrlclient.GetOption) error {
					ds.SetName(existingDS.Name)
					ds.SetNamespace(existingDS.Namespace)
					return nil
				},
			),
			mockDS.EXPECT().SetTopologyDaemonsetAsDesired(ctx, &nfdCR, &existingDS).Return(nil),
		)

		err := nfdh.handleTopology(ctx, &nfdCR)
		Expect(err).To(BeNil())
	})

	It("error flow, failed to populate daemonset object", func() {
		nfdCR := nfdv1.NodeFeatureDiscovery{
			Spec: nfdv1.NodeFeatureDiscoverySpec{
				TopologyUpdater: true,
			},
		}
		gomock.InOrder(
			clnt.EXPECT().Get(ctx, gomock.Any(), gomock.Any()).Return(apierrors.NewNotFound(schema.GroupResource{}, "whatever")),
			mockDS.EXPECT().SetTopologyDaemonsetAsDesired(ctx, &nfdCR, gomock.Any()).Return(fmt.Errorf("some error")),
		)

		err := nfdh.handleTopology(ctx, &nfdCR)
		Expect(err).To(HaveOccurred())
	})

	It("if TopologyUpdate not set - nothing to do", func() {
		nfdCR := nfdv1.NodeFeatureDiscovery{}

		err := nfdh.handleTopology(ctx, &nfdCR)
		Expect(err).To(BeNil())
	})
})

var _ = Describe("handleGC", func() {
	var (
		ctrl           *gomock.Controller
		clnt           *client.MockClient
		mockDeployment *deployment.MockDeploymentAPI
		nfdh           nodeFeatureDiscoveryHelperAPI
	)

	BeforeEach(func() {
		ctrl = gomock.NewController(GinkgoT())
		clnt = client.NewMockClient(ctrl)
		mockDeployment = deployment.NewMockDeploymentAPI(ctrl)

		nfdh = newNodeFeatureDiscoveryHelperAPI(clnt, mockDeployment, nil, nil, nil, nil, scheme)
	})

	ctx := context.Background()

	It("should create new nfd-gc deployment if it does not exist", func() {
		nfdCR := nfdv1.NodeFeatureDiscovery{}
		gomock.InOrder(
			clnt.EXPECT().Get(ctx, gomock.Any(), gomock.Any()).Return(apierrors.NewNotFound(schema.GroupResource{}, "whatever")),
			mockDeployment.EXPECT().SetGCDeploymentAsDesired(&nfdCR, gomock.Any()).Return(nil),
			clnt.EXPECT().Create(ctx, gomock.Any()).Return(nil),
		)

		err := nfdh.handleGC(ctx, &nfdCR)
		Expect(err).To(BeNil())
	})

	It("nfd-gc deployment exists, no need to create it, update is not executed", func() {
		nfdCR := nfdv1.NodeFeatureDiscovery{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "nfd-cr",
				Namespace: "test-namespace",
			},
		}
		existingDeployment := appsv1.Deployment{
			ObjectMeta: metav1.ObjectMeta{Namespace: nfdCR.Namespace, Name: "nfd-gc"},
		}
		gomock.InOrder(
			clnt.EXPECT().Get(ctx, gomock.Any(), gomock.Any()).DoAndReturn(
				func(_ interface{}, _ interface{}, dp *appsv1.Deployment, _ ...ctrlclient.GetOption) error {
					dp.SetName(existingDeployment.Name)
					dp.SetNamespace(existingDeployment.Namespace)
					return nil
				},
			),
			mockDeployment.EXPECT().SetGCDeploymentAsDesired(&nfdCR, &existingDeployment).Return(nil),
		)

		err := nfdh.handleGC(ctx, &nfdCR)
		Expect(err).To(BeNil())
	})

	It("error flow, failed to populate nfd-gc deployment object", func() {
		nfdCR := nfdv1.NodeFeatureDiscovery{}
		gomock.InOrder(
			clnt.EXPECT().Get(ctx, gomock.Any(), gomock.Any()).Return(apierrors.NewNotFound(schema.GroupResource{}, "whatever")),
			mockDeployment.EXPECT().SetGCDeploymentAsDesired(&nfdCR, gomock.Any()).Return(fmt.Errorf("some error")),
		)

		err := nfdh.handleGC(ctx, &nfdCR)
		Expect(err).To(HaveOccurred())
	})
})

var _ = Describe("hasFinalizer", func() {
	It("checking return status whether finalizer set or not", func() {
		nfdh := newNodeFeatureDiscoveryHelperAPI(nil, nil, nil, nil, nil, nil, nil)

		By("finalizers was empty")
		nfdCR := nfdv1.NodeFeatureDiscovery{
			ObjectMeta: metav1.ObjectMeta{
				Name:       "nfd-cr",
				Finalizers: nil,
			},
		}
		res := nfdh.hasFinalizer(&nfdCR)
		Expect(res).To(BeFalse())

		By("finalizers exists, but NFD finalizer missing")
		nfdCR = nfdv1.NodeFeatureDiscovery{
			ObjectMeta: metav1.ObjectMeta{
				Name:       "nfd-cr",
				Finalizers: []string{"some finalizer"},
			},
		}
		res = nfdh.hasFinalizer(&nfdCR)
		Expect(res).To(BeFalse())

		By("finalizers exists, but NFD finalizer present")
		nfdCR = nfdv1.NodeFeatureDiscovery{
			ObjectMeta: metav1.ObjectMeta{
				Name:       "nfd-cr",
				Finalizers: []string{"some finalizer", finalizerLabel},
			},
		}
		res = nfdh.hasFinalizer(&nfdCR)
		Expect(res).To(BeTrue())
	})
})

var _ = Describe("setFinalizer", func() {
	var (
		ctrl *gomock.Controller
		clnt *client.MockClient
		nfdh nodeFeatureDiscoveryHelperAPI
	)

	BeforeEach(func() {
		ctrl = gomock.NewController(GinkgoT())
		clnt = client.NewMockClient(ctrl)
		nfdh = newNodeFeatureDiscoveryHelperAPI(clnt, nil, nil, nil, nil, nil, nil)
	})

	It("checking the return status of setFinalizer function", func() {
		ctx := context.Background()

		By("Updating the NFD instance fails, original finalizers was empty")
		nfdCR := nfdv1.NodeFeatureDiscovery{
			ObjectMeta: metav1.ObjectMeta{
				Name:       "nfd-cr",
				Finalizers: nil,
			},
		}
		expectedCR := nfdv1.NodeFeatureDiscovery{
			ObjectMeta: metav1.ObjectMeta{
				Name:       "nfd-cr",
				Finalizers: []string{finalizerLabel},
			},
		}
		clnt.EXPECT().Update(ctx, &expectedCR).Return(fmt.Errorf("some error"))
		err := nfdh.setFinalizer(ctx, &nfdCR)
		Expect(err).ToNot(BeNil())

		By("Updating the NFD instance succeeds")
		nfdCR = nfdv1.NodeFeatureDiscovery{
			ObjectMeta: metav1.ObjectMeta{
				Name:       "nfd-cr",
				Finalizers: []string{"some finalizer"},
			},
		}
		expectedCR = nfdv1.NodeFeatureDiscovery{
			ObjectMeta: metav1.ObjectMeta{
				Name:       "nfd-cr",
				Finalizers: []string{"some finalizer", finalizerLabel},
			},
		}
		clnt.EXPECT().Update(ctx, &expectedCR).Return(nil)
		err = nfdh.setFinalizer(ctx, &nfdCR)
		Expect(err).To(BeNil())
	})
})

var _ = Describe("finalizeComponents", func() {
	var (
		ctrl           *gomock.Controller
		clnt           *client.MockClient
		mockDeployment *deployment.MockDeploymentAPI
		mockDS         *daemonset.MockDaemonsetAPI
		mockCM         *configmap.MockConfigMapAPI
		nfdh           nodeFeatureDiscoveryHelperAPI
	)

	BeforeEach(func() {
		ctrl = gomock.NewController(GinkgoT())
		clnt = client.NewMockClient(ctrl)
		mockDeployment = deployment.NewMockDeploymentAPI(ctrl)
		mockDS = daemonset.NewMockDaemonsetAPI(ctrl)
		mockCM = configmap.NewMockConfigMapAPI(ctrl)

		nfdh = newNodeFeatureDiscoveryHelperAPI(clnt, mockDeployment, mockDS, mockCM, nil, nil, scheme)
	})

	ctx := context.Background()
	namespace := "test-namespace"
	nfdCR := nfdv1.NodeFeatureDiscovery{
		ObjectMeta: metav1.ObjectMeta{Namespace: namespace},
		Spec: nfdv1.NodeFeatureDiscoverySpec{
			TopologyUpdater: true,
		},
	}

	DescribeTable("check finalization normal and error flows", func(deleteWorkerDSError,
		deleteWorkerCMError,
		deleteTopologyDSError,
		deleteMasterDeploymentError,
		deleteGCDeploymentError bool) {

		if deleteWorkerDSError {
			mockDS.EXPECT().DeleteDaemonSet(ctx, &nfdCR, "nfd-worker").Return(fmt.Errorf("some error"))
			goto executeTestFunction
		}
		mockDS.EXPECT().DeleteDaemonSet(ctx, &nfdCR, "nfd-worker").Return(nil)
		if deleteWorkerCMError {
			mockCM.EXPECT().DeleteConfigMap(ctx, &nfdCR, "nfd-worker").Return(fmt.Errorf("some error"))
			goto executeTestFunction
		}
		mockCM.EXPECT().DeleteConfigMap(ctx, &nfdCR, "nfd-worker").Return(nil)
		if deleteTopologyDSError {
			mockDS.EXPECT().DeleteDaemonSet(ctx, &nfdCR, "nfd-topology-updater").Return(fmt.Errorf("some error"))
			goto executeTestFunction
		}
		mockDS.EXPECT().DeleteDaemonSet(ctx, &nfdCR, "nfd-topology-updater").Return(nil)
		if deleteMasterDeploymentError {
			mockDeployment.EXPECT().DeleteDeployment(ctx, &nfdCR, "nfd-master").Return(fmt.Errorf("some error"))
			goto executeTestFunction
		}
		mockDeployment.EXPECT().DeleteDeployment(ctx, &nfdCR, "nfd-master").Return(nil)
		if deleteGCDeploymentError {
			mockDeployment.EXPECT().DeleteDeployment(ctx, &nfdCR, "nfd-gc").Return(fmt.Errorf("some error"))
			goto executeTestFunction
		}
		mockDeployment.EXPECT().DeleteDeployment(ctx, &nfdCR, "nfd-gc").Return(nil)

	executeTestFunction:

		err := nfdh.finalizeComponents(ctx, &nfdCR)

		if deleteGCDeploymentError || deleteWorkerDSError || deleteWorkerCMError ||
			deleteTopologyDSError || deleteMasterDeploymentError {
			Expect(err).To(HaveOccurred())
		} else {
			Expect(err).To(BeNil())
		}
	},
		Entry("delete worker daemonset failed", true, false, false, false, false),
		Entry("delete worker configmap failed", false, true, false, false, false),
		Entry("delete topology daemonset failed", false, false, true, false, false),
		Entry("delete master deployment failed", false, false, false, true, false),
		Entry("delete gc deployment failed", false, false, false, false, true),
		Entry("finalization flow was succesful", false, false, false, false, false),
	)
})

var _ = Describe("removeFinalizer", func() {
	var (
		ctrl *gomock.Controller
		clnt *client.MockClient
		nfdh nodeFeatureDiscoveryHelperAPI
	)

	BeforeEach(func() {
		ctrl = gomock.NewController(GinkgoT())
		clnt = client.NewMockClient(ctrl)

		nfdh = newNodeFeatureDiscoveryHelperAPI(clnt, nil, nil, nil, nil, nil, scheme)
	})

	ctx := context.Background()

	It("removing existing finalizer", func() {
		nfdCR := nfdv1.NodeFeatureDiscovery{}
		controllerutil.AddFinalizer(&nfdCR, finalizerLabel)
		clnt.EXPECT().Update(ctx, gomock.Any()).Return(nil)

		err := nfdh.removeFinalizer(ctx, &nfdCR)

		Expect(err).To(BeNil())
	})

	It("removing existing finalizer failed", func() {
		nfdCR := nfdv1.NodeFeatureDiscovery{}
		controllerutil.AddFinalizer(&nfdCR, finalizerLabel)
		clnt.EXPECT().Update(ctx, gomock.Any()).Return(fmt.Errorf("some error"))

		err := nfdh.removeFinalizer(ctx, &nfdCR)

		Expect(err).To(HaveOccurred())
	})

	It("removing non-existing finalizer", func() {
		nfdCR := nfdv1.NodeFeatureDiscovery{}

		err := nfdh.removeFinalizer(ctx, &nfdCR)

		Expect(err).To(BeNil())
	})
})

var _ = Describe("activeInstance", func() {
	ctx := context.Background()
	namespace := "test-namespace"

	instance := func(name string, created int64, changes ...func(*nfdv1.NodeFeatureDiscovery)) *nfdv1.NodeFeatureDiscovery {
		cr := &nfdv1.NodeFeatureDiscovery{ObjectMeta: metav1.ObjectMeta{
			Namespace:         namespace,
			Name:              name,
			UID:               types.UID("uid-of-" + name),
			CreationTimestamp: metav1.Unix(created, 0),
		}}
		for _, change := range changes {
			change(cr)
		}
		return cr
	}
	deleted := func(cr *nfdv1.NodeFeatureDiscovery) {
		cr.DeletionTimestamp = ptr.To(metav1.Unix(1000, 0))
		cr.Finalizers = append(cr.Finalizers, "example.com/hold")
	}
	marked := func(cr *nfdv1.NodeFeatureDiscovery) {
		metav1.SetMetaDataAnnotation(&cr.ObjectMeta, "nfd.kubernetes.io/active-instance", "true")
	}
	inOtherNamespace := func(cr *nfdv1.NodeFeatureDiscovery) { cr.Namespace = "other-namespace" }
	master := func(owners ...metav1.OwnerReference) *appsv1.Deployment {
		return &appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{
			Namespace: namespace, Name: "nfd-master", OwnerReferences: owners,
		}}
	}
	controller := func(name string) metav1.OwnerReference {
		return metav1.OwnerReference{Name: name, UID: types.UID("uid-of-" + name), Controller: ptr.To(true)}
	}
	pruneJob := func(owner metav1.OwnerReference) *batchv1.Job {
		return &batchv1.Job{ObjectMeta: metav1.ObjectMeta{
			Namespace: namespace, Name: "nfd-prune", OwnerReferences: []metav1.OwnerReference{owner},
		}}
	}
	helper := func(clnt ctrlclient.Client) nodeFeatureDiscoveryHelperAPI {
		return newNodeFeatureDiscoveryHelperAPI(clnt, deployment.NewDeploymentAPI(clnt, scheme), nil, nil, job.NewJobAPI(clnt, scheme), nil, scheme)
	}

	DescribeTable("picks", func(want string, objects ...ctrlclient.Object) {
		nfdh := helper(fake.NewClientBuilder().WithScheme(scheme).WithObjects(objects...).Build())

		active, err := nfdh.activeInstance(ctx, instance("nfd-a", 0))

		Expect(err).NotTo(HaveOccurred())
		if want == "" {
			Expect(active).To(BeNil())
			return
		}
		Expect(active).NotTo(BeNil())
		Expect(active.Name).To(Equal(want))
	},
		Entry("the one that controls nfd-master, before an older one that holds the finalizer", "nfd-b",
			master(controller("nfd-b")), instance("nfd-a", 1, withFinalizer), instance("nfd-b", 2)),
		Entry("none, if something else controls nfd-master", "",
			master(controller("gone")), instance("nfd-a", 1, withFinalizer)),
		Entry("none, if something else controls nfd-master, even if one is marked", "",
			master(controller("gone")), instance("nfd-a", 1, withFinalizer, deleted, marked)),
		Entry("none, if nothing controls nfd-master", "",
			master(), instance("nfd-a", 1, withFinalizer)),
		Entry("none, if the one that controls nfd-master is deleted and never got the finalizer", "",
			master(controller("nfd-b")), instance("nfd-a", 1), instance("nfd-b", 2, deleted)),
		Entry("without nfd-master, one that holds the finalizer before an older one", "nfd-b",
			instance("nfd-a", 1), instance("nfd-b", 2, withFinalizer)),
		Entry("without nfd-master, one that holds the finalizer until it is finalized", "nfd-b",
			instance("nfd-a", 1), instance("nfd-b", 2, withFinalizer, deleted)),
		Entry("without nfd-master, a deleted one that is marked, before an older one that holds the finalizer", "nfd-b",
			instance("nfd-a", 1, withFinalizer), instance("nfd-b", 2, withFinalizer, deleted, marked)),
		Entry("without nfd-master, a deleted one that is marked, before an older one that is deleted too", "nfd-b",
			instance("nfd-a", 1, withFinalizer, deleted), instance("nfd-b", 2, withFinalizer, deleted, marked)),
		Entry("without nfd-master, a deleted one that is marked, before an older one that controls the prune job", "nfd-b",
			pruneJob(controller("nfd-a")), instance("nfd-a", 1, withFinalizer, deleted), instance("nfd-b", 2, withFinalizer, deleted, marked)),
		Entry("without nfd-master, the one that controls the prune job, before an older one that holds the finalizer", "nfd-b",
			pruneJob(controller("nfd-b")), instance("nfd-a", 1, withFinalizer), instance("nfd-b", 2, withFinalizer, deleted)),
		Entry("without nfd-master, not the one that controls the prune job, if it is finalized", "nfd-b",
			pruneJob(controller("nfd-a")), instance("nfd-a", 1, deleted), instance("nfd-b", 2)),
		Entry("without nfd-master, the oldest that holds the finalizer, even if it is deleted", "nfd-a",
			instance("nfd-a", 1, withFinalizer, deleted), instance("nfd-b", 2, withFinalizer)),
		Entry("without nfd-master, the oldest that holds the finalizer, before one that is marked but not deleted", "nfd-a",
			instance("nfd-a", 1, withFinalizer), instance("nfd-b", 2, withFinalizer, marked)),
		Entry("without nfd-master and finalizers, the oldest", "nfd-b",
			instance("nfd-a", 2), instance("nfd-b", 1)),
		Entry("without nfd-master and finalizers, one that is not being deleted", "nfd-b",
			instance("nfd-a", 1, deleted), instance("nfd-b", 2)),
		Entry("without nfd-master and finalizers, the first name of the same age", "nfd-a",
			instance("nfd-b", 1), instance("nfd-a", 1)),
		Entry("only from the same namespace", "nfd-a",
			instance("nfd-a", 2), instance("nfd-b", 1, inOtherNamespace)),
	)

	DescribeTable("fails", func(funcs interceptor.Funcs) {
		nfdh := helper(fake.NewClientBuilder().WithScheme(scheme).WithInterceptorFuncs(funcs).Build())

		_, err := nfdh.activeInstance(ctx, instance("nfd-a", 0))

		Expect(err).To(MatchError(ContainSubstring("refused by the test")))
	},
		Entry("when the NodeFeatureDiscovery objects cannot be listed", interceptor.Funcs{
			List: func(context.Context, ctrlclient.WithWatch, ctrlclient.ObjectList, ...ctrlclient.ListOption) error {
				return errors.New("list refused by the test")
			},
		}),
		Entry("when the prune job cannot be read", interceptor.Funcs{
			Get: func(ctx context.Context, clnt ctrlclient.WithWatch, key ctrlclient.ObjectKey, obj ctrlclient.Object, opts ...ctrlclient.GetOption) error {
				if isJob(obj) {
					return errors.New("job refused by the test")
				}
				return clnt.Get(ctx, key, obj, opts...)
			},
		}),
	)
})

var _ = Describe("markActive", func() {
	var (
		clnt *client.MockClient
		nfdh nodeFeatureDiscoveryHelperAPI
	)

	BeforeEach(func() {
		clnt = client.NewMockClient(gomock.NewController(GinkgoT()))
		nfdh = newNodeFeatureDiscoveryHelperAPI(clnt, nil, nil, nil, nil, nil, scheme)
	})

	ctx := context.Background()

	DescribeTable("saves the mark", func(updateError error) {
		nfdCR := nfdv1.NodeFeatureDiscovery{}
		clnt.EXPECT().Update(ctx, &nfdCR).DoAndReturn(func(_ context.Context, cr *nfdv1.NodeFeatureDiscovery, _ ...ctrlclient.UpdateOption) error {
			Expect(cr.Annotations).To(Equal(map[string]string{"nfd.kubernetes.io/active-instance": "true"}))
			return updateError
		})

		err := nfdh.markActive(ctx, &nfdCR)
		if updateError != nil {
			Expect(err).To(MatchError(updateError))
		} else {
			Expect(err).NotTo(HaveOccurred())
		}
	},
		Entry("and the update succeeds", nil),
		Entry("but the update fails", fmt.Errorf("some error")),
	)
})

var _ = Describe("handlePrune", func() {
	var (
		ctrl    *gomock.Controller
		mockJob *job.MockJobAPI
		nfdh    nodeFeatureDiscoveryHelperAPI
	)

	BeforeEach(func() {
		ctrl = gomock.NewController(GinkgoT())
		mockJob = job.NewMockJobAPI(ctrl)
		nfdh = newNodeFeatureDiscoveryHelperAPI(nil, nil, nil, nil, mockJob, nil, scheme)
	})

	ctx := context.Background()
	namespace := "test-namespace"
	nfdCR := nfdv1.NodeFeatureDiscovery{
		ObjectMeta: metav1.ObjectMeta{Namespace: namespace},
	}

	It("prune not defined in the CR", func() {
		done, err := nfdh.handlePrune(ctx, &nfdCR)
		Expect(err).To(BeNil())
		Expect(done).To(BeTrue())
	})

	It("failed to get prune job from the cluster", func() {
		nfdCR.Spec.PruneOnDelete = true
		mockJob.EXPECT().GetJob(ctx, namespace, "nfd-prune").Return(nil, fmt.Errorf("some error"))

		done, err := nfdh.handlePrune(ctx, &nfdCR)

		Expect(err).To(HaveOccurred())
		Expect(done).To(BeFalse())
	})

	It("job does not exists, creating it fails", func() {
		nfdCR.Spec.PruneOnDelete = true
		gomock.InOrder(
			mockJob.EXPECT().GetJob(ctx, namespace, "nfd-prune").Return(nil, apierrors.NewNotFound(schema.GroupResource{}, "whatever")),
			mockJob.EXPECT().CreatePruneJob(ctx, &nfdCR).Return(fmt.Errorf("some error")),
		)

		done, err := nfdh.handlePrune(ctx, &nfdCR)

		Expect(err).To(HaveOccurred())
		Expect(done).To(BeFalse())
	})

	It("job does not exists, creating it succeeds", func() {
		nfdCR.Spec.PruneOnDelete = true
		gomock.InOrder(
			mockJob.EXPECT().GetJob(ctx, namespace, "nfd-prune").Return(nil, apierrors.NewNotFound(schema.GroupResource{}, "whatever")),
			mockJob.EXPECT().CreatePruneJob(ctx, &nfdCR).Return(nil),
		)

		done, err := nfdh.handlePrune(ctx, &nfdCR)

		Expect(err).To(BeNil())
		Expect(done).To(BeFalse())
	})

	DescribeTable("prune job exsists flows", func(podFailed, podSucceeded, jobFailed, expectDone, expectErr bool) {
		nfdCR.Spec.PruneOnDelete = true
		foundJob := batchv1.Job{}
		if podFailed {
			foundJob.Status.Failed = 1
		}
		if podSucceeded {
			foundJob.Status.Succeeded = 1
		}
		if jobFailed {
			foundJob.Status.Conditions = []batchv1.JobCondition{{
				Type:    batchv1.JobFailed,
				Status:  corev1.ConditionTrue,
				Reason:  "BackoffLimitExceeded",
				Message: "Job has reached the specified backoff limit",
			}}
		}
		mockJob.EXPECT().GetJob(ctx, namespace, "nfd-prune").Return(&foundJob, nil)

		done, err := nfdh.handlePrune(ctx, &nfdCR)

		Expect(done).To(Equal(expectDone))
		if expectErr {
			Expect(err).To(HaveOccurred())
		} else {
			Expect(err).NotTo(HaveOccurred())
		}
	},
		Entry("job has not finished yet", false, false, false, false, false),
		Entry("job finished, its pod successfull", false, true, false, true, false),
		// The Job retries a failed pod (backoffLimit), so one failed pod is not
		// the end of pruning.
		Entry("a pod failed and the job retries it", true, false, false, false, false),
		// Success wins: a retry that succeeded after a failed pod finishes the
		// prune, otherwise the finalizer is never removed.
		Entry("a pod failed, then a retry succeeded", true, true, false, true, false),
		Entry("job failed after the backoff limit", true, false, true, false, true),
	)

	// Only a Failed condition with status True ends the Job.
	It("a Failed condition with status False is not a failure", func() {
		nfdCR.Spec.PruneOnDelete = true
		foundJob := batchv1.Job{}
		foundJob.Status.Conditions = []batchv1.JobCondition{{
			Type:   batchv1.JobFailed,
			Status: corev1.ConditionFalse,
		}}
		mockJob.EXPECT().GetJob(ctx, namespace, "nfd-prune").Return(&foundJob, nil)

		done, err := nfdh.handlePrune(ctx, &nfdCR)

		Expect(err).NotTo(HaveOccurred())
		Expect(done).To(BeFalse())
	})
})

var _ = Describe("handleStatus", func() {
	var (
		ctrl       *gomock.Controller
		clnt       *client.MockClient
		mockStatus *status.MockStatusAPI
		nfdh       nodeFeatureDiscoveryHelperAPI
	)

	BeforeEach(func() {
		ctrl = gomock.NewController(GinkgoT())
		clnt = client.NewMockClient(ctrl)
		mockStatus = status.NewMockStatusAPI(ctrl)
		nfdh = newNodeFeatureDiscoveryHelperAPI(clnt, nil, nil, nil, nil, mockStatus, scheme)
	})

	ctx := context.Background()
	nfdCR := nfdv1.NodeFeatureDiscovery{
		Status: nfdv1.NodeFeatureDiscoveryStatus{
			Conditions: []metav1.Condition{},
		},
	}
	newConditions := []metav1.Condition{}

	It("conditions are equal, no status update is needed", func() {
		gomock.InOrder(
			mockStatus.EXPECT().GetConditions(ctx, &nfdCR).Return(newConditions),
			mockStatus.EXPECT().AreConditionsEqual(newConditions, nfdCR.Status.Conditions).Return(true),
		)

		err := nfdh.handleStatus(ctx, &nfdCR, nil)
		Expect(err).To(BeNil())
	})

	It("conditions are not equal, status update is needed", func() {
		statusWriter := client.NewMockStatusWriter(ctrl)
		expectedNFD := nfdv1.NodeFeatureDiscovery{
			Status: nfdv1.NodeFeatureDiscoveryStatus{
				Conditions: newConditions,
			},
		}
		gomock.InOrder(
			mockStatus.EXPECT().GetConditions(ctx, &nfdCR).Return(newConditions),
			mockStatus.EXPECT().AreConditionsEqual(newConditions, nfdCR.Status.Conditions).Return(false),
			clnt.EXPECT().Status().Return(statusWriter),
			statusWriter.EXPECT().Patch(ctx, &expectedNFD, gomock.Any()).Return(nil),
		)

		err := nfdh.handleStatus(ctx, &nfdCR, nil)
		Expect(err).To(BeNil())
	})

	It("conditions are not equal, status update failed", func() {
		statusWriter := client.NewMockStatusWriter(ctrl)
		expectedNFD := nfdv1.NodeFeatureDiscovery{
			Status: nfdv1.NodeFeatureDiscoveryStatus{
				Conditions: newConditions,
			},
		}
		gomock.InOrder(
			mockStatus.EXPECT().GetConditions(ctx, &nfdCR).Return(newConditions),
			mockStatus.EXPECT().AreConditionsEqual(newConditions, nfdCR.Status.Conditions).Return(false),
			clnt.EXPECT().Status().Return(statusWriter),
			statusWriter.EXPECT().Patch(ctx, &expectedNFD, gomock.Any()).Return(fmt.Errorf("some error")),
		)

		err := nfdh.handleStatus(ctx, &nfdCR, nil)
		Expect(err).To(HaveOccurred())
	})
})
