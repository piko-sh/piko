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
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"piko.sh/piko/wdk/browser/internal/browser_provider_chromedp"
	"piko.sh/safedisk"
)

const (
	// serverOutputLimit is how many bytes of the server's most recent output the harness
	// keeps, to report when the server fails to start.
	serverOutputLimit = 64 << 10

	// serverWaitDelay bounds how long reaping the server waits for its output pipes to
	// close after the process exits, in case a grandchild outside its process group still
	// holds them.
	serverWaitDelay = 5 * time.Second

	// serverPollInterval is how often the harness tries to connect to the server's port.
	serverPollInterval = 100 * time.Millisecond

	// serverDialTimeout bounds one attempt to connect to the server's port.
	serverDialTimeout = 50 * time.Millisecond

	// alternativePortMessage is the message the server logs when the port it was given is
	// taken and it binds the next free one instead, as development modes do.
	alternativePortMessage = "HTTP server using alternative port"

	// serverLineLimit is the longest line the port scanner keeps while waiting for its
	// end; a longer line is dropped.
	serverLineLimit = 64 << 10

	// maxPort is the highest TCP port number.
	maxPort = 65535
)

var (
	// errBrowserStart is returned by Setup when the browser cannot be launched.
	errBrowserStart = errors.New("starting browser")

	// ansiEscapePattern matches the terminal colour codes the pretty log output adds.
	ansiEscapePattern = regexp.MustCompile(`\x1b\[[0-9;]*[A-Za-z]`)

	// loggedPortPattern finds the port attribute in a pretty (port=8081) or JSON
	// ("port":8081) log line.
	loggedPortPattern = regexp.MustCompile(`(?:\bport=|"port":)(\d+)`)

	// globalHarness holds the shared browser test harness singleton.
	globalHarness *Harness

	// globalMu guards concurrent access to globalHarness.
	globalMu sync.RWMutex
)

// Harness manages the test environment for end-to-end browser tests. Create one in
// TestMain and call Setup before running tests.
type Harness struct {
	// setupErr stores any error that occurs during setup; protected by setupOnce.
	setupErr error

	// browser is the headless browser for UI testing; nil until Setup is called.
	browser *browser_provider_chromedp.Browser

	// serverCommand is the running server process.
	serverCommand *exec.Cmd

	// serverOutput keeps the tail of the server's standard output and error, reported
	// when the server fails to start.
	serverOutput *outputTail

	// serverPortScanner reads the server's output for the port it really bound.
	serverPortScanner *portScanner

	// serverStartupOutput passes the server's output to serverOutput and
	// serverPortScanner until the server is ready, then discards it.
	serverStartupOutput *startupOutput

	// serverExited is closed once the server process has been reaped; nil before the
	// server starts.
	serverExited chan struct{}

	// serverWaitErr is the server process's exit status; read it only after serverExited
	// is closed.
	serverWaitErr error

	// serverURL is the base URL of the running test server.
	serverURL string

	// tempDir is the path to a temporary directory for build files.
	tempDir string

	// srcSandbox provides sandboxed access to the project source directory.
	srcSandbox safedisk.Sandbox

	// opts holds the settings for this harness instance.
	opts harnessOptions

	// serverPort is the TCP port number for the test server.
	serverPort int

	// serverStopped is set by the first stopServer call, so the server is stopped once.
	serverStopped atomic.Bool

	// serverReaped is true once the server process has been reaped and what was left of
	// its process tree killed; guarded by serverTreeMu.
	serverReaped bool

	// serverTreeMu makes the kill in stopServer and the reap in the waiter goroutine
	// exclusive, so no signal is sent to a process ID that has been freed.
	serverTreeMu sync.Mutex

	// setupOnce guards single execution of Setup, even with concurrent calls.
	setupOnce sync.Once

	// mu guards the browser and its state during cleanup and page creation.
	mu sync.Mutex
}

// NewHarness creates a new end-to-end test harness.
//
// Takes opts (...HarnessOption) which sets the harness behaviour.
//
// Returns *Harness which is the test harness ready for use.
//
// Safe for concurrent use. Sets itself as the global harness using a mutex.
func NewHarness(opts ...HarnessOption) *Harness {
	options := defaultHarnessOptions()
	for _, opt := range opts {
		opt(&options)
	}

	h := &Harness{}
	h.opts = options

	globalMu.Lock()
	globalHarness = h
	globalMu.Unlock()

	return h
}

// Setup builds the project and starts the server. Safe to call many times; uses sync.Once
// internally.
//
// Returns error when the build or server start fails.
func (h *Harness) Setup() error {
	h.setupOnce.Do(func() {
		h.setupErr = h.doSetup()
	})
	return h.setupErr
}

// Cleanup stops the server and closes the browser. Call this in defer after NewHarness.
//
// Safe for concurrent use. Acquires the harness mutex before releasing resources.
func (h *Harness) Cleanup() {
	h.mu.Lock()
	defer h.mu.Unlock()

	if h.browser != nil {
		h.browser.Close()
		h.browser = nil
	}

	h.stopServer()

	if h.srcSandbox != nil {
		_ = h.srcSandbox.Close()
		h.srcSandbox = nil
	}

	if h.tempDir != "" {
		_ = os.RemoveAll(h.tempDir)
		h.tempDir = ""
	}

	globalMu.Lock()
	if globalHarness == h {
		globalHarness = nil
	}
	globalMu.Unlock()
}

// ServerURL returns the base URL of the running server.
//
// Returns string which is the base URL for making requests to the test server.
func (h *Harness) ServerURL() string {
	return h.serverURL
}

// IsInteractive returns whether interactive mode is enabled.
//
// Returns bool which is true when interactive mode is enabled.
func (h *Harness) IsInteractive() bool {
	return h.opts.interactive
}

// NewSession opens a tab in the harness browser.
//
// The tab shares storage with other tabs in the same browser.
//
// Returns *Session which the caller must close.
// Returns error when the harness has not been set up or page creation fails.
//
// Concurrency: Safe for concurrent use.
func (h *Harness) NewSession() (*Session, error) {
	h.mu.Lock()
	defer h.mu.Unlock()

	if h.browser == nil {
		return nil, errors.New("harness not set up - call Setup() first")
	}

	incognitoPage, err := h.browser.NewIncognitoPage()
	if err != nil {
		return nil, fmt.Errorf("creating session: %w", err)
	}

	return &Session{
		page:      incognitoPage,
		serverURL: h.serverURL,
		owner:     nil,
		closeErr:  nil,
		closeOnce: sync.Once{},
	}, nil
}

// doSetup performs the actual setup work.
//
// Returns error when the project path cannot be resolved, the temp directory cannot be
// created, the project build fails, no port is available, the server fails to start, or
// the browser fails to start.
func (h *Harness) doSetup() error {
	absProjectDir, err := filepath.Abs(h.opts.projectDir)
	if err != nil {
		return fmt.Errorf("getting absolute project path: %w", err)
	}

	if h.opts.sandboxFactory != nil {
		h.srcSandbox, err = h.opts.sandboxFactory.Create("browser-harness-source", absProjectDir, safedisk.ModeReadOnly)
	} else {
		h.srcSandbox, err = safedisk.NewNoOpSandbox(absProjectDir, safedisk.ModeReadOnly)
	}
	if err != nil {
		return fmt.Errorf("creating source sandbox: %w", err)
	}

	h.tempDir, err = os.MkdirTemp("", "piko-e2e-*")
	if err != nil {
		return fmt.Errorf("creating temp directory: %w", err)
	}

	if !h.opts.skipBuild {
		if err := h.buildProject(absProjectDir); err != nil {
			return fmt.Errorf("building project: %w", err)
		}
	}

	if h.opts.port == 0 {
		h.serverPort, err = browser_provider_chromedp.FindAvailablePort()
		if err != nil {
			return fmt.Errorf("finding available port: %w", err)
		}
	} else {
		h.serverPort = h.opts.port
	}
	h.serverURL = fmt.Sprintf("http://localhost:%d", h.serverPort)

	if err := h.startServer(absProjectDir); err != nil {
		return fmt.Errorf("starting server: %w", err)
	}

	browserOpts := browser_provider_chromedp.BrowserOptions{
		Headless:         h.opts.headless,
		ChromePath:       "",
		ChromeFlags:      nil,
		IgnoreCertErrors: false,
		SocketDir:        "",
	}
	h.browser, err = browser_provider_chromedp.NewBrowser(browserOpts)
	if err != nil {
		h.stopServer()
		return fmt.Errorf("%w: %w", errBrowserStart, err)
	}

	return nil
}

// buildProject runs the piko generate command using go run.
//
// It names the generator by its package path, not its file: in a multi-module Go
// workspace a file-path "go run" builds a command-line-arguments package that no module
// owns, so the generator's import of the project's internal packages is refused.
//
// Takes projectDir (string) which specifies the path to the project directory.
//
// Returns error when the piko generate command fails.
func (*Harness) buildProject(projectDir string) error {
	command := exec.CommandContext(context.Background(), "go", "run", "./cmd/generator/main.go", "all")
	command.Dir = projectDir
	command.Stdout = os.Stdout
	command.Stderr = os.Stderr

	command.Env = append(os.Environ(), "PIKO_E2E_MODE=true")

	if err := command.Run(); err != nil {
		return fmt.Errorf("piko generate failed: %w", err)
	}

	return nil
}

// startServer starts the piko server.
//
// Takes projectDir (string) which specifies the project root folder.
//
// Returns error when the server fails to start or does not become ready.
func (h *Harness) startServer(projectDir string) error {
	var commandArgs []string

	if len(h.opts.serverCommand) > 0 {
		commandArgs = h.opts.serverCommand
	} else {
		commandArgs = defaultServerCommand(projectDir)
	}

	commandArgs = append(commandArgs, h.opts.serverArgs...)

	execPath, err := exec.LookPath(commandArgs[0])
	if err != nil {
		return fmt.Errorf("command %q not found: %w", commandArgs[0], err)
	}

	h.serverCommand = exec.CommandContext(context.Background(), execPath, commandArgs[1:]...) //nolint:gosec // test harness, developer-controlled path
	h.serverCommand.Dir = projectDir

	configureServerProcessGroup(h.serverCommand)

	env := append(os.Environ(),
		"PIKO_E2E_MODE=true",
		fmt.Sprintf("PIKO_PORT=%d", h.serverPort),
	)
	for key, value := range h.opts.env {
		env = append(env, fmt.Sprintf("%s=%s", key, value))
	}
	h.serverCommand.Env = env

	// A port someone else already holds makes a development server move to the next
	// free one, so a connection to it would not prove that this server is ready.
	portTaken := h.serverPort > 0 && !portIsFree(h.serverPort)

	h.attachServerOutput()
	h.serverCommand.WaitDelay = serverWaitDelay

	if err := h.serverCommand.Start(); err != nil {
		return fmt.Errorf("starting server: %w", err)
	}

	h.followServer()

	if err := h.awaitServer(h.opts.serverReadyTimeout, portTaken); err != nil {
		h.stopServer()
		return fmt.Errorf("server not ready: %w\n%s", err, h.serverOutput.report(commandArgs))
	}
	h.serverStartupOutput.detach()

	return nil
}

// followServer reaps the started server in the background. Straight after the reap it
// kills what is left of the server's process tree, so a child the server left behind
// does not outlive it, and the kill happens before the server's process ID can be
// given to another process.
func (h *Harness) followServer() {
	command := h.serverCommand
	exited := make(chan struct{})
	h.serverExited = exited
	go func() {
		waitErr := command.Wait()
		h.serverTreeMu.Lock()
		_ = killServerProcessTree(command)
		h.serverReaped = true
		h.serverTreeMu.Unlock()
		h.serverWaitErr = waitErr
		close(exited)
	}()
}

// awaitServer waits until the server accepts a connection on the port it bound, the
// server process exits, or timeout passes. The port is the one the harness gave the
// server, unless the server logged that it moved to another; then the harness uses that
// port and updates the server URL to match.
//
// Takes timeout (time.Duration) which bounds the wait.
// Takes portTaken (bool) which is true when something else held the given port before the
// server started, so only a port the server logs moving to is trusted.
//
// Returns error when the process exited first or the timeout passed.
func (h *Harness) awaitServer(timeout time.Duration, portTaken bool) error {
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	ticker := time.NewTicker(serverPollInterval)
	defer ticker.Stop()

	for {
		select {
		case <-h.serverExited:
			return h.exitedBeforeReadyError()
		case <-deadline.C:
			if portTaken {
				return fmt.Errorf("timed out after %s: port %d was already in use and the server did not log a move to another port",
					timeout, h.serverPort)
			}
			return fmt.Errorf("timed out after %s waiting for the server to accept connections on port %d",
				timeout, h.serverPort)
		case <-ticker.C:
			port, ready := h.readyPort(portTaken)
			if !ready {
				continue
			}
			h.serverPort = port
			h.serverURL = fmt.Sprintf("http://localhost:%d", port)
			return nil
		}
	}
}

// attachServerOutput sends the server's standard output and error to a new output tail
// and a new port scanner until the server is ready.
func (h *Harness) attachServerOutput() {
	h.serverOutput = newOutputTail(serverOutputLimit)
	h.serverPortScanner = newPortScanner()
	h.serverStartupOutput = &startupOutput{
		output: io.MultiWriter(h.serverOutput, h.serverPortScanner),
		ready:  atomic.Bool{},
	}

	// One writer for both streams, so exec copies them through a single pipe and lines
	// from the two never interleave inside the scanner.
	h.serverCommand.Stdout = h.serverStartupOutput
	h.serverCommand.Stderr = h.serverStartupOutput
}

// readyPort returns the port the server should be listening on and whether it accepts a
// connection there.
//
// Takes portTaken (bool) which is true when only a port the server logs moving to is
// trusted.
//
// Returns int which is the port, and bool which is true when the server is ready on it.
func (h *Harness) readyPort(portTaken bool) (int, bool) {
	port, moved := h.serverPortScanner.port()
	if !moved {
		if portTaken {
			return 0, false
		}
		port = h.serverPort
	}
	return port, acceptsConnections(port)
}

// exitedBeforeReadyError describes a server process that exited before it was ready.
// Call it only after serverExited is closed.
//
// Returns error which carries the process's exit status.
func (h *Harness) exitedBeforeReadyError() error {
	if h.serverWaitErr == nil {
		return fmt.Errorf("server process exited with status 0 before port %d accepted connections",
			h.serverPort)
	}
	return fmt.Errorf("server process exited before port %d accepted connections: %w",
		h.serverPort, h.serverWaitErr)
}

// stopServer stops the server process and all its child processes, and waits until it
// has been reaped. Only the first call does anything. A server that has already been
// reaped needs no kill: what was left of its process tree was killed when it was reaped.
func (h *Harness) stopServer() {
	if h.serverExited == nil || !h.serverStopped.CompareAndSwap(false, true) {
		return
	}
	h.serverTreeMu.Lock()
	if !h.serverReaped {
		_ = killServerProcessTree(h.serverCommand)
	}
	h.serverTreeMu.Unlock()
	<-h.serverExited
}

// startupOutput passes the server's output on until the server is ready, then discards
// it, so a chatty server costs nothing for the rest of the run.
type startupOutput struct {
	// output receives the server's output until ready is set.
	output io.Writer

	// ready is set once the server accepts connections.
	ready atomic.Bool
}

// Write passes p on, or discards it once the server is ready.
//
// Takes p ([]byte) which is output from the server.
//
// Returns int which is len(p), and error when the output cannot be written.
func (s *startupOutput) Write(p []byte) (int, error) {
	if s.ready.Load() {
		return len(p), nil
	}
	return s.output.Write(p)
}

// detach makes later writes discard the server's output.
func (s *startupOutput) detach() {
	s.ready.Store(true)
}

// outputTail keeps the last limit bytes written to it in a ring buffer, so each write
// costs only the bytes it adds. It is safe for concurrent use.
type outputTail struct {
	// buf is the ring buffer; it holds limit bytes once anything has been written.
	buf []byte

	// written counts every byte written so far.
	written int64

	// next is the index in buf where the next byte goes.
	next int

	// limit is the most bytes kept.
	limit int

	// mu guards buf, written and next.
	mu sync.Mutex
}

// Write adds p, overwriting the oldest bytes beyond the limit.
//
// Takes p ([]byte) which is output from the server.
//
// Returns int which is always len(p), and error which is always nil.
func (o *outputTail) Write(p []byte) (int, error) {
	o.mu.Lock()
	defer o.mu.Unlock()

	count := len(p)
	o.written += int64(count)
	if o.limit <= 0 {
		return count, nil
	}
	if o.buf == nil {
		o.buf = make([]byte, o.limit)
	}
	if len(p) > o.limit {
		p = p[len(p)-o.limit:]
	}
	copied := copy(o.buf[o.next:], p)
	copy(o.buf, p[copied:])
	o.next = (o.next + len(p)) % o.limit
	return count, nil
}

// contents returns the kept bytes in the order they were written. Callers must hold mu.
//
// Returns []byte which is a new slice holding the kept bytes.
func (o *outputTail) contents() []byte {
	if o.written < int64(o.limit) {
		return bytes.Clone(o.buf[:o.written])
	}
	return append(bytes.Clone(o.buf[o.next:]), o.buf[:o.next]...)
}

// report formats the kept output for an error message.
//
// Takes commandArgs ([]string) which is the server command that produced it.
//
// Returns string which names the command and carries the output.
func (o *outputTail) report(commandArgs []string) string {
	o.mu.Lock()
	defer o.mu.Unlock()

	kept := o.contents()
	header := fmt.Sprintf("--- output of %q ---", commandArgs)
	if dropped := o.written - int64(len(kept)); dropped > 0 {
		header = fmt.Sprintf("--- output of %q (last %d bytes; %d earlier bytes dropped) ---",
			commandArgs, len(kept), dropped)
	}
	if len(kept) == 0 {
		return header + "\n(no output)"
	}
	return header + "\n" + string(kept)
}

// portScanner reads the server's output line by line and records the port from the last
// line that says the server moved to an alternative port. It is safe for concurrent use.
type portScanner struct {
	// pending holds the start of a line whose end has not been written yet.
	pending []byte

	// movedPort is the port the server last said it moved to; zero when it has not.
	movedPort int

	// mu guards pending and movedPort.
	mu sync.Mutex
}

// Write scans p for complete lines and records any alternative port they announce.
//
// Takes p ([]byte) which is output from the server.
//
// Returns int which is always len(p), and error which is always nil.
func (s *portScanner) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.pending = append(s.pending, p...)
	for {
		line, rest, found := bytes.Cut(s.pending, []byte{'\n'})
		if !found {
			break
		}
		if port, moved := parseAlternativePort(line); moved {
			s.movedPort = port
		}
		s.pending = rest
	}
	if len(s.pending) > serverLineLimit {
		s.pending = nil
	}
	return len(p), nil
}

// port returns the port the server said it moved to.
//
// Returns int which is the port, and bool which is false when the server has not said
// it moved.
func (s *portScanner) port() (int, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.movedPort, s.movedPort > 0
}

// newPage creates a new isolated browser page for a test.
//
// Takes t (testing.TB) which receives test failures and logs.
//
// Returns *Page which is the configured page ready for browser interaction.
// Returns error when the harness has not been set up or page creation fails.
//
// Safe for concurrent use. Uses a mutex to protect access to the browser.
func (h *Harness) newPage(t testing.TB) (*Page, error) {
	h.mu.Lock()
	defer h.mu.Unlock()

	if h.browser == nil {
		return nil, errors.New("harness not set up - call Setup() first")
	}

	incognitoPage, err := h.browser.NewIncognitoPage()
	if err != nil {
		return nil, fmt.Errorf("creating browser page: %w", err)
	}

	var outputSandbox safedisk.Sandbox
	if h.opts.sandboxFactory != nil {
		outputSandbox, err = h.opts.sandboxFactory.Create("browser-harness-output", h.opts.outputDir, safedisk.ModeReadWrite)
	} else {
		outputSandbox, err = safedisk.NewNoOpSandbox(h.opts.outputDir, safedisk.ModeReadWrite)
	}
	if err != nil {
		_ = incognitoPage.Close()
		return nil, fmt.Errorf("creating output sandbox: %w", err)
	}

	page := &Page{
		t:                 t,
		interactiveRunner: nil,
		incognitoPage:     incognitoPage,
		harness:           h,
		pageHelper:        browser_provider_chromedp.NewPageHelper(incognitoPage.Ctx),
		dialogHandler:     nil,
		outputSandbox:     outputSandbox,
		baseURL:           h.serverURL,
		currentPath:       "",
	}

	if h.opts.interactive {
		page.enableInteractive(h.opts.interactiveTUI)
	}

	return page, nil
}

// New creates a browser page for a test using the global harness set up in TestMain. Each
// test should call this to get its own page.
//
// Takes t (testing.TB) which is the test context for error reporting.
//
// Returns *Page which is the browser page for the test.
//
// Safe for use by multiple goroutines at the same time.
func New(t testing.TB) *Page {
	globalMu.RLock()
	h := globalHarness
	globalMu.RUnlock()

	if h == nil {
		t.Fatal("browser: no harness available - create one in TestMain and call Setup()")
	}

	page, err := h.newPage(t)
	if err != nil {
		t.Fatalf("browser: failed to create page: %v", err)
	}

	return page
}

// newOutputTail returns an empty tail that keeps at most limit bytes.
//
// Takes limit (int) which is the number of bytes kept.
//
// Returns *outputTail which is ready for writes.
func newOutputTail(limit int) *outputTail {
	return &outputTail{
		buf:     nil,
		written: 0,
		next:    0,
		limit:   limit,
		mu:      sync.Mutex{},
	}
}

// newPortScanner returns a scanner that has seen no output yet.
//
// Returns *portScanner which is ready for writes.
func newPortScanner() *portScanner {
	return &portScanner{
		pending:   nil,
		movedPort: 0,
		mu:        sync.Mutex{},
	}
}

// parseAlternativePort reads the port from a server log line that says the server moved
// to an alternative port.
//
// Takes line ([]byte) which is one line of server output.
//
// Returns int which is the port, and bool which is false when the line does not announce
// a move or carries no valid port.
func parseAlternativePort(line []byte) (int, bool) {
	// The colour codes sit around attribute keys, never inside the message, so a plain
	// search rules out almost every line before the regular expressions run.
	if !bytes.Contains(line, []byte(alternativePortMessage)) {
		return 0, false
	}
	text := ansiEscapePattern.ReplaceAllString(string(line), "")
	if !strings.Contains(text, alternativePortMessage) {
		return 0, false
	}
	match := loggedPortPattern.FindStringSubmatch(text)
	if match == nil {
		return 0, false
	}
	port, err := strconv.Atoi(match[1])
	if err != nil || port <= 0 || port > maxPort {
		return 0, false
	}
	return port, true
}

// acceptsConnections reports whether something accepts a TCP connection on port at
// localhost.
//
// Takes port (int) which is the port to dial.
//
// Returns bool which is true when the connection succeeded.
func acceptsConnections(port int) bool {
	conn, err := net.DialTimeout("tcp", net.JoinHostPort("localhost", strconv.Itoa(port)), serverDialTimeout)
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}

// portIsFree reports whether the harness can bind port on the loopback interface, which
// means nothing else is listening there.
//
// Takes port (int) which is the port to bind.
//
// Returns bool which is true when the bind succeeded.
func portIsFree(port int) bool {
	listener, err := net.Listen("tcp", net.JoinHostPort("localhost", strconv.Itoa(port)))
	if err != nil {
		return false
	}
	_ = listener.Close()
	return true
}

// ignoreFinishedProcess drops the error a kill returns for a process that has already
// finished, which needs no stopping.
//
// Takes err (error) which is the result of the kill.
//
// Returns error which is err, or nil when the process had already finished.
func ignoreFinishedProcess(err error) error {
	if errors.Is(err, os.ErrProcessDone) {
		return nil
	}
	return err
}

// defaultServerCommand picks the server command used when WithServerCommand is not set.
//
// A prebuilt "server" binary in the project root wins. Otherwise the scaffolded
// ./cmd/main package is run with "go run", or ./cmd/server when the project has only that
// package.
//
// Takes projectDir (string) which specifies the project root folder.
//
// Returns []string which is the command and its arguments.
func defaultServerCommand(projectDir string) []string {
	binaryPath := filepath.Join(projectDir, "server")
	if info, err := os.Stat(binaryPath); err == nil && !info.IsDir() {
		return []string{binaryPath}
	}

	if !dirExists(filepath.Join(projectDir, "cmd", "main")) && dirExists(filepath.Join(projectDir, "cmd", "server")) {
		return []string{"go", "run", "./cmd/server"}
	}

	return []string{"go", "run", "./cmd/main"}
}

// dirExists reports whether path exists and is a directory.
//
// Takes path (string) which is the path to check.
//
// Returns bool which is true when path is a directory.
func dirExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}
