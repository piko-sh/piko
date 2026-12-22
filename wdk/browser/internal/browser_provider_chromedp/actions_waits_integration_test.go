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
	"os"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	testHTMLHistoryHome = `<!DOCTYPE html><html><head><title>Home</title></head><body><p id="where">home</p></body></html>`

	testHTMLHistoryOther = `<!DOCTYPE html><html><head><title>Other</title></head><body><p id="where">other</p></body></html>`

	testHTMLPikoWaits = `<!DOCTYPE html>
<html>
<head>
<title>Piko Waits Test</title>
<script type="module">
import { piko } from '/_piko/dist/ppframework.core.es.js';
window.pikoBus = piko.bus;
</script>
</head>
<body>
<div id="cart" partial_name="cart">cart</div>
<div id="fragment"><span>old</span></div>
<div partial_name='odd"name'>odd</div>
</body>
</html>`
)

func TestGoBackAndGoForward_MoveThroughHistory(t *testing.T) {
	t.Parallel()
	server := newTestServerWithRoutes(map[string]string{
		"/":      testHTMLHistoryHome,
		"/other": testHTMLHistoryOther,
	})
	defer server.Close()

	withTestPage(t, server.URL, func(t *testing.T, page *PageHelper) {
		actx := newActionContext(page)
		actx.ServerURL = server.URL

		require.NoError(t, Navigate(actx, "/other"))

		require.NoError(t, GoBack(actx))
		title, err := GetTitle(actx)
		require.NoError(t, err)
		assert.Equal(t, "Home", title)
		text, err := GetElementText(actx.Ctx, "#where")
		require.NoError(t, err, "element queries must work after going back")
		assert.Equal(t, "home", text)

		require.NoError(t, GoForward(actx))
		title, err = GetTitle(actx)
		require.NoError(t, err)
		assert.Equal(t, "Other", title)

		err = GoForward(actx)
		require.ErrorIs(t, err, errNoHistoryEntry)
	})
}

func TestGoBack_FollowsSameDocumentHistory(t *testing.T) {
	t.Parallel()
	server := newTestServerWithRoutes(map[string]string{"/": testHTMLHistoryHome})
	defer server.Close()

	withTestPage(t, server.URL, func(t *testing.T, page *PageHelper) {
		actx := newActionContext(page)

		require.NoError(t, Eval(actx, "", `history.pushState({}, '', '/pushed')`))

		require.NoError(t, GoBack(actx))
		url, err := GetURL(actx)
		require.NoError(t, err)
		assert.Equal(t, server.URL+"/", url)
	})
}

func TestWaitsStopAtOnceWhenTheTabContextHasEnded(t *testing.T) {
	t.Parallel()
	server := newTestServer(testHTMLErrorPaths)
	defer server.Close()

	withTestPage(t, server.URL, func(t *testing.T, page *PageHelper) {
		endedCtx, cancel := context.WithCancelCause(page.Ctx())
		cancel(errors.New("test: tab closed"))
		actx := &ActionContext{Ctx: endedCtx, PageHelper: page}

		testCases := []struct {
			action func() error
			name   string
		}{
			{name: "WaitForNotVisible", action: func() error { return WaitForNotVisible(actx, "#visible", 5*time.Second) }},
			{name: "WaitForNotPresent", action: func() error { return WaitForNotPresent(actx, "#visible", 5*time.Second) }},
			{name: "WaitForSelector", action: func() error { return WaitForSelector(actx, noSuchSelector, 5*time.Second) }},
			{name: "WaitForText", action: func() error { return WaitForText(actx, "#visible", "never", 5*time.Second) }},
			{name: "WaitForEnabled", action: func() error { return WaitForEnabled(actx, "#disabled-input", 5*time.Second) }},
			{name: "CheckText", action: func() error { return CheckText(actx, "#visible", "never") }},
			{name: "CheckElementCount", action: func() error { return CheckElementCount(actx, noSuchSelector, 3) }},
		}

		for _, testCase := range testCases {
			t.Run(testCase.name, func(t *testing.T) {
				start := time.Now()
				err := testCase.action()
				require.Error(t, err)
				assert.Less(t, time.Since(start), 2*time.Second, "a wait on an ended tab must not poll until its timeout")
			})
		}

		t.Run("not visible and not present report the ended tab", func(t *testing.T) {
			require.ErrorIs(t, WaitForNotVisible(actx, "#visible", 5*time.Second), errTabContextEnded)
			require.ErrorIs(t, WaitForNotPresent(actx, "#visible", 5*time.Second), errTabContextEnded)
		})
	})
}

func TestWaitForNotVisible_TimesOutWhileTheElementStaysVisible(t *testing.T) {
	t.Parallel()
	server := newTestServer(testHTMLErrorPaths)
	defer server.Close()

	withTestPage(t, server.URL, func(t *testing.T, page *PageHelper) {
		actx := newActionContext(page)

		require.NoError(t, WaitForNotVisible(actx, "#hidden", time.Second))
		require.Error(t, WaitForNotVisible(actx, "#visible", 300*time.Millisecond))
	})
}

func TestWaitForNetworkIdle_ResolvesOnAQuietPage(t *testing.T) {
	t.Parallel()
	server := newTestServer(testHTMLEmpty)
	defer server.Close()

	withTestPage(t, server.URL, func(t *testing.T, page *PageHelper) {
		actx := newActionContext(page)

		require.NoError(t, WaitForNetworkIdle(actx, 100*time.Millisecond, 3*time.Second))
	})
}

func TestPikoScripts_WorkAgainstTheRealCoreBundle(t *testing.T) {
	t.Parallel()
	server, err := newPikoTestServer(testHTMLPikoWaits)
	require.NoError(t, err)
	defer server.Close()

	withTestPage(t, server.URL, func(t *testing.T, page *PageHelper) {
		actx := newActionContext(page)
		require.Eventually(t, func() bool {
			var ready bool
			return chromedp.Run(actx.Ctx, chromedp.Evaluate("window.pikoBus !== undefined", &ready)) == nil && ready
		}, 5*time.Second, 50*time.Millisecond, "the page must load the core bundle")

		t.Run("bus wait returns the event detail", func(t *testing.T) {
			require.NoError(t, Eval(actx, "", `window.laterTimer = setInterval(() => window.pikoBus.emit('later', {value: 7}), 50)`))
			defer func() { assert.NoError(t, Eval(actx, "", `clearInterval(window.laterTimer)`)) }()

			detail, err := PikoBusWaitForEvent(actx, "later", 5*time.Second)
			require.NoError(t, err)
			assert.Equal(t, map[string]any{"value": float64(7)}, detail)
		})

		t.Run("bus wait fails when the event never comes", func(t *testing.T) {
			_, err := PikoBusWaitForEvent(actx, "never", 200*time.Millisecond)
			require.Error(t, err)
		})

		t.Run("event log records emitted events", func(t *testing.T) {
			require.NoError(t, PikoSetupEventLog(actx))
			require.NoError(t, PikoBusEmit(actx, "logged", map[string]any{"value": 1}))

			received, err := PikoCheckBusEventReceived(actx, "logged")
			require.NoError(t, err)
			assert.True(t, received)
		})

		t.Run("partial state reads a real partial", func(t *testing.T) {
			state, err := PikoGetPartialState(actx, "cart")
			require.NoError(t, err)
			assert.Equal(t, map[string]any{"name": "cart", "isLoading": false, "exists": true}, state)

			state, err = PikoGetPartialState(actx, "missing")
			require.NoError(t, err)
			assert.Equal(t, false, state["exists"])
		})

		t.Run("partial reload fails for a missing partial", func(t *testing.T) {
			err := PikoPartialReload(actx, "missing", nil)
			require.Error(t, err)
			assert.Contains(t, err.Error(), "partial not found")
		})

		t.Run("fragment morph patches the element", func(t *testing.T) {
			require.NoError(t, PikoDispatchFragmentMorph(actx, "#fragment", "<b>new</b>"))
			require.NoError(t, WaitForText(actx, "#fragment", "new", 2*time.Second))
		})

		t.Run("partial reload wait finds a real partial", func(t *testing.T) {
			require.NoError(t, WaitForPartialReload(actx, "cart", 2*time.Second))
			require.NoError(t, WaitForPartialReload(actx, `odd"name`, 2*time.Second))
		})

		t.Run("partial reload wait says when the partial does not exist", func(t *testing.T) {
			err := WaitForPartialReload(actx, "missing", 300*time.Millisecond)
			require.ErrorIs(t, err, errPartialNotFound)
			assert.Contains(t, err.Error(), `"missing"`)
		})

		t.Run("fragment morph fails when the selector needs the page around it", func(t *testing.T) {
			err := PikoDispatchFragmentMorph(actx, "div:nth-of-type(2)", "<i>never</i>")
			require.Error(t, err)
			assert.Contains(t, err.Error(), "fragment morph did not apply")
		})

		t.Run("event log keeps the detail as it was when sent", func(t *testing.T) {
			require.NoError(t, PikoSetupEventLog(actx))
			require.NoError(t, Eval(actx, "", `const detail = { count: 1 }; window.pikoBus.emit('snapshot', detail); detail.count = 2;`))

			log, err := PikoGetEventLog(actx)
			require.NoError(t, err)
			require.Len(t, log, 1)
			assert.Equal(t, map[string]any{"count": float64(1)}, log[0]["detail"])
		})
	})
}

func TestWaitForDownload_ReportsTheSavedFile(t *testing.T) {
	t.Parallel()
	server := newDownloadTestServer()
	defer server.Close()

	withTestPage(t, server.URL, func(t *testing.T, page *PageHelper) {
		actx := newActionContext(page)
		downloadDir := t.TempDir()

		info, err := WaitForDownload(actx, downloadDir, 10*time.Second, func() error {
			return TriggerDownload(actx, server.URL+"/download/test.txt", "test.txt")
		})
		require.NoError(t, err)
		require.NotNil(t, info)

		assert.Equal(t, "completed", info.State)
		assert.Equal(t, "test.txt", info.SuggestedFilename)
		assert.True(t, strings.HasSuffix(info.Path, info.GUID), "the browser saves the file under its GUID")

		content, err := os.ReadFile(info.Path)
		require.NoError(t, err)
		assert.Equal(t, "test file content", string(content))
	})
}

func TestDownloadTracker_ReportsTheSavedFile(t *testing.T) {
	t.Parallel()
	server := newDownloadTestServer()
	defer server.Close()

	withTestPage(t, server.URL, func(t *testing.T, page *PageHelper) {
		actx := newActionContext(page)
		downloadDir := t.TempDir()
		tracker := NewDownloadTracker(downloadDir)
		require.NoError(t, tracker.Enable(actx))
		defer func() { assert.NoError(t, tracker.Disable(actx)) }()

		require.NoError(t, TriggerDownload(actx, server.URL+"/download/test.txt", "test.txt"))

		info, err := tracker.WaitForDownload(10 * time.Second)
		require.NoError(t, err)

		content, err := os.ReadFile(info.Path)
		require.NoError(t, err)
		assert.Equal(t, "test file content", string(content))
	})
}
