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

package utils

import (
	"errors"
	"os"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// The tests below send real signals to this test process. They are not
// parallel: signals are process-wide.

func TestRunWithSignals(t *testing.T) {
	errRun := errors.New("run failed")
	tests := []struct {
		name      string
		signal    syscall.Signal // 0: no signal sent
		runErr    error
		wantStops int32
	}{
		{name: "clean return does not call stop", wantStops: 0},
		{name: "run error is returned unchanged and stop is not called", runErr: errRun, wantStops: 0},
		{name: "SIGTERM mid-run calls stop once", signal: syscall.SIGTERM, wantStops: 1},
		{name: "SIGINT mid-run calls stop once", signal: syscall.SIGINT, wantStops: 1},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var stops atomic.Int32
			stopped := make(chan struct{})
			stop := func() {
				if stops.Add(1) == 1 {
					close(stopped)
				}
			}
			run := func() error {
				if tc.signal != 0 {
					require.NoError(t, syscall.Kill(os.Getpid(), tc.signal))
					select {
					case <-stopped:
					case <-time.After(10 * time.Second):
						return errors.New("stop not called within 10s of the signal")
					}
				}
				return tc.runErr
			}
			err := RunWithSignals(run, stop)
			if tc.runErr != nil {
				require.ErrorIs(t, err, tc.runErr)
			} else {
				require.NoError(t, err)
			}
			require.Equal(t, tc.wantStops, stops.Load())
		})
	}
}

func TestRunWithSignalsWaitsForStop(t *testing.T) {
	stopStarted := make(chan struct{})
	var stopFinished atomic.Bool
	stop := func() {
		close(stopStarted)
		time.Sleep(200 * time.Millisecond)
		stopFinished.Store(true)
	}
	run := func() error {
		require.NoError(t, syscall.Kill(os.Getpid(), syscall.SIGTERM))
		select {
		case <-stopStarted: // return while stop is still running
		case <-time.After(10 * time.Second):
			return errors.New("stop not called within 10s of the signal")
		}
		return nil
	}
	require.NoError(t, RunWithSignals(run, stop))
	require.True(t, stopFinished.Load(), "RunWithSignals returned before stop finished")
}
