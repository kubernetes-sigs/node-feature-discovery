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
	"time"

	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/labels"
	k8sclient "k8s.io/client-go/kubernetes"
	restclient "k8s.io/client-go/rest"
)

// TestNewNamespaceListerStop: with the API server unreachable the namespace
// cache never syncs, so a closed stop channel is the only way out of the wait.
func TestNewNamespaceListerStop(t *testing.T) {
	cli, err := k8sclient.NewForConfig(&restclient.Config{Host: "https://127.0.0.1:1"})
	require.NoError(t, err)
	stop := make(chan struct{})
	close(stop)

	done := make(chan error, 1)
	go func() {
		_, err := newNamespaceLister(cli, labels.Everything(), stop)
		done <- err
	}()

	select {
	case err := <-done:
		require.ErrorContains(t, err, "namespace informer cache failed to sync")
	case <-time.After(10 * time.Second):
		require.FailNow(t, "newNamespaceLister kept waiting for its cache after stop was closed")
	}
}
