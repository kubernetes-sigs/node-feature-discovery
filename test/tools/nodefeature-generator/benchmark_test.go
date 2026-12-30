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
	"fmt"
	"io"
	"testing"
)

func BenchmarkGenerate(b *testing.B) {
	for _, profile := range []string{"homogeneous", "heterogeneous"} {
		for _, nodes := range []int{1000, 5000, 10000} {
			b.Run(fmt.Sprintf("%s/%d", profile, nodes), func(b *testing.B) {
				cfg := validConfig()
				cfg.nodes = nodes
				cfg.profile = profile

				b.ReportAllocs()

				for b.Loop() {
					result, err := generate(cfg)
					if err != nil {
						b.Fatal(err)
					}
					if len(result.Items) != nodes {
						b.Fatal("incorrect node count")
					}
				}
			})
		}
	}
}

func BenchmarkGenerateAndEncode(b *testing.B) {
	for _, profile := range []string{"homogeneous", "heterogeneous"} {
		for _, nodes := range []int{1000, 5000, 10000} {
			b.Run(fmt.Sprintf("%s/%d", profile, nodes), func(b *testing.B) {
				args := []string{
					fmt.Sprintf("--nodes=%d", nodes),
					"--profile=" + profile,
				}

				b.ReportAllocs()

				for b.Loop() {
					if err := run(args, io.Discard, io.Discard); err != nil {
						b.Fatal(err)
					}
				}
			})
		}
	}
}
