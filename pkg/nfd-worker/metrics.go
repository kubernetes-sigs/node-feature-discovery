/*
Copyright 2023 The Kubernetes Authors.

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
	"github.com/prometheus/client_golang/prometheus"
	"sigs.k8s.io/node-feature-discovery/pkg/utils"
	"sigs.k8s.io/node-feature-discovery/pkg/version"
	"sigs.k8s.io/node-feature-discovery/source"
)

// When adding metric names, see https://prometheus.io/docs/practices/naming/#metric-names
const (
	buildInfoQuery                = "build_info"
	featureDiscoveryDurationQuery = "feature_discovery_duration_seconds"
)

const (
	// nfdWorkerPrefix - subsystem name used by nfd worker.
	nfdWorkerPrefix = "nfd_worker"
)

var (
	featureDiscoveryDuration = prometheus.NewHistogramVec(
		prometheus.HistogramOpts{
			Subsystem: nfdWorkerPrefix,
			Name:      featureDiscoveryDurationQuery,
			Help:      "Time taken to discover features",
			Buckets:   []float64{0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1},
		},
		[]string{"node"},
	)
	buildInfo = prometheus.NewGauge(prometheus.GaugeOpts{
		Subsystem: nfdWorkerPrefix,
		Name:      buildInfoQuery,
		Help:      "Version from which Node Feature Discovery was built.",
		ConstLabels: map[string]string{
			"version": version.Get(),
		},
	})
)

// registerVersion exposes the Operator build version.
func registerVersion(version string) {
	buildInfo.SetToCurrentTime()
}

func newMetricsRegistry() *prometheus.Registry {
	// Initialize the known series so a healthy worker exposes zero counts
	// and a subsequent first failure can be observed by Prometheus.
	node := utils.NodeName()
	source.FeatureDiscoveryFailures.WithLabelValues(node, "kernel", "read_builtin_modules")
	source.FeatureDiscoveryFailures.WithLabelValues(node, "local", "read_directory")
	source.FeatureDiscoveryFailures.WithLabelValues(node, "local", "read_file")

	registry := prometheus.NewRegistry()
	registry.MustRegister(
		buildInfo,
		featureDiscoveryDuration,
		source.FeatureDiscoveryFailures,
	)
	return registry
}
