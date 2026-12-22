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

package browser

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"piko.sh/piko/wdk/browser/internal/browser_provider_chromedp"
	"piko.sh/piko/wdk/json"
)

const (
	// fixtureServerEnv marks a run of the test binary as the fixture server that
	// the shared harness starts.
	fixtureServerEnv = "WDK_BROWSER_FIXTURE_SERVER"

	// fixtureDirectory holds the pages and scripts the fixture server serves.
	fixtureDirectory = "testdata/fixtures"

	// fixtureReadHeaderTimeout bounds how long the fixture server waits for
	// request headers.
	fixtureReadHeaderTimeout = 10 * time.Second
)

var (
	// sharedHarnessState holds the one harness that every browser test shares,
	// so Chrome and the fixture server start once per test binary.
	sharedHarnessState struct {
		harness   *Harness
		err       error
		outputDir string
		once      sync.Once
	}
)

// sharedHarnessMain runs the tests and then stops the shared harness, before
// goleak looks for leaked goroutines.
type sharedHarnessMain struct {
	m *testing.M
}

// Run runs the tests and stops the shared harness.
//
// Returns int which is the exit code of the test run.
func (s sharedHarnessMain) Run() int {
	defer stopSharedHarness()
	return s.m.Run()
}

// failureRecorder stands in for a test's testing.TB so a test can check the
// failures a Page reports. Fatal calls end the calling goroutine, as they do
// for a real test.
type failureRecorder struct {
	testing.TB

	failures []string

	mu sync.Mutex
}

// Helper does nothing; the recorder reports no file positions.
func (*failureRecorder) Helper() {}

// Errorf records a failure.
//
// Takes format (string) and args (...any) which describe the failure.
func (r *failureRecorder) Errorf(format string, args ...any) {
	r.record(fmt.Sprintf(format, args...))
}

// Error records a failure.
//
// Takes args (...any) which describe the failure.
func (r *failureRecorder) Error(args ...any) {
	r.record(fmt.Sprint(args...))
}

// Fatalf records a failure and ends the calling goroutine.
//
// Takes format (string) and args (...any) which describe the failure.
func (r *failureRecorder) Fatalf(format string, args ...any) {
	r.record(fmt.Sprintf(format, args...))
	runtime.Goexit()
}

// Fatal records a failure and ends the calling goroutine.
//
// Takes args (...any) which describe the failure.
func (r *failureRecorder) Fatal(args ...any) {
	r.record(fmt.Sprint(args...))
	runtime.Goexit()
}

// Logf drops log output so expected failures stay out of the test log.
func (*failureRecorder) Logf(string, ...any) {}

// record stores one failure message.
//
// Takes message (string) which is the failure text.
func (r *failureRecorder) record(message string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.failures = append(r.failures, message)
}

// messages returns a copy of the recorded failures.
//
// Returns []string which holds the failures in the order they were reported.
func (r *failureRecorder) messages() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.failures...)
}

// stepRecorder is an InteractiveRunner that records the steps a Page
// reports and never pauses.
type stepRecorder struct {
	events []string

	mu sync.Mutex
}

// Start records the test name.
//
// Takes testName (string) which names the test.
//
// Returns error which is always nil.
func (r *stepRecorder) Start(testName string) error {
	r.add("start " + testName)
	return nil
}

// BeforeStep records that a step began.
//
// Takes action (string) and detail (string) which describe the step.
func (r *stepRecorder) BeforeStep(action, detail string) {
	r.add(fmt.Sprintf("before %s %s", action, detail))
}

// AfterStep records that a step ended and whether it failed.
//
// Takes action (string) and detail (string) which describe the step.
// Takes failed (bool) which is true when the step failed.
func (r *stepRecorder) AfterStep(action, detail string, failed bool, _ time.Duration) {
	r.add(fmt.Sprintf("after %s %s failed=%v", action, detail, failed))
}

// WaitForContinue returns at once.
func (r *stepRecorder) WaitForContinue() {
	r.add("wait")
}

// Close records that the runner closed.
func (r *stepRecorder) Close() {
	r.add("close")
}

// add stores one event.
//
// Takes event (string) which describes what happened.
func (r *stepRecorder) add(event string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.events = append(r.events, event)
}

// recorded returns a copy of the recorded events.
//
// Returns []string which holds the events in order.
func (r *stepRecorder) recorded() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.events...)
}

// sharedHarness returns the harness every browser test shares, starting it on
// first use. The test is skipped when Chrome cannot be launched.
//
// Takes t (*testing.T) which is the calling test.
//
// Returns *Harness which is set up and serves the fixture pages.
func sharedHarness(t *testing.T) *Harness {
	t.Helper()

	if testing.Short() {
		t.Skip("skipping browser test in short mode")
	}

	sharedHarnessState.once.Do(startSharedHarness)
	if sharedHarnessState.err != nil {
		if errors.Is(sharedHarnessState.err, errBrowserStart) {
			t.Skipf("no browser available: %v", sharedHarnessState.err)
		}
		require.NoError(t, sharedHarnessState.err, "starting the shared harness")
	}

	globalMu.Lock()
	globalHarness = sharedHarnessState.harness
	globalMu.Unlock()

	return sharedHarnessState.harness
}

// newTestPage opens a page on the shared harness and closes it when the test
// ends.
//
// Takes t (*testing.T) which is the calling test.
//
// Returns *Page which is ready to navigate to the fixture pages.
func newTestPage(t *testing.T) *Page {
	t.Helper()

	sharedHarness(t)
	page := New(t)
	t.Cleanup(page.Close)
	return page
}

// recordFailures runs action with a recorder in place of a testing.TB and
// returns the failures it reported. The action runs on its own goroutine so a
// Fatal call ends only that goroutine.
//
// Takes t (*testing.T) which is the calling test.
// Takes action (func(testing.TB)) which reports through the recorder.
//
// Returns []string which holds the reported failures.
func recordFailures(t *testing.T, action func(tb testing.TB)) []string {
	t.Helper()

	recorder := &failureRecorder{TB: t, failures: nil, mu: sync.Mutex{}}
	done := make(chan struct{})
	go func() {
		defer close(done)
		action(recorder)
	}()
	<-done

	return recorder.messages()
}

// captureFailures runs action with the page's testing.TB replaced by a
// recorder and returns the failures it reported.
//
// Takes t (*testing.T) which is the calling test.
// Takes page (*Page) which reports the failures.
// Takes action (func()) which uses the page.
//
// Returns []string which holds the reported failures.
func captureFailures(t *testing.T, page *Page, action func()) []string {
	t.Helper()

	original := page.t
	defer func() { page.t = original }()

	return recordFailures(t, func(tb testing.TB) {
		page.t = tb
		action()
	})
}

// requireFailure checks that action reports exactly one failure that contains
// want.
//
// Takes t (*testing.T) which is the calling test.
// Takes page (*Page) which reports the failure.
// Takes want (string) which the failure must contain.
// Takes action (func()) which uses the page.
func requireFailure(t *testing.T, page *Page, want string, action func()) {
	t.Helper()

	failures := captureFailures(t, page, action)
	require.Len(t, failures, 1, "want one failure containing %q", want)
	require.Contains(t, failures[0], want)
}

// requireNoFailure checks that action reports no failure.
//
// Takes t (*testing.T) which is the calling test.
// Takes page (*Page) which would report a failure.
// Takes action (func()) which uses the page.
func requireNoFailure(t *testing.T, page *Page, action func()) {
	t.Helper()

	require.Empty(t, captureFailures(t, page, action))
}

// closedTestPage returns a page whose browser tab has been closed, so every
// browser action on it fails at once.
//
// Takes t (*testing.T) which is the calling test.
//
// Returns *Page which has no live tab.
func closedTestPage(t *testing.T) *Page {
	t.Helper()

	page := newTestPage(t)
	require.NoError(t, page.incognitoPage.Close())
	return page
}

// startSharedHarness starts the shared harness. The fixture server is this test
// binary run again with fixtureServerEnv set.
func startSharedHarness() {
	executable, err := os.Executable()
	if err != nil {
		sharedHarnessState.err = fmt.Errorf("finding the test binary: %w", err)
		return
	}

	outputDir, err := os.MkdirTemp("", "wdk-browser-output-*")
	if err != nil {
		sharedHarnessState.err = fmt.Errorf("creating the output directory: %w", err)
		return
	}
	sharedHarnessState.outputDir = outputDir

	harness := NewHarness(
		WithProjectDir(fixtureDirectory),
		WithOutputDir(outputDir),
		WithSkipBuild(true),
		WithHeadless(true),
		WithServerCommand(executable),
		WithEnv(fixtureServerEnv, "1"),
		WithServerReadyTimeout(time.Minute),
	)
	sharedHarnessState.harness = harness
	sharedHarnessState.err = harness.Setup()
}

// stopSharedHarness stops the shared harness if it was started.
func stopSharedHarness() {
	if sharedHarnessState.harness != nil {
		sharedHarnessState.harness.Cleanup()
	}
	if sharedHarnessState.outputDir != "" {
		_ = os.RemoveAll(sharedHarnessState.outputDir)
	}
}

// runFixtureServer serves the fixture directory on the port in PIKO_PORT until
// the process is killed.
//
// Returns int which is the process exit code.
func runFixtureServer() int {
	listener, err := net.Listen("tcp", net.JoinHostPort("localhost", os.Getenv("PIKO_PORT")))
	if err != nil {
		_, _ = fmt.Fprintf(os.Stderr, "fixture server: %v\n", err)
		return 1
	}

	server := &http.Server{
		Handler:           staticFixtureHandler(),
		ReadHeaderTimeout: fixtureReadHeaderTimeout,
	}
	if err := server.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
		_, _ = fmt.Fprintf(os.Stderr, "fixture server: %v\n", err)
		return 1
	}
	return 0
}

// staticFixtureHandler serves the static fixtures and the few dynamic endpoints the
// browser tests use.
//
// Returns http.Handler which serves the fixtures from the working directory.
func staticFixtureHandler() http.Handler {
	mux := http.NewServeMux()
	mux.Handle("/", http.FileServer(http.Dir(".")))
	mux.HandleFunc(browser_provider_chromedp.PikoFrameworkURL, func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Content-Type", "text/javascript")
		http.ServeFile(writer, request, "piko_framework_stub.js")
	})
	mux.HandleFunc("/api/data", func(writer http.ResponseWriter, _ *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		_, _ = writer.Write([]byte(`{"source":"server"}`))
	})
	mux.HandleFunc("/api/headers", func(writer http.ResponseWriter, request *http.Request) {
		headers := make(map[string]string, len(request.Header))
		for name := range request.Header {
			headers[strings.ToLower(name)] = request.Header.Get(name)
		}
		body, err := json.Marshal(headers)
		if err != nil {
			http.Error(writer, err.Error(), http.StatusInternalServerError)
			return
		}
		writer.Header().Set("Content-Type", "application/json")
		_, _ = writer.Write(body)
	})
	mux.HandleFunc("/download.txt", func(writer http.ResponseWriter, _ *http.Request) {
		writer.Header().Set("Content-Type", "text/plain")
		writer.Header().Set("Content-Disposition", `attachment; filename="download.txt"`)
		_, _ = writer.Write([]byte("downloaded content"))
	})
	return mux
}
