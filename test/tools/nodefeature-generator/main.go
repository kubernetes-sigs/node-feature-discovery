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
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/validation"

	nfd "sigs.k8s.io/node-feature-discovery/api/nfd/v1alpha1"
)

const maxNodes = 10000

type config struct {
	nodes      int
	namespace  string
	nodePrefix string
	profile    string
}

// hardwareFeatures returns a fresh synthetic hardware profile.
// It does not inspect the host or require physical devices.
func hardwareFeatures(accelerated bool) nfd.Features {
	features := nfd.NewFeatures()

	flags := []string{"AVX", "AVX2"}
	numaNodes := 1

	devices := []nfd.InstanceFeature{
		{
			Attributes: map[string]string{
				"class":  "0200",
				"vendor": "8086",
				"device": "10fb",
			},
		},
	}

	if accelerated {
		flags = append(flags, "AVX512F")
		numaNodes = 2

		devices = append(devices, nfd.InstanceFeature{
			Attributes: map[string]string{
				"class":  "0302",
				"vendor": "10de",
				"device": "20b0",
			},
		})
	}

	features.Flags["cpu.cpuid"] =
		nfd.NewFlagFeatures(flags...)

	features.Attributes["memory.numa"] =
		nfd.NewAttributeFeatures(map[string]string{
			"is_numa":    strconv.FormatBool(numaNodes > 1),
			"node_count": strconv.Itoa(numaNodes),
		})

	features.Instances["pci.device"] =
		nfd.NewInstanceFeatures(devices...)

	return *features
}

func generate(cfg config) (*nfd.NodeFeatureList, error) {
	if cfg.nodes < 1 || cfg.nodes > maxNodes {
		return nil, fmt.Errorf(
			"nodes must be between 1 and %d", maxNodes)
	}

	if errs := validation.IsDNS1123Label(cfg.namespace); len(errs) > 0 {
		return nil, fmt.Errorf(
			"invalid namespace: %s", strings.Join(errs, "; "))
	}

	if errs := validation.IsDNS1123Label(cfg.nodePrefix); len(errs) > 0 {
		return nil, fmt.Errorf(
			"invalid node prefix: %s", strings.Join(errs, "; "))
	}

	lastName := fmt.Sprintf("%s-%d", cfg.nodePrefix, cfg.nodes)

	if errs := validation.IsDNS1123Label(lastName); len(errs) > 0 {
		return nil, fmt.Errorf(
			"invalid generated node name: %s", strings.Join(errs, "; "))
	}

	if cfg.profile != "homogeneous" && cfg.profile != "heterogeneous" {
		return nil, fmt.Errorf("unknown profile %q", cfg.profile)
	}

	result := &nfd.NodeFeatureList{
		TypeMeta: metav1.TypeMeta{
			APIVersion: nfd.SchemeGroupVersion.String(),
			Kind:       "NodeFeatureList",
		},
		Items: make([]nfd.NodeFeature, 0, cfg.nodes),
	}

	for i := 0; i < cfg.nodes; i++ {
		name := fmt.Sprintf("%s-%d", cfg.nodePrefix, i+1)

		accelerated := cfg.profile == "homogeneous" || i%2 == 0

		result.Items = append(result.Items, nfd.NodeFeature{
			TypeMeta: metav1.TypeMeta{
				APIVersion: nfd.SchemeGroupVersion.String(),
				Kind:       "NodeFeature",
			},
			ObjectMeta: metav1.ObjectMeta{
				Name:      name,
				Namespace: cfg.namespace,
				Labels: map[string]string{
					nfd.NodeFeatureObjNodeNameLabel: name,
				},
			},
			Spec: nfd.NodeFeatureSpec{
				Features: hardwareFeatures(accelerated),
			},
		})
	}

	return result, nil
}

func run(args []string, stdout, stderr io.Writer) error {
	var cfg config

	fs := flag.NewFlagSet(
		"nodefeature-generator", flag.ContinueOnError)
	fs.SetOutput(stderr)

	fs.IntVar(&cfg.nodes, "nodes", 1000,
		"Number of synthetic nodes")

	fs.StringVar(&cfg.namespace, "namespace",
		"node-feature-discovery",
		"Namespace monitored by nfd-master")

	fs.StringVar(&cfg.nodePrefix, "node-prefix",
		"synthetic-node",
		"Prefix of simulated node names")

	fs.StringVar(&cfg.profile, "profile", "homogeneous",
		"Hardware profile: homogeneous or heterogeneous")

	if err := fs.Parse(args); err != nil {
		return err
	}

	if fs.NArg() != 0 {
		return fmt.Errorf("unexpected positional arguments")
	}

	features, err := generate(cfg)
	if err != nil {
		return err
	}

	return json.NewEncoder(stdout).Encode(features)
}

func main() {
	if err := run(os.Args[1:], os.Stdout, os.Stderr); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return
		}

		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
