// Copyright 2026 PolitePixels Limited
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

// This project stands against fascism, authoritarianism, and all forms of
// oppression. We built this to empower people, not to enable those who would
// strip others of their rights and dignity.

package piko

import (
	"context"
	"net/http"
	"piko.sh/piko/internal/daemon/daemon_frontend"

	"piko.sh/piko/internal/profiler"
)

const (
	// ProfilingBasePath is the path, below the profiling server's address, at which the
	// standard pprof index is served when profiling is enabled with WithProfiling.
	ProfilingBasePath = profiler.BasePath + "/debug/pprof/"
)

// EmbeddedServer is the contract a host that runs piko in its own process programs
// against. *SSRServer implements it; a host takes an EmbeddedServer rather than an
// *SSRServer so it depends on the lifecycle, not on piko's internals, and so its tests can
// substitute their own server.
//
// The methods other than Start and Shutdown are safe to call from any goroutine at any
// time, before Start, while it runs and after Shutdown.
type EmbeddedServer interface {
	// Start assembles the server and returns the handler that serves it in-process. See
	// SSRServer.Start.
	//
	// Takes runMode (string) which is RunModeProd, RunModeDev or RunModeDevInterpreted.
	//
	// Returns http.Handler which serves the application in-process.
	// Returns error when the server cannot start.
	Start(ctx context.Context, runMode string) (http.Handler, error)

	// Shutdown refuses new requests, waits for in-flight ones, stops the server, cleans up
	// and frees the process, within ctx's deadline. See SSRServer.Shutdown.
	//
	// Returns error wrapping ErrShutdownIncomplete when ctx ends first.
	Shutdown(ctx context.Context) error

	// ProfilingURL returns the pprof index URL, or empty when profiling is not serving.
	//
	// Returns string which is the URL, or empty.
	ProfilingURL() string

	// ProfilingAddress returns the bound host:port when profiling is available.
	ProfilingAddress() string

	// DiagnosticSnapshot collects a snapshot from the monitoring collectors.
	//
	// Takes request (DiagnosticRequest) which selects the trace and the limit.
	//
	// Returns DiagnosticSnapshot which holds what was collected.
	// Returns error wrapping ErrMonitoringUnavailable when monitoring is not enabled or
	// the server is not built yet.
	DiagnosticSnapshot(ctx context.Context, request DiagnosticRequest) (DiagnosticSnapshot, error)

	// BuildInfo identifies the build the server runs.
	//
	// Returns BuildInfo which names the release and the piko version.
	BuildInfo() BuildInfo
}

// FrameworkAsset identifies the exact bytes served for a framework module.
type FrameworkAsset = daemon_frontend.FrameworkAsset

// BuildInfo identifies what a server runs, so a host can check that the artefacts it
// holds (a native AOT library, a cached bundle) came from the same build.
type BuildInfo struct {
	// Release is the release identifier stamped on the build's variants: the WithReleaseID
	// value when one was given, else the binary's VCS revision, else "unversioned". It is
	// empty until the server's container is built by Start, Setup, Generate, Run or
	// RetireRelease, because WithReleaseID is applied then.
	Release string

	// PikoVersion is the piko framework version the binary was built with (Version).
	PikoVersion string
	// CoreVariant identifies the selected core build after container setup.
	CoreVariant string
	// FrameworkAssets lists the selected built-in modules in stable URL order.
	FrameworkAssets []FrameworkAsset
}

var _ EmbeddedServer = (*SSRServer)(nil)

// BuildInfo identifies the build this server runs.
//
// Returns BuildInfo whose Release is empty until the container is built.
func (s *SSRServer) BuildInfo() BuildInfo {
	info := BuildInfo{Release: "", PikoVersion: Version}
	if container := s.container.Load(); container != nil {
		info.Release = container.BuildRelease()
		info.FrameworkAssets = container.FrameworkAssets().Selected()
		for _, asset := range info.FrameworkAssets {
			if asset.ServedURL == daemon_frontend.CoreServeURL {
				info.CoreVariant = asset.Variant
				break
			}
		}
	}
	return info
}

// ProfilingAddress returns the host:port the profiling server bound to.
//
// Returns string which is empty when profiling is not enabled, the profiling server has
// not started yet (it starts while Start or Run builds the daemon) or it failed to start.
func (s *SSRServer) ProfilingAddress() string {
	container := s.container.Load()
	if container == nil {
		return ""
	}
	return container.GetProfilingAddress()
}

// ProfilingURL returns the URL of the pprof index the profiling server serves, built
// from ProfilingAddress and ProfilingBasePath, so a host never has to know the path.
//
// Returns string which is the URL, or empty when ProfilingAddress is empty.
func (s *SSRServer) ProfilingURL() string {
	address := s.ProfilingAddress()
	if address == "" {
		return ""
	}
	return profilingURLFor(address)
}

// profilingURLFor builds the pprof index URL for a bound profiling address.
//
// Takes address (string) which is the host:port the profiling server bound to.
//
// Returns string which is the pprof index URL.
func profilingURLFor(address string) string {
	return "http://" + address + ProfilingBasePath
}
