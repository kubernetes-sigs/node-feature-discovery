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

package source

import "github.com/prometheus/client_golang/prometheus"

// FeatureDiscoveryFailures counts failures encountered during
// feature discovery, including failures that do not stop discovery.
var FeatureDiscoveryFailures = prometheus.NewCounterVec(
	prometheus.CounterOpts{
		Subsystem: "nfd_worker",
		Name:      "feature_discovery_failures_total",
		Help:      "Number of feature discovery failures by source and operation.",
	},
	[]string{"node", "source", "operation"},
)
