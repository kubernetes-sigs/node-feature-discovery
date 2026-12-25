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
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/prometheus/client_golang/prometheus/promhttp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"sigs.k8s.io/node-feature-discovery/source"
)

func TestDiscoveryFailureMetricExposition(t *testing.T) {
	counter := source.FeatureDiscoveryFailures
	counter.WithLabelValues("test-node", "local", "read_file").Add(2)

	t.Cleanup(func() {
		counter.DeleteLabelValues("test-node", "local", "read_file")
	})

	registry := newMetricsRegistry()

	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/metrics", nil)

	promhttp.HandlerFor(
		registry, promhttp.HandlerOpts{},
	).ServeHTTP(recorder, request)

	require.Equal(t, http.StatusOK, recorder.Code)

	assert.Contains(t, recorder.Body.String(),
		"# TYPE nfd_worker_feature_discovery_failures_total counter")

	assert.Contains(t, recorder.Body.String(),
		`nfd_worker_feature_discovery_failures_total{node="test-node",operation="read_file",source="local"} 2`)
}
