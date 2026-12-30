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

package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"reflect"
	"strings"
	"testing"

	nfd "sigs.k8s.io/node-feature-discovery/api/nfd/v1alpha1"
)

func validConfig() config {
	return config{
		nodes:      5,
		namespace:  "node-feature-discovery",
		nodePrefix: "synthetic-node",
		profile:    "homogeneous",
	}
}

func TestGenerateMetadata(t *testing.T) {
	cfg := validConfig()

	result, err := generate(cfg)
	if err != nil {
		t.Fatal(err)
	}

	if result.Kind != "NodeFeatureList" {
		t.Fatalf("unexpected list kind: %s", result.Kind)
	}

	if result.APIVersion != nfd.SchemeGroupVersion.String() {
		t.Fatalf("unexpected API version: %s", result.APIVersion)
	}

	if len(result.Items) != cfg.nodes {
		t.Fatalf("expected %d nodes, got %d",
			cfg.nodes, len(result.Items))
	}

	for i, node := range result.Items {
		wantName := fmt.Sprintf("%s-%d", cfg.nodePrefix, i+1)

		if node.Name != wantName {
			t.Fatalf("expected %s, got %s", wantName, node.Name)
		}

		if node.Namespace != cfg.namespace {
			t.Fatalf("unexpected namespace: %s", node.Namespace)
		}

		if node.Kind != "NodeFeature" {
			t.Fatalf("unexpected kind: %s", node.Kind)
		}

		if node.APIVersion != nfd.SchemeGroupVersion.String() {
			t.Fatalf("unexpected API version: %s", node.APIVersion)
		}

		if node.Labels[nfd.NodeFeatureObjNodeNameLabel] != node.Name {
			t.Fatalf("incorrect node association for %s", node.Name)
		}

		if !node.HasFeatures() {
			t.Fatalf("node %s has no features", node.Name)
		}
	}
}

func TestHomogeneousProfiles(t *testing.T) {
	cfg := validConfig()

	result, err := generate(cfg)
	if err != nil {
		t.Fatal(err)
	}

	want := result.Items[0].Spec.Features

	hasGPU := false
	for _, device := range want.Instances["pci.device"].Elements {
		if device.Attributes["vendor"] == "10de" {
			hasGPU = true
		}
	}
	if !hasGPU {
		t.Fatal("homogeneous profile must include a GPU")
	}

	if want.Attributes["memory.numa"].Elements["node_count"] != "2" {
		t.Fatal("homogeneous profile must have two NUMA nodes")
	}

	if _, ok := want.Flags["cpu.cpuid"].Elements["AVX512F"]; !ok {
		t.Fatal("homogeneous profile must include AVX512F")
	}

	for _, node := range result.Items {
		if !reflect.DeepEqual(want, node.Spec.Features) {
			t.Fatalf("different hardware profile for %s", node.Name)
		}
	}
}

func TestHeterogeneousProfiles(t *testing.T) {
	cfg := validConfig()
	cfg.profile = "heterogeneous"

	result, err := generate(cfg)
	if err != nil {
		t.Fatal(err)
	}

	gpuNodes := 0

	for i, node := range result.Items {
		features := node.Spec.Features
		hasGPU := false

		for _, device := range features.Instances["pci.device"].Elements {
			if device.Attributes["vendor"] == "10de" {
				hasGPU = true
			}
		}

		wantGPU := i%2 == 0

		if hasGPU != wantGPU {
			t.Fatalf("unexpected GPU profile for %s", node.Name)
		}

		wantNUMA := "1"
		if wantGPU {
			wantNUMA = "2"
			gpuNodes++
		}

		numa := features.Attributes["memory.numa"].Elements
		if numa["node_count"] != wantNUMA {
			t.Fatalf("unexpected NUMA count for %s", node.Name)
		}

		_, hasAVX512 := features.Flags["cpu.cpuid"].Elements["AVX512F"]

		if hasAVX512 != wantGPU {
			t.Fatalf("unexpected CPU profile for %s", node.Name)
		}
	}

	if gpuNodes != 3 {
		t.Fatalf("expected 3 GPU nodes, got %d", gpuNodes)
	}

	if reflect.DeepEqual(result.Items[0].Spec.Features,
		result.Items[1].Spec.Features) {
		t.Fatal("expected different hardware profiles")
	}
}

func TestIndependentFeatures(t *testing.T) {
	cfg := validConfig()
	cfg.nodes = 2

	result, err := generate(cfg)
	if err != nil {
		t.Fatal(err)
	}

	first := &result.Items[0].Spec.Features
	second := &result.Items[1].Spec.Features

	first.Attributes["memory.numa"].Elements["node_count"] = "99"

	if second.Attributes["memory.numa"].Elements["node_count"] != "2" {
		t.Fatal("attribute maps are shared between nodes")
	}

	first.Instances["pci.device"].Elements[0].Attributes["vendor"] = "ffff"

	if second.Instances["pci.device"].Elements[0].Attributes["vendor"] != "8086" {
		t.Fatal("PCI device attributes are shared between nodes")
	}

	delete(first.Flags["cpu.cpuid"].Elements, "AVX2")

	if _, ok := second.Flags["cpu.cpuid"].Elements["AVX2"]; !ok {
		t.Fatal("CPU flag maps are shared between nodes")
	}
}

func TestDeterministicOutput(t *testing.T) {
	for _, profile := range []string{"homogeneous", "heterogeneous"} {
		t.Run(profile, func(t *testing.T) {
			args := []string{
				"--nodes=100",
				"--profile=" + profile,
			}

			var first, second bytes.Buffer

			if err := run(args, &first, io.Discard); err != nil {
				t.Fatal(err)
			}

			if err := run(args, &second, io.Discard); err != nil {
				t.Fatal(err)
			}

			if !bytes.Equal(first.Bytes(), second.Bytes()) {
				t.Fatal("generator output is not deterministic")
			}
		})
	}
}

func TestInvalidConfig(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*config)
	}{
		{"zero nodes", func(c *config) { c.nodes = 0 }},
		{"negative nodes", func(c *config) { c.nodes = -1 }},
		{"too many nodes", func(c *config) { c.nodes = maxNodes + 1 }},
		{"invalid namespace", func(c *config) { c.namespace = "Bad_NS" }},
		{"empty namespace", func(c *config) { c.namespace = "" }},
		{"invalid prefix", func(c *config) { c.nodePrefix = "Bad_Node" }},
		{"empty prefix", func(c *config) { c.nodePrefix = "" }},
		{"long node name", func(c *config) {
			c.nodePrefix = strings.Repeat("a", 63)
		}},
		{"unknown profile", func(c *config) { c.profile = "unknown" }},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := validConfig()
			tt.mutate(&cfg)

			result, err := generate(cfg)

			if err == nil || result != nil {
				t.Fatal("expected invalid configuration to be rejected")
			}
		})
	}
}

func TestCLIOutput(t *testing.T) {
	var output bytes.Buffer

	args := []string{
		"--nodes=3",
		"--namespace=nfd-test",
		"--node-prefix=kwok-node",
		"--profile=heterogeneous",
	}

	if err := run(args, &output, io.Discard); err != nil {
		t.Fatal(err)
	}

	var result nfd.NodeFeatureList

	if err := json.Unmarshal(output.Bytes(), &result); err != nil {
		t.Fatal(err)
	}

	if len(result.Items) != 3 {
		t.Fatalf("expected 3 nodes, got %d", len(result.Items))
	}

	if result.Items[0].Name != "kwok-node-1" {
		t.Fatalf("unexpected node name: %s", result.Items[0].Name)
	}

	if result.Items[0].Namespace != "nfd-test" {
		t.Fatal("incorrect namespace")
	}
}

func TestCLIInvalidInput(t *testing.T) {
	for _, args := range [][]string{
		{"--nodes=0"},
		{"--nodes=invalid"},
		{"--profile=unknown"},
		{"unexpected"},
		{"--unknown-flag"},
	} {
		t.Run(strings.Join(args, "_"), func(t *testing.T) {
			var output bytes.Buffer

			if err := run(args, &output, io.Discard); err == nil {
				t.Fatal("expected CLI error")
			}

			if output.Len() != 0 {
				t.Fatal("invalid input produced resource output")
			}
		})
	}
}
