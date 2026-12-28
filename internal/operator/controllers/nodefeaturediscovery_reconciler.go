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
	"reflect"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/builder"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	"sigs.k8s.io/controller-runtime/pkg/event"
	"sigs.k8s.io/controller-runtime/pkg/predicate"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	nfdv1 "sigs.k8s.io/node-feature-discovery/api/operator/v1"
	"sigs.k8s.io/node-feature-discovery/internal/operator/configmap"
	"sigs.k8s.io/node-feature-discovery/internal/operator/daemonset"
	"sigs.k8s.io/node-feature-discovery/internal/operator/deployment"
	"sigs.k8s.io/node-feature-discovery/internal/operator/job"
	"sigs.k8s.io/node-feature-discovery/internal/operator/status"
)

const (
	finalizerLabel = "nfd-finalizer"

	// takeoverCheckInterval is how often an NFD CR that waits for the active
	// instance of its namespace checks whether it can take over.
	takeoverCheckInterval = 30 * time.Second

	// activeInstanceAnnotation marks the active instance of a namespace while it
	// is being deleted. Its nfd-master, which says the same, is gone before
	// pruning starts.
	activeInstanceAnnotation = "nfd.kubernetes.io/active-instance"
)

// NodeFeatureDiscoveryReconciler reconciles a NodeFeatureDiscovery object
type nodeFeatureDiscoveryReconciler struct {
	helper nodeFeatureDiscoveryHelperAPI
}

func NewNodeFeatureDiscoveryReconciler(client client.Client, deploymentAPI deployment.DeploymentAPI, daemonsetAPI daemonset.DaemonsetAPI,
	configmapAPI configmap.ConfigMapAPI, jobAPI job.JobAPI, statusAPI status.StatusAPI, scheme *runtime.Scheme) *nodeFeatureDiscoveryReconciler {
	helper := newNodeFeatureDiscoveryHelperAPI(client, deploymentAPI, daemonsetAPI, configmapAPI, jobAPI, statusAPI, scheme)
	return &nodeFeatureDiscoveryReconciler{
		helper: helper,
	}
}

// SetupWithManager sets up the controller with a specified manager responsible for
// initializing shared dependencies (like caches and clients)
func (r *nodeFeatureDiscoveryReconciler) SetupWithManager(mgr ctrl.Manager) error {
	p := getPredicates()

	// watch for all events on NodeFeatureDiscovery and for
	// update and delete events for the resource created by operator
	return ctrl.NewControllerManagedBy(mgr).
		For(&nfdv1.NodeFeatureDiscovery{}).
		Owns(&appsv1.Deployment{}, builder.WithPredicates(p)).
		Owns(&appsv1.DaemonSet{}, builder.WithPredicates(p)).
		Owns(&corev1.ConfigMap{}, builder.WithPredicates(p)).
		Owns(&batchv1.Job{}, builder.WithPredicates(p)).
		Complete(reconcile.AsReconciler[*nfdv1.NodeFeatureDiscovery](mgr.GetClient(), r))
}

func getPredicates() predicate.Predicate {
	return predicate.Funcs{
		CreateFunc:  func(event.CreateEvent) bool { return false },
		GenericFunc: func(event.GenericEvent) bool { return false },
		UpdateFunc: func(e event.UpdateEvent) bool {
			return isControlledByNFD(e.ObjectNew)
		},
		DeleteFunc: func(e event.DeleteEvent) bool {
			return isControlledByNFD(e.Object)
		},
	}
}

func isControlledByNFD(obj client.Object) bool {
	controller := metav1.GetControllerOf(obj)
	if controller == nil {
		return false
	}
	nfdKind := reflect.TypeOf(nfdv1.NodeFeatureDiscovery{}).Name()
	return controller.Kind == nfdKind
}

// +kubebuilder:rbac:groups=apps,resources=daemonsets,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=apps,resources=deployments,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=core,resources=configmaps,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=batch,resources=jobs,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=nfd.k8s-sigs.io,resources=nodefeaturerules,verbs=get;list;watch
// +kubebuilder:rbac:groups=nfd.kubernetes.io,resources=nodefeaturediscoveries,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=nfd.kubernetes.io,resources=nodefeaturediscoveries/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=nfd.kubernetes.io,resources=nodefeaturediscoveries/finalizers,verbs=update

// Reconcile moves the current state of the cluster closer to the desired state.
// It creates/pataches the NFD components ( master, worker, topology, prune, GC) in accordance with
// NFD CR Spec. In addition it also updates the Status of the NFD CR
//
// The component names are fixed, so a namespace runs one instance of NFD, that of the NFD CR that
// controls nfd-master. Any other NFD CR in the namespace deploys nothing and is Degraded until it
// can take over.
func (r *nodeFeatureDiscoveryReconciler) Reconcile(ctx context.Context, nfdInstance *nfdv1.NodeFeatureDiscovery) (ctrl.Result, error) {
	res := ctrl.Result{}
	logger := ctrl.LoggerFrom(ctx).WithValues("instance namespace", nfdInstance.Namespace, "instance name", nfdInstance.Name)

	active, err := r.helper.activeInstance(ctx, nfdInstance)
	if err != nil {
		return res, fmt.Errorf("failed to find the active instance for %s/%s: %w", nfdInstance.Namespace, nfdInstance.Name, err)
	}
	isActive := active != nil && active.UID == nfdInstance.UID

	if nfdInstance.DeletionTimestamp != nil {
		// NFD CR is being deleted
		if isActive && !isMarkedActive(nfdInstance) {
			if err := r.helper.markActive(ctx, nfdInstance); err != nil {
				return res, fmt.Errorf("failed to mark %s/%s as the active instance: %w", nfdInstance.Namespace, nfdInstance.Name, err)
			}
			// The update triggers the next pass, which deletes the components. The
			// cache has the mark by then, so no later pass can miss it.
			return res, nil
		}
		err := r.helper.finalizeComponents(ctx, nfdInstance)
		if err != nil {
			return res, fmt.Errorf("failed to finalize components for %s/%s: %w", nfdInstance.Namespace, nfdInstance.Name, err)
		}
		// Pruning strips the NFD labels from every node, so it is up to the
		// instance whose nfd-master put them there.
		if isActive {
			done, err := r.helper.handlePrune(ctx, nfdInstance)
			if err != nil {
				return res, fmt.Errorf("failed to handle pruning for %s/%s: %w", nfdInstance.Namespace, nfdInstance.Name, err)
			}
			if !done {
				// reconcile will be called again when prune job has been completed
				return res, nil
			}
		} else if nfdInstance.Spec.PruneOnDelete {
			logger.Info("not pruning, this is not the active instance in the namespace")
		}
		return res, r.helper.removeFinalizer(ctx, nfdInstance)
	}

	if active != nil && !isActive {
		logger.Info("another instance is active in the namespace", "active instance", active.Name)
		if err := r.helper.removeFinalizer(ctx, nfdInstance); err != nil {
			return res, fmt.Errorf("failed to remove finalizer from %s/%s: %w", nfdInstance.Namespace, nfdInstance.Name, err)
		}
		if err := r.helper.handleStatus(ctx, nfdInstance, &ownedByOtherError{
			fmt.Sprintf("NodeFeatureDiscovery %s is the active instance in namespace %s, and a namespace runs only one", active.Name, active.Namespace),
		}); err != nil {
			return res, err
		}
		return ctrl.Result{RequeueAfter: takeoverCheckInterval}, nil
	}

	errs := make([]error, 0, 10)
	logger.Info("reconciling master component")
	err = r.helper.handleMaster(ctx, nfdInstance)
	if _, ok := errors.AsType[*ownedByOtherError](err); ok || k8serrors.IsAlreadyExists(err) {
		// Something else runs NFD in the namespace, or may do so: an nfd-master that
		// already exists is not in the cache yet. Deploy nothing next to it.
		return res, errors.Join(err, r.helper.handleStatus(ctx, nfdInstance, err))
	}
	errs = append(errs, err)

	// The finalizer says that this NFD CR controls nfd-master, or did until its
	// deletion. Nothing else is deployed without it.
	if !r.helper.hasFinalizer(nfdInstance) {
		if err != nil {
			return res, errors.Join(err, r.helper.handleStatus(ctx, nfdInstance, err))
		}
		if err := r.helper.setFinalizer(ctx, nfdInstance); err != nil {
			return res, fmt.Errorf("failed to add finalizer to %s/%s: %w", nfdInstance.Namespace, nfdInstance.Name, err)
		}
	}

	logger.Info("reconciling worker component")
	err = r.helper.handleWorker(ctx, nfdInstance)
	errs = append(errs, err)

	logger.Info("reconciling topology components")
	err = r.helper.handleTopology(ctx, nfdInstance)
	errs = append(errs, err)

	logger.Info("reconciling garbage collector")
	err = r.helper.handleGC(ctx, nfdInstance)
	errs = append(errs, err)

	logger.Info("reconciling NFD status")
	err = r.helper.handleStatus(ctx, nfdInstance, errors.Join(errs...))
	errs = append(errs, err)

	return res, errors.Join(errs...)
}

//go:generate go tool mockgen -source=nodefeaturediscovery_reconciler.go -package=new_controllers -destination=mock_nodefeaturediscovery_reconciler.go nodeFeatureDiscoveryHelperAPI

type nodeFeatureDiscoveryHelperAPI interface {
	activeInstance(ctx context.Context, nfdInstance *nfdv1.NodeFeatureDiscovery) (*nfdv1.NodeFeatureDiscovery, error)
	markActive(ctx context.Context, instance *nfdv1.NodeFeatureDiscovery) error
	finalizeComponents(ctx context.Context, nfdInstance *nfdv1.NodeFeatureDiscovery) error
	hasFinalizer(nfdInstance *nfdv1.NodeFeatureDiscovery) bool
	setFinalizer(ctx context.Context, instance *nfdv1.NodeFeatureDiscovery) error
	removeFinalizer(ctx context.Context, instance *nfdv1.NodeFeatureDiscovery) error
	handleMaster(ctx context.Context, nfdInstance *nfdv1.NodeFeatureDiscovery) error
	handleWorker(ctx context.Context, nfdInstance *nfdv1.NodeFeatureDiscovery) error
	handleTopology(ctx context.Context, nfdInstance *nfdv1.NodeFeatureDiscovery) error
	handleGC(ctx context.Context, nfdInstance *nfdv1.NodeFeatureDiscovery) error
	handlePrune(ctx context.Context, nfdInstance *nfdv1.NodeFeatureDiscovery) (bool, error)
	handleStatus(ctx context.Context, nfdInstance *nfdv1.NodeFeatureDiscovery, reconcileErr error) error
}

type nodeFeatureDiscoveryHelper struct {
	client        client.Client
	deploymentAPI deployment.DeploymentAPI
	daemonsetAPI  daemonset.DaemonsetAPI
	configmapAPI  configmap.ConfigMapAPI
	jobAPI        job.JobAPI
	statusAPI     status.StatusAPI
	scheme        *runtime.Scheme
}

func newNodeFeatureDiscoveryHelperAPI(client client.Client, deploymentAPI deployment.DeploymentAPI, daemonsetAPI daemonset.DaemonsetAPI,
	configmapAPI configmap.ConfigMapAPI, jobAPI job.JobAPI, statusAPI status.StatusAPI, scheme *runtime.Scheme) nodeFeatureDiscoveryHelperAPI {
	return &nodeFeatureDiscoveryHelper{
		client:        client,
		deploymentAPI: deploymentAPI,
		daemonsetAPI:  daemonsetAPI,
		configmapAPI:  configmapAPI,
		jobAPI:        jobAPI,
		statusAPI:     statusAPI,
		scheme:        scheme,
	}
}

// ownedByOtherError says why an NFD CR cannot deploy a component: something else
// has its name already.
type ownedByOtherError struct {
	message string
}

func (e *ownedByOtherError) Error() string { return e.message }

// checkControl returns an ownedByOtherError if obj exists and nfdInstance does
// not control it.
func checkControl(nfdInstance *nfdv1.NodeFeatureDiscovery, obj client.Object) error {
	// An object that was not read from the API server has no UID.
	if obj.GetUID() == "" || metav1.IsControlledBy(obj, nfdInstance) {
		return nil
	}
	name := fmt.Sprintf("%s %s/%s", reflect.TypeOf(obj).Elem().Name(), obj.GetNamespace(), obj.GetName())
	if controller := metav1.GetControllerOf(obj); controller != nil {
		return &ownedByOtherError{fmt.Sprintf("%s is controlled by %s %s", name, controller.Kind, controller.Name)}
	}
	return &ownedByOtherError{name + " exists without a controller, and the operator does not take it over"}
}

// createOrPatch creates obj, or patches it if nfdInstance controls it.
func (nfdh *nodeFeatureDiscoveryHelper) createOrPatch(ctx context.Context, nfdInstance *nfdv1.NodeFeatureDiscovery, obj client.Object,
	setAsDesired controllerutil.MutateFn) (controllerutil.OperationResult, error) {
	return controllerutil.CreateOrPatch(ctx, nfdh.client, obj, func() error {
		if err := checkControl(nfdInstance, obj); err != nil {
			return err
		}
		return setAsDesired()
	})
}

// activeInstance returns the NFD CR that runs NFD in the namespace of
// nfdInstance: the one that controls nfd-master. It returns nil if nfd-master
// belongs to something else.
//
// Without an nfd-master, it is the CR that most likely controlled it before,
// because that one may still be pruning. If none did, the oldest CR is next.
func (nfdh *nodeFeatureDiscoveryHelper) activeInstance(ctx context.Context, nfdInstance *nfdv1.NodeFeatureDiscovery) (*nfdv1.NodeFeatureDiscovery, error) {
	master, err := nfdh.deploymentAPI.GetDeployment(ctx, nfdInstance.Namespace, "nfd-master")
	if client.IgnoreNotFound(err) != nil {
		return nil, fmt.Errorf("failed to get master deployment: %w", err)
	}
	masterExists := err == nil

	var pruneJob *batchv1.Job
	if !masterExists {
		pruneJob, err = nfdh.jobAPI.GetJob(ctx, nfdInstance.Namespace, "nfd-prune")
		if client.IgnoreNotFound(err) != nil {
			return nil, fmt.Errorf("failed to get nfd-prune job: %w", err)
		}
	}

	instances := nfdv1.NodeFeatureDiscoveryList{}
	if err := nfdh.client.List(ctx, &instances, client.InNamespace(nfdInstance.Namespace)); err != nil {
		return nil, fmt.Errorf("failed to list NodeFeatureDiscovery objects: %w", err)
	}

	var active *nfdv1.NodeFeatureDiscovery
	for i := range instances.Items {
		candidate := &instances.Items[i]
		// A CR that is being deleted and does not hold the finalizer is done.
		if candidate.DeletionTimestamp != nil && !nfdh.hasFinalizer(candidate) {
			continue
		}
		if masterExists {
			if metav1.IsControlledBy(master, candidate) {
				return candidate, nil
			}
		} else if active == nil || nfdh.precedes(candidate, active, pruneJob) {
			active = candidate
		}
	}
	return active, nil
}

// precedes says whether a comes before b while there is no nfd-master.
func (nfdh *nodeFeatureDiscoveryHelper) precedes(a, b *nfdv1.NodeFeatureDiscovery, pruneJob *batchv1.Job) bool {
	if rankA, rankB := nfdh.rank(a, pruneJob), nfdh.rank(b, pruneJob); rankA != rankB {
		return rankA > rankB
	}
	if !a.CreationTimestamp.Equal(&b.CreationTimestamp) {
		return a.CreationTimestamp.Before(&b.CreationTimestamp)
	}
	return a.Name < b.Name
}

// rank rates the signs that nfdInstance is the active instance while there is no
// nfd-master.
func (nfdh *nodeFeatureDiscoveryHelper) rank(nfdInstance *nfdv1.NodeFeatureDiscovery, pruneJob *batchv1.Job) int {
	switch {
	case !nfdh.hasFinalizer(nfdInstance):
		return 0
	case nfdInstance.DeletionTimestamp != nil && isMarkedActive(nfdInstance):
		return 3
	case pruneJob != nil && metav1.IsControlledBy(pruneJob, nfdInstance):
		// An operator build that does not mark the active instance started to
		// prune for this one, and the next one has to wait for that.
		return 2
	default:
		// Operator builds that added the finalizer first left it on every NFD CR.
		return 1
	}
}

func isMarkedActive(nfdInstance *nfdv1.NodeFeatureDiscovery) bool {
	return metav1.HasAnnotation(nfdInstance.ObjectMeta, activeInstanceAnnotation)
}

// markActive records that instance is the active one. The mark counts while
// instance is being deleted and there is no nfd-master.
func (nfdh *nodeFeatureDiscoveryHelper) markActive(ctx context.Context, instance *nfdv1.NodeFeatureDiscovery) error {
	metav1.SetMetaDataAnnotation(&instance.ObjectMeta, activeInstanceAnnotation, "true")
	return nfdh.client.Update(ctx, instance)
}

func (nfdh *nodeFeatureDiscoveryHelper) finalizeComponents(ctx context.Context, nfdInstance *nfdv1.NodeFeatureDiscovery) error {
	err := nfdh.daemonsetAPI.DeleteDaemonSet(ctx, nfdInstance, "nfd-worker")
	if err != nil {
		return fmt.Errorf("failed to delete worker daemonset: %w", err)
	}

	err = nfdh.configmapAPI.DeleteConfigMap(ctx, nfdInstance, "nfd-worker")
	if err != nil {
		return fmt.Errorf("failed to delete worker config map: %w", err)
	}

	if nfdInstance.Spec.TopologyUpdater {
		err = nfdh.daemonsetAPI.DeleteDaemonSet(ctx, nfdInstance, "nfd-topology-updater")
		if err != nil {
			return fmt.Errorf("failed to delete topology-updater daemonset: %w", err)
		}
	}
	err = nfdh.deploymentAPI.DeleteDeployment(ctx, nfdInstance, "nfd-master")
	if err != nil {
		return fmt.Errorf("failed to delete master deployment: %w", err)
	}

	return nfdh.deploymentAPI.DeleteDeployment(ctx, nfdInstance, "nfd-gc")
}

func (nfdh *nodeFeatureDiscoveryHelper) hasFinalizer(nfdInstance *nfdv1.NodeFeatureDiscovery) bool {
	return controllerutil.ContainsFinalizer(nfdInstance, finalizerLabel)
}

func (nfdh *nodeFeatureDiscoveryHelper) setFinalizer(ctx context.Context, instance *nfdv1.NodeFeatureDiscovery) error {
	instance.Finalizers = append(instance.Finalizers, finalizerLabel)
	return nfdh.client.Update(ctx, instance)
}

func (nfdh *nodeFeatureDiscoveryHelper) removeFinalizer(ctx context.Context, instance *nfdv1.NodeFeatureDiscovery) error {
	updated := controllerutil.RemoveFinalizer(instance, finalizerLabel)
	if updated {
		return nfdh.client.Update(ctx, instance)
	}
	return nil
}

func (nfdh *nodeFeatureDiscoveryHelper) handleMaster(ctx context.Context, nfdInstance *nfdv1.NodeFeatureDiscovery) error {
	if len(nfdInstance.Spec.ResourceLabels) > 0 {
		ctrl.LoggerFrom(ctx).Info("spec.resourceLabels is ignored: nfd-master removed -resource-labels in NFD v0.17.0; "+
			"publish extended resources with a NodeFeatureRule (extendedResources) instead",
			"namespace", nfdInstance.Namespace, "name", nfdInstance.Name, "resourceLabels", nfdInstance.Spec.ResourceLabels)
	}
	masterDep := appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{Name: "nfd-master", Namespace: nfdInstance.Namespace},
	}
	opRes, err := nfdh.createOrPatch(ctx, nfdInstance, &masterDep, func() error {
		return nfdh.deploymentAPI.SetMasterDeploymentAsDesired(nfdInstance, &masterDep)
	})

	if err != nil {
		return fmt.Errorf("failed to reconcile master deployment %s/%s: %w", nfdInstance.Namespace, nfdInstance.Name, err)
	}
	ctrl.LoggerFrom(ctx).Info("reconciled master deployment", "namespace", nfdInstance.Namespace, "name", nfdInstance.Name, "result", opRes)
	return nil
}

func (nfdh *nodeFeatureDiscoveryHelper) handleWorker(ctx context.Context, nfdInstance *nfdv1.NodeFeatureDiscovery) error {
	logger := ctrl.LoggerFrom(ctx)

	workerCM := corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Name: "nfd-worker", Namespace: nfdInstance.Namespace},
	}
	cmRes, err := nfdh.createOrPatch(ctx, nfdInstance, &workerCM, func() error {
		return nfdh.configmapAPI.SetWorkerConfigMapAsDesired(ctx, nfdInstance, &workerCM)
	})
	if err != nil {
		return fmt.Errorf("failed to reconcile worker configmap %s/%s: %w", nfdInstance.Namespace, nfdInstance.Name, err)
	}
	logger.Info("reconciled worker ConfigMap", "namespace", nfdInstance.Namespace, "name", nfdInstance.Name, "result", cmRes)

	workerDS := appsv1.DaemonSet{
		ObjectMeta: metav1.ObjectMeta{Name: "nfd-worker", Namespace: nfdInstance.Namespace},
	}
	opRes, err := nfdh.createOrPatch(ctx, nfdInstance, &workerDS, func() error {
		return nfdh.daemonsetAPI.SetWorkerDaemonsetAsDesired(ctx, nfdInstance, &workerDS)
	})
	if err != nil {
		return fmt.Errorf("failed to reconcile worker DaemonSet %s/%s: %w", nfdInstance.Namespace, nfdInstance.Name, err)
	}

	logger.Info("reconciled worker DaemonSet", "namespace", nfdInstance.Namespace, "name", nfdInstance.Name, "result", opRes)

	return nil
}

func (nfdh *nodeFeatureDiscoveryHelper) handleTopology(ctx context.Context, nfdInstance *nfdv1.NodeFeatureDiscovery) error {
	if !nfdInstance.Spec.TopologyUpdater {
		return nil
	}
	topologyDS := appsv1.DaemonSet{
		ObjectMeta: metav1.ObjectMeta{Name: "nfd-topology-updater", Namespace: nfdInstance.Namespace},
	}
	opRes, err := nfdh.createOrPatch(ctx, nfdInstance, &topologyDS, func() error {
		return nfdh.daemonsetAPI.SetTopologyDaemonsetAsDesired(ctx, nfdInstance, &topologyDS)
	})

	if err != nil {
		return fmt.Errorf("failed to reconcile topology daemonset %s/%s: %w", nfdInstance.Namespace, nfdInstance.Name, err)
	}
	ctrl.LoggerFrom(ctx).Info("reconciled topoplogy daemonset", "namespace", nfdInstance.Namespace, "name", nfdInstance.Name, "result", opRes)
	return nil
}

func (nfdh *nodeFeatureDiscoveryHelper) handleGC(ctx context.Context, nfdInstance *nfdv1.NodeFeatureDiscovery) error {
	gcDep := appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{Name: "nfd-gc", Namespace: nfdInstance.Namespace},
	}
	opRes, err := nfdh.createOrPatch(ctx, nfdInstance, &gcDep, func() error {
		return nfdh.deploymentAPI.SetGCDeploymentAsDesired(nfdInstance, &gcDep)
	})

	if err != nil {
		return fmt.Errorf("failed to reconcile nfd-gc deployment %s/%s: %w", nfdInstance.Namespace, nfdInstance.Name, err)
	}
	ctrl.LoggerFrom(ctx).Info("reconciled nfd-gc deployment", "namespace", nfdInstance.Namespace, "name", nfdInstance.Name, "result", opRes)
	return nil
}

func (nfdh *nodeFeatureDiscoveryHelper) handlePrune(ctx context.Context, nfdInstance *nfdv1.NodeFeatureDiscovery) (bool, error) {
	if !nfdInstance.Spec.PruneOnDelete {
		return true, nil
	}

	pruneJob, err := nfdh.jobAPI.GetJob(ctx, nfdInstance.Namespace, "nfd-prune")
	if err != nil {
		if k8serrors.IsNotFound(err) {
			err = nfdh.jobAPI.CreatePruneJob(ctx, nfdInstance)
			if err != nil {
				return false, fmt.Errorf("failed to create nfd-prune job: %w", err)
			}
			return false, nil
		}
		return false, fmt.Errorf("failed to get nfd-prune job: %w", err)
	}
	if err := checkControl(nfdInstance, pruneJob); err != nil {
		return false, err
	}

	// no need to explicitly delete Prune job,
	// it will be deleted by K8S scheduler once NFD CR is deleted from etcd

	// The Job retries a failed pod up to its backoff limit, so a failed pod
	// is not the end of pruning, and a later success finishes it.
	if pruneJob.Status.Succeeded > 0 {
		return true, nil
	}
	for _, cond := range pruneJob.Status.Conditions {
		if cond.Type == batchv1.JobFailed && cond.Status == corev1.ConditionTrue {
			return false, fmt.Errorf("prune job failed: %s: %s", cond.Reason, cond.Message)
		}
	}
	return false, nil
}

// handleStatus updates the conditions of the NFD CR. reconcileErr is the outcome
// of reconciling its components.
func (nfdh *nodeFeatureDiscoveryHelper) handleStatus(ctx context.Context, nfdInstance *nfdv1.NodeFeatureDiscovery, reconcileErr error) error {
	var conditions []metav1.Condition
	if ownedByOther, ok := errors.AsType[*ownedByOtherError](reconcileErr); ok {
		conditions = nfdh.statusAPI.GetOwnedByOtherInstanceConditions(ownedByOther.Error())
	} else {
		conditions = nfdh.statusAPI.GetConditions(ctx, nfdInstance)
	}
	if nfdh.statusAPI.AreConditionsEqual(nfdInstance.Status.Conditions, conditions) {
		return nil
	}
	unmodifiedCR := nfdInstance.DeepCopy()
	nfdInstance.Status.Conditions = conditions
	return nfdh.client.Status().Patch(ctx, nfdInstance, client.MergeFrom(unmodifiedCR))
}
