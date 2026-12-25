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

package nfdmaster

import (
	"context"
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	k8slabels "k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/runtime"
	fakeclient "k8s.io/client-go/kubernetes/fake"
	clienttesting "k8s.io/client-go/testing"
	"k8s.io/client-go/tools/cache"

	fakenfdclient "sigs.k8s.io/node-feature-discovery/api/generated/clientset/versioned/fake"
	nfdinformers "sigs.k8s.io/node-feature-discovery/api/generated/informers/externalversions"
	nfdlisters "sigs.k8s.io/node-feature-discovery/api/generated/listers/nfd/v1alpha1"
	nfdv1alpha1 "sigs.k8s.io/node-feature-discovery/api/nfd/v1alpha1"
)

const (
	ruleMetricsNodes     = 32
	ruleMetricsRules     = 10
	ruleMetricsWave      = 16 // nodes replaced at a time
	ruleMetricsNamespace = "node-feature-discovery"
)

// ruleMetricsEnv is an nfd-master on fake clients that runs the event handlers
// of the real controller. Its updater pool has no workers unless a test starts
// them: processQueue does their work, so every step is complete on return.
type ruleMetricsEnv struct {
	master       *nfdMaster
	k8sCli       *fakeclient.Clientset
	nfdCli       *fakenfdclient.Clientset
	nodeFeatures cache.Indexer
	liveNodes    []string // oldest first
	nodesCreated int      // keeps node names unique
}

// newRuleMetricsEnv returns an environment where every live node was updated
// once, so that each has one observation of each rule.
func newRuleMetricsEnv(t *testing.T) *ruleMetricsEnv {
	t.Helper()

	// The histogram is global: start empty and leave nothing behind.
	nfrProcessingTime.Reset()
	t.Cleanup(nfrProcessingTime.Reset)

	//nolint:staticcheck // See issue #2400 for migration to NewClientset
	nfdCli := fakenfdclient.NewSimpleClientset()
	for i := range ruleMetricsRules {
		name := fmt.Sprintf("rule-%d", i)
		_, err := nfdCli.NfdV1alpha1().NodeFeatureRules().Create(context.TODO(), &nfdv1alpha1.NodeFeatureRule{
			Name: name,
			Spec: nfdv1alpha1.NodeFeatureRuleSpec{
				Rules: []nfdv1alpha1.Rule{{Name: "match-all", Labels: map[string]string{name: "true"}}},
			},
		}, metav1.CreateOptions{})
		require.NoError(t, err)
	}

	k8sCli := fakeclient.NewClientset()
	master := newFakeMaster(WithKubernetesClient(k8sCli), withNFDClient(nfdCli))
	nodeFeatures := cache.NewIndexer(cache.MetaNamespaceKeyFunc, cache.Indexers{cache.NamespaceIndex: cache.MetaNamespaceIndexFunc})
	master.nfdController = &nfdController{
		featureLister:           nfdlisters.NewNodeFeatureLister(nodeFeatures),
		stopChan:                make(chan struct{}),
		updateAllNodesChan:      make(chan struct{}, ruleMetricsRules), // one per rule event, see waitForRuleEvent
		updateOneNodeChan:       make(chan string, 1),
		onDelete:                master.markPendingDelete,
		disableNodeFeatureGroup: true,
	}

	e := &ruleMetricsEnv{master: master, k8sCli: k8sCli, nfdCli: nfdCli, nodeFeatures: nodeFeatures}

	informers := nfdinformers.NewSharedInformerFactory(nfdCli, 0)
	require.NoError(t, master.addNodeFeatureRuleInformer(informers))
	t.Cleanup(func() {
		master.Stop()
		informers.Shutdown()
	})
	informers.Start(master.stopChan)
	for range ruleMetricsRules {
		e.waitForRuleEvent(t)
	}

	master.updaterPool.start(0)
	e.addNewNodes(t, ruleMetricsNodes)
	e.processQueue(t)
	e.requireSeries(t, ruleMetricsNodes*ruleMetricsRules)
	return e
}

// addNode creates a node and its NodeFeature.
func (e *ruleMetricsEnv) addNode(t *testing.T, name string) {
	t.Helper()
	// Like on a real node, there are labels and annotations to patch.
	_, err := e.k8sCli.CoreV1().Nodes().Create(context.TODO(), &corev1.Node{
		Name:        name,
		Labels:      map[string]string{corev1.LabelHostname: name},
		Annotations: map[string]string{"node.alpha.kubernetes.io/ttl": "0"},
	}, metav1.CreateOptions{})
	require.NoError(t, err)
	e.liveNodes = append(e.liveNodes, name)

	nodeFeature := &nfdv1alpha1.NodeFeature{
		Name:      name,
		Namespace: ruleMetricsNamespace,
		Labels:    map[string]string{nfdv1alpha1.NodeFeatureObjNodeNameLabel: name},
		Spec:      *nfdv1alpha1.NewNodeFeatureSpec(),
	}
	require.NoError(t, e.nodeFeatures.Add(nodeFeature))
	e.master.onNodeFeatureAdd(nodeFeature)
	e.queueEvent()
}

// addNewNodes creates n nodes with names that were not used before.
func (e *ruleMetricsEnv) addNewNodes(t *testing.T, n int) {
	t.Helper()
	for range n {
		e.nodesCreated++
		e.addNode(t, fmt.Sprintf("node-%042d", e.nodesCreated)) // 47 bytes, like a cloud provider's node name
	}
}

// removeNode deletes a node and then its NodeFeature, whose event queues an
// update that finds the node gone.
func (e *ruleMetricsEnv) removeNode(t *testing.T, name string) {
	t.Helper()
	e.removeNodeSilently(t, name)

	nodeFeature, exists, err := e.nodeFeatures.GetByKey(ruleMetricsNamespace + "/" + name)
	require.NoError(t, err)
	require.True(t, exists)
	require.NoError(t, e.nodeFeatures.Delete(nodeFeature))
	e.master.onNodeFeatureDelete(nodeFeature)
	e.queueEvent()
}

// removeNodeSilently deletes a node but not its NodeFeature, so no event tells
// the master about it.
func (e *ruleMetricsEnv) removeNodeSilently(t *testing.T, name string) {
	t.Helper()
	require.NoError(t, e.k8sCli.CoreV1().Nodes().Delete(context.TODO(), name, metav1.DeleteOptions{}))
	e.liveNodes = slices.DeleteFunc(e.liveNodes, func(n string) bool { return n == name })
}

// replaceNodes removes the oldest nodes, one wave of them, with the given
// function and creates as many new ones.
func (e *ruleMetricsEnv) replaceNodes(t *testing.T, remove func(*testing.T, string)) {
	t.Helper()
	for _, name := range slices.Clone(e.liveNodes[:ruleMetricsWave]) {
		remove(t, name)
	}
	e.addNewNodes(t, ruleMetricsWave)
}

// removeRule deletes a NodeFeatureRule and waits until the master handled it.
func (e *ruleMetricsEnv) removeRule(t *testing.T, name string) {
	t.Helper()
	require.NoError(t, e.nfdCli.NfdV1alpha1().NodeFeatureRules().Delete(context.TODO(), name, metav1.DeleteOptions{}))
	e.waitForRuleEvent(t)
}

// waitForRuleEvent waits until the informer has run a rule event handler. The
// last thing that each handler does is to ask for a full update.
func (e *ruleMetricsEnv) waitForRuleEvent(t *testing.T) {
	t.Helper()
	select {
	case <-e.master.updateAllNodesChan:
	case <-time.After(10 * time.Second):
		require.FailNow(t, "no event for a NodeFeatureRule")
	}
}

// queueEvent queues the update that a NodeFeature handler asked for, like
// nfdAPIUpdateHandler does.
func (e *ruleMetricsEnv) queueEvent() {
	e.master.updaterPool.addNode(<-e.master.updateOneNodeChan)
}

// processQueue does the work of the updater pool until its queue is empty. A
// failed update would be retried later, at a time that the test does not control.
func (e *ruleMetricsEnv) processQueue(t *testing.T) {
	t.Helper()
	queue := e.master.updaterPool.queue
	for queue.Len() > 0 {
		e.master.updaterPool.processNodeUpdateRequest(e.k8sCli)
	}
	for _, name := range e.liveNodes {
		require.Zero(t, queue.NumRequeues(name), "failed updates of node %q", name)
	}
}

// updateAllNodes runs a full update, as the master does after every rule event
// and every resyncPeriod, and checks that only live nodes keep state.
func (e *ruleMetricsEnv) updateAllNodes(t *testing.T) {
	t.Helper()
	require.NoError(t, e.master.nfdAPIUpdateAllNodes())
	e.processQueue(t)

	e.master.pendingDeletesMu.Lock()
	defer e.master.pendingDeletesMu.Unlock()
	assert.Equal(t, len(e.liveNodes), e.master.processedOnce.Len(), "nodes in processedOnce")
	assert.Zero(t, e.master.pendingDeletes.Len(), "nodes in pendingDeletes")
}

// duringUpdate updates a node and calls f in the middle: after the update has
// got the node and listed the rules, and before it processes any of them.
func (e *ruleMetricsEnv) duringUpdate(name string, f func()) {
	lister := e.master.ruleLister
	e.master.ruleLister = hookedRuleLister{NodeFeatureRuleLister: lister, afterList: f}
	defer func() { e.master.ruleLister = lister }()

	e.master.updaterPool.addNode(name)
	e.master.updaterPool.processNodeUpdateRequest(e.k8sCli)
}

type hookedRuleLister struct {
	nfdlisters.NodeFeatureRuleLister
	afterList func()
}

func (l hookedRuleLister) List(selector k8slabels.Selector) ([]*nfdv1alpha1.NodeFeatureRule, error) {
	rules, err := l.NodeFeatureRuleLister.List(selector)
	l.afterList()
	return rules, err
}

// requireSeries checks that the histogram has the given number of label sets,
// and that they are those of the live nodes and rules. It returns the _count of
// each.
func (e *ruleMetricsEnv) requireSeries(t *testing.T, want int) map[ruleMetricsLabels]uint64 {
	t.Helper()
	series := ruleMetricsSeries(t)
	require.Equal(t, want, len(series), "label sets in the histogram")

	rules, err := e.master.ruleLister.List(k8slabels.Everything())
	require.NoError(t, err)
	require.Equal(t, want, len(e.liveNodes)*len(rules), "live nodes x live rules")
	for _, node := range e.liveNodes {
		for _, rule := range rules {
			require.NotZero(t, series[ruleMetricsLabels{rule: rule.Name, node: node}], "_count of rule %q on node %q", rule.Name, node)
		}
	}
	return series
}

type ruleMetricsLabels struct {
	rule string
	node string
}

// ruleMetricsSeries scrapes the histogram and returns the _count of each label
// set.
func ruleMetricsSeries(t *testing.T) map[ruleMetricsLabels]uint64 {
	t.Helper()
	families, err := newMetricsRegistry().Gather()
	require.NoError(t, err)

	series := map[ruleMetricsLabels]uint64{}
	for _, family := range families {
		if family.GetName() != nfdMasterPrefix+"_"+nfrProcessingTimeQuery {
			continue
		}
		for _, metric := range family.GetMetric() {
			var labels ruleMetricsLabels
			for _, label := range metric.GetLabel() {
				switch label.GetName() {
				case "name":
					labels.rule = label.GetValue()
				case "node":
					labels.node = label.GetValue()
				}
			}
			series[labels] = metric.GetHistogram().GetSampleCount()
		}
	}
	return series
}

// TestRuleHistogramFollowsLiveObjects checks that the NodeFeatureRule histogram
// has series for the live nodes and rules only, whichever way the others were
// deleted. It is not parallel because the histogram is global.
func TestRuleHistogramFollowsLiveObjects(t *testing.T) {
	testCases := []struct {
		name string
		act  func(t *testing.T, e *ruleMetricsEnv)
		want int
	}{
		{
			name: "nodes deleted with their NodeFeature",
			act: func(t *testing.T, e *ruleMetricsEnv) {
				for range 512 / ruleMetricsWave {
					e.replaceNodes(t, e.removeNode)
					e.processQueue(t)
				}
			},
			want: 320,
		},
		{
			name: "nodes deleted without an event",
			act: func(t *testing.T, e *ruleMetricsEnv) {
				e.replaceNodes(t, e.removeNodeSilently)
				e.processQueue(t)
				require.Equal(t, 480, len(ruleMetricsSeries(t)), "label sets before the full update")
				e.updateAllNodes(t)
			},
			want: 320,
		},
		{
			name: "rule deleted",
			act: func(t *testing.T, e *ruleMetricsEnv) {
				e.removeRule(t, "rule-0")
			},
			want: 288,
		},
		{
			name: "node deleted and added back",
			act: func(t *testing.T, e *ruleMetricsEnv) {
				name := e.liveNodes[0]
				e.removeNode(t, name)
				e.processQueue(t)
				e.addNode(t, name)
				e.processQueue(t)
				for labels, count := range ruleMetricsSeries(t) {
					if labels.node == name {
						require.Equal(t, uint64(1), count, "_count of rule %q on the node added back", labels.rule)
					}
				}
			},
			want: 320,
		},
		{
			name: "nodes deleted while 10 workers update them",
			act: func(t *testing.T, e *ruleMetricsEnv) {
				pool := e.master.updaterPool
				pool.stop()
				pool.start(10)
				var wg sync.WaitGroup
				for wave := range 8 {
					for _, name := range e.liveNodes {
						pool.addNode(name)
					}
					if wave%2 == 0 {
						e.replaceNodes(t, e.removeNode)
					} else {
						e.replaceNodes(t, e.removeNodeSilently)
					}
					wg.Go(func() { assert.NoError(t, e.master.nfdAPIUpdateAllNodes()) })
				}
				wg.Wait()

				// Workers can still be updating a node that this full update
				// finds deleted. The next one cleans up after them.
				require.NoError(t, e.master.nfdAPIUpdateAllNodes())
				pool.stop()
				pool.start(0)
				e.updateAllNodes(t)
			},
			want: 320,
		},
		{
			name: "node deleted during its update",
			act: func(t *testing.T, e *ruleMetricsEnv) {
				name := e.liveNodes[0]
				e.duringUpdate(name, func() {
					e.removeNodeSilently(t, name)
					require.NoError(t, e.master.nfdAPIUpdateAllNodes())
				})
				e.updateAllNodes(t)
			},
			want: 310,
		},
		{
			name: "rule deleted during an update",
			act: func(t *testing.T, e *ruleMetricsEnv) {
				e.duringUpdate(e.liveNodes[0], func() { e.removeRule(t, "rule-0") })
			},
			want: 288,
		},
		{
			name: "node added during a full update",
			act: func(t *testing.T, e *ruleMetricsEnv) {
				nodes, err := e.k8sCli.CoreV1().Nodes().List(context.TODO(), metav1.ListOptions{})
				require.NoError(t, err)
				listCli := fakeclient.NewClientset(nodes)
				listCli.PrependReactor("list", "nodes", func(clienttesting.Action) (bool, runtime.Object, error) {
					e.addNewNodes(t, 1)
					e.processQueue(t)
					return false, nil, nil // the answer does not have the new node
				})
				e.master.k8sClient = listCli
				require.NoError(t, e.master.nfdAPIUpdateAllNodes())
				e.master.k8sClient = e.k8sCli
				assert.True(t, e.master.processedOnce.Has(e.liveNodes[ruleMetricsNodes]), "new node in processedOnce")
			},
			want: 330,
		},
		{
			name: "all nodes deleted without an event",
			act: func(t *testing.T, e *ruleMetricsEnv) {
				for _, name := range slices.Clone(e.liveNodes) {
					e.removeNodeSilently(t, name)
				}
				e.updateAllNodes(t)
			},
			want: 0,
		},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			e := newRuleMetricsEnv(t)
			tc.act(t, e)
			before := e.requireSeries(t, tc.want)

			e.updateAllNodes(t)
			after := e.requireSeries(t, tc.want)
			for labels, count := range before {
				require.Equal(t, count+1, after[labels], "_count of rule %q on node %q after one more update", labels.rule, labels.node)
			}
		})
	}
}

// TestOnNodeFeatureRuleDelete checks each form in which an informer reports a
// deleted rule.
func TestOnNodeFeatureRuleDelete(t *testing.T) {
	rule := &nfdv1alpha1.NodeFeatureRule{Name: "deleted"}
	testCases := []struct {
		name string
		obj  any
	}{
		{name: "the rule", obj: rule},
		{name: "a rule whose delete event was missed", obj: cache.DeletedFinalStateUnknown{Key: "deleted", Obj: rule}},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			nfrProcessingTime.Reset()
			t.Cleanup(nfrProcessingTime.Reset)
			nfrProcessingTime.WithLabelValues("deleted", "node").Observe(0)
			nfrProcessingTime.WithLabelValues("live", "node").Observe(0)
			c := &nfdController{updateAllNodesChan: make(chan struct{}, 1)}

			c.onNodeFeatureRuleDelete(tc.obj)

			assert.Equal(t, map[ruleMetricsLabels]uint64{{rule: "live", node: "node"}: 1}, ruleMetricsSeries(t))
			assert.Len(t, c.updateAllNodesChan, 1, "requests for a full update")
		})
	}
}
