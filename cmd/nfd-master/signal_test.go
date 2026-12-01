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
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

const (
	runMainEnv    = "NFD_MASTER_TEST_RUN_MAIN"
	kubeconfigEnv = "NFD_MASTER_TEST_KUBECONFIG"
	configFileEnv = "NFD_MASTER_TEST_CONFIG"
	pruneTimeout  = 60 * time.Second
	postMainGrace = 500 * time.Millisecond
)

// placeholderKubeconfig points at a closed port. With -prune -no-publish,
// nfd-master builds clients from it but never contacts the API server.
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

// TestRunMasterMainHelper is not a test on its own. TestMasterPruneExitsZero
// re-executes the test binary with only this function selected, so that
// main() runs in a child process whose exit status the parent can read.
func TestRunMasterMainHelper(t *testing.T) {
	if os.Getenv(runMainEnv) != "1" {
		t.Skip("helper process for TestMasterPruneExitsZero")
	}
	os.Args = []string{
		ProgramName,
		"-kubeconfig=" + os.Getenv(kubeconfigEnv),
		"-config=" + os.Getenv(configFileEnv),
		"-prune",
		"-no-publish",
		"-port=0",
	}
	main()
	// A goroutine that main() leaves behind, such as a signal handler that
	// calls Stop() on a clean return, would race the process exit. The real
	// binary lost that race in 10 of 10 runs; the test binary exits faster and
	// mostly wins it. Give such goroutines time to run so a panic is caught.
	time.Sleep(postMainGrace)
}

// TestMasterPruneExitsZero guards the Helm post-delete prune Job: Run() returns
// on its own there, and calling Stop() after that clean return made the
// process panic and exit 2.
func TestMasterPruneExitsZero(t *testing.T) {
	dir := t.TempDir()
	kubeconfig := filepath.Join(dir, "kubeconfig")
	require.NoError(t, os.WriteFile(kubeconfig, []byte(placeholderKubeconfig), 0o600))

	ctx, cancel := context.WithTimeout(context.Background(), pruneTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestRunMasterMainHelper$")
	cmd.Env = append(os.Environ(),
		runMainEnv+"=1",
		kubeconfigEnv+"="+kubeconfig,
		configFileEnv+"="+filepath.Join(dir, "nfd-master.conf"),
	)
	out, err := cmd.CombinedOutput()

	require.NoError(t, err, "nfd-master -prune -no-publish did not exit 0\n%s", out)
	require.NotContains(t, string(out), "panic:")
}
