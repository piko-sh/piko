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

//go:build integration

package lsp_stress_test

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	protocol "github.com/politepixels/golang-language-server"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	typingKeystrokes  = 24
	typingSettleBound = 8 * time.Second
)

func testScenarioTypingWithCompletionsSettlesPromptly(t *testing.T) {
	t.Parallel()

	harness := newStressHarness(t)
	client, cleanup := harness.startSession()
	defer cleanup()

	ctx, cancel := context.WithTimeoutCause(t.Context(), testTimeout, errScenarioTimedOut)
	defer cancel()

	homeURI := harness.fileURI("pages/home.pk")
	homeContent := harness.readFile("pages/home.pk")
	require.NoError(t, client.DidOpen(ctx, homeURI, homeContent))
	require.True(t, client.WaitForAnalysisComplete(homeURI, analysisTimeout), "initial analysis should complete")

	anchor := "<p>{{ state.Welcome }}</p>"
	insertAt := strings.Index(homeContent, anchor) + len(anchor)
	require.Greater(t, insertAt, len(anchor))
	typed := "{{ state.Welcome }} {{ sta"
	cursorLine := uint32(strings.Count(homeContent[:insertAt], "\n"))
	lineStart := strings.LastIndexByte(homeContent[:insertAt], '\n') + 1

	var completions sync.WaitGroup
	version := int32(1)
	for index := range typingKeystrokes {
		text := homeContent[:insertAt] + typed[:index%len(typed)+1] + homeContent[insertAt:]
		version++
		require.NoError(t, client.DidChange(ctx, homeURI, version, text))
		position := protocol.Position{Line: cursorLine, Character: uint32(insertAt - lineStart + index%len(typed) + 1)}
		completions.Go(func() {
			requestCtx, requestCancel := context.WithTimeoutCause(ctx, requestTimeout, errRequestTimedOut)
			defer requestCancel()
			_, _ = client.Completion(requestCtx, homeURI, position)
		})
	}
	lastEdit := time.Now()

	require.True(t, client.WaitForAnalysisComplete(homeURI, analysisTimeout), "the final edit is analysed")
	settled := time.Since(lastEdit)
	completions.Wait()

	assert.Less(t, settled, typingSettleBound,
		"edits typed while completions wait for analysis must not queue behind them")
	_, published := client.WaitForDiagnostics(homeURI, func([]protocol.Diagnostic) bool {
		return client.DiagnosticsVersion(homeURI) == uint32(version)
	}, analysisTimeout)
	assert.True(t, published, "the final diagnostics publish carries the final document version")
	assert.Empty(t, client.GetErrors(), "no protocol errors while typing")
}
