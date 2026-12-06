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

package lsp_domain

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/resolver/resolver_domain"
	"piko.sh/piko/wdk/clock"
)

const (
	cacheHintTemplate = "<template>\n\t<p>{{ state.Title }}</p>\n</template>\n\n"
	cacheHintScript   = "<script type=\"application/x-go\">\npackage main\n\nfunc Render() string {\n\treturn \"BODY\"\n}\n</script>\n"
	drainWait         = 10 * time.Second
)

type fakeComponentFacts struct {
	interfaceOf func(content []byte) string
}

func (f *fakeComponentFacts) ComponentFacts(_ context.Context, _ resolver_domain.ResolverPort, _ string, content []byte) (annotator_dto.ComponentFacts, error) {
	return annotator_dto.ComponentFacts{InterfaceDigest: f.interfaceOf(content), Phase1Digest: "phase1"}, nil
}

func signatureInterface(content []byte) string {
	if strings.Contains(string(content), "func Render() string") {
		return "render-string"
	}
	return "render-other"
}

func cacheHintPage(template, body string) []byte {
	return []byte(template + strings.Replace(cacheHintScript, "BODY", body, 1))
}

func drainWithin(t *testing.T, server *Server) bool {
	t.Helper()
	drained := make(chan struct{})
	go func() {
		drainEditTestServer(server)
		close(drained)
	}()
	timer := time.NewTimer(drainWait)
	defer timer.Stop()
	select {
	case <-drained:
		return true
	case <-timer.C:
		return false
	}
}

func analysesStarted(ws *workspace) uint64 {
	ws.mu.RLock()
	defer ws.mu.RUnlock()
	return ws.analysisCounter
}

func TestEditAnalysis_StartsAtOnceOnlyWhenTheCachesAnswer(t *testing.T) {
	committed := cacheHintPage(cacheHintTemplate, "first")
	testCases := []struct {
		name      string
		edited    []byte
		remember  [][]byte
		immediate bool
	}{
		{
			name:      "a change inside a function body",
			edited:    cacheHintPage(cacheHintTemplate, "second"),
			immediate: true,
		},
		{
			name:      "a return to content analysed before",
			edited:    cacheHintPage(strings.Replace(cacheHintTemplate, "Title", "Name", 1), "first"),
			remember:  [][]byte{cacheHintPage(strings.Replace(cacheHintTemplate, "Title", "Name", 1), "first")},
			immediate: true,
		},
		{
			name:      "a template edit",
			edited:    cacheHintPage(strings.Replace(cacheHintTemplate, "Title", "Titl", 1), "first"),
			immediate: false,
		},
		{
			name:      "a script edit that changes the interface",
			edited:    []byte(cacheHintTemplate + strings.Replace(cacheHintScript, "func Render() string", "func Render() int", 1)),
			immediate: false,
		},
		{
			name:      "an edit to both the template and a function body",
			edited:    cacheHintPage(strings.Replace(cacheHintTemplate, "Title", "Titl", 1), "second"),
			immediate: false,
		},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			ws := createTestWorkspace()
			ws.componentFacts = &fakeComponentFacts{interfaceOf: signatureInterface}
			ws.documents[editTestURI] = &document{URI: editTestURI, Content: committed, dirty: false}
			for _, content := range testCase.remember {
				ws.rememberAnalysedContentLocked(editTestURI, content)
			}
			mockClock := clock.NewMockClock(time.Unix(1_000, 0))
			server := newEditTestServer(t, ws, mockClock)
			baseline := mockClock.TimerCount()

			gen := ws.UpdateDocument(editTestURI, testCase.edited, 2)
			server.runEditAnalysis(editTestURI, gen, testCase.edited, nil)

			if testCase.immediate {
				require.True(t, drainWithin(t, server), "an edit the caches answer does not wait on the clock")
				assert.Equal(t, uint64(1), analysesStarted(ws))
				assert.Equal(t, baseline, mockClock.TimerCount(), "no edit delay timer was started")
				assert.Empty(t, ws.scheduledEdits, "the released schedule does not hold back re-arming")
				return
			}
			require.True(t, mockClock.AwaitTimerSetup(baseline, timerSetupWait), "the edit waits out the delay")
			assert.Zero(t, analysesStarted(ws), "no analysis starts before the delay ends")
			mockClock.Advance(editTestDelay)
			require.True(t, drainWithin(t, server))
			assert.Equal(t, uint64(1), analysesStarted(ws))
		})
	}
}

func TestScriptOnlyChange(t *testing.T) {
	testCases := []struct {
		name     string
		previous string
		current  string
		want     bool
	}{
		{name: "body edit", previous: cacheHintTemplate + cacheHintScript, current: cacheHintTemplate + strings.Replace(cacheHintScript, "BODY", "BODYZ", 1), want: true},
		{name: "identical", previous: cacheHintTemplate + cacheHintScript, current: cacheHintTemplate + cacheHintScript, want: false},
		{name: "template edit", previous: cacheHintTemplate + cacheHintScript, current: "<template><p>x</p></template>\n" + cacheHintScript, want: false},
		{name: "no script", previous: cacheHintTemplate, current: cacheHintTemplate + " ", want: false},
		{
			name:     "script tag after multibyte text on the same line",
			previous: "<template><p>café ☃</p></template><script type=\"application/x-go\">package main\nvar a = 1\n</script>",
			current:  "<template><p>café ☃</p></template><script type=\"application/x-go\">package main\nvar a = 12\n</script>",
			want:     true,
		},
		{
			name:     "style edit beside a script edit",
			previous: cacheHintTemplate + cacheHintScript + "<style>p { color: red; }</style>",
			current:  cacheHintTemplate + strings.Replace(cacheHintScript, "BODY", "Z", 1) + "<style>p { color: blue; }</style>",
			want:     false,
		},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			assert.Equal(t, testCase.want, scriptOnlyChange([]byte(testCase.previous), []byte(testCase.current)))
		})
	}
}

func TestAnalysedContentDigests_RemembersTheLatestFew(t *testing.T) {
	var digests analysedContentDigests
	for digest := range uint64(analysedContentDigestCount + 2) {
		digests.remember(digest)
	}
	digests.remember(analysedContentDigestCount + 1)

	assert.False(t, digests.contains(0), "the oldest digests are forgotten")
	assert.False(t, digests.contains(1))
	for digest := uint64(2); digest < analysedContentDigestCount+2; digest++ {
		assert.True(t, digests.contains(digest))
	}
}

func TestRemoveDocument_ForgetsItsAnalysedContents(t *testing.T) {
	ws := createTestWorkspace()
	ws.rememberAnalysedContentLocked(editTestURI, []byte("content"))
	ws.recordEditGap(editTestURI, time.Unix(1, 0))

	ws.RemoveDocument(t.Context(), editTestURI)
	ws.goroutineWG.Wait()

	assert.Empty(t, ws.analysedContents)
	assert.Empty(t, ws.lastEditAt)
}

func TestEditAnalysis_ABurstOfBodyEditsStaysCoalesced(t *testing.T) {
	ws := createTestWorkspace()
	ws.componentFacts = &fakeComponentFacts{interfaceOf: signatureInterface}
	ws.documents[editTestURI] = &document{URI: editTestURI, Content: cacheHintPage(cacheHintTemplate, "x"), dirty: false}
	mockClock := clock.NewMockClock(time.Unix(1_000, 0))
	server := newEditTestServer(t, ws, mockClock)

	first := cacheHintPage(cacheHintTemplate, "xy")
	server.runEditAnalysis(editTestURI, ws.UpdateDocument(editTestURI, first, 2), first, nil)
	require.True(t, drainWithin(t, server), "the first edit after a quiet period starts at once")
	require.Equal(t, uint64(1), analysesStarted(ws))

	for index, body := range []string{"xyz", "xyzw"} {
		baseline := mockClock.TimerCount()
		edited := cacheHintPage(cacheHintTemplate, body)
		server.runEditAnalysis(editTestURI, ws.UpdateDocument(editTestURI, edited, int32(index+3)), edited, nil)
		require.True(t, mockClock.AwaitTimerSetup(baseline, timerSetupWait), "edits within the delay of the previous one wait")
	}
	assert.Equal(t, uint64(1), analysesStarted(ws), "no analysis starts while the burst continues")

	mockClock.Advance(editTestDelay)
	require.True(t, drainWithin(t, server))
	assert.Equal(t, uint64(2), analysesStarted(ws), "the rest of the burst costs one analysis")
}

func TestEditAnalysis_AScriptBurstWaitsOnlyForItsOwnCadence(t *testing.T) {
	const cadence = 30 * time.Millisecond
	testCases := []struct {
		name       string
		edits      []string
		shortened  bool
		pageFormat func(body string) []byte
	}{
		{
			name:       "function body keystrokes",
			edits:      []string{"xyz", "xyzw"},
			shortened:  true,
			pageFormat: func(body string) []byte { return cacheHintPage(cacheHintTemplate, body) },
		},
		{
			name:      "template keystrokes",
			edits:     []string{"Titlez", "Titlezw"},
			shortened: false,
			pageFormat: func(title string) []byte {
				return cacheHintPage(strings.Replace(cacheHintTemplate, "Title", title, 1), "x")
			},
		},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			ws := createTestWorkspace()
			ws.componentFacts = &fakeComponentFacts{interfaceOf: signatureInterface}
			ws.documents[editTestURI] = &document{URI: editTestURI, Content: cacheHintPage(cacheHintTemplate, "x"), dirty: false}
			mockClock := clock.NewMockClock(time.Unix(1_000, 0))
			server := newEditTestServer(t, ws, mockClock)
			ws.recordEditGap(editTestURI, mockClock.Now())

			for index, edit := range testCase.edits {
				mockClock.Advance(cadence)
				baseline := mockClock.TimerCount()
				edited := testCase.pageFormat(edit)
				server.runEditAnalysis(editTestURI, ws.UpdateDocument(editTestURI, edited, int32(index+2)), edited, nil)
				require.True(t, mockClock.AwaitTimerSetup(baseline, timerSetupWait), "an edit within a burst waits")
			}
			assert.Zero(t, analysesStarted(ws), "no analysis starts while the burst continues")

			mockClock.Advance(cadence * 3 / 2)
			if testCase.shortened {
				require.True(t, drainWithin(t, server), "a script burst waits about one and a half of its own gaps")
				assert.Equal(t, uint64(1), analysesStarted(ws), "the burst still costs one analysis")
				return
			}
			assert.Zero(t, analysesStarted(ws), "a template burst waits the full delay")
			mockClock.Advance(editTestDelay)
			require.True(t, drainWithin(t, server))
			assert.Equal(t, uint64(1), analysesStarted(ws))
		})
	}
}

func TestScriptBurstDelay_FollowsTheCadenceWithinBounds(t *testing.T) {
	testCases := []struct {
		name string
		gap  time.Duration
		want time.Duration
	}{
		{name: "fast typing is floored", gap: time.Millisecond, want: minimumScriptBurstDelay},
		{name: "typical cadence", gap: 30 * time.Millisecond, want: 45 * time.Millisecond},
		{name: "never longer than the edit delay", gap: 70 * time.Millisecond, want: editTestDelay},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			assert.Equal(t, testCase.want, scriptBurstDelay(testCase.gap, editTestDelay))
		})
	}
}
