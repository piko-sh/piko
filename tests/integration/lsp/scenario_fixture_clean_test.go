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
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func testScenarioFixturePagesAnalyseCleanly(t *testing.T) {
	t.Parallel()

	harness := newStressHarness(t)
	client, cleanup := harness.startSession()
	defer cleanup()

	ctx, cancel := context.WithTimeoutCause(t.Context(), testTimeout, errScenarioTimedOut)
	defer cancel()

	for _, page := range []string{"pages/home.pk", "pages/about.pk", "pages/contact.pk", "partials/nav.pk"} {
		uri := harness.fileURI(page)
		require.NoError(t, client.DidOpen(ctx, uri, harness.readFile(page)))
		require.True(t, client.WaitForAnalysisComplete(uri, analysisTimeout), "%s is analysed", page)
		diagnostics := client.GetDiagnostics(uri)
		assert.False(t, hasErrors(diagnostics), "the shared fixture's %s has no errors, so scenarios measure a clean page: %+v", page, diagnostics)
	}
	assert.Empty(t, client.GetErrors())
}
