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
	"path/filepath"
	"slices"
	"strings"
	"testing"

	protocol "github.com/politepixels/golang-language-server"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	moduleAHome = "a/src/pages/home.pk"
	moduleBHome = "b/src/pages/home.pk"
)

func mentionsMissingField(diagnostics []protocol.Diagnostic) bool {
	return slices.ContainsFunc(diagnostics, func(diagnostic protocol.Diagnostic) bool {
		return strings.Contains(diagnostic.Message, "OnlyBroken")
	})
}

func testScenarioTwoModuleIsolation(t *testing.T) {
	t.Helper()
	t.Parallel()

	workspace := t.TempDir()
	copyFixtureToTemp(t, "stress_project", filepath.Join(workspace, "a"))
	copyFixtureToTemp(t, "stress_project", filepath.Join(workspace, "b"))
	harness := newStressHarnessForFixture(t, "stress_project", t.TempDir())
	harness.srcDir = workspace
	client, cleanup := harness.startSession()
	defer cleanup()

	ctx, cancel := context.WithTimeoutCause(t.Context(), testTimeout, errScenarioTimedOut)
	defer cancel()

	homeA := harness.fileURI(moduleAHome)
	homeB := harness.fileURI(moduleBHome)
	brokenB := strings.Replace(harness.readFile(moduleBHome), "{{ state.Welcome }}", "{{ state.OnlyBroken }}", 1)

	require.NoError(t, client.DidOpen(ctx, homeA, harness.readFile(moduleAHome)))
	require.True(t, client.WaitForAnalysisComplete(homeA, analysisTimeout))
	require.NoError(t, client.DidOpen(ctx, homeB, brokenB))
	require.True(t, client.WaitForAnalysisComplete(homeB, analysisTimeout))
	_, brokenReported := client.WaitForDiagnostics(homeB, mentionsMissingField, analysisTimeout)
	require.True(t, brokenReported, "module B reports its own missing field")

	require.NoError(t, client.DidChange(ctx, homeA, 2, generateModifiedTemplate(harness.readFile(moduleAHome), 1)))
	require.True(t, client.WaitForAnalysisComplete(homeA, analysisTimeout))

	assert.False(t, mentionsMissingField(client.GetDiagnostics(homeA)), "module B's error never reaches module A")
	assert.True(t, mentionsMissingField(client.GetDiagnostics(homeB)), "module A's analysis does not clear module B's diagnostics")

	require.NoError(t, client.DidChange(ctx, homeB, 2, harness.readFile(moduleBHome)))
	require.True(t, client.WaitForAnalysisComplete(homeB, analysisTimeout))
	_, cleared := client.WaitForDiagnostics(homeB, func(diagnostics []protocol.Diagnostic) bool {
		return !mentionsMissingField(diagnostics)
	}, analysisTimeout)
	assert.True(t, cleared, "fixing module B clears its error")
	assert.False(t, mentionsMissingField(client.GetDiagnostics(homeA)))
	assert.Empty(t, client.GetErrors(), "no protocol errors across modules")
}
