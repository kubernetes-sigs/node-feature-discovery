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
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

const (
	runMainEnv       = "NFD_WORKER_TEST_RUN_MAIN"
	kubeconfigEnv    = "NFD_WORKER_TEST_KUBECONFIG"
	configFileEnv    = "NFD_WORKER_TEST_CONFIG"
	readyLogLine     = "http server starting"
	shutdownLogLine  = "shutting down nfd-worker"
	readyTimeout     = 60 * time.Second
	terminateTimeout = 30 * time.Second // kubelet's default terminationGracePeriodSeconds
)

// placeholderKubeconfig points at a closed port. nfd-worker only needs it to
// build a client; with -no-publish it never contacts the API server.
const placeholderKubeconfig = `apiVersion: v1
kind: Config
clusters:
- name: none
  cluster:
    server: https://127.0.0.1:1
contexts:
- name: none
  context:
    cluster: none
    user: none
users:
- name: none
  user: {}
current-context: none
`

// TestRunWorkerMainHelper is not a test on its own. TestWorkerExitsZeroOnSIGTERM
// re-executes the test binary with only this function selected, so that main()
// runs in a child process the parent can signal.
func TestRunWorkerMainHelper(t *testing.T) {
	if os.Getenv(runMainEnv) != "1" {
		t.Skip("helper process for TestWorkerExitsZeroOnSIGTERM")
	}
	os.Args = []string{
		ProgramName,
		"-kubeconfig=" + os.Getenv(kubeconfigEnv),
		"-config=" + os.Getenv(configFileEnv),
		"-no-publish",
		// Without this a POD_NAME in the environment, as in a pod running
		// the tests, makes the worker look up its Pod in the API server.
		"-no-owner-refs",
		"-port=0",
	}
	main()
}

// syncBuffer collects the child's stderr while the test polls it.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// TestWorkerExitsZeroOnSIGTERM reproduces issue #2546: kubelet stops a pod by
// sending SIGTERM, and nfd-worker must take its Stop() path and exit 0 rather
// than die from the signal. SIGINT (Ctrl-C on a local run) gets the same path.
func TestWorkerExitsZeroOnSIGTERM(t *testing.T) {
	tests := []struct {
		name   string
		signal syscall.Signal
	}{
		{name: "SIGTERM from kubelet on pod deletion", signal: syscall.SIGTERM},
		{name: "SIGINT from an interactive run", signal: syscall.SIGINT},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			out, err := runWorkerAndSignal(t, tc.signal)
			require.NoError(t, err, "nfd-worker did not exit with status 0 on %s\n%s", tc.signal, out)
			require.Contains(t, out, shutdownLogLine,
				"nfd-worker exited 0 without taking its Stop() path")
		})
	}
}

// runWorkerAndSignal starts nfd-worker's main() in a child process, waits until
// it is serving, sends sig and returns the child's output and its Wait() error.
func runWorkerAndSignal(t *testing.T, sig syscall.Signal) (string, error) {
	t.Helper()

	dir := t.TempDir()
	kubeconfig := filepath.Join(dir, "kubeconfig")
	require.NoError(t, os.WriteFile(kubeconfig, []byte(placeholderKubeconfig), 0o600))

	cmd := exec.Command(os.Args[0], "-test.run=^TestRunWorkerMainHelper$")
	cmd.Env = append(os.Environ(),
		runMainEnv+"=1",
		kubeconfigEnv+"="+kubeconfig,
		configFileEnv+"="+filepath.Join(dir, "nfd-worker.conf"),
		"NODE_NAME=signal-test-node",
	)
	out := &syncBuffer{}
	cmd.Stdout = out
	cmd.Stderr = out
	require.NoError(t, cmd.Start(), "starting nfd-worker")

	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		if err := <-exited; err != nil {
			t.Logf("nfd-worker child exit after cleanup: %v", err)
		}
	})

	deadline := time.Now().Add(readyTimeout)
	for !strings.Contains(out.String(), readyLogLine) {
		select {
		case err := <-exited:
			exited <- err // let Cleanup's receive return
			require.FailNowf(t, "nfd-worker exited before becoming ready", "%v\n%s", err, out.String())
		default:
		}
		require.False(t, time.Now().After(deadline), "nfd-worker not ready after %s\n%s", readyTimeout, out.String())
		time.Sleep(50 * time.Millisecond)
	}

	require.NoError(t, cmd.Process.Signal(sig), "sending %s", sig)

	select {
	case err := <-exited:
		exited <- err // let Cleanup's receive return
		return out.String(), err
	case <-time.After(terminateTimeout):
		require.FailNowf(t, "nfd-worker still running after signal", "%s after %s\n%s", terminateTimeout, sig, out.String())
	}
	return "", nil // unreachable: FailNowf stops the test
}
