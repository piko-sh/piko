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

package browser_provider_chromedp

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/emulation"
	"github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/cdproto/target"
	"github.com/chromedp/chromedp"
	"piko.sh/piko/wdk/browser/internal/browser_provider_chromedp/scripts"
)

const (
	// maxPageCreationRetries is the number of times to retry creating an incognito page if
	// the page fails health checks.
	maxPageCreationRetries = 3

	// executablePermissionBits selects the owner, group, and other execute bits.
	executablePermissionBits = 0o111

	// disableBackForwardCacheFlag forces a fresh DOM after history navigation so chromedp
	// can resolve selectors.
	disableBackForwardCacheFlag = "disable-back-forward-cache"

	// gracefulCloseTimeout bounds how long Close waits for Chrome to shut down its processes
	// before the browser is killed.
	gracefulCloseTimeout = 5 * time.Second
)

var (
	// ErrChromePathNotAbsolute is returned for a relative browser executable path.
	ErrChromePathNotAbsolute = errors.New("browser executable path must be absolute")

	// ErrChromePathNotExecutable is returned for a path that cannot be run.
	ErrChromePathNotExecutable = errors.New("browser executable is not an executable file")

	// errBrowserNotInitialised is returned when a browser-level CDP command is attempted
	// before the browser connection exists.
	errBrowserNotInitialised = errors.New("browser connection is not initialised")

	// errPageHasNoBrowser is returned when a sibling page is requested from a page that was
	// not opened by a Browser.
	errPageHasNoBrowser = errors.New("page has no owning browser")
)

// Browser wraps a chromedp browser instance and manages its lifecycle. It implements
// io.Closer.
type Browser struct {
	// allocatorCtx is the context for the browser allocator.
	allocatorCtx context.Context

	// allocatorCancel stops the browser allocator when called; nil if not set.
	allocatorCancel context.CancelFunc

	// browserCtx is the parent context for all browser operations.
	browserCtx context.Context

	// browserCancel cancels the browser context when Close is called.
	browserCancel context.CancelFunc

	// userDataDir is the temporary directory for the browser profile. Managed explicitly
	// because chromedp's context-based cleanup is unreliable.
	userDataDir string

	// headless indicates whether the browser runs without a visible window.
	headless bool

	// closed records that Close has run, so later calls do nothing.
	closed bool

	// mu guards access to browser state during page creation and cleanup.
	mu sync.Mutex
}

// ChromeFlag is a key-value pair passed as a Chrome command-line flag.
type ChromeFlag struct {
	// Value is the flag value passed to Chrome.
	Value any

	// Name is the flag name without the leading dashes.
	Name string
}

// BrowserOptions holds settings for creating a browser instance.
type BrowserOptions struct {
	// ChromePath is the browser executable to launch.
	ChromePath string

	// SocketDir optionally gives Chrome a short TMPDIR for its singleton sockets. The
	// profile is always created under the calling process's temporary directory.
	SocketDir string

	// ChromeFlags overrides the default Chrome flags when non-nil, with each flag passed to
	// Chrome via --name=value; when nil, DefaultChromeFlags is used.
	ChromeFlags []ChromeFlag

	// Headless controls whether the browser runs without a visible window.
	Headless bool

	// IgnoreCertErrors makes the browser accept any TLS certificate, including self-signed
	// ones. Use this for testing servers with self-signed certs.
	IgnoreCertErrors bool
}

// DefaultChromeFlags returns the Chrome command-line flags applied on top of
// chromedp.DefaultExecAllocatorOptions. Only flags NOT already covered by the chromedp
// defaults are listed here.
//
// The back/forward cache is turned off because chromedp cannot query the DOM of a page
// restored from it, so element actions after GoBack or GoForward would hang.
//
// Returns []ChromeFlag which contains the default set of extra Chrome flags.
func DefaultChromeFlags() []ChromeFlag {
	return []ChromeFlag{
		{Name: "disable-gpu", Value: true},
		{Name: "no-sandbox", Value: true},
		{Name: "mute-audio", Value: true},
		{Name: "disable-component-update", Value: true},
		{Name: "disable-domain-reliability", Value: true},
		{Name: "autoplay-policy", Value: "no-user-gesture-required"},
		{Name: "disable-back-forward-cache", Value: true},
	}
}

// IncognitoPage owns a page target and its cleanup.
type IncognitoPage struct {
	// Ctx runs commands on the page target.
	Ctx context.Context

	// Cancel stops the page context when called; nil means no cleanup is needed.
	Cancel context.CancelFunc

	// browser references the parent Browser instance for context cleanup.
	browser *Browser

	// releaseFunction releases the pool semaphore slot. Set by BrowserPool when
	// MaxConcurrentPages is configured; nil for pages created directly.
	releaseFunction func()

	// slots limits sibling pages in a pool and is nil for pages opened directly.
	slots chan struct{}

	// browserContextID is the CDP context identifier; empty after CloseContext.
	browserContextID cdp.BrowserContextID

	// releaseOnce ensures the pool semaphore slot is released exactly once.
	releaseOnce sync.Once
}

// NewSiblingPage opens another rendering window that shares the browser's storage.
//
// A sibling of a pooled page waits for its own slot and releases it on close.
//
// Returns *IncognitoPage which is the new page, owned and closed by the caller.
// Returns error when the page has no owning browser, ctx ends while waiting for a pool
// slot or the page cannot be created.
func (ip *IncognitoPage) NewSiblingPage(ctx context.Context) (*IncognitoPage, error) {
	if ip.browser == nil {
		return nil, errPageHasNoBrowser
	}
	return acquirePage(ctx, ip.slots, ip.browser.NewIncognitoPage)
}

// Close closes the page and releases its pool slot, if any.
//
// Returns error when the context cannot be closed.
func (ip *IncognitoPage) Close() error {
	var errs []error

	if ip.Cancel != nil {
		ip.Cancel()
	}

	if err := ip.CloseContext(); err != nil {
		errs = append(errs, err)
	}

	if ip.releaseFunction != nil {
		ip.releaseOnce.Do(ip.releaseFunction)
	}

	if len(errs) > 0 {
		return errs[0]
	}
	return nil
}

// CloseContext closes just the incognito browser context (not the page). Use this when
// the page is closed separately (e.g., via PageHelper.Close).
//
// Returns error when disposing the browser context fails.
func (ip *IncognitoPage) CloseContext() error {
	if ip.browserContextID != "" && ip.browser != nil {
		timedCtx, cancel := context.WithTimeoutCause(
			ip.browser.browserCtx, DefaultActionTimeout,
			fmt.Errorf("browser CloseContext exceeded %s timeout", DefaultActionTimeout),
		)
		defer cancel()

		err := chromedp.Run(timedCtx,
			chromedp.ActionFunc(func(ctx context.Context) error {
				return target.DisposeBrowserContext(ip.browserContextID).Do(ctx)
			}),
		)
		if err != nil {
			return fmt.Errorf("closing incognito context: %w", err)
		}
		ip.browserContextID = ""
	}
	return nil
}

// validateChromePath checks a caller-supplied browser executable before it reaches the
// process allocator.
//
// Takes chromePath (string) which is the configured browser executable path.
//
// Returns error when the path is relative, missing, or not an executable file.
func validateChromePath(chromePath string) error {
	if chromePath == "" {
		return nil
	}

	if !filepath.IsAbs(chromePath) {
		return fmt.Errorf("browser executable %q: %w", chromePath, ErrChromePathNotAbsolute)
	}

	info, err := os.Stat(chromePath)
	if err != nil {
		return fmt.Errorf("stating browser executable %q: %w", chromePath, err)
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&executablePermissionBits == 0 {
		return fmt.Errorf("browser executable %q: %w", chromePath, ErrChromePathNotExecutable)
	}

	return nil
}

// NewBrowser creates a new browser instance.
//
// Takes opts (BrowserOptions) which specifies the browser settings.
//
// Returns *Browser which is the configured browser ready for use.
// Returns error when the browser fails to start.
func NewBrowser(opts BrowserOptions) (*Browser, error) {
	return NewBrowserContext(context.Background(), opts)
}

// NewBrowserContext starts Chrome with its lifetime and startup bound to ctx.
//
// Takes opts (BrowserOptions) which specifies the browser settings.
//
// Returns *Browser which is the started browser.
// Returns error when the options are invalid, ctx is done or Chrome fails to start.
func NewBrowserContext(ctx context.Context, opts BrowserOptions) (*Browser, error) {
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("launching Chrome: %w", context.Cause(ctx))
	}
	if err := validateChromePath(opts.ChromePath); err != nil {
		return nil, err
	}

	userDataDir, err := os.MkdirTemp("", "piko-chromedp-*")
	if err != nil {
		return nil, fmt.Errorf("creating browser temp directory: %w", err)
	}

	allocatorCtx, allocatorCancel := chromedp.NewExecAllocator(ctx, allocatorOptions(opts, userDataDir)...)
	browserCtx, browserCancel := chromedp.NewContext(allocatorCtx)

	if err := chromedp.Run(browserCtx); err != nil {
		browserCancel()
		allocatorCancel()
		removeErr := os.RemoveAll(userDataDir)
		if ctx.Err() != nil {
			err = errors.Join(err, context.Cause(ctx))
		}
		return nil, fmt.Errorf("launching Chrome: %w", errors.Join(err, removeErr))
	}

	return &Browser{
		allocatorCtx:    allocatorCtx,
		allocatorCancel: allocatorCancel,
		browserCtx:      browserCtx,
		browserCancel:   browserCancel,
		userDataDir:     userDataDir,
		headless:        opts.Headless,
		closed:          false,
		mu:              sync.Mutex{},
	}, nil
}

// NewIncognitoPage opens a page in a separate window with shared browser storage.
//
// Returns *IncognitoPage which the caller must close.
// Returns error when the browser closes or page creation fails after retries.
func (b *Browser) NewIncognitoPage() (*IncognitoPage, error) {
	var lastErr error
	for attempt := range maxPageCreationRetries {
		if err := b.browserCtx.Err(); err != nil {
			return nil, fmt.Errorf("browser is closed: %w", err)
		}
		ip, err := b.createIncognitoPageOnce()
		if err == nil {
			if err = b.verifyPageHealthy(ip.Ctx); err == nil {
				return ip, nil
			}
			ip.Cancel()
			err = fmt.Errorf("page health check failed (attempt %d): %w", attempt+1, err)
		}
		lastErr = err
		if attempt+1 < maxPageCreationRetries {
			timer := time.NewTimer(time.Duration(attempt+1) * pageCreationBackoffStep)
			select {
			case <-b.browserCtx.Done():
				timer.Stop()
				return nil, fmt.Errorf("browser is closed: %w", errors.Join(context.Cause(b.browserCtx), lastErr))
			case <-timer.C:
			}
		}
	}
	return nil, fmt.Errorf("failed to create healthy page after %d attempts: %w", maxPageCreationRetries, lastErr)
}

// Close closes the browser and cleans up resources, including the temporary user-data
// directory on disk.
//
// Chrome is first asked to close and given up to gracefulCloseTimeout to stop all of its
// processes, so none of them can write into the user-data directory after it is removed.
// If that fails, the browser is killed.
//
// Concurrency: safe for concurrent use. Repeated calls are no-ops because the mutex
// serialises access and the closed flag is checked first.
func (b *Browser) Close() {
	b.mu.Lock()
	defer b.mu.Unlock()

	if b.closed {
		return
	}
	b.closed = true

	if b.browserCtx != nil {
		closeCtx, cancelClose := context.WithTimeoutCause(b.browserCtx, gracefulCloseTimeout,
			fmt.Errorf("graceful browser close exceeded %s", gracefulCloseTimeout))
		_ = chromedp.Cancel(closeCtx)
		cancelClose()
	}
	if b.browserCancel != nil {
		b.browserCancel()
	}
	if b.allocatorCancel != nil {
		b.allocatorCancel()
	}
	if b.userDataDir != "" {
		_ = os.RemoveAll(b.userDataDir)
		b.userDataDir = ""
	}
}

// BrowserCtx returns the underlying chromedp browser context. Use with caution - prefer
// using the wrapped methods.
//
// Returns context.Context which is the chromedp browser context.
func (b *Browser) BrowserCtx() context.Context {
	return b.browserCtx
}

// createIncognitoPageOnce opens a page in a new window without retrying.
//
// Separate windows keep pages rendering when screenshots are taken in parallel.
//
// Returns *IncognitoPage which is the new page ready for use.
// Returns error when the page fails to initialise.
func (b *Browser) createIncognitoPageOnce() (*IncognitoPage, error) {
	targetID, err := b.createWindowTarget()
	if err != nil {
		return nil, fmt.Errorf("opening page window: %w", err)
	}

	pageCtx, pageCancel := chromedp.NewContext(b.browserCtx, chromedp.WithTargetID(targetID))

	err = chromedp.Run(pageCtx,
		chromedp.Navigate("about:blank"),
		chromedp.WaitReady("body"),
		chromedp.ActionFunc(func(ctx context.Context) error {
			return emulation.SetFocusEmulationEnabled(true).Do(ctx)
		}),
	)
	if err != nil {
		attached := chromedp.FromContext(pageCtx).Target != nil
		pageCancel()
		initialiseErr := fmt.Errorf("initialising page: %w", err)
		if attached {
			return nil, initialiseErr
		}
		return nil, errors.Join(initialiseErr, b.closeTarget(targetID))
	}

	select {
	case <-pageCtx.Done():
		cause := context.Cause(pageCtx)
		pageCancel()
		return nil, fmt.Errorf("initialising page: %w", cause)
	case <-time.After(pageInitialiseDelay):
	}

	return &IncognitoPage{
		Ctx:              pageCtx,
		Cancel:           pageCancel,
		browserContextID: "",
		browser:          b,
		releaseFunction:  nil,
		slots:            nil,
		releaseOnce:      sync.Once{},
	}, nil
}

// createWindowTarget opens a blank page target in a new browser window.
//
// Returns target.ID which identifies the new page target.
// Returns error when the browser is not initialised or the target cannot be created.
func (b *Browser) createWindowTarget() (target.ID, error) {
	executor, err := b.browserExecutor()
	if err != nil {
		return "", err
	}
	targetID, err := target.CreateTarget("about:blank").WithNewWindow(true).Do(executor)
	if err != nil {
		return "", fmt.Errorf("creating page target: %w", err)
	}
	return targetID, nil
}

// closeTarget closes a page target that no chromedp context has attached to, so that a
// failed page initialisation does not leave an orphaned window behind.
//
// Takes targetID (target.ID) which identifies the page target to close.
//
// Returns error when the target cannot be closed.
func (b *Browser) closeTarget(targetID target.ID) error {
	executor, err := b.browserExecutor()
	if err != nil {
		return err
	}
	if err := target.CloseTarget(targetID).Do(executor); err != nil {
		return fmt.Errorf("closing page target %s: %w", targetID, err)
	}
	return nil
}

// browserExecutor returns a context that sends CDP commands to the browser itself rather
// than to a page target.
//
// Returns context.Context which carries the browser-level CDP executor.
// Returns error when the browser connection has not been established.
func (b *Browser) browserExecutor() (context.Context, error) {
	chromedpContext := chromedp.FromContext(b.browserCtx)
	if chromedpContext == nil || chromedpContext.Browser == nil {
		return nil, errBrowserNotInitialised
	}
	return cdp.WithExecutor(b.browserCtx, chromedpContext.Browser), nil
}

// verifyPageHealthy checks that the page is responsive to CDP commands.
//
// Returns error when the page fails to respond within the timeout or the document ready
// state is neither complete nor interactive.
func (*Browser) verifyPageHealthy(ctx context.Context) error {
	timedCtx, cancel := context.WithTimeoutCause(
		ctx, 2*time.Second,
		fmt.Errorf("browser verifyPageHealthy exceeded %s timeout", 2*time.Second),
	)
	defer cancel()

	js := scripts.MustGet(documentReadyStateScript)
	var readyState string
	err := chromedp.Run(timedCtx,
		chromedp.Evaluate(js, &readyState),
	)
	if err != nil {
		return fmt.Errorf("page eval check failed: %w", err)
	}

	if readyState != "complete" && readyState != "interactive" {
		return fmt.Errorf("unexpected ready state: %s", readyState)
	}

	return nil
}

// ConsoleLog represents a browser console message with its severity level.
type ConsoleLog struct {
	// Time is when the log entry was created.
	Time time.Time

	// Level is the log severity: "log", "warn", "error", "info", "debug", or "trace".
	Level string

	// Message is the text content of the console log entry.
	Message string
}

// PageHelper wraps a chromedp context with additional helper methods for E2E testing. It
// implements io.Closer.
type PageHelper struct {
	// ctx is the chromedp context for browser automation.
	ctx context.Context

	// cancel stops all page operations when called, providing a cause for cancellation
	// diagnostics.
	cancel context.CancelCauseFunc

	// stopChan signals when to stop console capture.
	stopChan chan struct{}

	// documentHeaders records the response headers of each document the page loads.
	documentHeaders *documentHeaderStore

	// consoleLogs stores console messages as strings; protected by consoleMutex.
	consoleLogs []string

	// consoleLogsV2 stores console logs with their severity levels.
	consoleLogsV2 []ConsoleLog

	// consoleMutex guards access to consoleLogs and consoleLogsV2.
	consoleMutex sync.Mutex

	// stopped tracks whether stopChan has been closed.
	stopped bool
}

// NewPageHelper creates a new page helper that sets up console log capture.
//
// Returns *PageHelper which is the configured helper ready for use.
func NewPageHelper(ctx context.Context) *PageHelper {
	helperCtx, cancel := context.WithCancelCause(ctx)
	ph := &PageHelper{
		ctx:             helperCtx,
		cancel:          cancel,
		stopChan:        make(chan struct{}),
		documentHeaders: newDocumentHeaderStore(),
		consoleLogs:     []string{},
		consoleLogsV2:   []ConsoleLog{},
		consoleMutex:    sync.Mutex{},
		stopped:         false,
	}
	ph.setupConsoleCapture()
	return ph
}

// Ctx returns the underlying chromedp context.
//
// Returns context.Context which is the chromedp browser context.
func (ph *PageHelper) Ctx() context.Context {
	return ph.ctx
}

// ConsoleLogs returns a copy of the captured console logs.
//
// Returns []string which contains a copy of all logged messages.
//
// Safe for concurrent use.
func (ph *PageHelper) ConsoleLogs() []string {
	ph.consoleMutex.Lock()
	defer ph.consoleMutex.Unlock()

	logs := make([]string, len(ph.consoleLogs))
	copy(logs, ph.consoleLogs)
	return logs
}

// ClearConsoleLogs clears the console log buffer.
//
// Safe for concurrent use. Uses mutex to protect internal state.
func (ph *PageHelper) ClearConsoleLogs() {
	js := scripts.MustGet("console_clear.js")
	clearContext, cancel := context.WithTimeoutCause(ph.ctx, 2*time.Second, errors.New("browser timeout"))
	defer cancel()
	_ = chromedp.Run(clearContext, chromedp.Evaluate(js, nil))

	time.Sleep(consoleClearDelay)

	ph.consoleMutex.Lock()
	ph.consoleLogs = []string{}
	ph.consoleLogsV2 = []ConsoleLog{}
	ph.consoleMutex.Unlock()
}

// ConsoleLogsWithLevel returns a copy of the captured console logs with their levels.
//
// Returns []ConsoleLog which contains a snapshot of all captured logs.
//
// Safe for concurrent use. The returned slice is a copy, so callers may modify it without
// affecting the internal state.
func (ph *PageHelper) ConsoleLogsWithLevel() []ConsoleLog {
	ph.consoleMutex.Lock()
	defer ph.consoleMutex.Unlock()

	logs := make([]ConsoleLog, len(ph.consoleLogsV2))
	copy(logs, ph.consoleLogsV2)
	return logs
}

// ConsoleLogsByLevel returns console logs filtered by level.
//
// Takes level (string) which specifies the log level to filter by.
//
// Returns []ConsoleLog which contains all logs matching the given level.
//
// Safe for concurrent use. Guards access with a mutex.
func (ph *PageHelper) ConsoleLogsByLevel(level string) []ConsoleLog {
	ph.consoleMutex.Lock()
	defer ph.consoleMutex.Unlock()

	var filtered []ConsoleLog
	for _, log := range ph.consoleLogsV2 {
		if log.Level == level {
			filtered = append(filtered, log)
		}
	}
	return filtered
}

// HasConsoleErrors returns true if any error-level messages were logged.
//
// Returns bool which is true when at least one console log has error level.
//
// Safe for concurrent use; protects access with a mutex.
func (ph *PageHelper) HasConsoleErrors() bool {
	ph.consoleMutex.Lock()
	defer ph.consoleMutex.Unlock()

	for _, log := range ph.consoleLogsV2 {
		if log.Level == "error" {
			return true
		}
	}
	return false
}

// ConsoleErrors returns all error-level console messages.
//
// Returns []ConsoleLog which contains all console entries logged at error level.
func (ph *PageHelper) ConsoleErrors() []ConsoleLog {
	return ph.ConsoleLogsByLevel("error")
}

// Close closes the page, handling beforeunload dialogues and signalling the console
// capture task to stop.
//
// Concurrency: safe for concurrent use. The stop channel is closed under consoleMutex to
// prevent double-close.
func (ph *PageHelper) Close() {
	ph.consoleMutex.Lock()
	if !ph.stopped {
		close(ph.stopChan)
		ph.stopped = true
	}
	ph.consoleMutex.Unlock()

	ph.cancel(errors.New("page helper closed"))
}

// Navigate navigates to a URL and waits for the page to stabilise.
//
// Takes url (string) which specifies the target URL to navigate to.
//
// Returns error when navigation fails or the page does not become ready.
func (ph *PageHelper) Navigate(url string) error {
	_, err := ph.NavigateStatus(url)
	return err
}

// NavigateStatus navigates to a URL, waits for the page to stabilise and reports the HTTP
// status of the document it landed on, after any redirects.
//
// Takes url (string) which specifies the target URL to navigate to.
//
// Returns int which is the final document's HTTP status, or zero when the navigation
// produced no HTTP response.
// Returns error when navigation fails or the page does not become ready.
func (ph *PageHelper) NavigateStatus(url string) (int, error) {
	timedCtx, cancel := context.WithTimeoutCause(ph.ctx, navigationTimeout, fmt.Errorf("browser Navigate exceeded %s timeout", navigationTimeout))
	defer cancel()

	response, err := chromedp.RunResponse(timedCtx, chromedp.Navigate(url))
	if err != nil {
		return 0, fmt.Errorf("navigating to %s: %w", url, err)
	}
	if err := chromedp.Run(timedCtx, chromedp.WaitReady("body")); err != nil {
		return 0, fmt.Errorf("waiting for %s to be ready: %w", url, err)
	}

	_ = WaitStable(timedCtx, stableCheckInterval)

	if response == nil {
		return 0, nil
	}
	return int(response.Status), nil
}

// setupConsoleCapture begins capturing console logs and document response headers from
// the page.
func (ph *PageHelper) setupConsoleCapture() {
	chromedp.ListenTarget(ph.ctx, func(ev any) {
		ph.documentHeaders.record(ev)
		ph.handleConsoleEvent(ev)
	})
}

// currentDocumentHeaders returns the recorded response headers of the document shown in
// the main frame.
//
// Returns map[string]string which holds the headers with lower-case names, or nil when
// the document's response was not recorded.
// Returns error when the main frame cannot be read.
func (ph *PageHelper) currentDocumentHeaders(ctx context.Context) (map[string]string, error) {
	loaderID, err := mainFrameLoaderID(ctx)
	if err != nil {
		return nil, err
	}
	return ph.documentHeaders.lookup(loaderID), nil
}

// handleConsoleEvent processes a console API event.
//
// Takes ev (any) which is the raw console event to process.
func (ph *PageHelper) handleConsoleEvent(ev any) {
	select {
	case <-ph.stopChan:
		return
	default:
	}

	e, ok := ev.(*runtime.EventConsoleAPICalled)
	if !ok {
		return
	}

	message := buildConsoleMessage(e.Args)
	level := mapConsoleLevel(e.Type)
	ph.recordConsoleLog(message, level)
}

// recordConsoleLog records a console log entry under lock.
//
// Takes message (string) which is the log message to record.
// Takes level (string) which is the log severity level.
//
// Safe for concurrent use. Uses consoleMutex to protect access to the log slices. Does
// nothing if the helper has been stopped.
func (ph *PageHelper) recordConsoleLog(message, level string) {
	ph.consoleMutex.Lock()
	defer ph.consoleMutex.Unlock()

	if ph.stopped {
		return
	}

	ph.consoleLogs = append(ph.consoleLogs, message)
	ph.consoleLogsV2 = append(ph.consoleLogsV2, ConsoleLog{
		Time:    time.Now(),
		Level:   level,
		Message: message,
	})
}

// DefaultBrowserOptions returns the default browser options.
//
// Returns BrowserOptions which is configured with headless mode enabled.
func DefaultBrowserOptions() BrowserOptions {
	return BrowserOptions{
		Headless:         true,
		ChromePath:       "",
		ChromeFlags:      nil,
		IgnoreCertErrors: false,
		SocketDir:        "",
	}
}

// WaitStable waits for the page DOM to stabilise, meaning no changes occur for the given
// interval.
//
// Takes interval (time.Duration) which sets how long to wait between checks.
//
// Returns error when the context is cancelled or the DOM cannot be read.
func WaitStable(ctx context.Context, interval time.Duration) error {
	var previousHTML string
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	deadline := time.Now().Add(stableMaxWait)

	for {
		select {
		case <-ctx.Done():
			return context.Cause(ctx)
		case <-ticker.C:
			var html string
			err := chromedp.Run(ctx, chromedp.OuterHTML("html", &html, chromedp.ByQuery))
			if err != nil {
				return err
			}
			if html == previousHTML {
				return nil
			}
			previousHTML = html

			if time.Now().After(deadline) {
				return nil
			}
		}
	}
}

// buildConsoleMessage converts console arguments to a single message string.
//
// Takes arguments ([]*runtime.RemoteObject) which are the console arguments to convert.
//
// Returns string which is the space-separated message built from all arguments.
func buildConsoleMessage(arguments []*runtime.RemoteObject) string {
	parts := make([]string, 0, len(arguments))
	for _, argument := range arguments {
		parts = append(parts, remoteObjectToString(argument))
	}
	return strings.Join(parts, " ")
}

// remoteObjectToString converts a CDP RemoteObject to its string representation.
//
// Takes argument (*runtime.RemoteObject) which is the remote object to convert.
//
// Returns string which is the value, description, or formatted representation.
func remoteObjectToString(argument *runtime.RemoteObject) string {
	if len([]byte(argument.Value)) > 0 {
		s := string([]byte(argument.Value))
		if len(s) >= 2 && s[0] == '"' && s[len(s)-1] == '"' {
			return s[1 : len(s)-1]
		}
		return s
	}
	if argument.Description != "" {
		return argument.Description
	}
	return fmt.Sprintf("%v", argument)
}

// mapConsoleLevel maps a runtime.APIType to a simple level string.
//
// Takes t (runtime.APIType) which specifies the console API type to map.
//
// Returns string which is the corresponding level name such as "debug", "info", "error",
// "warn", "trace", or "log" for unhandled types.
func mapConsoleLevel(t runtime.APIType) string {
	switch t {
	case runtime.APITypeDebug:
		return "debug"
	case runtime.APITypeInfo:
		return "info"
	case runtime.APITypeError:
		return "error"
	case runtime.APITypeWarning:
		return "warn"
	case runtime.APITypeTrace:
		return "trace"
	default:
		return "log"
	}
}

// allocatorOptions builds the Chrome launch options.
//
// Takes opts (BrowserOptions) which specifies the browser settings.
// Takes userDataDir (string) which is the private profile directory.
//
// Returns []chromedp.ExecAllocatorOption which configures the Chrome process.
func allocatorOptions(opts BrowserOptions, userDataDir string) []chromedp.ExecAllocatorOption {
	var headless any = false
	if opts.Headless {
		headless = "new"
	}
	chromeFlags := opts.ChromeFlags
	if chromeFlags == nil {
		chromeFlags = DefaultChromeFlags()
	}

	options := append(chromedp.DefaultExecAllocatorOptions[:],
		chromedp.UserDataDir(userDataDir),
		chromedp.Flag("headless", headless),
		chromedp.Flag(disableBackForwardCacheFlag, true),
	)
	for _, flag := range chromeFlags {
		options = append(options, chromedp.Flag(flag.Name, flag.Value))
	}
	if opts.IgnoreCertErrors {
		options = append(options, chromedp.Flag("ignore-certificate-errors", true))
	}
	if opts.ChromePath != "" {
		options = append(options, chromedp.ExecPath(opts.ChromePath))
	}
	if opts.SocketDir != "" {
		options = append(options, chromedp.Env("TMPDIR="+opts.SocketDir))
	}
	return options
}
