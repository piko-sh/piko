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

package cache_invalidation_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/piko"
	"piko.sh/piko/internal/annotator/annotator_dto"
)

const (
	fastPathBaseFixture = "03_template_only_modification"
)

func fastPathPage(templateAttrs, body, clientScript, extraImport string) string {
	var builder strings.Builder
	builder.WriteString("<template" + templateAttrs + ">\n<!DOCTYPE html>\n<html>\n<head>\n\t<title>Fast Path Witness</title>\n</head>\n<body>\n")
	builder.WriteString(body)
	builder.WriteString("\n</body>\n</html>\n</template>\n\n")
	builder.WriteString("<script type=\"application/x-go\">\npackage main\n\nimport (\n\t\"piko.sh/piko\"\n")
	if extraImport != "" {
		builder.WriteString("\t" + extraImport + "\n")
	}
	builder.WriteString(")\n\nfunc Render(r *piko.RequestData, props piko.NoProps) (piko.NoResponse, piko.Metadata, error) {\n\treturn piko.NoResponse{}, piko.Metadata{}, nil\n}\n</script>\n")
	if clientScript != "" {
		builder.WriteString("\n<script lang=\"ts\">\n" + clientScript + "\n</script>\n")
	}
	return builder.String()
}

func setupFastPathServer(t *testing.T, mainPage string) stagedServerResult {
	t.Helper()

	absTestCasePath, err := filepath.Abs(filepath.Join("testdata", fastPathBaseFixture))
	require.NoError(t, err)
	origSrcDir := filepath.Join(absTestCasePath, "src")
	tmpSrcDir := filepath.Join(t.TempDir(), "src")
	copyDirRecursive(t, origSrcDir, tmpSrcDir)
	fixGoModReplace(t, origSrcDir, tmpSrcDir)
	for _, staged := range []string{"main.pk_1", "main.pk_2"} {
		require.NoError(t, os.Remove(filepath.Join(tmpSrcDir, "pages", staged)))
	}
	require.NoError(t, os.WriteFile(filepath.Join(tmpSrcDir, "pages", "main.pk"), []byte(mainPage), 0644))

	return startStagedServer(t, tmpSrcDir, absTestCasePath)
}

func generateFastPathStage(t *testing.T, result stagedServerResult, mainPage string) {
	t.Helper()
	if mainPage != "" {
		require.NoError(t, replaceStageFile(filepath.Join(result.srcDir, "pages", "main.pk"), []byte(mainPage)))
	}
	result.server.PreBuildHook = func() {
		result.tier2Spy.ResetStats()
		result.introspectionSpy.ResetStats()
	}
	require.NoError(t, result.server.Generate(context.Background(), piko.RunModeDevInterpreted))
}

func lastBuiltMainPage(t *testing.T, server *piko.SSRServer) *annotator_dto.ParsedComponent {
	t.Helper()
	coordinatorService, err := containerOf(server).GetCoordinatorService()
	require.NoError(t, err)
	result, ok := coordinatorService.GetLastSuccessfulBuild()
	require.True(t, ok, "expected a successful build")
	require.NotNil(t, result.VirtualModule)
	for _, component := range result.VirtualModule.ComponentsByHash {
		if component.Source != nil && strings.HasSuffix(filepath.ToSlash(component.Source.SourcePath), "pages/main.pk") {
			return component.Source
		}
	}
	require.FailNow(t, "pages/main.pk not found in the last build")
	return nil
}

func TestFastPath_ClientScriptEditRefreshesJS(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping fast-path integration test in short mode")
	}
	resetGlobalStateForTestIsolation()

	const body = "\t<h1>Client script edit</h1>"
	result := setupFastPathServer(t, fastPathPage("", body, `console.log("CLIENT SCRIPT ONE");`, ""))
	defer result.cleanup()
	defer result.server.Close()

	generateFastPathStage(t, result, "")
	require.Contains(t, lastBuiltMainPage(t, result.server).ClientScript, "CLIENT SCRIPT ONE")

	generateFastPathStage(t, result, fastPathPage("", body, `console.log("CLIENT SCRIPT TWO");`, ""))
	assert.Greater(t, result.introspectionSpy.GetStats().HitCount, 0, "a client-script-only edit takes the fast path")
	assert.Contains(t, lastBuiltMainPage(t, result.server).ClientScript, "CLIENT SCRIPT TWO",
		"the fast path must refresh the client script")
}

func TestFastPath_NoindexEditRefreshesMetadata(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping fast-path integration test in short mode")
	}
	resetGlobalStateForTestIsolation()

	const body = "\t<h1>Noindex edit</h1>"
	result := setupFastPathServer(t, fastPathPage("", body, "", ""))
	defer result.cleanup()
	defer result.server.Close()

	generateFastPathStage(t, result, "")
	require.False(t, lastBuiltMainPage(t, result.server).SitemapNoindex)

	generateFastPathStage(t, result, fastPathPage(" p-noindex", body, "", ""))
	assert.Greater(t, result.introspectionSpy.GetStats().HitCount, 0, "a directive-only edit takes the fast path")
	assert.True(t, lastBuiltMainPage(t, result.server).SitemapNoindex,
		"the fast path must refresh the p-noindex directive")
}

func TestFastPath_TemplateUsesDroppedImport(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping fast-path integration test in short mode")
	}
	resetGlobalStateForTestIsolation()

	const extraImport = `"strings"`
	result := setupFastPathServer(t, fastPathPage("", "\t<h1>plain heading</h1>", "", extraImport))
	defer result.cleanup()
	defer result.server.Close()

	generateFastPathStage(t, result, "")
	html := makeStagedRequest(t, result.server, "/main")
	require.Contains(t, string(html), "plain heading")

	coordinatorService, err := containerOf(result.server).GetCoordinatorService()
	require.NoError(t, err)
	fallbacks, ok := coordinatorService.(interface{ FastPathFallbacks() uint64 })
	require.True(t, ok, "the coordinator reports fast path fallbacks")
	fallbacksBefore := fallbacks.FastPathFallbacks()

	generateFastPathStage(t, result, fastPathPage("", `	<h1>{{ strings.ToUpper("shouted heading") }}</h1>`, "", extraImport))
	tookSlowPath := fallbacks.FastPathFallbacks() > fallbacksBefore || result.introspectionSpy.GetStats().MissCount > 0
	assert.True(t, tookSlowPath, "the edit must reach the slow path, by fallback or by a Tier-1 miss")
	html = makeStagedRequest(t, result.server, "/main")
	assert.Contains(t, string(html), "SHOUTED HEADING",
		"a template that starts using a previously dropped import must render through a fresh introspection")
}

func TestFastPath_TemplateUsesImportFromColdStart(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping fast-path integration test in short mode")
	}
	resetGlobalStateForTestIsolation()

	result := setupFastPathServer(t, fastPathPage("", `	<h1>{{ strings.ToUpper("shouted heading") }}</h1>`, "", `"strings"`))
	defer result.cleanup()
	defer result.server.Close()

	generateFastPathStage(t, result, "")
	assert.Contains(t, string(makeStagedRequest(t, result.server, "/main")), "SHOUTED HEADING")
}
