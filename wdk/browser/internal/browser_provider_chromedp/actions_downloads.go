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
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/chromedp/cdproto/browser"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/chromedp"
	"piko.sh/piko/wdk/browser/internal/browser_provider_chromedp/scripts"
	"piko.sh/safedisk"
)

const (
	// downloadDirPerm is the permission mode for created download directories.
	downloadDirPerm = 0750

	// downloadChannelBufferSize is the buffer size for the download notification channel.
	downloadChannelBufferSize = 10

	// errFmtCreateDownloadDir is the error format for download directory creation failures.
	errFmtCreateDownloadDir = "creating download directory: %w"

	// safeFilenameHashLength bounds the prefix of the SHA-256 digest used when synthesising
	// a replacement for an unsafe suggested filename.
	safeFilenameHashLength = 16
)

var (
	// errDownloadTimeout is the cause when a download does not finish within its timeout.
	errDownloadTimeout = errors.New("download did not finish within its timeout")

	// errDownloadCancelled reports that the browser cancelled a download before it
	// completed.
	errDownloadCancelled = errors.New("download was cancelled")

	// ErrUnsafeDownloadPath indicates the suggested filename was rejected because it
	// contained path separators, parent traversal segments, or escaped the download
	// directory.
	ErrUnsafeDownloadPath = errors.New("download filename rejected as unsafe")
)

// DownloadInfo holds details about a file download, including its progress and state.
type DownloadInfo struct {
	// GUID is the unique identifier for this download.
	GUID string

	// URL is the download location for this resource.
	URL string

	// SuggestedFilename is the filename from the Content-Disposition header.
	SuggestedFilename string

	// Path is the full file path where the download is saved.
	Path string

	// State indicates the download status: "inProgress", "completed", or "canceled".
	State string

	// ReceivedBytes is the number of bytes downloaded so far.
	ReceivedBytes int64

	// TotalBytes is the total size of the download in bytes; -1 if unknown.
	TotalBytes int64
}

// downloadOutcome is the single result a download listener reports.
type downloadOutcome struct {
	// info holds the completed download, or nil when err is set.
	info *DownloadInfo

	// err holds why the download did not complete.
	err error
}

// singleDownloadListener follows the first download that starts after it is set up, and
// reports its outcome once.
type singleDownloadListener struct {
	// outcomeCh receives the single result.
	outcomeCh chan downloadOutcome

	// started holds the download being followed; nil until one begins.
	started *DownloadInfo

	// downloadDir is the directory the browser saves downloads in.
	downloadDir string

	// mu guards started and done.
	mu sync.Mutex

	// done is true once the outcome has been reported.
	done bool
}

// handleEvent processes one browser event.
//
// Takes ev (any) which is the browser event.
//
// Safe for concurrent use.
func (l *singleDownloadListener) handleEvent(ev any) {
	l.mu.Lock()
	defer l.mu.Unlock()

	if l.done {
		return
	}

	switch event := ev.(type) {
	case *browser.EventDownloadWillBegin:
		l.handleBegin(event)
	case *browser.EventDownloadProgress:
		l.handleProgress(event)
	}
}

// handleBegin starts following the first download. Callers must hold mu.
//
// Takes event (*browser.EventDownloadWillBegin) which describes the new download.
func (l *singleDownloadListener) handleBegin(event *browser.EventDownloadWillBegin) {
	if l.started != nil {
		return
	}
	path, err := savedDownloadPath(l.downloadDir, event.GUID)
	if err != nil {
		l.report(downloadOutcome{info: nil, err: err})
		return
	}
	l.started = &DownloadInfo{
		GUID:              event.GUID,
		URL:               event.URL,
		SuggestedFilename: event.SuggestedFilename,
		Path:              path,
		State:             string(browser.DownloadProgressStateInProgress),
		ReceivedBytes:     0,
		TotalBytes:        0,
	}
}

// handleProgress records progress on the followed download and reports it once it has
// completed or was cancelled. Callers must hold mu.
//
// Takes event (*browser.EventDownloadProgress) which describes the progress.
func (l *singleDownloadListener) handleProgress(event *browser.EventDownloadProgress) {
	if l.started == nil || event.GUID != l.started.GUID {
		return
	}
	l.started.ReceivedBytes = int64(event.ReceivedBytes)
	l.started.TotalBytes = int64(event.TotalBytes)
	l.started.State = string(event.State)

	switch event.State {
	case browser.DownloadProgressStateCompleted:
		l.report(downloadOutcome{info: new(*l.started), err: nil})
	case browser.DownloadProgressStateCanceled:
		l.report(downloadOutcome{info: nil, err: fmt.Errorf("download %s: %w", event.GUID, errDownloadCancelled)})
	default:
	}
}

// report sends the outcome once. Callers must hold mu.
//
// Takes outcome (downloadOutcome) which is the result to send.
func (l *singleDownloadListener) report(outcome downloadOutcome) {
	l.done = true
	select {
	case l.outcomeCh <- outcome:
	default:
	}
}

// DownloadTracker monitors file downloads and manages their progress.
type DownloadTracker struct {
	// downloads maps download GUIDs to their tracking information.
	downloads map[string]*DownloadInfo

	// downloadCh receives the outcome of each download that completes or is cancelled.
	downloadCh chan downloadOutcome

	// stopChan signals the event listener to stop processing.
	stopChan chan struct{}

	// sandbox provides sandboxed filesystem access for download directory operations.
	sandbox safedisk.Sandbox

	// sandboxFactory creates sandboxes for filesystem access. When nil,
	// safedisk.NewNoOpSandbox is used as a fallback.
	sandboxFactory safedisk.Factory

	// downloadDir is the directory path for saving downloaded files; empty means the path is
	// not modified.
	downloadDir string

	// mu sync.RWMutex // mu guards access to the tracker state.
	mu sync.RWMutex

	// enabled indicates whether download tracking is active.
	enabled bool

	// stopped tracks whether stopChan has been closed.
	stopped bool
}

// DownloadTrackerOption configures a DownloadTracker.
type DownloadTrackerOption func(*DownloadTracker)

// NewDownloadTracker creates a new download tracker.
//
// Takes downloadDir (string) which specifies the directory for downloads.
// Takes opts (...DownloadTrackerOption) which provides optional configuration for the
// tracker.
//
// Returns *DownloadTracker which is ready for use but not yet enabled.
func NewDownloadTracker(downloadDir string, opts ...DownloadTrackerOption) *DownloadTracker {
	dt := &DownloadTracker{
		downloads:      make(map[string]*DownloadInfo),
		downloadCh:     make(chan downloadOutcome, downloadChannelBufferSize),
		stopChan:       make(chan struct{}),
		downloadDir:    downloadDir,
		mu:             sync.RWMutex{},
		enabled:        false,
		stopped:        false,
		sandbox:        nil,
		sandboxFactory: nil,
	}

	for _, opt := range opts {
		opt(dt)
	}

	if dt.sandbox == nil && downloadDir != "" {
		var sandbox safedisk.Sandbox
		var err error
		if dt.sandboxFactory != nil {
			sandbox, err = dt.sandboxFactory.Create("browser-download-dir", downloadDir, safedisk.ModeReadWrite)
		} else {
			sandbox, err = safedisk.NewNoOpSandbox(downloadDir, safedisk.ModeReadWrite)
		}
		if err == nil {
			dt.sandbox = sandbox
		}
	}

	return dt
}

// Enable enables download tracking and sets the download directory.
//
// Takes ctx (*ActionContext) which provides the browser context for setting download
// behaviour and event listeners.
//
// Returns error when creating the download directory fails or setting the download
// behaviour fails.
//
// Safe for concurrent use; protected by a mutex.
func (dt *DownloadTracker) Enable(ctx *ActionContext) error {
	dt.mu.Lock()
	defer dt.mu.Unlock()

	if dt.enabled {
		return nil
	}

	if err := dt.createDownloadDir(); err != nil {
		return err
	}

	if err := dt.setDownloadBehavior(ctx); err != nil {
		return err
	}

	dt.setupEventListener(ctx)
	dt.enabled = true
	return nil
}

// Disable disables download tracking.
//
// Takes ctx (*ActionContext) which provides the browser context for the operation.
//
// Returns error when the download behaviour cannot be reset.
//
// Safe for concurrent use. Signals any active listener goroutine to stop.
func (dt *DownloadTracker) Disable(ctx *ActionContext) error {
	dt.mu.Lock()

	if !dt.enabled {
		dt.mu.Unlock()
		return nil
	}

	if !dt.stopped {
		close(dt.stopChan)
		dt.stopped = true
	}
	dt.enabled = false
	dt.mu.Unlock()

	err := chromedp.Run(ctx.Ctx, chromedp.ActionFunc(func(ctx2 context.Context) error {
		return browser.SetDownloadBehavior(browser.SetDownloadBehaviorBehaviorDefault).Do(ctx2)
	}))
	if err != nil {
		return fmt.Errorf("disabling download behaviour: %w", err)
	}

	return nil
}

// WaitForDownload waits for a download to complete within the timeout.
//
// The browser saves each download under its GUID, so Path is the download directory
// joined with the GUID, not the suggested filename.
//
// Takes timeout (time.Duration) which specifies the maximum time to wait for a download
// to complete.
//
// Returns *DownloadInfo which contains details about the completed download.
// Returns error when the timeout is reached before a download completes (wrapping
// errDownloadTimeout), when the download is cancelled (wrapping errDownloadCancelled), or
// when the GUID would escape the download directory.
func (dt *DownloadTracker) WaitForDownload(timeout time.Duration) (*DownloadInfo, error) {
	timer := time.NewTimer(timeout)
	defer timer.Stop()

	select {
	case outcome := <-dt.downloadCh:
		if outcome.err != nil {
			return nil, outcome.err
		}
		info := outcome.info
		if dt.downloadDir != "" {
			path, err := savedDownloadPath(dt.downloadDir, info.GUID)
			if err != nil {
				return nil, err
			}
			dt.mu.Lock()
			info.Path = path
			dt.mu.Unlock()
		}
		return info, nil
	case <-timer.C:
		return nil, fmt.Errorf("waiting %s for a download: %w", timeout, errDownloadTimeout)
	}
}

// sanitiseSuggestedFilename normalises a remote-supplied filename so it cannot escape its
// containing directory. Returns the cleaned base name when the input is safe, or a
// SHA-256 derived replacement when the input contains separators, parent traversal
// segments, leading dots, or reduces to an empty component.
//
// Takes suggested (string) which is the filename hint received from the remote (typically
// Content-Disposition).
//
// Returns string which is always a single, safe path component with no separators.
func sanitiseSuggestedFilename(suggested string) string {
	trimmed := strings.TrimSpace(suggested)
	if trimmed == "" {
		return synthesiseSafeFilename(suggested)
	}

	if strings.ContainsAny(trimmed, "/\\") || strings.Contains(trimmed, "..") {
		return synthesiseSafeFilename(suggested)
	}

	if strings.HasPrefix(trimmed, ".") {
		return synthesiseSafeFilename(suggested)
	}

	base := filepath.Base(trimmed)
	if base == "" || base == "." || base == ".." || base != trimmed {
		return synthesiseSafeFilename(suggested)
	}

	return base
}

// synthesiseSafeFilename produces a deterministic safe filename from the rejected input
// by hashing it and preserving any safe-looking extension.
//
// Takes original (string) which is the rejected filename used to derive the replacement
// so callers can correlate downloads with their attempts.
//
// Returns string which is a deterministic, separator-free filename.
func synthesiseSafeFilename(original string) string {
	digest := sha256.Sum256([]byte(original))
	prefix := hex.EncodeToString(digest[:])
	if len(prefix) > safeFilenameHashLength {
		prefix = prefix[:safeFilenameHashLength]
	}

	ext := filepath.Ext(original)
	cleanExt := safeExtension(ext)

	return "download-" + prefix + cleanExt
}

// safeExtension returns the input extension when it consists solely of an initial '.'
// followed by alphanumerics or hyphens. Anything else becomes an empty string so a
// hostile suffix cannot leak through.
//
// Takes ext (string) which is the candidate extension including the leading dot, or empty
// when the original had none.
//
// Returns string which is the extension when safe, or empty otherwise.
func safeExtension(ext string) string {
	if ext == "" || ext == "." {
		return ""
	}
	if !strings.HasPrefix(ext, ".") {
		return ""
	}
	for _, r := range ext[1:] {
		switch {
		case r >= 'a' && r <= 'z':
		case r >= 'A' && r <= 'Z':
		case r >= '0' && r <= '9':
		case r == '-':
		default:
			return ""
		}
	}
	return ext
}

var (
	// pathComparisonIsCaseInsensitive selects case-insensitive path prefix matching.
	//
	// NTFS and the default macOS filesystem (HFS+/APFS in case-insensitive mode) treat
	// `C:\Foo` and `c:\foo` as the same path, so a case-sensitive prefix check would either
	// falsely reject legitimate downloads or fail to recognise an escape attempt that varies
	// only by letter case. Tests override this to exercise both branches on a single host.
	pathComparisonIsCaseInsensitive = runtime.GOOS == "windows"
)

// pathHasPrefix reports whether path begins with prefix.
//
// Uses platform-appropriate case sensitivity: on Windows the comparison is
// case-insensitive to match NTFS semantics; on POSIX systems it is byte-exact. Both
// inputs are expected to already be cleaned and to share a trailing separator so
// substring boundaries match directory boundaries.
//
// Takes path (string) which is the candidate cleaned absolute path.
// Takes prefix (string) which is the cleaned download directory plus separator.
//
// Returns bool which is true when path is rooted inside prefix.
func pathHasPrefix(path, prefix string) bool {
	if pathComparisonIsCaseInsensitive {
		if len(path) < len(prefix) {
			return false
		}
		return strings.EqualFold(path[:len(prefix)], prefix)
	}
	return strings.HasPrefix(path, prefix)
}

// safeDownloadPath joins a sanitised filename onto the download directory and verifies
// the resulting absolute path remains inside the directory.
//
// Takes downloadDir (string) which is the directory configured for downloads.
// Takes suggested (string) which is the remote-supplied filename hint.
//
// Returns string which is the validated absolute or directory-joined path.
// Returns error which wraps ErrUnsafeDownloadPath when the resolved path escapes
// downloadDir or the absolute path cannot be derived.
func safeDownloadPath(downloadDir, suggested string) (string, error) {
	safeName := sanitiseSuggestedFilename(suggested)
	joined := filepath.Join(downloadDir, safeName)

	absDir, err := filepath.Abs(downloadDir)
	if err != nil {
		return "", fmt.Errorf("resolving download directory: %w", err)
	}
	absJoined, err := filepath.Abs(joined)
	if err != nil {
		return "", fmt.Errorf("resolving download path: %w", err)
	}

	cleanDir := filepath.Clean(absDir) + string(filepath.Separator)
	cleanPath := filepath.Clean(absJoined) + string(filepath.Separator)

	if !pathHasPrefix(cleanPath, cleanDir) {
		return "", fmt.Errorf("filename %q escapes download directory: %w", suggested, ErrUnsafeDownloadPath)
	}

	return joined, nil
}

// GetDownload returns information about a specific download by GUID.
//
// Takes guid (string) which identifies the download to retrieve.
//
// Returns *DownloadInfo which contains the download details, or nil if not found.
//
// Safe for concurrent use.
func (dt *DownloadTracker) GetDownload(guid string) *DownloadInfo {
	dt.mu.RLock()
	defer dt.mu.RUnlock()
	return dt.downloads[guid]
}

// GetAllDownloads returns all tracked downloads.
//
// Returns []*DownloadInfo which contains a copy of all current downloads.
//
// Safe for concurrent use.
func (dt *DownloadTracker) GetAllDownloads() []*DownloadInfo {
	dt.mu.RLock()
	defer dt.mu.RUnlock()

	downloads := make([]*DownloadInfo, 0, len(dt.downloads))
	for _, d := range dt.downloads {
		downloads = append(downloads, d)
	}
	return downloads
}

// ClearDownloads clears the download history.
//
// Safe for concurrent use.
func (dt *DownloadTracker) ClearDownloads() {
	dt.mu.Lock()
	defer dt.mu.Unlock()
	dt.downloads = make(map[string]*DownloadInfo)
}

// createDownloadDir creates the download directory if it does not exist.
//
// Returns error when the directory cannot be created.
func (dt *DownloadTracker) createDownloadDir() error {
	if dt.downloadDir == "" {
		return nil
	}
	if dt.sandbox != nil {
		if err := dt.sandbox.MkdirAll(".", downloadDirPerm); err != nil {
			return fmt.Errorf(errFmtCreateDownloadDir, err)
		}
		return nil
	}
	sandbox, err := safedisk.NewSandbox(dt.downloadDir, safedisk.ModeReadWrite)
	if err != nil {
		return fmt.Errorf(errFmtCreateDownloadDir, err)
	}
	_ = sandbox.Close()
	return nil
}

// setDownloadBehavior configures the browser's download behaviour.
//
// Takes ctx (*ActionContext) which provides the browser context for the operation.
//
// Returns error when the download behaviour cannot be set.
func (dt *DownloadTracker) setDownloadBehavior(ctx *ActionContext) error {
	err := chromedp.Run(ctx.Ctx, chromedp.ActionFunc(func(ctx2 context.Context) error {
		return browser.SetDownloadBehavior(browser.SetDownloadBehaviorBehaviorAllowAndName).
			WithDownloadPath(dt.downloadDir).
			WithEventsEnabled(true).
			Do(ctx2)
	}))
	if err != nil {
		return fmt.Errorf("setting download behaviour: %w", err)
	}
	return nil
}

// setupEventListener sets up the download event listener.
//
// Takes ctx (*ActionContext) which provides the browser context for listening.
//
// Spawns a callback that runs on each download event until the stop channel is closed.
func (dt *DownloadTracker) setupEventListener(ctx *ActionContext) {
	chromedp.ListenTarget(ctx.Ctx, func(ev any) {
		select {
		case <-dt.stopChan:
			return
		default:
		}

		dt.mu.RLock()
		enabled := dt.enabled
		dt.mu.RUnlock()

		if !enabled {
			return
		}

		dt.handleDownloadEvent(ev)
	})
}

// handleDownloadEvent processes download-related browser events.
//
// Takes ev (any) which is the browser event to process.
func (dt *DownloadTracker) handleDownloadEvent(ev any) {
	switch e := ev.(type) {
	case *browser.EventDownloadWillBegin:
		dt.handleDownloadWillBegin(e)
	case *browser.EventDownloadProgress:
		dt.handleDownloadProgress(e)
	}
}

// handleDownloadWillBegin handles the start of a download.
//
// Takes e (*browser.EventDownloadWillBegin) which contains the download event details
// including GUID, URL, and suggested filename.
//
// Safe for concurrent use. Uses mutex to protect access to the downloads map.
func (dt *DownloadTracker) handleDownloadWillBegin(e *browser.EventDownloadWillBegin) {
	dt.mu.Lock()
	defer dt.mu.Unlock()

	dt.downloads[e.GUID] = &DownloadInfo{
		GUID:              e.GUID,
		URL:               e.URL,
		SuggestedFilename: e.SuggestedFilename,
		Path:              "",
		State:             "inProgress",
		ReceivedBytes:     0,
		TotalBytes:        0,
	}
}

// handleDownloadProgress handles download progress updates.
//
// Takes e (*browser.EventDownloadProgress) which contains the progress data.
//
// Safe for concurrent use; protected by mutex.
func (dt *DownloadTracker) handleDownloadProgress(e *browser.EventDownloadProgress) {
	dt.mu.Lock()
	defer dt.mu.Unlock()

	info, ok := dt.downloads[e.GUID]
	if !ok {
		return
	}

	info.ReceivedBytes = int64(e.ReceivedBytes)
	info.TotalBytes = int64(e.TotalBytes)
	info.State = string(e.State)

	if dt.stopped {
		return
	}
	switch e.State {
	case browser.DownloadProgressStateCompleted:
		dt.sendOutcome(downloadOutcome{info: info, err: nil})
	case browser.DownloadProgressStateCanceled:
		dt.sendOutcome(downloadOutcome{info: nil, err: fmt.Errorf("download %s: %w", e.GUID, errDownloadCancelled)})
	default:
	}
}

// sendOutcome passes a finished download to WaitForDownload without blocking the
// browser's event loop; an outcome is dropped when the channel is full. Callers must
// hold mu.
//
// Takes outcome (downloadOutcome) which is the finished download.
func (dt *DownloadTracker) sendOutcome(outcome downloadOutcome) {
	select {
	case dt.downloadCh <- outcome:
	default:
	}
}

// WithDownloadSandbox injects a sandbox for filesystem operations.
//
// Takes sandbox (safedisk.Sandbox) which provides sandboxed filesystem access for
// download operations.
//
// Returns DownloadTrackerOption which configures the tracker with the given sandbox.
func WithDownloadSandbox(sandbox safedisk.Sandbox) DownloadTrackerOption {
	return func(dt *DownloadTracker) {
		dt.sandbox = sandbox
	}
}

// WithDownloadSandboxFactory sets a factory for creating sandboxes in the download
// tracker instead of falling back to safedisk.NewNoOpSandbox.
//
// Takes factory (safedisk.Factory) which creates sandboxes for filesystem access.
//
// Returns DownloadTrackerOption which configures the tracker with the given factory.
func WithDownloadSandboxFactory(factory safedisk.Factory) DownloadTrackerOption {
	return func(dt *DownloadTracker) {
		dt.sandboxFactory = factory
	}
}

// GetDownloadedFile reads the contents of a downloaded file using a sandbox.
//
// Takes sandbox (safedisk.Sandbox) which provides access to the download directory.
// Takes filename (string) which is the name of the downloaded file, not a full path.
//
// Returns []byte which contains the file contents.
// Returns error when the file cannot be read.
func GetDownloadedFile(sandbox safedisk.Sandbox, filename string) ([]byte, error) {
	data, err := sandbox.ReadFile(filename)
	if err != nil {
		return nil, fmt.Errorf("reading downloaded file: %w", err)
	}
	return data, nil
}

// WaitForDownload waits for a download after triggering an action.
//
// It sets up download handling, executes the trigger function, and waits for the download
// to complete.
//
// Takes ctx (*ActionContext) which provides the browser action context.
// Takes downloadDir (string) which specifies the directory for downloaded files.
// Takes timeout (time.Duration) which sets the maximum time to wait.
// Takes trigger (func(...)) which is the function that initiates the download.
//
// Returns *DownloadInfo which contains details about the completed download.
// Returns error when directory creation fails, download setup fails, the trigger function
// returns an error, or the download times out.
func WaitForDownload(ctx *ActionContext, downloadDir string, timeout time.Duration, trigger func() error) (*DownloadInfo, error) {
	var sandbox safedisk.Sandbox
	var sErr error
	if ctx.SandboxFactory != nil {
		sandbox, sErr = ctx.SandboxFactory.Create("browser-download-verify", downloadDir, safedisk.ModeReadWrite)
	} else {
		sandbox, sErr = safedisk.NewNoOpSandbox(downloadDir, safedisk.ModeReadWrite)
	}
	if sErr != nil {
		return nil, fmt.Errorf("creating download sandbox: %w", sErr)
	}
	defer func() { _ = sandbox.Close() }()

	if err := sandbox.MkdirAll(".", downloadDirPerm); err != nil {
		return nil, fmt.Errorf(errFmtCreateDownloadDir, err)
	}

	if err := setDownloadBehaviorForDir(ctx, downloadDir); err != nil {
		return nil, err
	}

	outcomeCh := make(chan downloadOutcome, 1)
	stopListening := setupDownloadListener(ctx, downloadDir, outcomeCh)
	defer stopListening()

	if err := trigger(); err != nil {
		return nil, fmt.Errorf("triggering download: %w", err)
	}

	return waitForDownloadCompletion(ctx.Ctx, outcomeCh, timeout)
}

// CancelDownload cancels an in-progress download.
//
// Takes ctx (*ActionContext) which provides the browser context.
// Takes guid (string) which identifies the download to cancel.
//
// Returns error when the download cannot be cancelled.
func CancelDownload(ctx *ActionContext, guid string) error {
	err := chromedp.Run(ctx.Ctx, chromedp.ActionFunc(func(ctx2 context.Context) error {
		return browser.CancelDownload(guid).Do(ctx2)
	}))
	if err != nil {
		return fmt.Errorf("cancelling download: %w", err)
	}
	return nil
}

// SetDownloadPath sets the download directory for future downloads.
//
// Takes ctx (*ActionContext) which provides the browser context.
// Takes path (string) which specifies the directory path for downloads.
//
// Returns error when the directory cannot be created or the browser fails to accept the
// download path.
func SetDownloadPath(ctx *ActionContext, path string) error {
	var sandbox safedisk.Sandbox
	var sErr error
	if ctx.SandboxFactory != nil {
		sandbox, sErr = ctx.SandboxFactory.Create("browser-download-path", path, safedisk.ModeReadWrite)
	} else {
		sandbox, sErr = safedisk.NewNoOpSandbox(path, safedisk.ModeReadWrite)
	}
	if sErr != nil {
		return fmt.Errorf("creating download sandbox: %w", sErr)
	}
	defer func() { _ = sandbox.Close() }()

	if err := sandbox.MkdirAll(".", downloadDirPerm); err != nil {
		return fmt.Errorf(errFmtCreateDownloadDir, err)
	}

	err := chromedp.Run(ctx.Ctx, chromedp.ActionFunc(func(ctx2 context.Context) error {
		return browser.SetDownloadBehavior(browser.SetDownloadBehaviorBehaviorAllowAndName).
			WithDownloadPath(path).
			WithEventsEnabled(true).
			Do(ctx2)
	}))
	if err != nil {
		return fmt.Errorf("setting download path: %w", err)
	}
	return nil
}

// TriggerDownload triggers a file download via JavaScript.
//
// Takes ctx (*ActionContext) which provides the browser context for execution.
// Takes url (string) which specifies the URL of the file to download.
// Takes filename (string) which sets the name for the downloaded file.
//
// Returns error when the JavaScript execution fails.
func TriggerDownload(ctx *ActionContext, url, filename string) error {
	js := scripts.MustExecute("trigger_download.js.tmpl", map[string]any{
		"URL":      url,
		"Filename": filename,
	})

	return chromedp.Run(ctx.Ctx, chromedp.Evaluate(js, nil))
}

// CreateBlobDownload creates and triggers a download from blob data.
//
// Takes ctx (*ActionContext) which provides the browser context for execution.
// Takes content (string) which contains the blob data to download.
// Takes mimeType (string) which specifies the MIME type of the content.
// Takes filename (string) which sets the name for the downloaded file.
//
// Returns error when the browser script execution fails.
func CreateBlobDownload(ctx *ActionContext, content, mimeType, filename string) error {
	js := scripts.MustExecute("create_blob_download.js.tmpl", map[string]any{
		"Content":  content,
		"MimeType": mimeType,
		"Filename": filename,
	})

	return chromedp.Run(ctx.Ctx, chromedp.Evaluate(js, nil))
}

// DownloadScreenshot saves a screenshot as a download.
//
// Takes ctx (*ActionContext) which provides the browser context for the screenshot
// capture.
//
// Returns error when the screenshot cannot be captured.
func DownloadScreenshot(ctx *ActionContext) error {
	if _, err := captureScreenshot(ctx.Ctx, defaultScreenshotTimeout, page.CaptureScreenshot()); err != nil {
		return fmt.Errorf("capturing screenshot for download: %w", err)
	}
	return nil
}

// setDownloadBehaviorForDir configures download behaviour for a specific directory.
//
// Takes ctx (*ActionContext) which provides the browser action context.
// Takes downloadDir (string) which specifies the target download directory.
//
// Returns error when setting the download behaviour fails.
func setDownloadBehaviorForDir(ctx *ActionContext, downloadDir string) error {
	err := chromedp.Run(ctx.Ctx, chromedp.ActionFunc(func(ctx2 context.Context) error {
		return browser.SetDownloadBehavior(browser.SetDownloadBehaviorBehaviorAllowAndName).
			WithDownloadPath(downloadDir).
			WithEventsEnabled(true).
			Do(ctx2)
	}))
	if err != nil {
		return fmt.Errorf("setting download behaviour: %w", err)
	}
	return nil
}

// setupDownloadListener listens for the first download that starts after it is set up,
// and reports it once the browser says it has completed or was cancelled.
//
// Takes ctx (*ActionContext) which provides the browser context to listen on.
// Takes downloadDir (string) which specifies the directory for downloaded files.
// Takes outcomeCh (chan downloadOutcome) which receives the single result.
//
// Returns func() which removes the listener; call it once the wait is over.
func setupDownloadListener(ctx *ActionContext, downloadDir string, outcomeCh chan downloadOutcome) func() {
	listener := &singleDownloadListener{
		outcomeCh:   outcomeCh,
		started:     nil,
		downloadDir: downloadDir,
		mu:          sync.Mutex{},
		done:        false,
	}
	listenCtx, stopListening := context.WithCancelCause(ctx.Ctx)
	chromedp.ListenTarget(listenCtx, listener.handleEvent)
	return func() { stopListening(errListenerStopped) }
}

// waitForDownloadCompletion waits for the listener to report the download's outcome.
//
// Takes outcomeCh (chan downloadOutcome) which receives the result.
// Takes timeout (time.Duration) which bounds the whole wait, from the trigger to the
// browser reporting the download complete.
//
// Returns *DownloadInfo which contains details of the completed download.
// Returns error when the download is cancelled, its GUID is unsafe, it does not finish in
// time (wrapping errDownloadTimeout), or ctx ends (wrapping errTabContextEnded).
func waitForDownloadCompletion(ctx context.Context, outcomeCh chan downloadOutcome, timeout time.Duration) (*DownloadInfo, error) {
	waitCtx, cancel := context.WithTimeoutCause(ctx, timeout, errDownloadTimeout)
	defer cancel()

	select {
	case outcome := <-outcomeCh:
		return outcome.info, outcome.err
	case <-waitCtx.Done():
		if endedErr := tabContextEndedError(ctx); endedErr != nil {
			return nil, fmt.Errorf("waiting for the download to complete: %w", endedErr)
		}
		return nil, fmt.Errorf("waiting for the download to complete after %v: %w", timeout, context.Cause(waitCtx))
	}
}

// savedDownloadPath returns where the browser saves a download in downloadDir. The
// browser names the file after the download's GUID.
//
// Takes downloadDir (string) which is the directory configured for downloads.
// Takes guid (string) which is the browser's identifier for the download.
//
// Returns string which is the path of the saved file.
// Returns error which wraps ErrUnsafeDownloadPath when the GUID is not a plain file name.
func savedDownloadPath(downloadDir, guid string) (string, error) {
	if sanitiseSuggestedFilename(guid) != guid {
		return "", fmt.Errorf("download GUID %q is not a plain file name: %w", guid, ErrUnsafeDownloadPath)
	}
	return safeDownloadPath(downloadDir, guid)
}
