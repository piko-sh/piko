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
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/safedisk"
)

func TestPage_WorksInsideFrames(t *testing.T) {
	t.Parallel()

	page := newTestPage(t)
	page.Navigate("/frames.html")

	page.WaitForElementInFrame("#frame", "#inner-input")
	assert.True(t, page.IsFrameLoaded("#frame"))
	assert.Equal(t, 1, page.CountFrames())
	frameURLs := make([]string, 0)
	for _, frame := range page.GetFrames() {
		frameURLs = append(frameURLs, frame.URL)
	}
	assert.Contains(t, frameURLs, sharedHarness(t).ServerURL()+"/frames.html")

	assert.Equal(t, "inner text", page.GetTextInFrame("#frame", "#inner-out"))

	page.FillInFrame("#frame", "#inner-input", "typed in frame")
	assert.Equal(t, "typed in frame", page.EvalInFrame("#frame", `document.getElementById("inner-input").value`))

	page.ClickInFrame("#frame", "#inner-button")
	assert.Equal(t, "inner clicked", page.GetTextInFrame("#frame", "#inner-out"))

	assert.Contains(t, page.GetFrameDocument("#frame"), `id="inner-input"`)
	assert.Equal(t, "Fixture Inner", page.EvalInFrame("#frame", "document.title"))
}

func TestPage_StartsDownloads(t *testing.T) {
	t.Parallel()

	page := newTestPage(t)
	page.Navigate("/index.html")

	requireNoFailure(t, page, func() {
		page.SetDownloadPath(t.TempDir()).
			TriggerDownload("/download.txt", "download.txt").
			CreateBlobDownload("blob content", "text/plain", "blob.txt")
	})
}

func TestPage_ReadsDownloadedFiles(t *testing.T) {
	t.Parallel()

	page := newTestPage(t)
	directory := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(directory, "report.txt"), []byte("report body"), 0o600))
	sandbox, err := safedisk.NewNoOpSandbox(directory, safedisk.ModeReadOnly)
	require.NoError(t, err)
	t.Cleanup(func() { _ = sandbox.Close() })

	assert.Equal(t, []byte("report body"), page.GetDownloadedFile(sandbox, "report.txt"))
	requireFailure(t, page, `GetDownloadedFile("missing.txt") failed`, func() { page.GetDownloadedFile(sandbox, "missing.txt") })
}

func TestPage_FramesReportFailuresOnAClosedTab(t *testing.T) {
	t.Parallel()

	page := closedTestPage(t)
	directory := t.TempDir()

	testCases := []struct {
		action func()
		name   string
		want   string
	}{
		{name: "GetFrames", want: "GetFrames() failed", action: func() { page.GetFrames() }},
		{name: "CountFrames", want: "CountFrames() failed", action: func() { page.CountFrames() }},
		{name: "ClickInFrame", want: `ClickInFrame("#f", "#e") failed`, action: func() { page.ClickInFrame("#f", "#e") }},
		{name: "FillInFrame", want: `FillInFrame("#f", "#e", "v") failed`, action: func() { page.FillInFrame("#f", "#e", "v") }},
		{name: "GetTextInFrame", want: `GetTextInFrame("#f", "#e") failed`, action: func() { page.GetTextInFrame("#f", "#e") }},
		{name: "WaitForElementInFrame", want: `WaitForElementInFrame("#f", "#e") failed`, action: func() { page.WaitForElementInFrame("#f", "#e") }},
		{name: "GetFrameDocument", want: `GetFrameDocument("#f") failed`, action: func() { page.GetFrameDocument("#f") }},
		{name: "IsFrameLoaded", want: `IsFrameLoaded("#f") failed`, action: func() { page.IsFrameLoaded("#f") }},
		{name: "EvalInFrame", want: `EvalInFrame("#f") failed`, action: func() { page.EvalInFrame("#f", "1") }},
		{name: "SetDownloadPath", want: "SetDownloadPath(", action: func() { page.SetDownloadPath(directory) }},
		{name: "WaitForDownload", want: "WaitForDownload(", action: func() { page.WaitForDownload(directory, func() {}) }},
		{name: "TriggerDownload", want: `TriggerDownload("/d", "d.txt") failed`, action: func() { page.TriggerDownload("/d", "d.txt") }},
		{name: "CreateBlobDownload", want: `CreateBlobDownload("b.txt", "text/plain") failed`, action: func() { page.CreateBlobDownload("x", "text/plain", "b.txt") }},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			requireFailure(t, page, testCase.want, testCase.action)
		})
	}
}
