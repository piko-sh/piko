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
	"strings"
	"testing"

	protocol "github.com/politepixels/golang-language-server"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	savedModelsSource = "package savedmodels\n\ntype Site struct {\n\tTitle   string\n\tTagline string\n}\n"
	savedPageSource   = `<template>
	<h1>{{ state.Site.Title }}</h1>
	<p>{{ state.Site.Tagline }}</p>
</template>

<script type="application/x-go">
package main

import (
	"piko.sh/piko"
	"testcase_lsp_stress/savedmodels"
)

type SavedResponse struct {
	Site savedmodels.Site
}

func Render(_ *piko.RequestData, _ piko.NoProps) (SavedResponse, piko.Metadata, error) {
	return SavedResponse{Site: savedmodels.Site{Title: "Home"}}, piko.Metadata{}, nil
}
</script>
`
)

func testScenarioSavedGoChange(t *testing.T) {
	t.Parallel()

	harness := newStressHarness(t)
	require.NoError(t, os.MkdirAll(filepath.Join(harness.srcDir, "savedmodels"), 0o750))
	harness.writeFile("savedmodels/site.go", savedModelsSource)
	harness.writeFile("pages/saved.pk", savedPageSource)
	client, cleanup := harness.startSession()
	defer cleanup()

	ctx, cancel := context.WithTimeoutCause(t.Context(), testTimeout, errScenarioTimedOut)
	defer cancel()

	pageURI := harness.fileURI("pages/saved.pk")
	require.NoError(t, client.DidOpen(ctx, pageURI, savedPageSource))
	require.True(t, client.WaitForAnalysisComplete(pageURI, analysisTimeout))
	before, clean := client.WaitForDiagnostics(pageURI, func(diagnostics []protocol.Diagnostic) bool {
		return !hasErrors(diagnostics)
	}, analysisTimeout)
	require.True(t, clean, "the page is valid before the Go change: %v", before)

	harness.writeFile("savedmodels/site.go", strings.Replace(savedModelsSource, "\tTagline string\n", "", 1))
	require.NoError(t, client.DidChangeWatchedFiles(ctx, harness.fileURI("savedmodels/site.go"), protocol.FileChangeTypeChanged))

	after, reported := client.WaitForDiagnostics(pageURI, mentionsTagline, analysisTimeout)
	assert.True(t, reported, "a saved Go change re-analyses the open page without an edit to it: %v", after)
	assert.Empty(t, client.GetErrors())
}
