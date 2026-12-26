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

package local

import (
	"bytes"
	"io"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"k8s.io/klog/v2"
	"k8s.io/klog/v2/textlogger"

	"sigs.k8s.io/node-feature-discovery/pkg/utils"
	"sigs.k8s.io/node-feature-discovery/source"
)

// setFeatureFilesDir points the source at an empty features.d directory for
// the duration of the test and captures what it logs.
func setFeatureFilesDir(t *testing.T) (string, *bytes.Buffer) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "features.d")
	require.NoError(t, os.Mkdir(dir, 0o755))
	originalDir := featureFilesDir
	featureFilesDir = dir
	t.Cleanup(func() { featureFilesDir = originalDir })

	logs := &bytes.Buffer{}
	state := klog.CaptureState()
	t.Cleanup(state.Restore)
	klog.SetLogger(textlogger.NewLogger(textlogger.NewConfig(textlogger.Output(logs))))
	return dir, logs
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	require.NoError(t, os.WriteFile(path, []byte(content), 0o644))
}

// waitForReader fails the test if the reader does not finish, which means that
// it is blocked on the FIFO.
func waitForReader(t *testing.T, done <-chan struct{}, fifo string) {
	t.Helper()
	select {
	case <-done:
		return
	case <-time.After(5 * time.Second):
	}
	// Opening the other end releases the reader.
	if w, err := os.OpenFile(fifo, os.O_WRONLY|syscall.O_NONBLOCK, 0); err == nil {
		_ = w.Close()
	}
	<-done
	t.Fatal("reading feature files blocked on a FIFO")
}

// Links are followed only if they are relative and stay in features.d.
func TestGetFeaturesFromFiles_Links(t *testing.T) {
	dir, logs := setFeatureFilesDir(t)
	outside := filepath.Join(filepath.Dir(dir), "outside")

	// All files are hidden or outside features.d, so they are only read through a link.
	const configMapDir = "..2026_01_02_03_04_05.000000006"
	require.NoError(t, os.Mkdir(outside, 0o755))
	require.NoError(t, os.Mkdir(filepath.Join(dir, configMapDir), 0o755))
	for _, path := range []string{
		filepath.Join(dir, ".file"),
		filepath.Join(dir, configMapDir, "file"),
		filepath.Join(outside, "file"),
	} {
		writeFile(t, path, "feature=value\n")
	}
	require.NoError(t, os.Symlink(configMapDir, filepath.Join(dir, "..data")))
	require.NoError(t, os.Symlink("../outside", filepath.Join(dir, ".outside")))

	testCases := []struct {
		name     string
		target   string
		wantRead bool
	}{
		{name: "relative to a file inside", target: ".file", wantRead: true},
		{name: "ConfigMap volume", target: "..data/file", wantRead: true},
		{name: "relative to a file outside", target: "../outside/file"},
		{name: "relative through a directory link to the outside", target: ".outside/file"},
		{name: "relative out of the directory and back", target: "../features.d/.file"},
		{name: "absolute to a file outside", target: filepath.Join(outside, "file")},
		{name: "absolute to a file inside", target: filepath.Join(dir, ".file")},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			link := filepath.Join(dir, "link")
			require.NoError(t, os.Symlink(tc.target, link))
			defer os.Remove(link) // nolint: errcheck
			logs.Reset()

			features, labels, err := getFeaturesFromFiles()
			require.NoError(t, err)

			if tc.wantRead {
				assert.Equal(t, map[string]string{"feature": "value"}, features)
				assert.Equal(t, map[string]string{"feature": "value"}, labels)
				assert.Empty(t, logs.String())
			} else {
				assert.Empty(t, features)
				assert.Empty(t, labels)
				assert.Contains(t, logs.String(), `"failed to read file"`)
			}
		})
	}
}

// A refused link counts as one failure and the other files are still read.
func TestGetFeaturesFromFiles_RefusedLinkIsCounted(t *testing.T) {
	dir, _ := setFeatureFilesDir(t)
	writeFile(t, filepath.Join(filepath.Dir(dir), "outside"), "outside=true\n")

	// Files are read in the order of their names: one before and one after the link.
	writeFile(t, filepath.Join(dir, "a"), "first=true\n")
	require.NoError(t, os.Symlink("../outside", filepath.Join(dir, "b")))
	writeFile(t, filepath.Join(dir, "c"), "last=true\n")

	failures := source.FeatureDiscoveryFailures.WithLabelValues(utils.NodeName(), Name, "read_file")
	before := testutil.ToFloat64(failures)

	features, _, err := getFeaturesFromFiles()
	require.NoError(t, err)
	assert.Equal(t, map[string]string{"first": "true", "last": "true"}, features)
	assert.Equal(t, before+1, testutil.ToFloat64(failures))
}

// Anything but a regular file is skipped without an error in the log.
func TestGetFeaturesFromFiles_NotRegular(t *testing.T) {
	dir, logs := setFeatureFilesDir(t)
	writeFile(t, filepath.Join(dir, "file"), "feature=value\n")

	require.NoError(t, os.Mkdir(filepath.Join(dir, "directory"), 0o755))
	require.NoError(t, os.Symlink("directory", filepath.Join(dir, "link-to-directory")))
	fifo := filepath.Join(dir, "fifo")
	require.NoError(t, syscall.Mkfifo(fifo, 0o644))
	require.NoError(t, os.Symlink("fifo", filepath.Join(dir, "link-to-fifo")))
	t.Chdir(dir) // The path of a socket has a low length limit.
	socket, err := net.Listen("unix", "socket")
	require.NoError(t, err)
	defer socket.Close() // nolint: errcheck

	var features map[string]string
	done := make(chan struct{})
	go func() {
		defer close(done)
		features, _, err = getFeaturesFromFiles()
	}()
	waitForReader(t, done, fifo)

	require.NoError(t, err)
	assert.Equal(t, map[string]string{"feature": "value"}, features)
	assert.Empty(t, logs.String())
}

func TestGetFeaturesFromFiles_NoDirectory(t *testing.T) {
	dir, _ := setFeatureFilesDir(t)
	require.NoError(t, os.Remove(dir))

	features, labels, err := getFeaturesFromFiles()
	require.NoError(t, err)
	assert.Empty(t, features)
	assert.Empty(t, labels)
}

func TestGetFeaturesFromFiles_SizeLimit(t *testing.T) {
	dir, logs := setFeatureFilesDir(t)
	for name, size := range map[string]int{"at-limit": 65536, "over-limit": 65537} {
		feature := name + "=true\n"
		writeFile(t, filepath.Join(dir, name), feature+strings.Repeat("#", size-len(feature)))
	}

	features, _, err := getFeaturesFromFiles()
	require.NoError(t, err)
	assert.Equal(t, map[string]string{"at-limit": "true"}, features)
	assert.Contains(t, logs.String(), "file size limit exceeded: 65537 bytes > 65536 bytes")
}

// The size limit holds for a file that grows while it is read.
func TestGetFeaturesFromFiles_GrowingFile(t *testing.T) {
	dir, _ := setFeatureFilesDir(t)
	f, err := os.Create(filepath.Join(dir, "growing"))
	require.NoError(t, err)
	defer f.Close() // nolint: errcheck

	// A single line, so the length of the feature tells how much was read.
	line := bytes.Repeat([]byte("a"), 4*MaxFeatureFileSize)

	// The writer runs a fixed number of times and reuses the inode.
	written := make(chan struct{})
	go func() {
		defer close(written)
		for range 2000 {
			_ = f.Truncate(0)
			_, _ = f.WriteAt(line, 0)
		}
	}()
	defer func() { <-written }()

	for {
		features, _, err := getFeaturesFromFiles()
		require.NoError(t, err)
		for name := range features {
			require.LessOrEqual(t, len(name), MaxFeatureFileSize)
		}
		select {
		case <-written:
			return
		default:
		}
	}
}

// A file that turns into a FIFO after it was listed does not block the reader.
func TestGetFeaturesFromFiles_FileReplacedByFifo(t *testing.T) {
	dir, _ := setFeatureFilesDir(t)
	regular, fifo := filepath.Join(dir, ".regular"), filepath.Join(dir, ".fifo")
	writeFile(t, regular, "feature=value\n")
	require.NoError(t, syscall.Mkfifo(fifo, 0o644))
	file, next := filepath.Join(dir, "file"), filepath.Join(dir, ".next")
	require.NoError(t, os.Link(regular, file))

	// The writer runs a fixed number of times and only links the two inodes above.
	written := make(chan struct{})
	go func() {
		defer close(written)
		for i := range 4000 {
			target := []string{fifo, regular}[i%2]
			if !assert.NoError(t, os.Link(target, next)) || !assert.NoError(t, os.Rename(next, file)) {
				return
			}
		}
	}()

	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			_, _, err := getFeaturesFromFiles()
			assert.NoError(t, err)
			select {
			case <-written:
				return
			default:
			}
		}
	}()
	<-written
	waitForReader(t, done, fifo)
}

func TestGetFileContent(t *testing.T) {
	t.Run("a file that no longer exists", func(t *testing.T) {
		root, err := os.OpenRoot(t.TempDir())
		require.NoError(t, err)
		defer root.Close() // nolint: errcheck

		_, err = getFileContent(root, "missing")
		assert.ErrorIs(t, err, fs.ErrNotExist)
	})

	t.Run("a file that is longer than its reported size", func(t *testing.T) {
		// Files in /proc report the size 0.
		root, err := os.OpenRoot("/proc")
		if err != nil {
			t.Skipf("/proc is not available: %v", err)
		}
		defer root.Close() // nolint: errcheck
		f, err := root.Open("kallsyms")
		if err != nil {
			t.Skipf("/proc/kallsyms is not available: %v", err)
		}
		defer f.Close() // nolint: errcheck
		if _, err := io.CopyN(io.Discard, f, MaxFeatureFileSize+1); err != nil {
			t.Skipf("/proc/kallsyms is too short: %v", err)
		}

		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		lines, err := getFileContent(root, "kallsyms")
		runtime.ReadMemStats(&after)
		assert.EqualError(t, err, "file size limit exceeded: read more than 65536 bytes")
		assert.Empty(t, lines)
		// The read itself stops at the limit, too: the file has several megabytes.
		assert.Less(t, after.TotalAlloc-before.TotalAlloc, uint64(1<<20))
	})
}
