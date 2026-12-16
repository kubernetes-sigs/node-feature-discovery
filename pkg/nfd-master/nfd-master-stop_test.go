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
	"testing"

	"github.com/stretchr/testify/require"
)

// TestStop covers the callers of Stop() besides a signal handler: the -prune
// path returns from Run() before the nfd API controller exists, and losing the
// leader lease calls Stop() before the process exits.
func TestStop(t *testing.T) {
	tests := []struct {
		name       string
		controller bool // a started nfd API controller, as Run() leaves it
		calls      int
	}{
		{name: "before setup, as after -prune", controller: false, calls: 1},
		{name: "twice before setup", controller: false, calls: 2},
		{name: "twice with a controller, as after a lost lease then SIGTERM", controller: true, calls: 2},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			m := newFakeMaster()
			var ctrl *nfdController
			if tc.controller {
				ctrl = &nfdController{stopChan: make(chan struct{})}
				m.nfdController = ctrl
			}
			var instance NfdMaster = m // the interface main() calls Stop() through
			require.NotPanics(t, func() {
				for range tc.calls {
					instance.Stop()
				}
			})
			requireClosed(t, m.stop, "master stop channel")
			if ctrl != nil {
				requireClosed(t, ctrl.stopChan, "controller stop channel")
			}
		})
	}
}

func requireClosed(t *testing.T, ch <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-ch:
	default:
		require.FailNow(t, what+" not closed")
	}
}
