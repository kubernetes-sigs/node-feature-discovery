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

package new_controllers

import (
	"context"
	"errors"
	"maps"
	"slices"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/uuid"
	"k8s.io/utils/ptr"
	ctrlclient "sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	nfdv1 "sigs.k8s.io/node-feature-discovery/api/operator/v1"
	"sigs.k8s.io/node-feature-discovery/internal/operator/configmap"
	"sigs.k8s.io/node-feature-discovery/internal/operator/daemonset"
	"sigs.k8s.io/node-feature-discovery/internal/operator/deployment"
	"sigs.k8s.io/node-feature-discovery/internal/operator/job"
	"sigs.k8s.io/node-feature-discovery/internal/operator/status"
)

// ownershipNamespace is the namespace of every object in this file.
const ownershipNamespace = "nfd-ops"

// identity tells one object, and one version of it, from another.
type identity struct {
	uid             types.UID
	controller      types.UID
	resourceVersion string
}

// ownershipCluster runs the reconciler with the real component APIs against a
// fake client. The fake client has no garbage collector and ignores a UID
// precondition, so a replaced object is out of reach here.
type ownershipCluster struct {
	ctrlclient.Client
	reconciler reconcile.Reconciler
	// failCreate makes the creation of matching objects fail.
	failCreate func(obj ctrlclient.Object) bool
}

func newOwnershipCluster() *ownershipCluster {
	c := &ownershipCluster{}
	now := time.Date(2026, time.January, 1, 0, 0, 0, 0, time.UTC)
	c.Client = fake.NewClientBuilder().
		WithScheme(scheme).
		WithStatusSubresource(&nfdv1.NodeFeatureDiscovery{}).
		WithInterceptorFuncs(interceptor.Funcs{
			// The API server sets a UID and a creation time, the fake client
			// does not. A creation time that is already set stays, for the
			// cases that depend on it.
			Create: func(ctx context.Context, cl ctrlclient.WithWatch, obj ctrlclient.Object, opts ...ctrlclient.CreateOption) error {
				if c.failCreate != nil && c.failCreate(obj) {
					return errors.New("create refused by the test")
				}
				now = now.Add(time.Minute)
				obj.SetUID(uuid.NewUUID())
				if created := obj.GetCreationTimestamp(); created.IsZero() {
					obj.SetCreationTimestamp(metav1.NewTime(now))
				}
				return cl.Create(ctx, obj, opts...)
			},
		}).
		Build()

	deploymentAPI := deployment.NewDeploymentAPI(c, scheme)
	daemonsetAPI := daemonset.NewDaemonsetAPI(c, scheme)
	c.reconciler = reconcile.AsReconciler(c.Client, NewNodeFeatureDiscoveryReconciler(c,
		deploymentAPI,
		daemonsetAPI,
		configmap.NewConfigMapAPI(c, scheme),
		job.NewJobAPI(c, scheme),
		status.NewStatusAPI(deploymentAPI, daemonsetAPI),
		scheme))
	return c
}

// createCR creates a NodeFeatureDiscovery that deploys all five components.
func (c *ownershipCluster) createCR(ctx context.Context, name string, changes ...func(*nfdv1.NodeFeatureDiscovery)) *nfdv1.NodeFeatureDiscovery {
	GinkgoHelper()
	cr := &nfdv1.NodeFeatureDiscovery{
		ObjectMeta: metav1.ObjectMeta{Namespace: ownershipNamespace, Name: name},
		Spec: nfdv1.NodeFeatureDiscoverySpec{
			Operand:         nfdv1.OperandSpec{Image: "example.com/nfd:test"},
			TopologyUpdater: true,
		},
	}
	for _, change := range changes {
		change(cr)
	}
	Expect(c.Create(ctx, cr)).To(Succeed())
	return cr
}

// getCR returns the NodeFeatureDiscovery, or nil if it is gone.
func (c *ownershipCluster) getCR(ctx context.Context, name string) *nfdv1.NodeFeatureDiscovery {
	GinkgoHelper()
	cr := &nfdv1.NodeFeatureDiscovery{}
	err := c.Get(ctx, ctrlclient.ObjectKey{Namespace: ownershipNamespace, Name: name}, cr)
	if apierrors.IsNotFound(err) {
		return nil
	}
	Expect(err).NotTo(HaveOccurred())
	return cr
}

// degraded returns the Degraded condition of the NodeFeatureDiscovery.
func (c *ownershipCluster) degraded(ctx context.Context, name string) metav1.Condition {
	GinkgoHelper()
	cr := c.getCR(ctx, name)
	Expect(cr).NotTo(BeNil())
	condition := meta.FindStatusCondition(cr.Status.Conditions, "Degraded")
	Expect(condition).NotTo(BeNil(), "no Degraded condition on %s", name)
	return *condition
}

// reconcileOnce runs one pass for the named NodeFeatureDiscovery.
func (c *ownershipCluster) reconcileOnce(ctx context.Context, name string) (reconcile.Result, error) {
	return c.reconciler.Reconcile(ctx, reconcile.Request{
		NamespacedName: types.NamespacedName{Namespace: ownershipNamespace, Name: name},
	})
}

// reconcileTwice adds the pass that the writes of the first one trigger, and
// returns the error of the second one.
func (c *ownershipCluster) reconcileTwice(ctx context.Context, name string) error {
	_, _ = c.reconcileOnce(ctx, name)
	_, err := c.reconcileOnce(ctx, name)
	return err
}

// operands returns every object of the kinds that the operator deploys.
func (c *ownershipCluster) operands(ctx context.Context) map[string]identity {
	GinkgoHelper()
	found := map[string]identity{}
	for kind, list := range map[string]ctrlclient.ObjectList{
		"Deployment": &appsv1.DeploymentList{},
		"DaemonSet":  &appsv1.DaemonSetList{},
		"ConfigMap":  &corev1.ConfigMapList{},
		"Job":        &batchv1.JobList{},
	} {
		Expect(c.List(ctx, list, ctrlclient.InNamespace(ownershipNamespace))).To(Succeed())
		Expect(meta.EachListItem(list, func(item runtime.Object) error {
			obj := item.(ctrlclient.Object)
			id := identity{uid: obj.GetUID(), resourceVersion: obj.GetResourceVersion()}
			if ref := metav1.GetControllerOf(obj); ref != nil {
				id.controller = ref.UID
			}
			found[kind+"/"+obj.GetName()] = id
			return nil
		})).To(Succeed())
	}
	return found
}

// expectControlled checks that the namespace holds exactly the named objects
// and that cr controls each of them. It returns them.
func (c *ownershipCluster) expectControlled(ctx context.Context, cr *nfdv1.NodeFeatureDiscovery, names ...string) map[string]identity {
	GinkgoHelper()
	found := c.operands(ctx)
	Expect(slices.Collect(maps.Keys(found))).To(ConsistOf(names))
	for name, id := range found {
		Expect(id.controller).To(Equal(cr.UID), "controller of %s", name)
	}
	return found
}

// finishPrune lets the prune job succeed.
func (c *ownershipCluster) finishPrune(ctx context.Context) {
	GinkgoHelper()
	pruneJob := &batchv1.Job{}
	Expect(c.Get(ctx, ctrlclient.ObjectKey{Namespace: ownershipNamespace, Name: "nfd-prune"}, pruneJob)).To(Succeed())
	pruneJob.Status.Succeeded = 1
	Expect(c.Status().Update(ctx, pruneJob)).To(Succeed())
}

// deletePruneJob does the garbage collector's part once the owner is gone.
func (c *ownershipCluster) deletePruneJob(ctx context.Context) {
	GinkgoHelper()
	Expect(c.Delete(ctx, &batchv1.Job{ObjectMeta: metav1.ObjectMeta{Namespace: ownershipNamespace, Name: "nfd-prune"}})).To(Succeed())
}

func isJob(obj ctrlclient.Object) bool {
	_, ok := obj.(*batchv1.Job)
	return ok
}

var allComponents = []string{
	"Deployment/nfd-master",
	"Deployment/nfd-gc",
	"DaemonSet/nfd-worker",
	"DaemonSet/nfd-topology-updater",
	"ConfigMap/nfd-worker",
}

func withPrune(cr *nfdv1.NodeFeatureDiscovery) { cr.Spec.PruneOnDelete = true }

func withoutTopologyUpdater(cr *nfdv1.NodeFeatureDiscovery) { cr.Spec.TopologyUpdater = false }

func withFinalizer(cr *nfdv1.NodeFeatureDiscovery) { cr.Finalizers = []string{"nfd-finalizer"} }

func createdAt(t metav1.Time) func(*nfdv1.NodeFeatureDiscovery) {
	return func(cr *nfdv1.NodeFeatureDiscovery) { cr.CreationTimestamp = t }
}

var _ = Describe("two NodeFeatureDiscovery objects in one namespace", func() {
	var c *ownershipCluster

	ctx := context.Background()

	BeforeEach(func() {
		c = newOwnershipCluster()
	})

	It("deleting the second one leaves the components of the first one alone", func() {
		a := c.createCR(ctx, "nfd-a")
		Expect(c.reconcileTwice(ctx, "nfd-a")).To(Succeed())
		before := c.expectControlled(ctx, a, allComponents...)

		b := c.createCR(ctx, "nfd-b", withPrune)
		_ = c.reconcileTwice(ctx, "nfd-b")
		Expect(c.Delete(ctx, b)).To(Succeed())
		_ = c.reconcileTwice(ctx, "nfd-b")

		Expect(c.operands(ctx)).To(Equal(before))
		Expect(c.getCR(ctx, "nfd-b")).To(BeNil())
	})

	// Operator builds that added the finalizer first left it on every object.
	It("deleting a second one that already holds the finalizer leaves them alone as well", func() {
		a := c.createCR(ctx, "nfd-a")
		Expect(c.reconcileTwice(ctx, "nfd-a")).To(Succeed())
		before := c.expectControlled(ctx, a, allComponents...)

		b := c.createCR(ctx, "nfd-b", withPrune, withFinalizer)
		Expect(c.Delete(ctx, b)).To(Succeed())
		Expect(c.reconcileTwice(ctx, "nfd-b")).To(Succeed())

		Expect(c.operands(ctx)).To(Equal(before))
		Expect(c.getCR(ctx, "nfd-b")).To(BeNil())
	})

	It("the second one deploys nothing, holds no finalizer and reports Degraded", func() {
		a := c.createCR(ctx, "nfd-a", withoutTopologyUpdater)
		Expect(c.reconcileTwice(ctx, "nfd-a")).To(Succeed())
		before := c.expectControlled(ctx, a,
			"Deployment/nfd-master", "Deployment/nfd-gc", "DaemonSet/nfd-worker", "ConfigMap/nfd-worker")

		// nfd-b asks for a component that nfd-a does not deploy, so its name is free.
		c.createCR(ctx, "nfd-b", withFinalizer)
		result, err := c.reconcileOnce(ctx, "nfd-b")
		Expect(err).NotTo(HaveOccurred())
		Expect(result.RequeueAfter).To(Equal(30 * time.Second))

		Expect(c.operands(ctx)).To(Equal(before))
		Expect(c.getCR(ctx, "nfd-b").Finalizers).To(BeEmpty())
		condition := c.degraded(ctx, "nfd-b")
		Expect(condition.Status).To(Equal(metav1.ConditionTrue))
		Expect(condition.Reason).To(Equal("OwnedByOtherInstance"))
		Expect(condition.Message).To(Equal("NodeFeatureDiscovery nfd-a is the active instance in namespace nfd-ops, and a namespace runs only one"))

		Expect(c.getCR(ctx, "nfd-a").Finalizers).To(ConsistOf("nfd-finalizer"))
		Expect(c.degraded(ctx, "nfd-a").Reason).NotTo(Equal("OwnedByOtherInstance"))
	})

	It("deleting the first one removes its components, then the second one takes over", func() {
		a := c.createCR(ctx, "nfd-a")
		Expect(c.reconcileTwice(ctx, "nfd-a")).To(Succeed())
		c.expectControlled(ctx, a, allComponents...)
		b := c.createCR(ctx, "nfd-b")
		_ = c.reconcileTwice(ctx, "nfd-b")

		Expect(c.Delete(ctx, a)).To(Succeed())
		Expect(c.reconcileTwice(ctx, "nfd-a")).To(Succeed())
		Expect(c.operands(ctx)).To(BeEmpty())
		Expect(c.getCR(ctx, "nfd-a")).To(BeNil())
		_, err := c.reconcileOnce(ctx, "nfd-a")
		Expect(err).NotTo(HaveOccurred())

		Expect(c.reconcileTwice(ctx, "nfd-b")).To(Succeed())
		c.expectControlled(ctx, b, allComponents...)
		Expect(c.getCR(ctx, "nfd-b").Finalizers).To(ConsistOf("nfd-finalizer"))
		Expect(c.degraded(ctx, "nfd-b").Reason).NotTo(Equal("OwnedByOtherInstance"))
	})

	DescribeTable("the older one deploys NFD, whichever is reconciled first", func(created ...metav1.Time) {
		a := c.createCR(ctx, "nfd-a", createdAt(created[0]))
		c.createCR(ctx, "nfd-b", createdAt(created[1]))

		Expect(c.reconcileTwice(ctx, "nfd-b")).To(Succeed())
		Expect(c.operands(ctx)).To(BeEmpty())
		Expect(c.degraded(ctx, "nfd-b").Reason).To(Equal("OwnedByOtherInstance"))

		Expect(c.reconcileTwice(ctx, "nfd-a")).To(Succeed())
		c.expectControlled(ctx, a, allComponents...)
	},
		Entry("created a second apart", metav1.Unix(100, 0), metav1.Unix(101, 0)),
		Entry("created in the same second, the name decides", metav1.Unix(100, 0), metav1.Unix(100, 0)),
	)

	// API servers set the creation time from their own clocks, so an object that
	// arrives later can still look older.
	It("one that looks older does not take over from an active one, nor from one that prunes", func() {
		a := c.createCR(ctx, "nfd-a", withPrune, createdAt(metav1.Unix(200, 0)))
		Expect(c.reconcileTwice(ctx, "nfd-a")).To(Succeed())
		before := c.expectControlled(ctx, a, allComponents...)

		b := c.createCR(ctx, "nfd-b", createdAt(metav1.Unix(100, 0)))
		Expect(c.reconcileTwice(ctx, "nfd-b")).To(Succeed())
		Expect(c.reconcileTwice(ctx, "nfd-a")).To(Succeed())
		Expect(c.operands(ctx)).To(Equal(before))

		By("nfd-a deletes its components and starts to prune")
		Expect(c.Delete(ctx, a)).To(Succeed())
		Expect(c.reconcileTwice(ctx, "nfd-a")).To(Succeed())
		c.expectControlled(ctx, a, "Job/nfd-prune")

		Expect(c.reconcileTwice(ctx, "nfd-b")).To(Succeed())
		c.expectControlled(ctx, a, "Job/nfd-prune")

		By("nfd-a is done")
		c.finishPrune(ctx)
		Expect(c.reconcileTwice(ctx, "nfd-a")).To(Succeed())
		Expect(c.getCR(ctx, "nfd-a")).To(BeNil())
		c.deletePruneJob(ctx)

		Expect(c.reconcileTwice(ctx, "nfd-b")).To(Succeed())
		c.expectControlled(ctx, b, allComponents...)
	})

	// Operator builds that added the finalizer first left it on every object, so
	// the finalizer alone does not say which one ran NFD.
	DescribeTable("the one that ran NFD still prunes when an older one holds the finalizer too", func(olderIsDeleted, olderRunsInBetween bool) {
		a := c.createCR(ctx, "nfd-a", withPrune, createdAt(metav1.Unix(200, 0)))
		Expect(c.reconcileTwice(ctx, "nfd-a")).To(Succeed())
		c.expectControlled(ctx, a, allComponents...)
		b := c.createCR(ctx, "nfd-b", withFinalizer, createdAt(metav1.Unix(100, 0)))
		if olderIsDeleted {
			Expect(c.Delete(ctx, b)).To(Succeed())
		}

		By("nfd-a deletes its components, but cannot create the prune job yet")
		c.failCreate = isJob
		Expect(c.Delete(ctx, a)).To(Succeed())
		Expect(c.reconcileTwice(ctx, "nfd-a")).To(MatchError(ContainSubstring("failed to create nfd-prune job")))
		if olderRunsInBetween {
			Expect(c.reconcileTwice(ctx, "nfd-b")).To(Succeed())
		}
		Expect(c.operands(ctx)).To(BeEmpty())

		By("nfd-a creates the prune job and waits for it")
		c.failCreate = nil
		Expect(c.reconcileTwice(ctx, "nfd-a")).To(Succeed())
		Expect(c.reconcileTwice(ctx, "nfd-b")).To(Succeed())
		c.expectControlled(ctx, a, "Job/nfd-prune")
		Expect(c.getCR(ctx, "nfd-a")).NotTo(BeNil())

		By("the prune job succeeds")
		c.finishPrune(ctx)
		Expect(c.reconcileTwice(ctx, "nfd-a")).To(Succeed())
		Expect(c.getCR(ctx, "nfd-a")).To(BeNil())
		c.deletePruneJob(ctx)
		Expect(c.reconcileTwice(ctx, "nfd-b")).To(Succeed())
		if olderIsDeleted {
			Expect(c.operands(ctx)).To(BeEmpty())
			Expect(c.getCR(ctx, "nfd-b")).To(BeNil())
		} else {
			c.expectControlled(ctx, b, allComponents...)
		}
	},
		Entry("and waits to take over", false, true),
		Entry("and waits to take over, but is reconciled late", false, false),
		Entry("and is being deleted as well", true, true),
		Entry("and is being deleted as well, but is reconciled late", true, false),
	)

	// The operator is updated in the middle of a deletion that a build without
	// the mark started: nfd-master is gone, and both objects hold the finalizer.
	DescribeTable("the one that is being deleted when the operator is updated still prunes", func(otherCreated int64, hasPruneJob bool) {
		a := c.createCR(ctx, "nfd-a", withPrune, withFinalizer, createdAt(metav1.Unix(200, 0)))
		b := c.createCR(ctx, "nfd-b", withFinalizer, createdAt(metav1.Unix(otherCreated, 0)))
		Expect(c.Delete(ctx, a)).To(Succeed())
		if hasPruneJob {
			Expect(job.NewJobAPI(c, scheme).CreatePruneJob(ctx, a)).To(Succeed())
		}

		Expect(c.reconcileTwice(ctx, "nfd-b")).To(Succeed())
		Expect(c.reconcileTwice(ctx, "nfd-a")).To(Succeed())
		c.expectControlled(ctx, a, "Job/nfd-prune")
		Expect(c.getCR(ctx, "nfd-a")).NotTo(BeNil())

		By("the prune job succeeds")
		c.finishPrune(ctx)
		Expect(c.reconcileTwice(ctx, "nfd-a")).To(Succeed())
		Expect(c.getCR(ctx, "nfd-a")).To(BeNil())
		c.deletePruneJob(ctx)
		Expect(c.reconcileTwice(ctx, "nfd-b")).To(Succeed())
		c.expectControlled(ctx, b, allComponents...)
	},
		Entry("while its prune job runs, next to a younger one", int64(300), true),
		Entry("while its prune job runs, next to an older one", int64(100), true),
		Entry("before it has a prune job, next to a younger one", int64(300), false),
	)

	// Something else, such as a deletion hook, can hold an object back after the
	// operator is done with it.
	It("one that is finalized but not gone does not block the other one", func() {
		a := c.createCR(ctx, "nfd-a", func(cr *nfdv1.NodeFeatureDiscovery) {
			cr.Finalizers = []string{"example.com/hold"}
		})
		Expect(c.reconcileTwice(ctx, "nfd-a")).To(Succeed())
		b := c.createCR(ctx, "nfd-b")
		Expect(c.Delete(ctx, a)).To(Succeed())
		Expect(c.reconcileTwice(ctx, "nfd-a")).To(Succeed())
		Expect(c.getCR(ctx, "nfd-a").Finalizers).To(ConsistOf("example.com/hold"))

		Expect(c.reconcileTwice(ctx, "nfd-b")).To(Succeed())
		c.expectControlled(ctx, b, allComponents...)
	})
})

var _ = Describe("a NodeFeatureDiscovery next to objects it does not control", func() {
	var c *ownershipCluster

	ctx := context.Background()

	BeforeEach(func() {
		c = newOwnershipCluster()
	})

	objectMeta := func(name string) metav1.ObjectMeta {
		return metav1.ObjectMeta{Namespace: ownershipNamespace, Name: name}
	}

	// This is what an NFD installed with Kustomize in the same namespace looks like.
	It("neither adopts nor deletes an nfd-master without a controller, and deploys nothing", func() {
		Expect(c.Create(ctx, &appsv1.Deployment{ObjectMeta: objectMeta("nfd-master")})).To(Succeed())
		before := c.operands(ctx)

		a := c.createCR(ctx, "nfd-a", withPrune)
		Expect(c.reconcileTwice(ctx, "nfd-a")).To(HaveOccurred())

		Expect(c.operands(ctx)).To(Equal(before))
		Expect(c.getCR(ctx, "nfd-a").Finalizers).To(BeEmpty())
		condition := c.degraded(ctx, "nfd-a")
		Expect(condition.Status).To(Equal(metav1.ConditionTrue))
		Expect(condition.Reason).To(Equal("OwnedByOtherInstance"))
		Expect(condition.Message).To(Equal("Deployment nfd-ops/nfd-master exists without a controller, and the operator does not take it over"))

		Expect(c.Delete(ctx, a)).To(Succeed())
		Expect(c.reconcileTwice(ctx, "nfd-a")).To(Succeed())
		Expect(c.operands(ctx)).To(Equal(before))
		Expect(c.getCR(ctx, "nfd-a")).To(BeNil())
	})

	It("deploys nothing while something else runs nfd-master, even if it ran NFD before", func() {
		a := c.createCR(ctx, "nfd-a")
		Expect(c.reconcileTwice(ctx, "nfd-a")).To(Succeed())
		c.expectControlled(ctx, a, allComponents...)

		By("nfd-master is replaced, and the other components are gone")
		for _, kind := range []ctrlclient.Object{&appsv1.Deployment{}, &appsv1.DaemonSet{}, &corev1.ConfigMap{}} {
			Expect(c.DeleteAllOf(ctx, kind, ctrlclient.InNamespace(ownershipNamespace))).To(Succeed())
		}
		foreign := &appsv1.Deployment{ObjectMeta: objectMeta("nfd-master")}
		Expect(c.Create(ctx, foreign)).To(Succeed())
		before := c.operands(ctx)

		Expect(c.reconcileTwice(ctx, "nfd-a")).To(HaveOccurred())
		Expect(c.operands(ctx)).To(Equal(before))
		condition := c.degraded(ctx, "nfd-a")
		Expect(condition.Status).To(Equal(metav1.ConditionTrue))
		Expect(condition.Reason).To(Equal("OwnedByOtherInstance"))

		By("the name is free again")
		Expect(c.Delete(ctx, foreign)).To(Succeed())
		Expect(c.reconcileTwice(ctx, "nfd-a")).To(Succeed())
		c.expectControlled(ctx, a, allComponents...)
		Expect(c.degraded(ctx, "nfd-a").Reason).NotTo(Equal("OwnedByOtherInstance"))
	})

	It("does not prune when something else runs nfd-master, even if it holds the finalizer", func() {
		Expect(c.Create(ctx, &appsv1.Deployment{ObjectMeta: objectMeta("nfd-master")})).To(Succeed())
		before := c.operands(ctx)

		a := c.createCR(ctx, "nfd-a", withPrune, withFinalizer)
		Expect(c.Delete(ctx, a)).To(Succeed())
		Expect(c.reconcileTwice(ctx, "nfd-a")).To(Succeed())

		Expect(c.operands(ctx)).To(Equal(before))
		Expect(c.getCR(ctx, "nfd-a")).To(BeNil())
	})

	DescribeTable("neither changes nor deletes another component that it does not control", func(name string, obj ctrlclient.Object, message string) {
		Expect(c.Create(ctx, obj)).To(Succeed())
		foreign := c.operands(ctx)[name]

		a := c.createCR(ctx, "nfd-a")
		Expect(c.reconcileTwice(ctx, "nfd-a")).To(HaveOccurred())

		found := c.operands(ctx)
		Expect(found[name]).To(Equal(foreign))
		Expect(found["Deployment/nfd-master"].controller).To(Equal(a.UID))
		Expect(c.getCR(ctx, "nfd-a").Finalizers).To(ConsistOf("nfd-finalizer"))
		condition := c.degraded(ctx, "nfd-a")
		Expect(condition.Status).To(Equal(metav1.ConditionTrue))
		Expect(condition.Reason).To(Equal("OwnedByOtherInstance"))
		Expect(condition.Message).To(Equal(message))

		Expect(c.Delete(ctx, a)).To(Succeed())
		Expect(c.reconcileTwice(ctx, "nfd-a")).To(Succeed())
		Expect(c.operands(ctx)).To(Equal(map[string]identity{name: foreign}))
		Expect(c.getCR(ctx, "nfd-a")).To(BeNil())
	},
		Entry("nfd-gc", "Deployment/nfd-gc", &appsv1.Deployment{ObjectMeta: objectMeta("nfd-gc")},
			"Deployment nfd-ops/nfd-gc exists without a controller, and the operator does not take it over"),
		Entry("nfd-worker", "DaemonSet/nfd-worker", &appsv1.DaemonSet{ObjectMeta: objectMeta("nfd-worker")},
			"DaemonSet nfd-ops/nfd-worker exists without a controller, and the operator does not take it over"),
		Entry("the nfd-worker configuration", "ConfigMap/nfd-worker", &corev1.ConfigMap{ObjectMeta: objectMeta("nfd-worker")},
			"ConfigMap nfd-ops/nfd-worker exists without a controller, and the operator does not take it over"),
		Entry("nfd-topology-updater that has another controller", "DaemonSet/nfd-topology-updater",
			&appsv1.DaemonSet{ObjectMeta: metav1.ObjectMeta{
				Namespace: ownershipNamespace,
				Name:      "nfd-topology-updater",
				OwnerReferences: []metav1.OwnerReference{{
					APIVersion: "nfd.kubernetes.io/v1",
					Kind:       "NodeFeatureDiscovery",
					Name:       "nfd-b",
					UID:        "uid-of-nfd-b",
					Controller: ptr.To(true),
				}},
			}},
			"DaemonSet nfd-ops/nfd-topology-updater is controlled by NodeFeatureDiscovery nfd-b"),
	)

	It("still prunes when the prune job cannot be created right after nfd-master is gone", func() {
		a := c.createCR(ctx, "nfd-a", withPrune)
		Expect(c.reconcileTwice(ctx, "nfd-a")).To(Succeed())

		c.failCreate = isJob
		Expect(c.Delete(ctx, a)).To(Succeed())
		Expect(c.reconcileTwice(ctx, "nfd-a")).To(MatchError(ContainSubstring("failed to create nfd-prune job")))
		Expect(c.operands(ctx)).To(BeEmpty())

		c.failCreate = nil
		Expect(c.reconcileTwice(ctx, "nfd-a")).To(Succeed())
		c.expectControlled(ctx, a, "Job/nfd-prune")
		Expect(c.getCR(ctx, "nfd-a")).NotTo(BeNil())
	})

	It("does not take the prune job of another one for its own", func() {
		leftover := &batchv1.Job{ObjectMeta: objectMeta("nfd-prune"), Status: batchv1.JobStatus{Succeeded: 1}}
		Expect(c.Create(ctx, leftover)).To(Succeed())
		a := c.createCR(ctx, "nfd-a", withPrune)
		Expect(c.reconcileTwice(ctx, "nfd-a")).To(Succeed())

		Expect(c.Delete(ctx, a)).To(Succeed())
		Expect(c.reconcileTwice(ctx, "nfd-a")).To(MatchError(ContainSubstring("Job nfd-ops/nfd-prune exists without a controller")))
		Expect(c.getCR(ctx, "nfd-a")).NotTo(BeNil())

		Expect(c.Delete(ctx, leftover)).To(Succeed())
		Expect(c.reconcileTwice(ctx, "nfd-a")).To(Succeed())
		c.expectControlled(ctx, a, "Job/nfd-prune")
	})
})
