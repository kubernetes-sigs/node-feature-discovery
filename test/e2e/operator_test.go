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

package e2e

import (
	"context"
	"crypto/tls"
	"flag"
	"io"
	"net/http"
	"path/filepath"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	authenticationv1 "k8s.io/api/authentication/v1"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/kubernetes/test/e2e/framework"
	e2epod "k8s.io/kubernetes/test/e2e/framework/pod"
	admissionapi "k8s.io/pod-security-admission/api"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/e2e-framework/third_party/helm"

	nfdclient "sigs.k8s.io/node-feature-discovery/api/generated/clientset/versioned"
	nfdv1alpha1 "sigs.k8s.io/node-feature-discovery/api/nfd/v1alpha1"
	operatorv1 "sigs.k8s.io/node-feature-discovery/api/operator/v1"
	testutils "sigs.k8s.io/node-feature-discovery/test/e2e/utils"
	testpod "sigs.k8s.io/node-feature-discovery/test/e2e/utils/pod"
)

var (
	operatorRepo = flag.String("nfd.operator-repo", "", "Operator image repository (enables operator tests)")
	operatorTag  = flag.String("nfd.operator-tag", "master", "Operator image tag")
)

var _ = NFDDescribe(Label("operator"), Serial, func() {
	BeforeEach(func() {
		if *operatorRepo == "" {
			const reason = "Operator tests require -nfd.operator-repo (E2E_OPERATOR_IMAGE_REPO)"
			if GinkgoLabelFilter() == "operator" {
				Fail(reason)
			}
			Skip(reason)
		}
	})
	f := framework.NewDefaultFramework("nfd-operator")
	f.NamespacePodSecurityLevel = admissionapi.LevelPrivileged

	It("deploys NFD through the operator and prunes node features on deletion", func(ctx context.Context) {
		const waitTimeout = 3 * time.Minute
		const featureLabelPrefix = nfdv1alpha1.FeatureLabelNs + "/"
		namespace := f.Namespace.Name
		releaseName := getReleaseName("nfd-operator", namespace)
		pullPolicy := string(testpod.PullPolicy())
		helmMgr := helm.New(framework.TestContext.KubeConfig)
		deployments := f.ClientSet.AppsV1().Deployments(namespace)

		By("Installing the operator's local Helm chart")
		DeferCleanup(func() error {
			return helmMgr.RunUninstall(helm.WithReleaseName(releaseName), helm.WithNamespace(namespace),
				helm.WithArgs("--ignore-not-found"))
		})
		Expect(helmMgr.RunInstall(
			helm.WithName(releaseName),
			helm.WithNamespace(namespace),
			helm.WithChart(filepath.Join(filepath.Dir(getChartPath()), "nfd-operator")),
			helm.WithArgs("--set-string", "image.repository="+*operatorRepo,
				"--set-string", "image.tag="+*operatorTag, "--set", "image.pullPolicy="+pullPolicy),
			helm.WithWait(),
			helm.WithTimeout(helmInstallTimeout),
		)).To(Succeed())

		operator, err := deployments.Get(ctx, releaseName+"-controller-manager", metav1.GetOptions{})
		Expect(err).NotTo(HaveOccurred())
		Expect(operator.Spec.Template.Spec.Containers).To(ContainElement(HaveField("Image", *operatorRepo+":"+*operatorTag)))

		By("Creating a NodeFeatureDiscovery with the operand image under test")
		scheme := runtime.NewScheme()
		Expect(operatorv1.AddToScheme(scheme)).To(Succeed())
		operatorClient, err := client.New(f.ClientConfig(), client.Options{Scheme: scheme})
		Expect(err).NotTo(HaveOccurred())
		operandImage := dockerImage()
		nfd := &operatorv1.NodeFeatureDiscovery{
			ObjectMeta: metav1.ObjectMeta{Name: releaseName, Namespace: namespace},
			Spec: operatorv1.NodeFeatureDiscoverySpec{
				Operand: operatorv1.OperandSpec{Image: operandImage, ImagePullPolicy: pullPolicy},
			},
		}
		Expect(operatorClient.Create(ctx, nfd)).To(Succeed())
		DeferCleanup(cleanupNode, f.ClientSet)
		deleteNFD := func(ctx context.Context, timeout time.Duration) {
			Expect(client.IgnoreNotFound(operatorClient.Delete(ctx, nfd))).To(Succeed())
			// Let the operator remove the finalizer before uninstalling it.
			Eventually(ctx, func() error {
				return operatorClient.Get(ctx, client.ObjectKeyFromObject(nfd), &operatorv1.NodeFeatureDiscovery{})
			}, timeout, time.Second).Should(MatchError(apierrors.IsNotFound, "the NodeFeatureDiscovery is deleted"))
		}
		DeferCleanup(deleteNFD, time.Minute)

		nodes, err := f.ClientSet.CoreV1().Nodes().List(ctx, metav1.ListOptions{})
		Expect(err).NotTo(HaveOccurred())
		Expect(nodes.Items).NotTo(BeEmpty())

		By("Waiting for the operand workloads to be ready with the expected image")
		Eventually(ctx, func(g Gomega) {
			for _, name := range []string{"nfd-master", "nfd-gc"} {
				deployment, err := deployments.Get(ctx, name, metav1.GetOptions{})
				g.Expect(err).NotTo(HaveOccurred())
				g.Expect(deployment.Status.AvailableReplicas).To(BeNumerically(">", 0), "%s has no available replicas", name)
				g.Expect(deployment.Status.AvailableReplicas).To(Equal(*deployment.Spec.Replicas), "%s is not ready", name)
				g.Expect(deployment.Spec.Template.Spec.Containers).To(HaveEach(HaveField("Image", operandImage)), name)
			}
			worker, err := f.ClientSet.AppsV1().DaemonSets(namespace).Get(ctx, "nfd-worker", metav1.GetOptions{})
			g.Expect(err).NotTo(HaveOccurred())
			g.Expect(worker.Status.NumberReady).To(Equal(int32(len(nodes.Items))), "nfd-worker is not ready on all nodes")
			g.Expect(worker.Status.UpdatedNumberScheduled).To(Equal(int32(len(nodes.Items))), "nfd-worker has not rolled out to all nodes")
			g.Expect(worker.Spec.Template.Spec.Containers).To(HaveEach(HaveField("Image", operandImage)), "nfd-worker")
		}, waitTimeout, time.Second).Should(Succeed())

		By("Waiting for NodeFeature objects and feature labels on all nodes")
		nfdClient := nfdclient.NewForConfigOrDie(f.ClientConfig())
		Eventually(ctx, func(g Gomega) {
			for _, node := range nodes.Items {
				feature, err := nfdClient.NfdV1alpha1().NodeFeatures(namespace).Get(ctx, node.Name, metav1.GetOptions{})
				g.Expect(err).NotTo(HaveOccurred())
				g.Expect(feature.Labels).To(HaveKeyWithValue(nfdv1alpha1.NodeFeatureObjNodeNameLabel, node.Name))
				current, err := f.ClientSet.CoreV1().Nodes().Get(ctx, node.Name, metav1.GetOptions{})
				g.Expect(err).NotTo(HaveOccurred())
				g.Expect(current.Labels).To(HaveKey(HavePrefix(featureLabelPrefix)), "node %s", node.Name)
			}
		}, waitTimeout, time.Second).Should(Succeed())

		By("Creating a NodeFeatureRule and waiting for its label and extended resource on all nodes")
		const ruleName = "nfd-operator-smoke"
		const resourceName = corev1.ResourceName("example.com/nfd-operator-smoke")
		Expect(testutils.CreateNodeFeatureRulesFromFile(ctx, nfdClient, "operator-nodefeaturerule.yaml")).To(Succeed())
		DeferCleanup(func(ctx context.Context) error {
			return client.IgnoreNotFound(nfdClient.NfdV1alpha1().NodeFeatureRules().Delete(ctx, ruleName, metav1.DeleteOptions{}))
		})
		Eventually(ctx, func(g Gomega) {
			for _, node := range nodes.Items {
				current, err := f.ClientSet.CoreV1().Nodes().Get(ctx, node.Name, metav1.GetOptions{})
				g.Expect(err).NotTo(HaveOccurred())
				g.Expect(current.Labels).To(HaveKeyWithValue(featureLabelPrefix+ruleName, "true"), "node %s", node.Name)
				g.Expect(current.Status.Capacity).To(HaveKey(resourceName), "node %s", node.Name)
			}
		}, waitTimeout, time.Second).Should(Succeed())

		By("Checking pod logs and container restart counts")
		operatorPods := checkOperatorSmokePods(ctx, f, operator.Spec.Selector.MatchLabels, "manager", "Reconciler error|panic")
		for _, name := range []string{"nfd-master", "nfd-gc", "nfd-worker"} {
			checkOperatorSmokePods(ctx, f, map[string]string{"app": name}, name, "forbidden")
		}

		By("Checking authentication and authorization on the operator metrics endpoint")
		checkOperatorMetrics(ctx, f, operatorPods[0].Name, releaseName)

		By("Deleting the NodeFeatureDiscovery with pruning enabled")
		withPruning := nfd.DeepCopy()
		withPruning.Spec.PruneOnDelete = true
		Expect(operatorClient.Patch(ctx, withPruning, client.MergeFrom(nfd))).To(Succeed())
		deleteNFD(ctx, waitTimeout)

		By("Verifying that pruning removes the feature labels and extended resource from all nodes")
		Eventually(ctx, func(g Gomega) {
			for _, node := range nodes.Items {
				current, err := f.ClientSet.CoreV1().Nodes().Get(ctx, node.Name, metav1.GetOptions{})
				g.Expect(err).NotTo(HaveOccurred())
				g.Expect(current.Labels).NotTo(HaveKey(HavePrefix(featureLabelPrefix)), "node %s", node.Name)
				g.Expect(current.Status.Capacity).NotTo(HaveKey(resourceName), "node %s", node.Name)
			}
		}, waitTimeout, time.Second).Should(Succeed())
	})
})

func checkOperatorSmokePods(ctx context.Context, f *framework.Framework, labels map[string]string, container, logError string) []corev1.Pod {
	namespace := f.Namespace.Name
	pods, err := e2epod.GetPods(ctx, f.ClientSet, namespace, labels)
	Expect(err).NotTo(HaveOccurred())
	Expect(pods).NotTo(BeEmpty(), "pods matching %v", labels)
	for _, pod := range pods {
		Expect(pod.Status.ContainerStatuses).To(HaveEach(HaveField("RestartCount", BeZero())), "pod %s", pod.Name)
		logs, err := e2epod.GetPodLogs(ctx, f.ClientSet, namespace, pod.Name, container)
		Expect(err).NotTo(HaveOccurred())
		Expect(logs).NotTo(BeEmpty(), "logs for pod %s", pod.Name)
		Expect(logs).NotTo(MatchRegexp(logError), "logs for pod %s", pod.Name)
	}
	return pods
}

func checkOperatorMetrics(ctx context.Context, f *framework.Framework, podName, releaseName string) {
	const reader = "smoke-metrics-reader"
	const unprivileged = "smoke-metrics-noperm"
	namespace := f.Namespace.Name
	accounts := f.ClientSet.CoreV1().ServiceAccounts(namespace)
	for _, name := range []string{reader, unprivileged} {
		_, err := accounts.Create(ctx, &corev1.ServiceAccount{ObjectMeta: metav1.ObjectMeta{Name: name}}, metav1.CreateOptions{})
		Expect(err).NotTo(HaveOccurred())
	}

	bindings := f.ClientSet.RbacV1().ClusterRoleBindings()
	bindingName := releaseName + "-smoke-metrics-reader"
	_, err := bindings.Create(ctx, &rbacv1.ClusterRoleBinding{
		ObjectMeta: metav1.ObjectMeta{Name: bindingName},
		RoleRef:    rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "ClusterRole", Name: releaseName + "-metrics-reader"},
		Subjects:   []rbacv1.Subject{{Kind: "ServiceAccount", Name: reader, Namespace: namespace}},
	}, metav1.CreateOptions{})
	Expect(err).NotTo(HaveOccurred())
	DeferCleanup(func(ctx context.Context) error {
		return client.IgnoreNotFound(bindings.Delete(ctx, bindingName, metav1.DeleteOptions{}))
	})

	transport := e2epod.NewTransport(f.ClientSet, f.ClientConfig())
	// The manager serves a self-signed certificate over the authenticated port-forward.
	transport.TLSClientConfig = &tls.Config{InsecureSkipVerify: true}
	defer transport.CloseIdleConnections()
	httpClient := &http.Client{
		Transport: transport,
		Timeout:   10 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	address := e2epod.Addr{Namespace: namespace, PodName: podName, Port: 8443}
	metricsURL := "https://" + address.String() + "/metrics"

	for _, tc := range []struct {
		account string
		status  int
	}{
		{"", http.StatusUnauthorized},
		{unprivileged, http.StatusForbidden},
		{reader, http.StatusOK},
	} {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, metricsURL, nil)
		Expect(err).NotTo(HaveOccurred())
		if tc.account != "" {
			token, err := accounts.CreateToken(ctx, tc.account, &authenticationv1.TokenRequest{}, metav1.CreateOptions{})
			Expect(err).NotTo(HaveOccurred())
			req.Header.Set("Authorization", "Bearer "+token.Status.Token)
		}

		res, err := httpClient.Do(req)
		Expect(err).NotTo(HaveOccurred())
		body, err := io.ReadAll(res.Body)
		closeErr := res.Body.Close()
		Expect(err).NotTo(HaveOccurred())
		Expect(closeErr).NotTo(HaveOccurred())
		Expect(res.StatusCode).To(Equal(tc.status), "GET /metrics with service account %q", tc.account)
		if tc.status == http.StatusOK {
			Expect(string(body)).To(MatchRegexp(`(?m)^# HELP`))
		}
	}
}
