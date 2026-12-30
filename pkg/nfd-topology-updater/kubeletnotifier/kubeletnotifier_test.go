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

package kubeletnotifier

import (
	"testing"

	"github.com/fsnotify/fsnotify"
)

func TestAllocatableMayHaveChanged(t *testing.T) {
	fsEvent := make(chan fsnotify.Event)
	dest := make(chan Info)
	notifier := Notifier{dest: dest, fsEvent: fsEvent}
	go notifier.Run()

	for name, expected := range map[string]bool{
		"cpu_manager_state":           false,
		"memory_manager_state":        false,
		"kubelet_internal_checkpoint": true,
	} {
		fsEvent <- fsnotify.Event{Name: "/var/lib/kubelet/" + name, Op: fsnotify.Write}
		if info := <-dest; info.Event != FSUpdate || info.AllocatableMayHaveChanged() != expected {
			t.Errorf("%s: unexpected event %+v, AllocatableMayHaveChanged()=%v", name, info, info.AllocatableMayHaveChanged())
		}
	}

	if !(Info{Event: IntervalBased}).AllocatableMayHaveChanged() {
		t.Errorf("expected interval based events to refresh the allocatable resources")
	}
}
