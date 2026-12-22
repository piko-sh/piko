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

//go:build integration

package inprocess_start_test

import (
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/piko"
	"piko.sh/piko/wdk/interp/interp_provider_pipit"
)

const (
	// frameworkCacheControl is the Cache-Control piko sends for a framework bundle, which
	// keeps a fixed URL while its bytes change, so the browser must always revalidate.
	frameworkCacheControl = "public, no-cache"

	// cleanupFailure is what piko's shutdown manager logs when a cleanup function returns
	// an error or runs out of time.
	cleanupFailure = "Cleanup function failed"
)

// TestStart_DevInterpreted is lane A: Start in dev-i mode inside the test process, with
// the base directory given only by WithBaseDir.
func TestStart_DevInterpreted(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping in-process Start integration test in short mode")
	}

	resetGlobalStateForTestIsolation()

	// The copy lives under the system temporary directory, which may sit inside an
	// unrelated repository; VCS stamping there would fail the interpreter's package load.
	t.Setenv("GOFLAGS", "-buildvcs=false")
	_, srcDir := copyFixture(t, "devi_minimal")
	server := piko.New(
		piko.WithBaseDir(srcDir),
		piko.WithShutdownDrainDelay(0),
	)
	server.WithInterpreterProvider(interp_provider_pipit.NewProvider())

	observe, seen := observeCarrier("/")
	server.AppRouter.Use(observe)

	handler, err := server.Start(t.Context(), piko.RunModeDevInterpreted)
	t.Cleanup(func() {
		_ = server.Stop()
		server.Close()
	})
	require.NoError(t, err, "Start must bring a dev-i server up in-process")
	require.NotNil(t, handler)

	pageResponse, page := serve(t, handler, "/")
	require.Equal(t, http.StatusOK, pageResponse.StatusCode, "the fixture page must render in-process")
	assert.Contains(t, page, `name="csrf-token"`, "the page must carry its CSRF token meta tag")
	wrapped := takeObservation(t, seen, "the handler Start returned")
	assert.True(t, wrapped.present, "the handler Start returns must attach the carrier")
	assert.True(t, wrapped.otelExtracted, "the handler Start returns must extract the trace context")
	assert.True(t, wrapped.developmentMode, "a dev-i carrier must report development mode")

	serve(t, server.GetHandler(), "/")
	raw := takeObservation(t, seen, "GetHandler")
	assert.False(t, raw.otelExtracted, "GetHandler stays the raw router, which is why embedders must not use it")

	secondHandler, secondErr := server.Start(t.Context(), piko.RunModeDevInterpreted)
	require.ErrorIs(t, secondErr, piko.ErrServerAlreadyStarted, "a second Start must be refused")
	assert.Nil(t, secondHandler)

	require.NoError(t, server.Stop(), "Stop must shut the in-process daemon down cleanly")
}

// TestStart_ProdSubprocess is lane B: a production application generated and then started
// in its own process (the one-server-per-process rule), built with GOWORK=off from the
// fixture's own go.mod, which replaces piko with this checkout. Each subtest runs the probe
// in a fresh process.
func TestStart_ProdSubprocess(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping in-process Start integration test in short mode")
	}

	originalDir, srcDir := copyFixture(t, "prod_minimal")
	generator := buildFixtureCommand(t, originalDir, srcDir, "./cmd/generator")
	runFixtureBinary(t, srcDir, generator, piko.GenerateModeAll)
	// Local components enable the runtime compiler and its project-scoped CSS reader.
	require.NoError(t, os.MkdirAll(filepath.Join(srcDir, "components"), 0o750))
	probe := buildFixtureCommand(t, originalDir, srcDir, "./cmd/probe")

	t.Run("serves after the initial tasks", func(t *testing.T) {
		reportPath := filepath.Join(t.TempDir(), "probe.json")
		removeTypeCache(t, srcDir)
		output := runFixtureBinary(t, srcDir, probe, "-out", reportPath)

		report := readProbeReport(t, reportPath)
		require.Empty(t, report.StartError, "Start must succeed on a generated production app")

		assert.Equal(t, http.StatusOK, report.Theme.Status,
			"/theme.css must be served on the first request: Start waits for the initial tasks")
		assert.Positive(t, report.Theme.BodyBytes, "/theme.css must have a body")

		assert.Equal(t, http.StatusOK, report.Index.Status, "the index page must render")
		assert.True(t, report.Index.HasCSRFToken, "the index page must carry its CSRF token meta tag")

		assert.Equal(t, http.StatusOK, report.Framework.Status, "the framework bundle must be served")
		assert.NotEmpty(t, report.Framework.ETag, "the framework bundle must carry an ETag")
		assert.Equal(t, frameworkCacheControl, report.Framework.CacheControl)

		assert.Empty(t, report.StopError, "Stop must shut the in-process daemon down cleanly")
		assert.NotContains(t, output, cleanupFailure, "Close must stop every service without a failed cleanup")
		assert.Contains(t, report.SecondStartError, "server closed", "a Start after Close must be refused")

		// The HTTP server and the health adapter are built, each given a port the probe
		// found free, but an in-process Start starts no listener: the probe can bind both
		// ports itself while the server is up and after Close, and Stop, which shuts the
		// health adapter down, returns no error and runs no failed cleanup (above).
		require.NotEmpty(t, report.HTTPAddress, "the probe must record the HTTP server's address")
		require.NotEmpty(t, report.HealthAddress, "the probe must record the health probe's address")
		assert.Empty(t, report.BoundAfterStart,
			"an in-process Start must not listen on any port; each entry holds the bind error, "+
				"which can also mean another process took the port after the probe found it free")
		assert.Empty(t, report.BoundAfterClose, "nothing may listen on the server's ports after Close")
		assert.Empty(t, report.Leaks, "Close must release every goroutine the serving server started")
	})

	// The path a host takes when it is interrupted during startup: a lifecycle component
	// ends the context while Start runs, Start sees it at its next step, stops whatever it
	// has built and returns an error wrapping the context's cause, and Close alone
	// releases the rest.
	t.Run("a context ending during startup stops Start and Close releases the rest", func(t *testing.T) {
		reportPath := filepath.Join(t.TempDir(), "probe.json")
		removeTypeCache(t, srcDir)
		output := runFixtureBinary(t, srcDir, probe, "-cancel-start", "-out", reportPath)

		report := readProbeReport(t, reportPath)
		require.NotEmpty(t, report.StartError, "Start with a context that ends during startup must fail")
		assert.True(t, report.StartCancelled,
			"the error must wrap the cause the context was ended with: %s", report.StartError)
		assert.False(t, report.HandlerReturned, "a failed Start returns no handler")

		assert.NotContains(t, output, cleanupFailure, "Close must stop every service without a failed cleanup")
		assert.Empty(t, report.Leaks, "Close alone must release every goroutine the server started")
		assert.Contains(t, report.SecondStartError, "server closed", "a Start after Close must be refused")
	})

	// The teardown a host should use: Shutdown refuses later requests with 503, stops
	// and cleans everything up within its deadline, and frees the process so a second
	// server can start in it.
	t.Run("Shutdown gates requests, releases everything and frees the process", func(t *testing.T) {
		reportPath := filepath.Join(t.TempDir(), "probe.json")
		removeTypeCache(t, srcDir)
		output := runFixtureBinary(t, srcDir, probe, "-shutdown", "-out", reportPath)

		report := readProbeReport(t, reportPath)
		require.Empty(t, report.StartError, "Start must succeed on a generated production app")
		assert.Equal(t, http.StatusOK, report.Index.Status, "the index page must render")
		assert.Empty(t, report.ShutdownError, "Shutdown must complete within its deadline")
		assert.Equal(t, http.StatusServiceUnavailable, report.AfterShutdown.Status,
			"the handler must refuse requests once Shutdown has begun")
		assert.Contains(t, report.SecondStartError, "server closed", "a Start after Shutdown must be refused")
		assert.Empty(t, report.NextStartError, "Shutdown must free the process for a new server")
		assert.Empty(t, report.NextShutdownErr)
		assert.NotContains(t, output, cleanupFailure, "Shutdown must stop every service without a failed cleanup")
		assert.Empty(t, report.Leaks, "Shutdown must release every goroutine both servers started")
		assert.Empty(t, report.OpenProjectFiles, "Shutdown must release the project directory handles for both servers")
	})
}
