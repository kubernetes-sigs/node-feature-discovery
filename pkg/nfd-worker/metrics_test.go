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

package nfdworker

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/prometheus/client_golang/prometheus/promhttp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"sigs.k8s.io/node-feature-discovery/pkg/utils"
	"sigs.k8s.io/node-feature-discovery/source"
)

func TestDiscoveryFailureMetricExposition(t *testing.T) {
	counter := source.FeatureDiscoveryFailures
	t.Setenv("NODE_NAME", "fake-node")
	node := utils.NodeName()
	labelSets := [][2]string{
		{"kernel", "read_builtin_modules"},
		{"local", "read_directory"},
		{"local", "read_file"},
	}
	for _, labels := range labelSets {
		// Remove any series left by earlier tests without creating new ones.
		counter.DeleteLabelValues(node, labels[0], labels[1])
		t.Cleanup(func() {
			counter.DeleteLabelValues(node, labels[0], labels[1])
		})
	}

	registry := newMetricsRegistry()
	scrape := func() string {
		recorder := httptest.NewRecorder()
		request := httptest.NewRequest(http.MethodGet, "/metrics", nil)
		promhttp.HandlerFor(registry, promhttp.HandlerOpts{}).ServeHTTP(recorder, request)
		require.Equal(t, http.StatusOK, recorder.Code)
		return recorder.Body.String()
	}

	const metric = "nfd_worker_feature_discovery_failures_total"
	output := scrape()
	assert.Contains(t, output, "# TYPE "+metric+" counter")
	for _, labels := range labelSets {
		assert.Contains(t, output, fmt.Sprintf(
			`%s{node=%q,operation=%q,source=%q} 0`, metric, node, labels[1], labels[0],
		))
	}

	counter.WithLabelValues(node, "local", "read_file").Add(2)
	assert.Contains(t, scrape(), fmt.Sprintf(
		`%s{node=%q,operation="read_file",source="local"} 2`, metric, node,
	))
}
