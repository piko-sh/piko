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
	"context"
	"testing"
	"time"

	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/chromedp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/wdk/browser/internal/browser_provider_chromedp"
)

const (
	// fetchSourceScript fetches the fixture JSON endpoint and returns where the
	// answer came from.
	fetchSourceScript = `fetch("/api/data").then((response) => response.json()).then((body) => body.source)`

	// dialogOpenTimeout bounds how long a test waits for a page to open a dialog.
	dialogOpenTimeout = 5 * time.Second
)

func TestPage_InterceptsRequests(t *testing.T) {
	t.Parallel()

	testPage := newTestPage(t)
	testPage.Navigate("/index.html")

	assert.Equal(t, "server", testPage.EvalReturn(fetchSourceScript))

	testPage.InterceptRequest("/api/data", browser_provider_chromedp.MockResponse{
		Headers:    map[string]string{"Content-Type": "application/json"},
		Body:       `{"source":"mock"}`,
		StatusCode: 200,
	})
	assert.Equal(t, "mock", testPage.EvalReturn(fetchSourceScript))

	testPage.RemoveRequestIntercept("/api/data")
	assert.Equal(t, "server", testPage.EvalReturn(fetchSourceScript))

	testPage.InterceptRequest("/api/data", browser_provider_chromedp.MockResponse{
		Headers: nil, Body: `{"source":"mock"}`, StatusCode: 200,
	})
	testPage.ClearRequestIntercepts()
	assert.Equal(t, "server", testPage.EvalReturn(fetchSourceScript))
}

func TestPage_TracksRequests(t *testing.T) {
	t.Parallel()

	testPage := newTestPage(t)
	testPage.Navigate("/index.html")
	require.NoError(t, browser_provider_chromedp.NewNetworkTracker().StartTracking(testPage.actionCtx()))

	testPage.Eval(`fetch("/api/data")`)

	request := testPage.WaitForRequest(browser_provider_chromedp.RequestMatcher{URLContains: "/api/data", URLPattern: "", Method: ""})
	require.NotNil(t, request)
	assert.Equal(t, "GET", request.Method)
	assert.True(t, testPage.CheckRequestMade(browser_provider_chromedp.RequestMatcher{URLContains: "/api/data", URLPattern: "", Method: "GET"}))
	assert.False(t, testPage.CheckRequestMade(browser_provider_chromedp.RequestMatcher{URLContains: "/api/data", URLPattern: "", Method: "POST"}))

	requireFailure(t, testPage, "WaitForRequest() failed", func() {
		testPage.WaitForRequest(browser_provider_chromedp.RequestMatcher{URLContains: "/never", URLPattern: "", Method: ""},
			WithTimeout(100*time.Millisecond))
	})
}

func TestPage_SendsExtraRequestHeaders(t *testing.T) {
	t.Parallel()

	testPage := newTestPage(t)
	testPage.Navigate("/index.html")

	testCases := []struct {
		set   func()
		name  string
		key   string
		value string
	}{
		{name: "extra headers", key: "x-extra", value: "one", set: func() { testPage.SetExtraHTTPHeaders(map[string]string{"X-Extra": "one"}) }},
		{name: "bearer token", key: "authorization", value: "Bearer token-1", set: func() { testPage.SetAuthorisationHeader("token-1") }},
		{name: "basic credentials", key: "authorization", value: "Basic dXNlcjpwYXNz", set: func() { testPage.SetBasicAuthHeader("dXNlcjpwYXNz") }},
		{name: "accept language", key: "accept-language", value: "en-GB", set: func() { testPage.SetAcceptLanguageHeader("en-GB") }},
		{name: "custom header", key: "x-custom", value: "two", set: func() { testPage.SetCustomHeader("X-Custom", "two") }},
		{name: "user agent", key: "user-agent", value: "wdk-test-agent", set: func() { testPage.SetUserAgent("wdk-test-agent") }},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			testCase.set()
			assert.Equal(t, testCase.value, fetchHeader(testPage, testCase.key))
		})
	}

	testPage.SetCustomHeader("X-Custom", "three").ClearExtraHTTPHeaders()
	assert.Nil(t, fetchHeader(testPage, "x-custom"))
}

func TestPage_ReadsResponseHeaders(t *testing.T) {
	t.Parallel()

	testPage := newTestPage(t)
	testPage.Navigate("/index.html")

	headers := testPage.GetResponseHeaders()

	assert.Equal(t, "text/html", headers["contentType"])
}

func TestPage_HandlesDialogsAutomatically(t *testing.T) {
	t.Parallel()

	testPage := newTestPage(t)
	testPage.Navigate("/index.html")

	testPage.SetupDialogAutoAccept("typed answer")
	assert.Equal(t, "typed answer", testPage.EvalReturn(`prompt("name?")`))

	testPage.SetupDialogAutoDismiss()
	assert.Equal(t, false, testPage.EvalReturn(`confirm("sure?")`))

	testPage.SetupDialogAutoAccept("")
	assert.Equal(t, true, testPage.EvalReturn(`confirm("sure?")`))
}

func TestPage_HandlesAnOpenDialog(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		handle func(testPage *Page)
		want   any
		name   string
		script string
	}{
		{name: "alert", script: `alert("hi")`, want: nil, handle: func(testPage *Page) { testPage.HandleAlert() }},
		{name: "confirm accepted", script: `confirm("ok?")`, want: true, handle: func(testPage *Page) { testPage.HandleConfirm(true) }},
		{name: "confirm dismissed", script: `confirm("ok?")`, want: false, handle: func(testPage *Page) { testPage.HandleConfirm(false) }},
		{name: "prompt answered", script: `prompt("name?")`, want: "Ada", handle: func(testPage *Page) { testPage.HandlePrompt(true, "Ada") }},
		{name: "dialog dismissed", script: `confirm("ok?")`, want: false, handle: func(testPage *Page) { testPage.DismissDialog() }},
		{name: "dialog accepted", script: `confirm("ok?")`, want: true, handle: func(testPage *Page) { testPage.AcceptDialog() }},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			testPage := newTestPage(t)
			testPage.Navigate("/index.html")
			opened := make(chan struct{}, 1)
			chromedp.ListenTarget(testPage.incognitoPage.Ctx, func(event any) {
				if _, ok := event.(*page.EventJavascriptDialogOpening); ok {
					select {
					case opened <- struct{}{}:
					default:
					}
				}
			})

			testPage.Eval(`setTimeout(() => { window.dialogResult = ` + testCase.script + `; }, 0)`)
			waitForSignal(t, opened, "the page must open a dialog")
			testCase.handle(testPage)

			assert.Equal(t, testCase.want, testPage.EvalReturn(`window.dialogResult`))
		})
	}
}

func TestPage_DialogActionsFailWithoutADialog(t *testing.T) {
	t.Parallel()

	testPage := newTestPage(t)
	testPage.Navigate("/index.html")

	testCases := []struct {
		action func()
		name   string
		want   string
	}{
		{name: "HandleAlert", want: "HandleAlert() failed", action: func() { testPage.HandleAlert() }},
		{name: "HandleConfirm", want: "HandleConfirm(true) failed", action: func() { testPage.HandleConfirm(true) }},
		{name: "HandlePrompt", want: `HandlePrompt(true, "x") failed`, action: func() { testPage.HandlePrompt(true, "x") }},
		{name: "DismissDialog", want: "DismissDialog() failed", action: func() { testPage.DismissDialog() }},
		{name: "AcceptDialog", want: "AcceptDialog() failed", action: func() { testPage.AcceptDialog() }},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			requireFailure(t, testPage, testCase.want, testCase.action)
		})
	}
}

func TestPage_NetworkReportsFailuresOnAClosedTab(t *testing.T) {
	t.Parallel()

	testPage := closedTestPage(t)
	matcher := browser_provider_chromedp.RequestMatcher{URLContains: "/x", URLPattern: "", Method: ""}
	mock := browser_provider_chromedp.MockResponse{Headers: nil, Body: "", StatusCode: 200}

	testCases := []struct {
		action func()
		name   string
		want   string
	}{
		{name: "WaitForNetworkIdle", want: "WaitForNetworkIdle(1ms) failed", action: func() { testPage.WaitForNetworkIdle(time.Millisecond) }},
		{name: "CheckRequestMade", want: "CheckRequestMade() failed", action: func() { testPage.CheckRequestMade(matcher) }},
		{name: "WaitForRequest", want: "WaitForRequest() failed", action: func() { testPage.WaitForRequest(matcher) }},
		{name: "InterceptRequest", want: `InterceptRequest("/x") failed`, action: func() { testPage.InterceptRequest("/x", mock) }},
		{name: "RemoveRequestIntercept", want: `RemoveRequestIntercept("/x") failed`, action: func() { testPage.RemoveRequestIntercept("/x") }},
		{name: "ClearRequestIntercepts", want: "ClearRequestIntercepts() failed", action: func() { testPage.ClearRequestIntercepts() }},
		{name: "SetExtraHTTPHeaders", want: "SetExtraHTTPHeaders() failed", action: func() { testPage.SetExtraHTTPHeaders(nil) }},
		{name: "SetAuthorisationHeader", want: "SetAuthorisationHeader() failed", action: func() { testPage.SetAuthorisationHeader("t") }},
		{name: "SetBasicAuthHeader", want: "SetBasicAuthHeader() failed", action: func() { testPage.SetBasicAuthHeader("c") }},
		{name: "SetUserAgent", want: `SetUserAgent("a") failed`, action: func() { testPage.SetUserAgent("a") }},
		{name: "ClearExtraHTTPHeaders", want: "ClearExtraHTTPHeaders() failed", action: func() { testPage.ClearExtraHTTPHeaders() }},
		{name: "SetAcceptLanguageHeader", want: `SetAcceptLanguageHeader("en") failed`, action: func() { testPage.SetAcceptLanguageHeader("en") }},
		{name: "SetCustomHeader", want: `SetCustomHeader("X", "y") failed`, action: func() { testPage.SetCustomHeader("X", "y") }},
		{name: "GetResponseHeaders", want: "GetResponseHeaders() failed", action: func() { testPage.GetResponseHeaders() }},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			requireFailure(t, testPage, testCase.want, testCase.action)
		})
	}
}

// fetchHeader fetches the fixture header echo endpoint and returns the value
// the server received for one header.
//
// Takes testPage (*Page) which makes the request.
// Takes key (string) which is the lower-case header name.
//
// Returns any which is the header value, or nil when the header was not sent.
func fetchHeader(testPage *Page, key string) any {
	return testPage.EvalReturn(`fetch("/api/headers").then((response) => response.json()).then((body) => body[` +
		"`" + key + "`" + `] ?? null)`)
}

// waitForSignal waits for a value on signal and fails the test if none arrives
// in time.
//
// Takes t (*testing.T) which is the calling test.
// Takes signal (<-chan struct{}) which receives the signal.
// Takes message (string) which explains the failure.
func waitForSignal(t *testing.T, signal <-chan struct{}, message string) {
	t.Helper()

	ctx, cancel := context.WithTimeoutCause(t.Context(), dialogOpenTimeout, context.DeadlineExceeded)
	defer cancel()
	select {
	case <-signal:
	case <-ctx.Done():
		require.Fail(t, message)
	}
}
