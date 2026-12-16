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
	"context"
	"errors"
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
	runMainEnv    = "NFD_MASTER_TEST_RUN_MAIN"
	argsEnv       = "NFD_MASTER_TEST_ARGS" // newline-separated arguments for main()
	pruneTimeout  = 60 * time.Second
	postMainGrace = 500 * time.Millisecond

	startupLogLine   = "starting the nfd api controller"
	startupTimeout   = 60 * time.Second
	terminateTimeout = 10 * time.Second
)

// placeholderKubeconfig points at a closed port. nfd-master builds clients
// from it; every API call it makes is refused.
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

// TestRunMasterMainHelper is not a test on its own. The tests below re-execute
// the test binary with only this function selected, so that main() runs in a
// child process whose exit status the parent can read.
func TestRunMasterMainHelper(t *testing.T) {
	if os.Getenv(runMainEnv) != "1" {
		t.Skip("helper process for the nfd-master child-process tests")
	}
	os.Args = append([]string{ProgramName}, strings.Split(os.Getenv(argsEnv), "\n")...)
	main()
	// A goroutine that main() leaves behind, such as a signal handler that
	// calls Stop() on a clean return, would race the process exit. The real
	// binary lost that race in 10 of 10 runs; the test binary exits faster and
	// mostly wins it. Give such goroutines time to run so a panic is caught.
	time.Sleep(postMainGrace)
}

// masterChild returns a command that runs nfd-master's main() with args, using
// a placeholder kubeconfig. The config file holds config, or does not exist
// when config is empty.
func masterChild(ctx context.Context, t *testing.T, config string, args ...string) *exec.Cmd {
	t.Helper()
	dir := t.TempDir()
	kubeconfig := filepath.Join(dir, "kubeconfig")
	require.NoError(t, os.WriteFile(kubeconfig, []byte(placeholderKubeconfig), 0o600))
	if config != "" {
		require.NoError(t, os.WriteFile(filepath.Join(dir, "nfd-master.conf"), []byte(config), 0o600))
	}

	args = append([]string{
		"-kubeconfig=" + kubeconfig,
		"-config=" + filepath.Join(dir, "nfd-master.conf"),
		"-port=0",
	}, args...)
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestRunMasterMainHelper$")
	cmd.Env = append(os.Environ(), runMainEnv+"=1", argsEnv+"="+strings.Join(args, "\n"))
	return cmd
}

// TestMasterPruneExitsZero is an end-to-end guard of the Helm post-delete
// prune Job's exit status: Run() returns on its own there, and nothing may
// call Stop() after that clean return.
func TestMasterPruneExitsZero(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), pruneTimeout)
	defer cancel()
	out, err := masterChild(ctx, t, "", "-prune", "-no-publish").CombinedOutput()

	require.NoError(t, err, "nfd-master -prune -no-publish did not exit 0\n%s", out)
	require.NotContains(t, string(out), "panic:")
}

// syncBuffer collects the child's output while the test polls it.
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

// TestMasterExitsOnSIGTERMDuringStartup: with the API server unreachable,
// nfd-master waits for its informer caches to sync. A SIGTERM there must end
// the process promptly with exit status 1, as nfd-gc and nfd-topology-updater
// do in their startup waits, instead of hanging until kubelet's SIGKILL.
func TestMasterExitsOnSIGTERMDuringStartup(t *testing.T) {
	tests := []struct {
		name   string
		config string
	}{
		{name: "NodeFeature informer sync"},
		{
			name: "namespace informer sync, with a NodeFeature namespace selector",
			config: "restrictions:\n  nodeFeatureNamespaceSelector:\n    matchLabels:\n" +
				"      kubernetes.io/metadata.name: node-feature-discovery\n",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			out, err := signalMasterDuringStartup(t, tc.config)
			var exitErr *exec.ExitError
			require.True(t, errors.As(err, &exitErr), "want exit status 1 after SIGTERM during startup, got %v\n%s", err, out)
			require.Equal(t, 1, exitErr.ExitCode(), "exit status after SIGTERM during startup\n%s", out)
			require.Contains(t, out, "received signal, stopping")
			require.NotContains(t, out, "panic:")
		})
	}
}

// signalMasterDuringStartup starts nfd-master, sends SIGTERM once it is
// waiting for its informers, and returns its output and Wait() error. It fails
// the test if the process is still running terminateTimeout after the signal.
func signalMasterDuringStartup(t *testing.T, config string) (string, error) {
	t.Helper()
	cmd := masterChild(context.Background(), t, config, "-no-publish")
	out := &syncBuffer{}
	cmd.Stdout = out
	cmd.Stderr = out
	require.NoError(t, cmd.Start(), "starting nfd-master")

	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		if err := <-exited; err != nil {
			t.Logf("nfd-master child exit after cleanup: %v", err)
		}
	})

	deadline := time.Now().Add(startupTimeout)
	for !strings.Contains(out.String(), startupLogLine) {
		select {
		case err := <-exited:
			exited <- err // let Cleanup's receive return
			require.FailNowf(t, "nfd-master exited before starting its informers", "%v\n%s", err, out.String())
		default:
		}
		require.False(t, time.Now().After(deadline), "nfd-master did not log %q within %s\n%s", startupLogLine, startupTimeout, out.String())
		time.Sleep(50 * time.Millisecond)
	}
	time.Sleep(time.Second) // let it reach the informer cache sync wait

	require.NoError(t, cmd.Process.Signal(syscall.SIGTERM), "sending SIGTERM")

	select {
	case err := <-exited:
		exited <- err // let Cleanup's receive return
		return out.String(), err
	case <-time.After(terminateTimeout):
		require.FailNowf(t, "nfd-master still running after SIGTERM", "%s after the signal\n%s", terminateTimeout, out.String())
	}
	return "", nil // unreachable: FailNowf stops the test
}
