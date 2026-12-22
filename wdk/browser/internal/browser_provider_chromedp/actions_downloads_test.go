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
	"errors"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/chromedp/cdproto/browser"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/safedisk"
)

func TestNewDownloadTracker(t *testing.T) {
	dt := NewDownloadTracker("/tmp/downloads")

	require.NotNil(t, dt)
	assert.Equal(t, "/tmp/downloads", dt.downloadDir)
	assert.False(t, dt.enabled, "a new tracker is not enabled")
	assert.False(t, dt.stopped, "a new tracker is not stopped")
	assert.Empty(t, dt.downloads)
}

func TestDownloadTracker_GetDownload(t *testing.T) {
	dt := NewDownloadTracker("")

	dt.downloads["guid-1"] = &DownloadInfo{
		GUID:       "guid-1",
		URL:        "https://example.com/file.pdf",
		State:      "completed",
		TotalBytes: 1024,
	}

	t.Run("existing download", func(t *testing.T) {
		d := dt.GetDownload("guid-1")
		require.NotNil(t, d)
		assert.Equal(t, "guid-1", d.GUID)
		assert.Equal(t, "https://example.com/file.pdf", d.URL)
	})

	t.Run("non-existent download", func(t *testing.T) {
		assert.Nil(t, dt.GetDownload("no-such-guid"))
	})
}

func TestDownloadTracker_GetAllDownloads(t *testing.T) {
	dt := NewDownloadTracker("")

	t.Run("empty tracker", func(t *testing.T) {
		assert.Empty(t, dt.GetAllDownloads())
	})

	t.Run("with downloads", func(t *testing.T) {
		dt.downloads["a"] = &DownloadInfo{GUID: "a"}
		dt.downloads["b"] = &DownloadInfo{GUID: "b"}

		assert.Len(t, dt.GetAllDownloads(), 2)
	})
}

func TestDownloadTracker_ClearDownloads(t *testing.T) {
	dt := NewDownloadTracker("")
	dt.downloads["a"] = &DownloadInfo{GUID: "a"}
	dt.downloads["b"] = &DownloadInfo{GUID: "b"}

	dt.ClearDownloads()

	assert.Empty(t, dt.downloads)
	assert.Empty(t, dt.GetAllDownloads())
}

func TestDownloadTracker_CreateDownloadDir_Sandbox(t *testing.T) {
	t.Parallel()

	t.Run("creates directory via sandbox", func(t *testing.T) {
		t.Parallel()
		sandbox := safedisk.NewMockSandbox("/downloads", safedisk.ModeReadWrite)
		defer func() { _ = sandbox.Close() }()

		dt := NewDownloadTracker("/downloads", WithDownloadSandbox(sandbox))

		require.NoError(t, dt.createDownloadDir())
		assert.GreaterOrEqual(t, sandbox.CallCounts["MkdirAll"], 1, "MkdirAll must be called")
	})

	t.Run("MkdirAll error propagates", func(t *testing.T) {
		t.Parallel()
		sandbox := safedisk.NewMockSandbox("/downloads", safedisk.ModeReadWrite)
		defer func() { _ = sandbox.Close() }()
		sandbox.MkdirAllErr = errors.New("disk full")

		dt := NewDownloadTracker("/downloads", WithDownloadSandbox(sandbox))

		require.Error(t, dt.createDownloadDir())
	})

	t.Run("empty download directory is noop", func(t *testing.T) {
		t.Parallel()
		dt := NewDownloadTracker("")

		require.NoError(t, dt.createDownloadDir())
	})
}

func TestSanitiseSuggestedFilename(t *testing.T) {
	t.Parallel()

	cases := []struct {
		wantMatch func(string) bool
		name      string
		input     string
		wantBase  string
		wantSafe  bool
	}{
		{
			name:     "plain filename passes through",
			input:    "report.pdf",
			wantSafe: true,
			wantBase: "report.pdf",
		},
		{
			name:      "parent traversal is rewritten",
			input:     "../../etc/passwd",
			wantSafe:  false,
			wantMatch: func(s string) bool { return strings.HasPrefix(s, "download-") && !strings.Contains(s, "..") },
		},
		{
			name:      "absolute path is rewritten",
			input:     "/etc/passwd",
			wantSafe:  false,
			wantMatch: func(s string) bool { return strings.HasPrefix(s, "download-") },
		},
		{
			name:      "windows separator is rewritten",
			input:     "..\\..\\windows\\system32\\cmd.exe",
			wantSafe:  false,
			wantMatch: func(s string) bool { return strings.HasPrefix(s, "download-") },
		},
		{
			name:      "leading dot is rewritten",
			input:     ".bashrc",
			wantSafe:  false,
			wantMatch: func(s string) bool { return strings.HasPrefix(s, "download-") },
		},
		{
			name:      "empty input is rewritten",
			input:     "",
			wantSafe:  false,
			wantMatch: func(s string) bool { return strings.HasPrefix(s, "download-") },
		},
		{
			name:      "dot only is rewritten",
			input:     ".",
			wantSafe:  false,
			wantMatch: func(s string) bool { return strings.HasPrefix(s, "download-") },
		},
		{
			name:      "double dot is rewritten",
			input:     "..",
			wantSafe:  false,
			wantMatch: func(s string) bool { return strings.HasPrefix(s, "download-") },
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			got := sanitiseSuggestedFilename(tc.input)

			require.NotContains(t, got, "/")
			require.NotContains(t, got, "\\")

			if tc.wantSafe {
				assert.Equal(t, tc.wantBase, got)
				return
			}

			assert.True(t, tc.wantMatch(got), "sanitised filename %q does not match the expected shape", got)
		})
	}
}

func TestSafeDownloadPath_RejectsEscapingAbsolutePath(t *testing.T) {
	t.Parallel()

	directory := t.TempDir()
	path, err := safeDownloadPath(directory, "/etc/passwd")
	require.NoError(t, err)

	absolutePath, err := filepath.Abs(path)
	require.NoError(t, err)
	absoluteDirectory, err := filepath.Abs(directory)
	require.NoError(t, err)
	assert.True(t, strings.HasPrefix(absolutePath, absoluteDirectory), "path %q escaped %q", absolutePath, absoluteDirectory)
	assert.NotContains(t, filepath.Base(absolutePath), "passwd", "the rewritten name must not keep the remote-supplied component")
}

func TestSafeDownloadPath_AllowsPlainFilename(t *testing.T) {
	t.Parallel()

	path, err := safeDownloadPath(t.TempDir(), "report.pdf")
	require.NoError(t, err)
	assert.Equal(t, "report.pdf", filepath.Base(path))
}

func TestDownloadTracker_WaitForDownload_PathIsTheGUID(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name              string
		guid              string
		suggestedFilename string
	}{
		{name: "parent traversal in the suggested name", guid: "guid-traverse", suggestedFilename: "../../etc/passwd"},
		{name: "absolute suggested name", guid: "guid-abs", suggestedFilename: "/etc/passwd"},
		{name: "blank suggested name", guid: "guid-empty", suggestedFilename: " "},
		{name: "plain suggested name", guid: "guid-plain", suggestedFilename: "report.pdf"},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			directory := t.TempDir()
			dt := NewDownloadTracker(directory)
			dt.downloadCh <- downloadOutcome{
				info: &DownloadInfo{
					GUID:              testCase.guid,
					URL:               "https://example.com/x",
					SuggestedFilename: testCase.suggestedFilename,
					State:             "completed",
				},
				err: nil,
			}

			info, err := dt.WaitForDownload(time.Second)
			require.NoError(t, err)
			require.NotNil(t, info)
			assert.Equal(t, filepath.Join(directory, testCase.guid), info.Path)
		})
	}
}

func TestDownloadTracker_WaitForDownload_RejectsAnUnsafeGUID(t *testing.T) {
	t.Parallel()

	dt := NewDownloadTracker(t.TempDir())
	dt.downloadCh <- downloadOutcome{info: &DownloadInfo{GUID: "../escape", State: "completed"}, err: nil}

	_, err := dt.WaitForDownload(time.Second)
	require.ErrorIs(t, err, ErrUnsafeDownloadPath)
}

func TestDownloadTracker_WaitForDownload_ReportsATimeout(t *testing.T) {
	t.Parallel()

	dt := NewDownloadTracker("")

	_, err := dt.WaitForDownload(10 * time.Millisecond)
	require.ErrorIs(t, err, errDownloadTimeout)
}

func TestDownloadTracker_HandleDownloadProgress(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		wantErr   error
		name      string
		state     browser.DownloadProgressState
		stopped   bool
		wantInfo  bool
		wantEmpty bool
	}{
		{name: "a completed download is delivered", state: browser.DownloadProgressStateCompleted, wantInfo: true},
		{name: "a cancelled download is reported at once", state: browser.DownloadProgressStateCanceled, wantErr: errDownloadCancelled},
		{name: "progress alone delivers nothing", state: browser.DownloadProgressStateInProgress, wantEmpty: true},
		{name: "a stopped tracker delivers nothing", state: browser.DownloadProgressStateCompleted, stopped: true, wantEmpty: true},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			dt := NewDownloadTracker("")
			dt.stopped = testCase.stopped
			dt.downloads["guid-1"] = &DownloadInfo{GUID: "guid-1", State: string(browser.DownloadProgressStateInProgress)}

			dt.handleDownloadProgress(&browser.EventDownloadProgress{
				GUID:          "guid-1",
				TotalBytes:    10,
				ReceivedBytes: 10,
				State:         testCase.state,
			})

			assert.Equal(t, string(testCase.state), dt.downloads["guid-1"].State)
			if testCase.wantEmpty {
				assert.Empty(t, dt.downloadCh)
				return
			}
			info, err := dt.WaitForDownload(time.Second)
			if testCase.wantErr != nil {
				require.ErrorIs(t, err, testCase.wantErr)
				assert.Nil(t, info)
				return
			}
			require.NoError(t, err)
			require.NotNil(t, info)
			assert.Equal(t, int64(10), info.ReceivedBytes)
		})
	}
}

func TestDownloadTracker_HandleDownloadProgress_IgnoresAnUnknownDownload(t *testing.T) {
	t.Parallel()

	dt := NewDownloadTracker("")

	dt.handleDownloadProgress(&browser.EventDownloadProgress{GUID: "unknown", State: browser.DownloadProgressStateCompleted})

	assert.Empty(t, dt.downloadCh)
}

func TestSingleDownloadListener_HandleEvent(t *testing.T) {
	t.Parallel()

	begin := func(guid string) *browser.EventDownloadWillBegin {
		return &browser.EventDownloadWillBegin{GUID: guid, URL: "https://example.com/file", SuggestedFilename: "file.txt"}
	}
	progress := func(guid string, state browser.DownloadProgressState) *browser.EventDownloadProgress {
		return &browser.EventDownloadProgress{GUID: guid, TotalBytes: 4, ReceivedBytes: 4, State: state}
	}

	testCases := []struct {
		wantErr  error
		name     string
		events   []any
		wantGUID string
		wantNone bool
	}{
		{
			name:     "a completed download is reported",
			events:   []any{begin("guid-1"), progress("guid-1", browser.DownloadProgressStateCompleted)},
			wantGUID: "guid-1",
		},
		{
			name:    "a cancelled download is reported as cancelled",
			events:  []any{begin("guid-1"), progress("guid-1", browser.DownloadProgressStateCanceled)},
			wantErr: errDownloadCancelled,
		},
		{
			name:    "an unsafe GUID is refused",
			events:  []any{begin("../escape")},
			wantErr: ErrUnsafeDownloadPath,
		},
		{
			name:     "progress on another download is ignored",
			events:   []any{begin("guid-1"), progress("guid-2", browser.DownloadProgressStateCompleted)},
			wantNone: true,
		},
		{
			name:     "progress before any download began is ignored",
			events:   []any{progress("guid-1", browser.DownloadProgressStateCompleted)},
			wantNone: true,
		},
		{
			name: "only the first download is followed and reported once",
			events: []any{
				begin("guid-1"), begin("guid-2"),
				progress("guid-2", browser.DownloadProgressStateCompleted),
				progress("guid-1", browser.DownloadProgressStateCompleted),
				progress("guid-1", browser.DownloadProgressStateCanceled),
			},
			wantGUID: "guid-1",
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			directory := t.TempDir()
			listener := &singleDownloadListener{
				outcomeCh:   make(chan downloadOutcome, 1),
				started:     nil,
				downloadDir: directory,
				mu:          sync.Mutex{},
				done:        false,
			}

			for _, event := range testCase.events {
				listener.handleEvent(event)
			}

			if testCase.wantNone {
				assert.Empty(t, listener.outcomeCh)
				return
			}
			require.Len(t, listener.outcomeCh, 1, "the outcome is reported exactly once")
			outcome := <-listener.outcomeCh
			if testCase.wantErr != nil {
				require.ErrorIs(t, outcome.err, testCase.wantErr)
				assert.Nil(t, outcome.info)
				return
			}
			require.NoError(t, outcome.err)
			require.NotNil(t, outcome.info)
			assert.Equal(t, testCase.wantGUID, outcome.info.GUID)
			assert.Equal(t, filepath.Join(directory, testCase.wantGUID), outcome.info.Path)
			assert.Equal(t, string(browser.DownloadProgressStateCompleted), outcome.info.State)
			assert.NotSame(t, listener.started, outcome.info, "the outcome is a copy of the followed download")
		})
	}
}

func TestPathHasPrefix_CaseSensitiveDefault(t *testing.T) {
	previous := pathComparisonIsCaseInsensitive
	pathComparisonIsCaseInsensitive = false
	defer func() { pathComparisonIsCaseInsensitive = previous }()

	assert.True(t, pathHasPrefix("/Foo/bar/", "/Foo/"), "an exact prefix matches")
	assert.False(t, pathHasPrefix("/foo/bar/", "/Foo/"), "case-sensitive comparison must reject mismatched case")
	assert.False(t, pathHasPrefix("/Foo/", "/Foo/bar/"), "a path shorter than the prefix must not match")
}

func TestPathHasPrefix_CaseInsensitiveWindows(t *testing.T) {
	previous := pathComparisonIsCaseInsensitive
	pathComparisonIsCaseInsensitive = true
	defer func() { pathComparisonIsCaseInsensitive = previous }()

	cases := []struct {
		name   string
		path   string
		prefix string
		want   bool
	}{
		{name: "exact case matches", path: `C:\Downloads\file.pdf\`, prefix: `C:\Downloads\`, want: true},
		{name: "lowercase path matches uppercase prefix", path: `c:\downloads\file.pdf\`, prefix: `C:\Downloads\`, want: true},
		{name: "mixed case still matches", path: `C:\DOWNLOADS\FILE.PDF\`, prefix: `c:\downloads\`, want: true},
		{name: "different directory rejected", path: `C:\Other\file.pdf\`, prefix: `C:\Downloads\`, want: false},
		{name: "path shorter than prefix rejected", path: `C:\Down\`, prefix: `C:\Downloads\`, want: false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, pathHasPrefix(tc.path, tc.prefix))
		})
	}
}

func TestSafeDownloadPath_WindowsCaseInsensitive(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("safeDownloadPath case-insensitive Windows path semantics require GOOS=windows; case-insensitive prefix logic is exercised by TestPathHasPrefix_CaseInsensitiveWindows")
	}

	previous := pathComparisonIsCaseInsensitive
	pathComparisonIsCaseInsensitive = true
	defer func() { pathComparisonIsCaseInsensitive = previous }()

	path, err := safeDownloadPath(t.TempDir(), "report.pdf")
	require.NoError(t, err)
	assert.Equal(t, "report.pdf", filepath.Base(path))
}
