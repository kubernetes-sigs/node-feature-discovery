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

// Package envtest deploys NFD to a real kube-apiserver and etcd, without nodes,
// kubelets or controllers. Run it with "make test-envtest".
package envtest

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	admissionregistrationv1 "k8s.io/api/admissionregistration/v1"
	authenticationv1 "k8s.io/api/authentication/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/klog/v2"
	ctrlenvtest "sigs.k8s.io/controller-runtime/pkg/envtest"
	ctrllog "sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/yaml"

	nfdclientset "sigs.k8s.io/node-feature-discovery/api/generated/clientset/versioned"
	nfdv1alpha1 "sigs.k8s.io/node-feature-discovery/api/nfd/v1alpha1"
	nfdworker "sigs.k8s.io/node-feature-discovery/pkg/nfd-worker"
)

const (
	overlaysDir = "../../deployment/overlays"
	chartDir    = "../../deployment/helm/node-feature-discovery"

	// fixtures are the node of the worker pod, and an extension that publishes
	// NodeFeatures from its own namespace. The name of its service account ends
	// like that of nfd-worker, but the policy must not apply to it.
	fixtures = `
apiVersion: v1
kind: Node
metadata:
  name: node-a
---
apiVersion: v1
kind: Namespace
metadata:
  name: vendor
---
apiVersion: v1
kind: ServiceAccount
metadata:
  name: vendor-nfd-worker
  namespace: vendor
---
apiVersion: rbac.authorization.k8s.io/v1
kind: Role
metadata:
  name: publisher
  namespace: vendor
rules:
- apiGroups: ["nfd.k8s-sigs.io"]
  resources: ["nodefeatures"]
  verbs: ["create"]
---
apiVersion: rbac.authorization.k8s.io/v1
kind: RoleBinding
metadata:
  name: publisher
  namespace: vendor
roleRef:
  apiGroup: rbac.authorization.k8s.io
  kind: Role
  name: publisher
subjects:
- kind: ServiceAccount
  name: vendor-nfd-worker
  namespace: vendor
`
)

// TestWorkerNodeFeatureAccess deploys NFD in each way that ships nfd-worker, and
// checks what a worker pod on node-a may do with NodeFeature objects. The worker
// uses a token that the API server issued for that pod, as a kubelet would.
func TestWorkerNodeFeatureAccess(t *testing.T) {
	for _, tc := range []struct {
		name      string
		deploy    func(t *testing.T, kubeconfig, namespace string)
		namespace string
		policy    string
		workerSA  string
		gcSA      string // empty if the deployment has no nfd-gc
	}{
		{
			name:      "kustomize default overlay",
			deploy:    applyOverlay("default"),
			namespace: "node-feature-discovery",
			policy:    "nfd-worker-own-node",
			workerSA:  "nfd-worker",
			gcSA:      "nfd-gc",
		},
		{
			name:      "kustomize default-job overlay in another namespace",
			deploy:    applyOverlay("default-job"),
			namespace: "nfd-custom",
			policy:    "nfd-worker-own-node",
			workerSA:  "nfd-worker",
		},
		{
			name:      "helm",
			deploy:    installChart(),
			namespace: "nfd-system",
			policy:    "nfd-node-feature-discovery-worker-own-node",
			workerSA:  "nfd-node-feature-discovery-worker",
			gcSA:      "nfd-node-feature-discovery-gc",
		},
		{
			// Charts that bundle NFD often run it this way.
			name: "helm with one service account for all components",
			deploy: installChart("--set", "master.serviceAccount.name=nfd"+
				",worker.serviceAccount.create=false,worker.serviceAccount.name=nfd"+
				",gc.serviceAccount.create=false,gc.serviceAccount.name=nfd"),
			namespace: "nfd-system",
			policy:    "nfd-node-feature-discovery-worker-own-node",
			workerSA:  "nfd",
			gcSA:      "nfd",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			cfg, kubeconfig := startAPIServer(t)
			run(t, fixtures, kubectl(t), "--kubeconfig", kubeconfig, "apply", "-f", "-")
			tc.deploy(t, kubeconfig, tc.namespace)

			admin := kubernetes.NewForConfigOrDie(cfg)
			adminNFD := nfdclientset.NewForConfigOrDie(cfg)
			pod := createWorkerPod(t, admin, tc.namespace, "nfd-worker", "node-a")
			require.Equal(t, tc.workerSA, pod.Spec.ServiceAccountName)

			worker := nfdclientset.NewForConfigOrDie(tokenConfig(t, cfg, tc.namespace, tc.workerSA, pod))
			unboundWorker := nfdclientset.NewForConfigOrDie(tokenConfig(t, cfg, tc.namespace, tc.workerSA, nil))
			extension := nfdclientset.NewForConfigOrDie(tokenConfig(t, cfg, "vendor", "vendor-nfd-worker", nil))

			require.EventuallyWithT(t, func(c *assert.CollectT) {
				_, err := adminNFD.NfdV1alpha1().NodeFeatures(tc.namespace).List(ctx, metav1.ListOptions{})
				assert.NoError(c, err)
			}, time.Minute, 100*time.Millisecond, "the API server does not serve NodeFeatures")

			deniedByPolicy := func(object, message string) string {
				return fmt.Sprintf("nodefeatures.nfd.k8s-sigs.io %q is forbidden: ValidatingAdmissionPolicy '%s' with binding '%s' denied request: %s",
					object, tc.policy, tc.policy, message)
			}
			policy, err := admin.AdmissionregistrationV1().ValidatingAdmissionPolicies().Get(ctx, tc.policy, metav1.GetOptions{})
			if assert.NoError(t, err, "nfd-worker is deployed without its policy") {
				assert.Equal(t, admissionregistrationv1.Fail, *policy.Spec.FailurePolicy)
				// The API server enforces a new policy only after a short delay.
				require.EventuallyWithT(t, func(c *assert.CollectT) {
					_, err := worker.NfdV1alpha1().NodeFeatures(tc.namespace).Create(ctx, nodeFeature("probe", "probe"),
						metav1.CreateOptions{DryRun: []string{metav1.DryRunAll}})
					assert.EqualError(c, err, deniedByPolicy("probe", "nfd-worker on node node-a may not write NodeFeature probe"))
				}, time.Minute, 100*time.Millisecond, "the API server does not enforce the policy")
			}

			t.Run("nfd-worker publishes, and publishes again from a new pod", func(t *testing.T) {
				for _, name := range []string{"first-pod", "second-pod"} {
					pod := createWorkerPod(t, admin, tc.namespace, name, "node-a")
					require.NoError(t, runWorker(t, tokenConfig(t, cfg, tc.namespace, tc.workerSA, pod), pod))
					nf, err := adminNFD.NfdV1alpha1().NodeFeatures(tc.namespace).Get(ctx, "node-a", metav1.GetOptions{})
					require.NoError(t, err)
					require.Equal(t, string(pod.UID), nf.Annotations["nfd.node.kubernetes.io/worker.pod.uid"])
				}
			})

			// The API server cannot tell nfd-worker from nfd-gc if they share a
			// service account, and nfd-gc deletes the NodeFeatures of removed nodes.
			deleteNodeB := deniedByPolicy("node-b", "nfd-worker on node node-a may not write NodeFeature node-b")
			if tc.gcSA == tc.workerSA {
				deleteNodeB = ""
			}

			for _, req := range []struct {
				name   string
				do     func(context.Context) error
				denied string // empty if the request is allowed
			}{
				{
					name:   "worker creates the NodeFeature of another node",
					do:     create(worker, tc.namespace, nodeFeature("node-c", "node-c")),
					denied: deniedByPolicy("node-c", "nfd-worker on node node-a may not write NodeFeature node-c"),
				},
				{
					name:   "worker creates an extra object for another node",
					do:     create(worker, tc.namespace, nodeFeature("extra", "node-b")),
					denied: deniedByPolicy("extra", "nfd-worker on node node-a may not write NodeFeature extra"),
				},
				{
					name:   "worker creates an extra object for its own node",
					do:     create(worker, tc.namespace, nodeFeature("extra", "node-a")),
					denied: deniedByPolicy("extra", "nfd-worker on node node-a may not write NodeFeature extra"),
				},
				{
					name: "worker points its NodeFeature at another node",
					do: update(adminNFD, worker, tc.namespace, "node-a", func(nf *nfdv1alpha1.NodeFeature) {
						nf.Labels = map[string]string{"nfd.node.kubernetes.io/node-name": "node-b"}
					}),
					denied: deniedByPolicy("node-a", "nfd-worker on node node-a must set the label nfd.node.kubernetes.io/node-name to node-a"),
				},
				{
					name: "worker removes the labels of its NodeFeature",
					do: update(adminNFD, worker, tc.namespace, "node-a", func(nf *nfdv1alpha1.NodeFeature) {
						nf.Labels = nil
					}),
					denied: deniedByPolicy("node-a", "nfd-worker on node node-a must set the label nfd.node.kubernetes.io/node-name to node-a"),
				},
				{
					name: "worker updates the NodeFeature of another node",
					do: update(adminNFD, worker, tc.namespace, "node-b", func(nf *nfdv1alpha1.NodeFeature) {
						nf.Spec.Labels = map[string]string{"example.com/feature": "true"}
					}),
					denied: deniedByPolicy("node-b", "nfd-worker on node node-a may not write NodeFeature node-b"),
				},
				{
					name:   "worker deletes the NodeFeature of another node",
					do:     remove(worker, tc.namespace, "node-b"),
					denied: deleteNodeB,
				},
				{
					name: "worker deletes its own NodeFeature",
					do:   remove(worker, tc.namespace, "node-a"),
				},
				{
					name: "worker creates its NodeFeature in another namespace",
					do:   create(worker, "vendor", nodeFeature("node-a", "node-a")),
					denied: fmt.Sprintf(`nodefeatures.nfd.k8s-sigs.io is forbidden: User "system:serviceaccount:%s:%s" cannot create resource "nodefeatures" in API group "nfd.k8s-sigs.io" in the namespace "vendor"`,
						tc.namespace, tc.workerSA),
				},
				{
					name: "worker uses a token that is not bound to its pod",
					do: update(adminNFD, unboundWorker, tc.namespace, "node-a", func(nf *nfdv1alpha1.NodeFeature) {
						nf.Spec.Labels = map[string]string{"example.com/feature": "true"}
					}),
					denied: deniedByPolicy("node-a", "nfd-worker needs a service account token that is bound to its pod and contains the name of its node"),
				},
				{
					name: "an extension creates a NodeFeature for any node",
					do:   create(extension, "vendor", nodeFeature("vendor-features", "node-b")),
				},
			} {
				t.Run(req.name, func(t *testing.T) {
					resetNodeFeatures(t, adminNFD, tc.namespace, "node-a", "node-b")
					checkRequest(t, req.do(ctx), req.denied)
				})
			}

			if tc.gcSA != "" {
				t.Run("nfd-gc deletes the NodeFeature of any node", func(t *testing.T) {
					resetNodeFeatures(t, adminNFD, tc.namespace, "node-b")
					gc := nfdclientset.NewForConfigOrDie(tokenConfig(t, cfg, tc.namespace, tc.gcSA, nil))
					checkRequest(t, remove(gc, tc.namespace, "node-b")(ctx), "")
				})
			}
		})
	}
}

// TestOverlaysWithWorkerIncludePolicy checks that no overlay deploys nfd-worker
// without its policy.
func TestOverlaysWithWorkerIncludePolicy(t *testing.T) {
	var withWorker []string
	for _, pattern := range []string{"*", "samples/*"} {
		paths, err := filepath.Glob(filepath.Join(overlaysDir, pattern, "kustomization.yaml"))
		require.NoError(t, err)
		for _, path := range paths {
			overlay, err := filepath.Rel(overlaysDir, filepath.Dir(path))
			require.NoError(t, err)

			hasWorker := false
			var objects []string
			for doc := range bytes.SplitSeq(run(t, "", kubectl(t), "kustomize", filepath.Dir(path)), []byte("\n---\n")) {
				obj := unstructured.Unstructured{}
				require.NoError(t, yaml.Unmarshal(doc, &obj.Object), overlay)
				objects = append(objects, obj.GetKind()+"/"+obj.GetName())
				sa, _, err := unstructured.NestedString(obj.Object, "spec", "template", "spec", "serviceAccountName")
				require.NoError(t, err, overlay)
				hasWorker = hasWorker || sa == "nfd-worker"
			}
			if hasWorker {
				withWorker = append(withWorker, overlay)
				assert.Contains(t, objects, "ValidatingAdmissionPolicy/nfd-worker-own-node", overlay)
				assert.Contains(t, objects, "ValidatingAdmissionPolicyBinding/nfd-worker-own-node", overlay)
			}
		}
	}
	assert.ElementsMatch(t, []string{
		"apparmor", "default", "default-job", "default-tls", "master-worker-topologyupdater", "samples/custom-rules",
	}, withWorker, "the list of overlays that deploy nfd-worker changed")
}

// startAPIServer starts a kube-apiserver and etcd that run until the end of the
// test. It returns a client configuration and a kubeconfig file for an admin.
func startAPIServer(t *testing.T) (*rest.Config, string) {
	t.Helper()
	ctrllog.SetLogger(klog.Background())

	var env *ctrlenvtest.Environment
	var cfg *rest.Config
	var err error
	// envtest gives the default namespace only five seconds to appear. A busy
	// machine can miss that, so try more than once.
	for range 3 {
		env = &ctrlenvtest.Environment{
			BinaryAssetsDirectory:    assetsDir(t),
			ControlPlaneStartTimeout: time.Minute,
			ControlPlaneStopTimeout:  time.Minute,
		}
		if cfg, err = env.Start(); err == nil {
			break
		}
		err = errors.Join(err, env.Stop())
	}
	require.NoError(t, err, "cannot start the API server")
	t.Cleanup(func() {
		assert.NoError(t, env.Stop(), "cannot stop the API server")
	})
	kubeconfig := filepath.Join(t.TempDir(), "kubeconfig")
	require.NoError(t, os.WriteFile(kubeconfig, env.KubeConfig, 0o600))
	return cfg, kubeconfig
}

// applyOverlay returns a function that deploys the overlay into the given
// namespace, with a kustomization.yaml like the one that "make yamls" writes.
func applyOverlay(overlay string) func(t *testing.T, kubeconfig, namespace string) {
	return func(t *testing.T, kubeconfig, namespace string) {
		t.Helper()
		// kustomize only accepts a relative path to the overlay, and resolves
		// symbolic links first.
		dir, err := filepath.EvalSymlinks(t.TempDir())
		require.NoError(t, err)
		base, err := filepath.Abs(filepath.Join(overlaysDir, overlay))
		require.NoError(t, err)
		base, err = filepath.EvalSymlinks(base)
		require.NoError(t, err)
		base, err = filepath.Rel(dir, base)
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(filepath.Join(dir, "kustomization.yaml"),
			fmt.Appendf(nil, "namespace: %s\nresources:\n- %s\n", namespace, base), 0o600))

		manifests := run(t, "", kubectl(t), "kustomize", dir)
		manifests = bytes.ReplaceAll(manifests, []byte("NUM_NODES"), []byte("1"))
		run(t, string(manifests), kubectl(t), "--kubeconfig", kubeconfig, "apply", "-f", "-")
	}
}

// installChart returns a function that installs the Helm chart as release "nfd".
func installChart(args ...string) func(t *testing.T, kubeconfig, namespace string) {
	return func(t *testing.T, kubeconfig, namespace string) {
		t.Helper()
		run(t, "", "helm", append([]string{"install", "nfd", chartDir, "--kubeconfig", kubeconfig,
			"--namespace", namespace, "--create-namespace"}, args...)...)
	}
}

// assetsDir returns the directory with the kube-apiserver, etcd and kubectl
// binaries.
func assetsDir(t *testing.T) string {
	t.Helper()
	dir := os.Getenv("KUBEBUILDER_ASSETS")
	require.NotEmpty(t, dir, `KUBEBUILDER_ASSETS is not set, run "make test-envtest"`)
	return dir
}

// kubectl returns the path of the kubectl that belongs to the API server.
func kubectl(t *testing.T) string {
	t.Helper()
	return filepath.Join(assetsDir(t), "kubectl")
}

func run(t *testing.T, stdin, name string, args ...string) []byte {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), name, args...)
	cmd.Stdin = bytes.NewBufferString(stdin)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	stdout, err := cmd.Output()
	require.NoError(t, err, "%s: %s", cmd, &stderr)
	return stdout
}

// createWorkerPod creates a pod like the one that the nfd-worker DaemonSet or Job
// in the namespace would run on the node.
func createWorkerPod(t *testing.T, client kubernetes.Interface, namespace, name, node string) *corev1.Pod {
	t.Helper()
	daemonSets, err := client.AppsV1().DaemonSets(namespace).List(t.Context(), metav1.ListOptions{})
	require.NoError(t, err)
	jobs, err := client.BatchV1().Jobs(namespace).List(t.Context(), metav1.ListOptions{})
	require.NoError(t, err)

	var templates []corev1.PodTemplateSpec
	for _, ds := range daemonSets.Items {
		templates = append(templates, ds.Spec.Template)
	}
	for _, job := range jobs.Items {
		templates = append(templates, job.Spec.Template)
	}
	require.Len(t, templates, 1, "want nfd-worker as the only DaemonSet or Job")
	require.Equal(t, []string{"nfd-worker"}, templates[0].Spec.Containers[0].Command)

	pod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace},
		Spec:       templates[0].Spec,
	}
	pod.Spec.NodeName = node
	pod, err = client.CoreV1().Pods(namespace).Create(t.Context(), pod, metav1.CreateOptions{})
	require.NoError(t, err)
	return pod
}

// tokenConfig returns a client configuration with a token that the API server
// issued for the service account, and bound to the pod unless that is nil.
func tokenConfig(t *testing.T, cfg *rest.Config, namespace, serviceAccount string, pod *corev1.Pod) *rest.Config {
	t.Helper()
	req := &authenticationv1.TokenRequest{}
	if pod != nil {
		req.Spec.BoundObjectRef = &authenticationv1.BoundObjectReference{APIVersion: "v1", Kind: "Pod", Name: pod.Name, UID: pod.UID}
	}
	token, err := kubernetes.NewForConfigOrDie(cfg).CoreV1().ServiceAccounts(namespace).
		CreateToken(t.Context(), serviceAccount, req, metav1.CreateOptions{})
	require.NoError(t, err)
	tokenCfg := rest.AnonymousClientConfig(cfg)
	tokenCfg.BearerToken = token.Status.Token
	return tokenCfg
}

// runWorker runs one pass of nfd-worker with the environment that the downward
// API gives the pod.
func runWorker(t *testing.T, cfg *rest.Config, pod *corev1.Pod) error {
	t.Helper()
	fields := map[string]string{"spec.nodeName": pod.Spec.NodeName, "metadata.name": pod.Name, "metadata.uid": string(pod.UID)}
	for _, env := range pod.Spec.Containers[0].Env {
		if env.ValueFrom != nil && env.ValueFrom.FieldRef != nil {
			require.Contains(t, fields, env.ValueFrom.FieldRef.FieldPath)
			t.Setenv(env.Name, fields[env.ValueFrom.FieldRef.FieldPath])
		}
	}
	t.Setenv("KUBERNETES_NAMESPACE", pod.Namespace)

	worker, err := nfdworker.NewNfdWorker(
		nfdworker.WithArgs(&nfdworker.Args{
			Oneshot: true,
			Options: `{"core": {"featureSources": ["fake"], "labelSources": ["fake"]}}`,
		}),
		nfdworker.WithKubernetesClient(kubernetes.NewForConfigOrDie(cfg)),
		nfdworker.WithNFDClient(nfdclientset.NewForConfigOrDie(cfg)),
	)
	require.NoError(t, err)
	return worker.Run()
}

func nodeFeature(name, node string) *nfdv1alpha1.NodeFeature {
	return &nfdv1alpha1.NodeFeature{
		ObjectMeta: metav1.ObjectMeta{Name: name, Labels: map[string]string{"nfd.node.kubernetes.io/node-name": node}},
		Spec:       nfdv1alpha1.NodeFeatureSpec{Features: *nfdv1alpha1.NewFeatures()},
	}
}

// resetNodeFeatures leaves only the NodeFeatures of the given nodes.
func resetNodeFeatures(t *testing.T, admin nfdclientset.Interface, namespace string, nodes ...string) {
	t.Helper()
	require.NoError(t, admin.NfdV1alpha1().NodeFeatures(namespace).DeleteCollection(t.Context(), metav1.DeleteOptions{}, metav1.ListOptions{}))
	for _, node := range nodes {
		require.NoError(t, create(admin, namespace, nodeFeature(node, node))(t.Context()))
	}
}

func create(client nfdclientset.Interface, namespace string, nf *nfdv1alpha1.NodeFeature) func(context.Context) error {
	return func(ctx context.Context) error {
		_, err := client.NfdV1alpha1().NodeFeatures(namespace).Create(ctx, nf, metav1.CreateOptions{})
		return err
	}
}

func update(admin, client nfdclientset.Interface, namespace, name string, change func(*nfdv1alpha1.NodeFeature)) func(context.Context) error {
	return func(ctx context.Context) error {
		nf, err := admin.NfdV1alpha1().NodeFeatures(namespace).Get(ctx, name, metav1.GetOptions{})
		if err != nil {
			return fmt.Errorf("cannot read the object to update: %w", err)
		}
		change(nf)
		_, err = client.NfdV1alpha1().NodeFeatures(namespace).Update(ctx, nf, metav1.UpdateOptions{})
		return err
	}
}

func remove(client nfdclientset.Interface, namespace, name string) func(context.Context) error {
	return func(ctx context.Context) error {
		return client.NfdV1alpha1().NodeFeatures(namespace).Delete(ctx, name, metav1.DeleteOptions{})
	}
}

// checkRequest checks that the request was denied with exactly the given
// message, or allowed if that is empty.
func checkRequest(t *testing.T, err error, denied string) {
	t.Helper()
	if denied == "" {
		require.NoError(t, err)
		return
	}
	require.EqualError(t, err, denied)
	assert.True(t, apierrors.IsForbidden(err), "want a Forbidden error, got %#v", err)
}
