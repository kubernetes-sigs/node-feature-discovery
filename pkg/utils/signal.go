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
	"os"
	"os/signal"
	"syscall"

	"k8s.io/klog/v2"
)

// RunWithSignals calls run and returns its error unchanged. If SIGTERM or
// SIGINT arrives while run is executing, stop is called once so that run can
// return through its normal shutdown path; kubelet stops a container with
// SIGTERM. stop is never called when run returns on its own. When a signal and
// run's return happen together, stop may be called after run has returned,
// and RunWithSignals waits for stop to finish before it returns.
func RunWithSignals(run func() error, stop func()) error {
	sigs := make(chan os.Signal, 1)
	signal.Notify(sigs, syscall.SIGTERM, syscall.SIGINT)
	defer signal.Stop(sigs)

	runDone := make(chan struct{})
	handlerDone := make(chan struct{})
	go func() {
		defer close(handlerDone)
		select {
		case sig := <-sigs:
			klog.InfoS("received signal, stopping", "signal", sig.String())
			stop()
		case <-runDone:
		}
	}()

	err := run()
	close(runDone)
	<-handlerDone
	return err
}
