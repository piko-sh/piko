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
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/safedisk"
)

func TestDefaultServerCommand(t *testing.T) {
	t.Run("scaffolded project runs cmd/main", func(t *testing.T) {
		dir := t.TempDir()
		require.NoError(t, os.MkdirAll(filepath.Join(dir, "cmd", "main"), 0o750))
		assert.Equal(t, []string{"go", "run", "./cmd/main"}, defaultServerCommand(dir))
	})

	t.Run("empty project defaults to cmd/main", func(t *testing.T) {
		assert.Equal(t, []string{"go", "run", "./cmd/main"}, defaultServerCommand(t.TempDir()))
	})

	t.Run("project with only cmd/server", func(t *testing.T) {
		dir := t.TempDir()
		require.NoError(t, os.MkdirAll(filepath.Join(dir, "cmd", "server"), 0o750))
		assert.Equal(t, []string{"go", "run", "./cmd/server"}, defaultServerCommand(dir))
	})

	t.Run("prebuilt server binary wins", func(t *testing.T) {
		dir := t.TempDir()
		require.NoError(t, os.MkdirAll(filepath.Join(dir, "cmd", "main"), 0o750))
		binary := filepath.Join(dir, "server")
		require.NoError(t, os.WriteFile(binary, []byte("#!/bin/sh\n"), 0o600))
		assert.Equal(t, []string{binary}, defaultServerCommand(dir))
	})
}

func TestHarnessBeforeSetup(t *testing.T) {
	harness := NewHarness(WithInteractive(true))
	t.Cleanup(harness.Cleanup)
	assert.Same(t, harness, getGlobalHarness())
	assert.True(t, harness.IsInteractive())
	assert.Empty(t, harness.ServerURL())

	_, err := harness.NewSession()
	require.ErrorContains(t, err, "harness not set up")
	_, err = harness.newPage(t)
	require.ErrorContains(t, err, "harness not set up")

	harness.Cleanup()
	assert.Nil(t, getGlobalHarness())
}

func TestHarnessSetupReportsMissingServerCommand(t *testing.T) {
	harness := NewHarness(
		WithProjectDir(t.TempDir()),
		WithSkipBuild(true),
		WithPort(1),
		WithServerCommand("wdk-browser-no-such-server-command"),
	)
	t.Cleanup(harness.Cleanup)
	err := harness.Setup()
	require.ErrorContains(t, err, `command "wdk-browser-no-such-server-command" not found`)
	assert.Equal(t, "http://localhost:1", harness.ServerURL())
	require.ErrorIs(t, harness.Setup(), err, "a failed setup is not retried")

	temporary := harness.tempDir
	require.DirExists(t, temporary)
	harness.Cleanup()
	assert.NoDirExists(t, temporary)
}

func TestHarnessSetupReportsBuildFailure(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses a shell script in place of the go command")
	}
	tools := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(tools, "go"), []byte("#!/bin/sh\nexit 3\n"), 0o700))
	t.Setenv("PATH", tools)

	harness := NewHarness(WithProjectDir(t.TempDir()))
	t.Cleanup(harness.Cleanup)
	require.ErrorContains(t, harness.Setup(), "piko generate failed")
}

func TestOutputTail_KeepsTheMostRecentBytes(t *testing.T) {
	testCases := []struct {
		name       string
		writes     []string
		wantReport []string
		limit      int
	}{
		{name: "nothing written", limit: 8, wantReport: []string{"(no output)"}},
		{name: "under the limit", writes: []string{"abc", "def"}, limit: 8, wantReport: []string{"abcdef"}},
		{
			name: "over the limit keeps the tail and says what it dropped", writes: []string{"0123456789", "abcdef"}, limit: 8,
			wantReport: []string{"89abcdef", "last 8 bytes; 8 earlier bytes dropped"},
		},
		{
			name: "writes that wrap the buffer keep their order", writes: []string{"01234", "56789", "abc"}, limit: 8,
			wantReport: []string{"56789abc", "last 8 bytes; 5 earlier bytes dropped"},
		},
		{
			name: "a zero limit keeps nothing and counts what it dropped", writes: []string{"abc"}, limit: 0,
			wantReport: []string{"(no output)", "last 0 bytes; 3 earlier bytes dropped"},
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			tail := newOutputTail(testCase.limit)
			for _, write := range testCase.writes {
				n, err := tail.Write([]byte(write))
				require.NoError(t, err)
				require.Equal(t, len(write), n)
			}
			report := tail.report([]string{"go", "run", "./cmd/main"})
			assert.True(t, strings.HasPrefix(report, `--- output of ["go" "run" "./cmd/main"]`), report)
			for _, want := range testCase.wantReport {
				assert.Contains(t, report, want)
			}
		})
	}
}

func TestStartupOutput_DiscardsOutputOnceDetached(t *testing.T) {
	tail := newOutputTail(64)
	output := &startupOutput{output: tail, ready: atomic.Bool{}}

	count, err := output.Write([]byte("before ready\n"))
	require.NoError(t, err)
	assert.Equal(t, len("before ready\n"), count)

	output.detach()
	count, err = output.Write([]byte("after ready\n"))
	require.NoError(t, err)
	assert.Equal(t, len("after ready\n"), count)

	report := tail.report(nil)
	assert.Contains(t, report, "before ready")
	assert.NotContains(t, report, "after ready")
}

func TestParseAlternativePort(t *testing.T) {
	testCases := []struct {
		name     string
		line     string
		wantPort int
		wantOK   bool
	}{
		{
			name:     "pretty output with colour codes",
			line:     "NOTICE HTTP server using alternative port \x1b[36mport\x1b[0m=8081 \x1b[36maddress\x1b[0m=:8081",
			wantPort: 8081,
			wantOK:   true,
		},
		{
			name:     "JSON output",
			line:     `{"level":"NOTICE","msg":"HTTP server using alternative port","port":9001,"address":":9001"}`,
			wantPort: 9001,
			wantOK:   true,
		},
		{name: "another message", line: "Binding HTTP server to port port=8080"},
		{name: "no port attribute", line: "HTTP server using alternative port address=:8081"},
		{name: "port out of range", line: "HTTP server using alternative port port=70000"},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			port, ok := parseAlternativePort([]byte(testCase.line))
			assert.Equal(t, testCase.wantOK, ok)
			assert.Equal(t, testCase.wantPort, port)
		})
	}
}

func TestPortScanner_ReadsLinesSplitAcrossWrites(t *testing.T) {
	scanner := newPortScanner()

	_, moved := scanner.port()
	assert.False(t, moved)

	for _, write := range []string{"starting\nHTTP server using alt", "ernative port port=8", "082\nready"} {
		count, err := scanner.Write([]byte(write))
		require.NoError(t, err)
		require.Equal(t, len(write), count)
	}

	port, moved := scanner.port()
	assert.True(t, moved)
	assert.Equal(t, 8082, port)
}

func TestPortScanner_DropsAnOverlongLine(t *testing.T) {
	scanner := newPortScanner()

	_, err := scanner.Write([]byte("HTTP server using alternative port port=8083 " + strings.Repeat("x", serverLineLimit)))
	require.NoError(t, err)
	_, err = scanner.Write([]byte("\n"))
	require.NoError(t, err)

	_, moved := scanner.port()
	assert.False(t, moved, "the start of an overlong line is dropped")
}

func TestWithServerReadyTimeout(t *testing.T) {
	testCases := []struct {
		name    string
		timeout time.Duration
		want    time.Duration
	}{
		{name: "a positive value is used", timeout: time.Minute, want: time.Minute},
		{name: "zero keeps the default", timeout: 0, want: defaultServerReadyTimeout},
		{name: "a negative value keeps the default", timeout: -time.Second, want: defaultServerReadyTimeout},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			options := defaultHarnessOptions()
			WithServerReadyTimeout(testCase.timeout)(&options)
			assert.Equal(t, testCase.want, options.serverReadyTimeout)
		})
	}
}

func TestHarness_SetsUpServesPagesAndCleansUp(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping browser test in short mode")
	}
	executable, err := os.Executable()
	require.NoError(t, err)
	port := freeLoopbackPort(t)
	factory := &sandboxFactoryStub{Factory: nil, failPurpose: "", created: nil, mu: sync.Mutex{}}

	harness := NewHarness(
		WithProjectDir(fixtureDirectory),
		WithOutputDir(t.TempDir()),
		WithPort(port),
		WithSkipBuild(true),
		WithHeadless(true),
		WithBuildTimeout(time.Minute),
		WithServerCommand(executable),
		WithServerArgs("-test.run=^$"),
		WithEnv(fixtureServerEnv, "1"),
		WithSandboxFactory(factory),
	)
	t.Cleanup(harness.Cleanup)

	setupErr := harness.Setup()
	if errors.Is(setupErr, errBrowserStart) {
		t.Skipf("no browser available: %v", setupErr)
	}
	require.NoError(t, setupErr)
	require.NoError(t, harness.Setup(), "a second Setup returns the first result")

	assert.Equal(t, fmt.Sprintf("http://localhost:%d", port), harness.ServerURL())
	assert.False(t, harness.IsInteractive())
	assert.Equal(t, harness, getGlobalHarness())
	assert.Equal(t, []string{"browser-harness-source"}, factory.purposes())

	session, err := harness.NewSession()
	require.NoError(t, err)
	require.NoError(t, session.Navigate(t.Context(), "/second.html"))
	title, err := session.EvalReturn(t.Context(), "document.title")
	require.NoError(t, err)
	assert.Equal(t, "Fixture Second", title)
	require.NoError(t, session.Close())

	page := New(t)
	page.Navigate("/index.html")
	assert.Equal(t, "Fixture Home", page.Title())
	page.Close()
	assert.Contains(t, factory.purposes(), "browser-harness-output")

	tempDir := harness.tempDir
	serverExited := harness.serverExited
	harness.Cleanup()

	assert.Nil(t, getGlobalHarness())
	assert.NoDirExists(t, tempDir)
	select {
	case <-serverExited:
	default:
		assert.Fail(t, "Cleanup must stop the server")
	}
	_, err = harness.NewSession()
	assert.ErrorContains(t, err, "harness not set up")
	_, err = harness.newPage(t)
	assert.ErrorContains(t, err, "harness not set up")
}

func TestHarness_SetupReportsWhyItFailed(t *testing.T) {
	executable, err := os.Executable()
	require.NoError(t, err)

	testCases := []struct {
		name    string
		want    string
		options []HarnessOption
	}{
		{
			name:    "the source sandbox cannot be created",
			want:    "creating source sandbox",
			options: []HarnessOption{WithSkipBuild(true), WithSandboxFactory(&sandboxFactoryStub{Factory: nil, failPurpose: "browser-harness-source", created: nil, mu: sync.Mutex{}})},
		},
		{
			name:    "the project does not build",
			want:    "building project: piko generate failed",
			options: []HarnessOption{WithProjectDir(t.TempDir())},
		},
		{
			name:    "the server command does not exist",
			want:    `command "wdk-browser-no-such-command" not found`,
			options: []HarnessOption{WithSkipBuild(true), WithServerCommand("wdk-browser-no-such-command")},
		},
		{
			name: "the server exits before it listens",
			want: "starting server: server not ready",
			options: []HarnessOption{
				WithSkipBuild(true), WithServerCommand(executable), WithServerArgs("-test.run=^$"), WithServerReadyTimeout(time.Minute),
			},
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			harness := NewHarness(append([]HarnessOption{WithProjectDir(t.TempDir())}, testCase.options...)...)
			t.Cleanup(harness.Cleanup)

			assert.ErrorContains(t, harness.Setup(), testCase.want)
			assert.Nil(t, harness.browser, "a failed Setup leaves no browser running")
		})
	}
}

func TestNew_FailsWithoutAUsableHarness(t *testing.T) {
	globalMu.Lock()
	previous := globalHarness
	globalHarness = nil
	globalMu.Unlock()
	t.Cleanup(func() {
		globalMu.Lock()
		globalHarness = previous
		globalMu.Unlock()
	})

	failures := recordFailures(t, func(tb testing.TB) { New(tb) })
	require.Len(t, failures, 1)
	assert.Contains(t, failures[0], "no harness available")

	failures = recordFailures(t, func(tb testing.TB) { RunSpec(tb, "missing.json") })
	require.Len(t, failures, 1)
	assert.Contains(t, failures[0], "no harness available")

	globalMu.Lock()
	globalHarness = &Harness{}
	globalMu.Unlock()
	failures = recordFailures(t, func(tb testing.TB) { New(tb) })
	require.Len(t, failures, 1)
	assert.Contains(t, failures[0], "failed to create page: harness not set up")
}

func TestNewPage_ReportsAnOutputSandboxFailure(t *testing.T) {
	harness := sharedHarness(t)
	harness.opts.sandboxFactory = &sandboxFactoryStub{Factory: nil, failPurpose: "browser-harness-output", created: nil, mu: sync.Mutex{}}
	t.Cleanup(func() { harness.opts.sandboxFactory = nil })

	page, err := harness.newPage(t)

	assert.Nil(t, page)
	assert.ErrorContains(t, err, "creating output sandbox")
}

// sandboxFactoryStub creates no-op sandboxes and records what each was for. It
// fails for one purpose when failPurpose is set. Only Create is implemented.
type sandboxFactoryStub struct {
	safedisk.Factory

	failPurpose string

	created []string

	mu sync.Mutex
}

// Create records the purpose and returns a no-op sandbox, or an error for the
// failing purpose.
//
// Takes purpose (string) which names what the sandbox is for.
// Takes path (string) which is the sandbox root.
// Takes mode (safedisk.Mode) which is the access mode.
//
// Returns safedisk.Sandbox which is the new sandbox.
// Returns error when purpose is the failing purpose.
func (f *sandboxFactoryStub) Create(purpose string, path string, mode safedisk.Mode) (safedisk.Sandbox, error) {
	f.mu.Lock()
	f.created = append(f.created, purpose)
	f.mu.Unlock()
	if purpose == f.failPurpose {
		return nil, errors.New("sandbox refused")
	}
	return safedisk.NewNoOpSandbox(path, mode)
}

// purposes returns the purposes of the sandboxes created so far.
//
// Returns []string which holds the purposes in order.
func (f *sandboxFactoryStub) purposes() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.created...)
}

// freeLoopbackPort returns a loopback port that was free a moment ago.
//
// Takes t (*testing.T) which is the calling test.
//
// Returns int which is the port.
func freeLoopbackPort(t *testing.T) int {
	t.Helper()

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	address, ok := listener.Addr().(*net.TCPAddr)
	require.True(t, ok, "a TCP listener must have a TCP address")
	require.NoError(t, listener.Close())
	return address.Port
}
