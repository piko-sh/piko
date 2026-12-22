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
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/wdk/browser/internal/browser_provider_chromedp"
)

// openPikoFixture opens the fixture page that loads the stub Piko framework.
//
// Takes t (*testing.T) which is the calling test.
//
// Returns *Page which shows the Piko fixture.
func openPikoFixture(t *testing.T) *Page {
	t.Helper()

	page := newTestPage(t)
	page.Navigate("/piko.html")
	page.WaitFor("#cart")
	return page
}

func TestPage_EmitsPikoBusEvents(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		emit func(page *Page)
		name string
		want string
	}{
		{name: "PikoBusEmit", want: `{"name":"Ada"}`, emit: func(page *Page) { page.PikoBusEmit("greet", map[string]any{"name": "Ada"}) }},
		{name: "TriggerBusEvent with a map", want: `{"name":"Grace"}`, emit: func(page *Page) { page.TriggerBusEvent("greet", map[string]any{"name": "Grace"}) }},
		{name: "TriggerBusEvent with a value", want: `{"payload":"plain"}`, emit: func(page *Page) { page.TriggerBusEvent("greet", "plain") }},
		{name: "TriggerBusEvent with no payload", want: `{}`, emit: func(page *Page) { page.TriggerBusEvent("greet", nil) }},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			page := openPikoFixture(t)
			testCase.emit(page)
			page.WaitForText("#bus-out", testCase.want)
		})
	}
}

func TestPage_WaitsForAPikoBusEvent(t *testing.T) {
	t.Parallel()

	page := openPikoFixture(t)

	page.Eval(`import('/_piko/dist/ppframework.core.es.js').then(({ bus }) => { window.laterTimer = setInterval(() => bus.emit('later', { value: 7 }), 50); })`)
	defer page.Eval(`clearInterval(window.laterTimer)`)
	var detail map[string]any
	requireNoFailure(t, page, func() { detail = page.PikoBusWaitForEvent("later", WithTimeout(5*time.Second)) })
	assert.Equal(t, map[string]any{"value": float64(7)}, detail)

	requireFailure(t, page, `PikoBusWaitForEvent("never") failed`, func() {
		page.PikoBusWaitForEvent("never", WithTimeout(200*time.Millisecond))
	})
}

func TestPage_ReloadsPikoPartials(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		reload    func(page *Page)
		name      string
		attribute string
		want      string
	}{
		{name: "TriggerPartialReload", attribute: "data-reloaded", want: `{"page":1}`,
			reload: func(page *Page) { page.TriggerPartialReload("cart", map[string]any{"page": 1}) }},
		{name: "PikoPartialReload", attribute: "data-reloaded", want: `{"page":2}`,
			reload: func(page *Page) { page.PikoPartialReload("cart", map[string]any{"page": 2}) }},
		{name: "PikoPartialReloadWithOptions without options", attribute: "data-reloaded", want: `{"page":3}`,
			reload: func(page *Page) { page.PikoPartialReloadWithOptions("cart", map[string]any{"page": 3}, nil) }},
		{name: "PikoPartialReloadWithOptions with a mode", attribute: "data-reloaded-with", want: `{"data":{"page":4},"mode":"replace"}`,
			reload: func(page *Page) {
				page.PikoPartialReloadWithOptions("cart", map[string]any{"page": 4},
					&browser_provider_chromedp.PartialReloadOptions{Mode: "replace", OwnedAttrs: nil, PreserveAttrs: nil})
			}},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			page := openPikoFixture(t)
			testCase.reload(page)
			page.WaitFor("#cart[" + testCase.attribute + "]")
			assert.Equal(t, testCase.want, page.GetAttribute("#cart", testCase.attribute))
		})
	}
}

func TestPage_WaitsForPikoPartials(t *testing.T) {
	t.Parallel()

	page := openPikoFixture(t)

	requireNoFailure(t, page, func() {
		page.WaitForPartialReload("cart").PikoWaitForPartialReload("cart", WithTimeout(time.Second))
	})
	requireFailure(t, page, `PikoWaitForPartialReload("missing") failed`, func() {
		page.PikoWaitForPartialReload("missing", WithTimeout(100*time.Millisecond))
	})
	requireNoFailure(t, page, func() { page.PikoGetPartialState("cart") })
}

func TestPage_LogsPikoBusEvents(t *testing.T) {
	t.Parallel()

	page := openPikoFixture(t)

	page.PikoSetupEventLog()
	require.Eventually(t, func() bool {
		page.PikoBusEmit("logged", map[string]any{"value": 1})
		return page.PikoCheckBusEventReceived("logged")
	}, 5*time.Second, 20*time.Millisecond, "the event log must record the emitted event")

	log := page.PikoGetEventLog()
	require.NotEmpty(t, log)
	assert.Equal(t, "logged", log[0]["event"])
	assert.False(t, page.PikoCheckBusEventReceived("other"))

	page.PikoClearEventLog()
	assert.Empty(t, page.PikoGetEventLog())
}

func TestPage_MorphsAPikoFragment(t *testing.T) {
	t.Parallel()

	page := openPikoFixture(t)

	page.PikoDispatchFragmentMorph("#cart", "<b>morphed</b>")

	page.WaitForText("#cart", "morphed")
}

func TestPage_ReadsThePikoDebugAPI(t *testing.T) {
	t.Parallel()

	page := openPikoFixture(t)

	assert.True(t, page.PikoDebugIsAvailable())
	assert.Equal(t, map[string]any{"id": "cart", "connected": true}, page.PikoDebugGetPartialInfo("#cart"))
	assert.True(t, page.PikoDebugIsConnected("#cart"))
	assert.Equal(t, 2, page.PikoDebugGetCleanupCount("#cart"))
	assert.Equal(t, []string{"onLoad", "onClick"}, page.PikoDebugGetRegisteredCallbacks("#cart"))
	assert.Equal(t, []string{`[data-partial-name="cart"]`}, page.PikoDebugGetAllConnectedPartials())

	requireFailure(t, page, `PikoDebugGetPartialInfo("#missing") failed`, func() { page.PikoDebugGetPartialInfo("#missing") })
}

func TestOptsModeOrDefault(t *testing.T) {
	testCases := []struct {
		options *browser_provider_chromedp.PartialReloadOptions
		name    string
		want    string
	}{
		{name: "no options merge", options: nil, want: "merge"},
		{name: "an empty mode merges", options: &browser_provider_chromedp.PartialReloadOptions{Mode: "", OwnedAttrs: nil, PreserveAttrs: nil}, want: "merge"},
		{name: "a set mode is kept", options: &browser_provider_chromedp.PartialReloadOptions{Mode: "replace", OwnedAttrs: nil, PreserveAttrs: nil}, want: "replace"},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			assert.Equal(t, testCase.want, optsModeOrDefault(testCase.options))
		})
	}
}

func TestPage_PikoReportsFailuresOnAClosedTab(t *testing.T) {
	t.Parallel()

	page := closedTestPage(t)

	testCases := []struct {
		action func()
		name   string
		want   string
	}{
		{name: "TriggerPartialReload", want: `TriggerPartialReload("p") failed`, action: func() { page.TriggerPartialReload("p", nil) }},
		{name: "TriggerBusEvent", want: `TriggerBusEvent("e") failed`, action: func() { page.TriggerBusEvent("e", nil) }},
		{name: "PikoBusEmit", want: `PikoBusEmit("e") failed`, action: func() { page.PikoBusEmit("e", nil) }},
		{name: "PikoBusWaitForEvent", want: `PikoBusWaitForEvent("e") failed`, action: func() { page.PikoBusWaitForEvent("e") }},
		{name: "PikoPartialReload", want: `PikoPartialReload("p") failed`, action: func() { page.PikoPartialReload("p", nil) }},
		{name: "PikoPartialReloadWithOptions", want: `PikoPartialReloadWithOptions("p") failed`, action: func() { page.PikoPartialReloadWithOptions("p", nil, nil) }},
		{name: "PikoGetPartialState", want: `PikoGetPartialState("p") failed`, action: func() { page.PikoGetPartialState("p") }},
		{name: "PikoSetupEventLog", want: "PikoSetupEventLog() failed", action: func() { page.PikoSetupEventLog() }},
		{name: "PikoGetEventLog", want: "PikoGetEventLog() failed", action: func() { page.PikoGetEventLog() }},
		{name: "PikoClearEventLog", want: "PikoClearEventLog() failed", action: func() { page.PikoClearEventLog() }},
		{name: "PikoCheckBusEventReceived", want: `PikoCheckBusEventReceived("e") failed`, action: func() { page.PikoCheckBusEventReceived("e") }},
		{name: "PikoDispatchFragmentMorph", want: `PikoDispatchFragmentMorph("#a") failed`, action: func() { page.PikoDispatchFragmentMorph("#a", "") }},
		{name: "PikoDebugGetPartialInfo", want: `PikoDebugGetPartialInfo("#a") failed`, action: func() { page.PikoDebugGetPartialInfo("#a") }},
		{name: "PikoDebugIsConnected", want: `PikoDebugIsConnected("#a") failed`, action: func() { page.PikoDebugIsConnected("#a") }},
		{name: "PikoDebugGetCleanupCount", want: `PikoDebugGetCleanupCount("#a") failed`, action: func() { page.PikoDebugGetCleanupCount("#a") }},
		{name: "PikoDebugGetRegisteredCallbacks", want: `PikoDebugGetRegisteredCallbacks("#a") failed`, action: func() { page.PikoDebugGetRegisteredCallbacks("#a") }},
		{name: "PikoDebugGetAllConnectedPartials", want: "PikoDebugGetAllConnectedPartials() failed", action: func() { page.PikoDebugGetAllConnectedPartials() }},
		{name: "PikoDebugIsAvailable", want: "PikoDebugIsAvailable() failed", action: func() { page.PikoDebugIsAvailable() }},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			requireFailure(t, page, testCase.want, testCase.action)
		})
	}
}
