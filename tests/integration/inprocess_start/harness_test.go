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
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"piko.sh/goastutil"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/caller"
	"piko.sh/piko/internal/collection/collection_domain"
	"piko.sh/piko/internal/compiler/compiler_domain"
	"piko.sh/piko/internal/config/config_domain"
	"piko.sh/piko/internal/daemon/daemon_dto"
	"piko.sh/piko/internal/generator/generator_helpers"
	"piko.sh/piko/internal/i18n/i18n_domain"
	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/piko/internal/render/render_domain"
	"piko.sh/piko/internal/shutdown"
	"piko.sh/piko/wdk/json"
	"piko.sh/piko/wdk/logger"
)

const (
	// fixtureBuildBudget bounds one go list or go build of a fixture command.
	fixtureBuildBudget = 10 * time.Minute

	// fixtureRunBudget bounds one run of a built fixture command.
	fixtureRunBudget = 3 * time.Minute

	// fixtureWaitDelay is how long Wait waits for the output pipes to close after a
	// fixture process has been killed.
	fixtureWaitDelay = 10 * time.Second

	// pikoReplacePrefix starts the go.mod line that points piko at this checkout.
	pikoReplacePrefix = "replace piko.sh/piko => "
)

var (
	// errFixtureBudget is the cause when a fixture command runs out of time.
	errFixtureBudget = errors.New("fixture command exceeded its time budget")
)

// carrierObservation is what application middleware saw of the per-request carrier.
type carrierObservation struct {
	present         bool
	otelExtracted   bool
	developmentMode bool
}

// observeCarrier returns application middleware that reports, on the returned channel,
// the carrier a request for path carries, and then passes the request on.
//
// It is middleware rather than a route because a dev-i daemon rebuilds its application
// router when it reloads routes, carrying over only the middleware of SSRServer.AppRouter
// (RouterManager.buildReloadedAppRouter), so a route registered on AppRouter before Start
// is never served. The send never blocks: an observation nobody takes is dropped.
func observeCarrier(path string) (func(http.Handler) http.Handler, <-chan carrierObservation) {
	seen := make(chan carrierObservation, 1)
	middleware := func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == path {
				select {
				case seen <- carrierFrom(r):
				default:
				}
			}
			next.ServeHTTP(w, r)
		})
	}
	return middleware, seen
}

// carrierFrom reads the per-request carrier on r.
func carrierFrom(r *http.Request) carrierObservation {
	pctx := daemon_dto.PikoRequestCtxFromContext(r.Context())
	if pctx == nil {
		return carrierObservation{}
	}
	return carrierObservation{
		present:         true,
		otelExtracted:   pctx.OtelExtracted,
		developmentMode: pctx.DevelopmentMode,
	}
}

// takeObservation returns what the observing middleware recorded while serving the
// request that has just returned, and fails the test at once when it never ran.
// ServeHTTP is synchronous, so there is nothing to wait for.
func takeObservation(t *testing.T, seen <-chan carrierObservation, via string) carrierObservation {
	t.Helper()

	select {
	case observed := <-seen:
		return observed
	default:
		require.FailNow(t, "the observing middleware did not run", "request served via %s", via)
		return carrierObservation{}
	}
}

// serve sends one GET request for path through handler and returns the recorded response
// and its body.
func serve(t *testing.T, handler http.Handler, path string) (*http.Response, string) {
	t.Helper()

	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, path, nil))

	response := recorder.Result()
	t.Cleanup(func() { _ = response.Body.Close() })

	body, err := io.ReadAll(response.Body)
	require.NoError(t, err, "reading the response body for %s", path)
	return response, string(body)
}

// fixtureSrc returns the absolute path of a fixture's src directory under testdata.
func fixtureSrc(t *testing.T, fixture string) string {
	t.Helper()

	srcDir, err := filepath.Abs(filepath.Join("testdata", fixture, "src"))
	require.NoError(t, err)
	return srcDir
}

// copyFixture copies a fixture's src directory into a fresh temporary directory, so a
// run never writes into testdata, and rewrites the go.mod replace of piko to an absolute
// path, since the relative one points from testdata to the piko checkout. It skips the
// generated dist directory and the .piko working directory.
//
// Returns the original src directory, for messages, and the copy.
func copyFixture(t *testing.T, fixture string) (originalDir string, copyDir string) {
	t.Helper()

	originalDir = fixtureSrc(t, fixture)
	copyDir = filepath.Join(t.TempDir(), "src")

	err := filepath.WalkDir(originalDir, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		relative, err := filepath.Rel(originalDir, path)
		if err != nil {
			return err
		}
		if entry.IsDir() {
			if relative == "dist" || relative == ".piko" {
				return filepath.SkipDir
			}
			return os.MkdirAll(filepath.Join(copyDir, relative), 0o750)
		}
		if !entry.Type().IsRegular() {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(copyDir, relative), data, 0o600)
	})
	require.NoError(t, err, "copying the %s fixture", fixture)

	rewritePikoReplace(t, originalDir, copyDir)
	return originalDir, copyDir
}

// rewritePikoReplace makes the piko replace in copyDir's go.mod absolute, resolving its
// relative target from originalDir.
func rewritePikoReplace(t *testing.T, originalDir string, copyDir string) {
	t.Helper()

	goModPath := filepath.Join(copyDir, "go.mod")
	data, err := os.ReadFile(goModPath)
	require.NoError(t, err)

	lines := strings.Split(string(data), "\n")
	rewritten := 0
	for index, line := range lines {
		target, found := strings.CutPrefix(strings.TrimSpace(line), pikoReplacePrefix)
		if !found {
			continue
		}
		target = strings.TrimSpace(target)
		if !filepath.IsAbs(target) {
			target = filepath.Join(originalDir, target)
		}
		lines[index] = pikoReplacePrefix + filepath.Clean(target)
		rewritten++
	}
	require.Equal(t, 1, rewritten, "the fixture go.mod must hold exactly one %q line", pikoReplacePrefix)
	require.NoError(t, os.WriteFile(goModPath, []byte(strings.Join(lines, "\n")), 0o600))
}

// checkFixtureModule fails the test when the fixture module in dir cannot list pattern
// without changing its go.mod or go.sum, which means the fixture's module files are out
// of date. originalDir names the testdata directory to tidy.
func checkFixtureModule(t *testing.T, originalDir string, dir string, pattern string) {
	t.Helper()

	output, err := runFixtureCommand(t, dir, fixtureBuildBudget, "go", "list", "-mod=readonly", pattern)
	if err != nil {
		require.FailNow(t, fmt.Sprintf("fixture go.mod out of date: run GOWORK=off go mod tidy in %s", originalDir),
			"go list %s failed: %v\n%s", pattern, err, output)
	}
}

// buildFixtureCommand builds the main package at pattern in the fixture module in dir,
// after checking the module is tidy, and returns the path of the binary.
func buildFixtureCommand(t *testing.T, originalDir string, dir string, pattern string) string {
	t.Helper()

	checkFixtureModule(t, originalDir, dir, pattern)

	binary := filepath.Join(t.TempDir(), filepath.Base(pattern))
	output, err := runFixtureCommand(t, dir, fixtureBuildBudget, "go", "build", "-o", binary, pattern)
	require.NoError(t, err, "go build %s in %s failed:\n%s", pattern, dir, output)
	return binary
}

// runFixtureBinary runs binary in dir, fails the test with its output when it does not
// exit 0, and otherwise returns that output (its standard output and error, where piko
// logs).
func runFixtureBinary(t *testing.T, dir string, binary string, args ...string) string {
	t.Helper()

	output, err := runFixtureCommand(t, dir, fixtureRunBudget, binary, args...)
	require.NoError(t, err, "%s %v in %s failed:\n%s", filepath.Base(binary), args, dir, output)
	return output
}

// runFixtureCommand runs name in dir with GOWORK=off, so a go command uses the fixture's
// own go.mod and replace rather than piko's workspace, and with VCS stamping off, since
// the copied fixture is not a checkout and a stray repository above the temporary
// directory would otherwise break every package load, the generator's included. The
// command, and every process it starts, is killed when budget runs out or the test ends.
//
// Returns the combined standard output and error, and the error from running it.
func runFixtureCommand(t *testing.T, dir string, budget time.Duration, name string, args ...string) (string, error) {
	t.Helper()

	ctx, cancel := context.WithTimeoutCause(t.Context(), budget,
		fmt.Errorf("%w: %s %v ran for longer than %s", errFixtureBudget, name, args, budget))
	defer cancel()

	command := exec.CommandContext(ctx, name, args...)
	command.Dir = dir
	command.Env = append(os.Environ(), "GOWORK=off",
		"GOFLAGS="+strings.TrimSpace(os.Getenv("GOFLAGS")+" -buildvcs=false"))
	command.WaitDelay = fixtureWaitDelay
	killProcessGroupOnCancel(command)

	output, err := command.CombinedOutput()
	if ctxErr := context.Cause(ctx); ctxErr != nil && err != nil {
		err = errors.Join(err, ctxErr)
	}
	return string(output), err
}

// removeTypeCache deletes the fixture's cached type data, so any project build the probe
// makes is a cold one. A production server must make none, since it serves the generated
// manifest, and a cold build runs long enough that the teardown would log a failed
// cleanup for it.
func removeTypeCache(t *testing.T, srcDir string) {
	t.Helper()

	require.NoError(t, os.RemoveAll(filepath.Join(srcDir, ".piko", "cache", "types")))
}

// probeResponse mirrors the probe command's record of one response.
type probeResponse struct {
	ETag         string `json:"etag"`
	CacheControl string `json:"cacheControl"`
	ContentType  string `json:"contentType"`
	Status       int    `json:"status"`
	BodyBytes    int    `json:"bodyBytes"`
	HasCSRFToken bool   `json:"hasCSRFToken"`
}

// probeReport mirrors the JSON report the probe command writes.
type probeReport struct {
	StartError       string        `json:"startError"`
	StopError        string        `json:"stopError"`
	SecondStartError string        `json:"secondStartError"`
	OpenProjectFiles []string      `json:"openProjectFiles"`
	Leaks            string        `json:"leaks"`
	HealthAddress    string        `json:"healthAddress"`
	HTTPAddress      string        `json:"httpAddress"`
	BoundAfterStart  []string      `json:"boundAfterStart"`
	BoundAfterClose  []string      `json:"boundAfterClose"`
	Index            probeResponse `json:"index"`
	Framework        probeResponse `json:"framework"`
	Theme            probeResponse `json:"theme"`
	ShutdownError    string        `json:"shutdownError"`
	NextStartError   string        `json:"nextStartError"`
	NextShutdownErr  string        `json:"nextShutdownError"`
	AfterShutdown    probeResponse `json:"afterShutdown"`
	StartCancelled   bool          `json:"startCancelled"`
	HandlerReturned  bool          `json:"handlerReturned"`
}

// readProbeReport decodes the probe command's report at path.
func readProbeReport(t *testing.T, path string) probeReport {
	t.Helper()

	data, err := os.ReadFile(path)
	require.NoError(t, err, "the probe must write its report")

	var report probeReport
	require.NoError(t, json.Unmarshal(data, &report), "decoding the probe report:\n%s", string(data))
	return report
}

// resetGlobalStateForTestIsolation clears piko's process-wide state before an in-process
// server is built, as the cache_rendering harness does.
func resetGlobalStateForTestIsolation() {
	shutdown.Reset()
	logger.ResetLogger()

	config_domain.ResetGlobalFlagCoordinator()
	config_domain.ResetGlobalResolverRegistry()
	config_domain.ResetDotEnvCache()
	config_domain.ResetSecretManager()

	ast_domain.ClearExpressionCache()
	ast_domain.ResetAllPools()

	compiler_domain.ClearIdentifierRegistry()
	compiler_domain.ClearBindingRegistry()
	compiler_domain.ClearLocRefRegistry()

	collection_domain.ResetStaticCollectionRegistry()
	collection_domain.ResetRuntimeProviderRegistry()
	collection_domain.ResetHybridRegistry()

	goastutil.ResetDynamicCaches()
	ast_domain.ClearSelectorCache()
	i18n_domain.ClearExpressionCache()
	generator_helpers.ClearModulePathCaches()
	render_domain.ClearHTMLLinksCache()
	caller.ResetFrameCache()
	logger_domain.ResetCallerCache()
}
