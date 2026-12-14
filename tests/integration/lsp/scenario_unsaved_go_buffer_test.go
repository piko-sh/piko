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
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	protocol "github.com/politepixels/golang-language-server"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	unsavedModelsSource = "package models\n\ntype Site struct {\n\tTitle string\n}\n"
	unsavedPageSource   = `<template>
	<h1>{{ state.Site.Title }}</h1>
	<p>{{ state.Site.Tagline }}</p>
</template>

<script type="application/x-go">
package main

import (
	"piko.sh/piko"
	"testcase_lsp_stress/MODELS_DIR"
)

type UnsavedResponse struct {
	Site models.Site
}

func Render(_ *piko.RequestData, _ piko.NoProps) (UnsavedResponse, piko.Metadata, error) {
	return UnsavedResponse{Site: models.Site{Title: "Home"}}, piko.Metadata{}, nil
}
</script>
`
)

func mentionsTagline(diagnostics []protocol.Diagnostic) bool {
	return slices.ContainsFunc(diagnostics, func(diagnostic protocol.Diagnostic) bool {
		return strings.Contains(diagnostic.Message, "Tagline")
	})
}

func hasErrors(diagnostics []protocol.Diagnostic) bool {
	return slices.ContainsFunc(diagnostics, func(diagnostic protocol.Diagnostic) bool {
		return diagnostic.Severity == protocol.DiagnosticSeverityError
	})
}

func testScenarioUnsavedGoBuffer(t *testing.T) {
	t.Helper()
	t.Parallel()

	for _, modelsDir := range []string{"models", "build/models"} {
		t.Run(strings.ReplaceAll(modelsDir, "/", "_"), func(t *testing.T) {
			t.Parallel()
			assertUnsavedGoBufferIsTypeChecked(t, modelsDir)
		})
	}
}

func assertUnsavedGoBufferIsTypeChecked(t *testing.T, modelsDir string) {
	t.Helper()
	harness := newStressHarness(t)
	pageSource := strings.Replace(unsavedPageSource, "MODELS_DIR", modelsDir, 1)
	require.NoError(t, os.MkdirAll(filepath.Join(harness.srcDir, modelsDir), 0o750))
	harness.writeFile(modelsDir+"/site.go", unsavedModelsSource)
	harness.writeFile("pages/unsaved.pk", pageSource)
	client, cleanup := harness.startSession()
	defer cleanup()

	ctx, cancel := context.WithTimeoutCause(t.Context(), testTimeout, errScenarioTimedOut)
	defer cancel()

	pageURI := harness.fileURI("pages/unsaved.pk")
	modelsURI := harness.fileURI(modelsDir + "/site.go")

	require.NoError(t, client.DidOpen(ctx, pageURI, pageSource))
	require.True(t, client.WaitForAnalysisComplete(pageURI, analysisTimeout))
	before, missing := client.WaitForDiagnostics(pageURI, mentionsTagline, analysisTimeout)
	require.True(t, missing, "the field does not exist on disk yet: %v", before)

	unsavedModels := strings.Replace(unsavedModelsSource, "\tTitle string\n", "\tTitle   string\n\tTagline string\n", 1)
	require.NoError(t, client.DidOpen(ctx, modelsURI, unsavedModels))
	require.NoError(t, client.DidChange(ctx, pageURI, 2, pageSource))
	require.True(t, client.WaitForAnalysisComplete(pageURI, analysisTimeout))

	after, cleared := client.WaitForDiagnostics(pageURI, func(diagnostics []protocol.Diagnostic) bool {
		return !hasErrors(diagnostics)
	}, analysisTimeout)
	assert.True(t, cleared, "the unsaved Go buffer is type-checked instead of the file on disk: %v", after)
	assert.Empty(t, client.GetErrors())
}
