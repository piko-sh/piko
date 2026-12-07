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

package generator_adapters

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/piko/internal/midend/midend_dto"
	"piko.sh/piko/internal/svgasset"
)

func captureSVGCatalogueLogs(t *testing.T) (context.Context, *bytes.Buffer) {
	t.Helper()
	var buffer bytes.Buffer
	handler := slog.NewJSONHandler(&buffer, &slog.HandlerOptions{Level: slog.LevelDebug})
	return logger_domain.WithLogger(t.Context(), logger_domain.New(slog.New(handler), "test")), &buffer
}

func countLogRecords(t *testing.T, buffer *bytes.Buffer, level, prefix string) []map[string]any {
	t.Helper()
	var matching []map[string]any
	for line := range strings.SplitSeq(strings.TrimSpace(buffer.String()), "\n") {
		if line == "" {
			continue
		}
		var record map[string]any
		require.NoError(t, json.Unmarshal([]byte(line), &record))
		message, isString := record["msg"].(string)
		require.True(t, isString, "every record has a message")
		if record["level"] == level && strings.HasPrefix(message, prefix) {
			matching = append(matching, record)
		}
	}
	return matching
}

func TestSVGCatalogueAdapter_CollectsOnlyTheSourceDirectorySVGsOutsideTheRoots(t *testing.T) {
	t.Parallel()

	projectDir := t.TempDir()
	writeTestSVGFile(t, projectDir, "lib/icons/star.svg", testStarSVG)
	writeTestSVGFile(t, projectDir, "lib/brand/logo.svg", testArrowSVG)
	writeTestSVGFile(t, projectDir, "lib/.cache/hidden.svg", testArrowSVG)
	writeTestSVGFile(t, projectDir, "lib/node_modules/package/icon.svg", testArrowSVG)
	writeTestSVGFile(t, projectDir, "lib/testdata/fixture.svg", testArrowSVG)
	writeTestSVGFile(t, projectDir, "components/ui/arrow.svg", testArrowSVG)
	writeTestSVGFile(t, projectDir, "docs/diagram.svg", testArrowSVG)
	writeTestSVGFile(t, projectDir, ".claude/skill.svg", testArrowSVG)
	writeTestSVGFile(t, projectDir, "assets/logo.svg", testArrowSVG)
	writeTestSVGFile(t, projectDir, "dist/built.svg", testArrowSVG)

	adapter, err := NewSVGCatalogueAdapter(openTestReadOnlySandbox(t, projectDir),
		WithSVGProjectRoots("lib/icons"),
		WithSVGSourceDirectories("lib", "components", "missing"))
	require.NoError(t, err)

	files, truncated, err := adapter.collectSVGsOutsideRoots(t.Context())

	require.NoError(t, err)
	assert.False(t, truncated)
	assert.Equal(t, []string{"components/ui/arrow.svg", "lib/brand/logo.svg"}, files,
		"only the source directories a src can resolve into are looked at, without hidden, vendored or fixture trees")
}

func TestSVGCatalogueAdapter_SkipsSourceDirectoriesInsideTheRoots(t *testing.T) {
	t.Parallel()

	projectDir := t.TempDir()
	writeTestSVGFile(t, projectDir, "lib/icons/star.svg", testStarSVG)
	writeTestSVGFile(t, projectDir, "lib/brand/logo.svg", testArrowSVG)

	adapter, err := NewSVGCatalogueAdapter(openTestReadOnlySandbox(t, projectDir),
		WithSVGProjectRoots("lib"),
		WithSVGSourceDirectories("lib", "lib/icons"))
	require.NoError(t, err)

	files, _, err := adapter.collectSVGsOutsideRoots(t.Context())

	require.NoError(t, err)
	assert.Empty(t, files, "a source directory that is a root, or lies inside one, is already scanned")
}

func TestSVGCatalogueAdapter_WarnsOnceWithASummaryOfTheSVGsOutsideTheRoots(t *testing.T) {
	t.Parallel()

	projectDir := t.TempDir()
	directory := "components/" + uniqueSVGDirectoryName(projectDir)
	extra := 3
	for index := range svgOutsideRootsExampleLimit + extra {
		writeTestSVGFile(t, projectDir, fmt.Sprintf("%s/icon-%02d.svg", directory, index), testArrowSVG)
	}
	writeTestSVGFile(t, projectDir, "lib/icons/star.svg", testStarSVG)

	adapter, err := NewSVGCatalogueAdapter(openTestReadOnlySandbox(t, projectDir),
		WithSVGProjectRoots("lib"),
		WithSVGSourceDirectories("lib", "components"))
	require.NoError(t, err)
	ctx, logs := captureSVGCatalogueLogs(t)

	_, _, err = adapter.LoadProjectSnapshot(ctx, nil, nil)
	require.NoError(t, err)
	_, _, err = adapter.LoadProjectSnapshot(ctx, nil, nil)
	require.NoError(t, err)

	warnings := countLogRecords(t, logs, "WARN", "SVGs are outside the scanned SVG project roots")
	require.Len(t, warnings, 1, "one summary warning per run, however many SVGs or loads")
	assert.InDelta(t, svgOutsideRootsExampleLimit+extra, warnings[0]["count"], 0)
	examples, isString := warnings[0]["examples"].(string)
	require.True(t, isString)
	assert.Len(t, strings.Split(examples, ","), svgOutsideRootsExampleLimit)
	assert.True(t, strings.HasSuffix(examples, fmt.Sprintf(" and %d more", extra)), "examples %q name how many are left out", examples)
	assert.Equal(t, false, warnings[0]["count_is_lower_bound"])
	assert.Contains(t, warnings[0]["msg"], "WithSVGProjectRoots")
	assert.Contains(t, warnings[0]["msg"], "PIKO_SVG_PROJECT_ROOTS")

	debugRecords := countLogRecords(t, logs, "DEBUG", "SVGs outside the scanned SVG project roots")
	require.Len(t, debugRecords, 1)
	allFiles, isString := debugRecords[0]["files"].(string)
	require.True(t, isString)
	assert.Len(t, strings.Split(allFiles, ","), svgOutsideRootsExampleLimit+extra, "the full list is logged at debug level")
}

func TestSVGCatalogueAdapter_StopsTheOutsideRootsScanAtTheProjectCap(t *testing.T) {
	t.Parallel()

	const limit = 3
	projectDir := t.TempDir()
	for index := range limit + 4 {
		writeTestSVGFile(t, projectDir, fmt.Sprintf("components/icon-%02d.svg", index), testArrowSVG)
	}

	adapter, err := NewSVGCatalogueAdapter(openTestReadOnlySandbox(t, projectDir),
		WithSVGProjectRoots("lib"),
		WithSVGSourceDirectories("components"),
		WithSVGMaxProjectSVGs(limit))
	require.NoError(t, err)

	files, truncated, err := adapter.collectSVGsOutsideRoots(t.Context())

	require.NoError(t, err)
	assert.True(t, truncated)
	assert.Len(t, files, limit)
}

func TestSVGCatalogueAdapter_MarksTheOutsideRootsCountAsALowerBoundWhenCapped(t *testing.T) {
	t.Parallel()

	const limit = 2
	projectDir := t.TempDir()
	for index := range limit + 2 {
		writeTestSVGFile(t, projectDir, fmt.Sprintf("components/icon-%02d.svg", index), testArrowSVG)
	}
	adapter, err := NewSVGCatalogueAdapter(openTestReadOnlySandbox(t, projectDir),
		WithSVGProjectRoots("lib"),
		WithSVGSourceDirectories("components"),
		WithSVGMaxProjectSVGs(limit))
	require.NoError(t, err)
	ctx, logs := captureSVGCatalogueLogs(t)

	adapter.warnAboutSVGsOutsideRoots(ctx)

	warnings := countLogRecords(t, logs, "WARN", "SVGs are outside the scanned SVG project roots")
	require.Len(t, warnings, 1)
	assert.Equal(t, true, warnings[0]["count_is_lower_bound"])
	assert.InDelta(t, limit, warnings[0]["count"], 0)
}

func TestSVGCatalogueAdapter_WarnsOnceAboutAMissingProjectRoot(t *testing.T) {
	t.Parallel()

	projectDir := t.TempDir()
	writeTestSVGFile(t, projectDir, "lib/icons/star.svg", testStarSVG)
	adapter, err := NewSVGCatalogueAdapter(openTestReadOnlySandbox(t, projectDir), WithSVGProjectRoots("lib", "missing"))
	require.NoError(t, err)
	ctx, logs := captureSVGCatalogueLogs(t)

	for range 2 {
		snapshot, _, loadErr := adapter.LoadProjectSnapshot(ctx, nil, nil)
		require.NoError(t, loadErr)
		directory, found := snapshot.LookupDynamicDirectory(midend_dto.SVGProjectDirectoryPrefix)
		require.True(t, found)
		assert.Len(t, directory.Entries, 1)
	}

	warnings := countLogRecords(t, logs, "WARN", "A configured SVG project root does not exist")
	require.Len(t, warnings, 1, "a missing root is reported once per adapter")
	assert.Equal(t, "missing", warnings[0]["svg_project_root"])
}

func TestSVGCatalogueAdapter_DoesNotWarnAboutAMissingProjectWithoutRoots(t *testing.T) {
	t.Parallel()

	adapter, err := NewSVGCatalogueAdapter(openTestReadOnlySandbox(t, t.TempDir()))
	require.NoError(t, err)
	ctx, logs := captureSVGCatalogueLogs(t)

	adapter.warnAboutMissingProjectRoot(ctx, ".")

	assert.Empty(t, countLogRecords(t, logs, "WARN", "A configured SVG project root does not exist"))
}

func TestSummariseOutsideRootsExamples(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name  string
		want  string
		files []string
	}{
		{name: "no files", files: nil, want: ""},
		{name: "fewer than the limit", files: []string{"a.svg", "b.svg"}, want: "a.svg,b.svg"},
		{name: "exactly the limit", files: []string{"a", "b", "c", "d", "e"}, want: "a,b,c,d,e"},
		{name: "more than the limit", files: []string{"a", "b", "c", "d", "e", "f", "g"}, want: "a,b,c,d,e and 2 more"},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, testCase.want, summariseOutsideRootsExamples(testCase.files))
		})
	}
}

func TestSVGCatalogueAdapter_WarnsOnlyOnProjectLoads(t *testing.T) {
	t.Parallel()

	projectDir := t.TempDir()
	writeTestSVGFile(t, projectDir, "lib/icons/star.svg", testStarSVG)
	writeTestSVGFile(t, projectDir, "components/"+uniqueSVGDirectoryName(projectDir)+"/arrow.svg", testArrowSVG)

	adapter, err := NewSVGCatalogueAdapter(openTestReadOnlySandbox(t, projectDir),
		WithSVGProjectRoots("lib"),
		WithSVGSourceDirectories("components"))
	require.NoError(t, err)
	ctx, logs := captureSVGCatalogueLogs(t)

	_, _, err = adapter.LoadSnapshot(ctx, nil, nil)
	require.NoError(t, err)
	assert.Empty(t, countLogRecords(t, logs, "WARN", "SVGs are outside"),
		"a load without a fully dynamic src does not need the project catalogue")

	_, _, err = adapter.LoadProjectSnapshot(ctx, nil, nil)
	require.NoError(t, err)
	assert.Len(t, countLogRecords(t, logs, "WARN", "SVGs are outside"), 1)
}

func TestSVGCatalogueAdapter_WithoutRootsDoesNotLookOutsideThem(t *testing.T) {
	t.Parallel()

	projectDir := t.TempDir()
	writeTestSVGFile(t, projectDir, "components/"+uniqueSVGDirectoryName(projectDir)+"/arrow.svg", testArrowSVG)

	adapter, err := NewSVGCatalogueAdapter(openTestReadOnlySandbox(t, projectDir), WithSVGSourceDirectories("components"))
	require.NoError(t, err)
	ctx, logs := captureSVGCatalogueLogs(t)

	_, _, err = adapter.LoadProjectSnapshot(ctx, nil, nil)
	require.NoError(t, err)
	assert.Empty(t, countLogRecords(t, logs, "WARN", "SVGs are outside"),
		"with no roots the whole project is catalogued, so nothing is outside it")
}

func TestSVGCatalogueAdapter_StaticSourcesOutsideTheRootsAreStillInlined(t *testing.T) {
	t.Parallel()

	projectDir := t.TempDir()
	writeTestSVGFile(t, projectDir, "lib/icons/star.svg", testStarSVG)
	writeTestSVGFile(t, projectDir, "docs/diagram.svg", testArrowSVG)

	adapter, err := NewSVGCatalogueAdapter(openTestReadOnlySandbox(t, projectDir), WithSVGProjectRoots("lib"))
	require.NoError(t, err)

	snapshot, _, err := adapter.LoadProjectSnapshot(t.Context(), []string{"@/docs/diagram.svg"}, []string{"@/docs/"})
	require.NoError(t, err)

	assert.True(t, snapshot.Lookup("@/docs/diagram.svg").Found, "a static src is read by path, whatever the roots")
	directory, found := snapshot.LookupDynamicDirectory("@/docs/")
	require.True(t, found, "a dynamic src with a known directory is scanned by that directory, whatever the roots")
	assert.Len(t, directory.Entries, 1)
}

func TestDisabledSVGCatalogue_DoesNotScanOutsideTheRoots(t *testing.T) {
	t.Parallel()

	adapter := DisabledSVGCatalogue()

	assert.NotPanics(t, func() { adapter.warnAboutSVGsOutsideRootsOnce(t.Context()) })
}

func TestSVGCatalogueAdapter_ConcurrentLoadsParseAndWarnOncePerContent(t *testing.T) {
	t.Parallel()

	const (
		concurrentLoads = 16
		minifyDelay     = 20 * time.Millisecond
	)
	projectDir := t.TempDir()
	writeTestSVGFile(t, projectDir, "lib/icons/broken.svg", svgThatFallsBackToAVerbatimSymbol())
	adapter, err := NewSVGCatalogueAdapter(openTestReadOnlySandbox(t, projectDir))
	require.NoError(t, err)
	var minifyCalls atomic.Int64
	adapter.minifyFunc = func(raw []byte) ([]byte, error) {
		minifyCalls.Add(1)
		time.Sleep(minifyDelay)
		return slices.Clone(raw), nil
	}
	ctx, logs := captureSVGCatalogueLogs(t)

	start := make(chan struct{})
	var loads sync.WaitGroup
	for range concurrentLoads {
		loads.Go(func() {
			<-start
			snapshot, _, loadErr := adapter.LoadSnapshot(ctx, []string{"@/lib/icons/broken.svg"}, nil)
			assert.NoError(t, loadErr)
			assert.True(t, snapshot.Lookup("@/lib/icons/broken.svg").Found)
		})
	}
	close(start)
	loads.Wait()

	assert.Equal(t, int64(1), minifyCalls.Load(), "concurrent loads of one SVG must share one parse and minify")
	assert.Len(t, countLogRecords(t, logs, "WARN", "SVG symbol build fell back to verbatim copy"), 1,
		"the fallback is warned about once per content, not once per concurrent load")
}

func svgThatFallsBackToAVerbatimSymbol() string {
	var builder strings.Builder
	builder.WriteString(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24"><use href="#i0"/>`)
	for index := range svgasset.DefaultMaxIDs + 1 {
		fmt.Fprintf(&builder, `<g id="i%d"/>`, index)
	}
	builder.WriteString(`</svg>`)
	return builder.String()
}

func uniqueSVGDirectoryName(projectDir string) string {
	return strings.ToLower(filepath.Base(filepath.Dir(projectDir)) + "-" + filepath.Base(projectDir))
}

func TestWithSVGProjectRoots_CleansDeduplicatesAndDropsNestedRoots(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name  string
		roots []string
		want  []string
	}{
		{name: "no roots", roots: nil, want: []string{}},
		{name: "blank and project roots are ignored", roots: []string{"", " ", ".", "./"}, want: []string{}},
		{name: "roots are cleaned", roots: []string{" lib/icons/ ", "./components//ui", "lib/../assets"}, want: []string{"assets", "components/ui", "lib/icons"}},
		{name: "repeated roots are kept once", roots: []string{"lib", "lib/", "./lib"}, want: []string{"lib"}},
		{name: "nested roots are dropped", roots: []string{"lib/icons", "lib", "lib/icons/brand", "lib-extra"}, want: []string{"lib", "lib-extra"}},
		{name: "a sibling sharing a prefix is kept", roots: []string{"lib/a", "lib/a-b", "lib/a/c"}, want: []string{"lib/a", "lib/a-b"}},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			adapter, err := NewSVGCatalogueAdapter(openTestReadOnlySandbox(t, t.TempDir()), WithSVGProjectRoots(testCase.roots...))

			require.NoError(t, err)
			assert.Equal(t, testCase.want, adapter.projectRoots)
		})
	}
}

func TestWithSVGProjectRoots_RejectsRootsOutsideTheProject(t *testing.T) {
	t.Parallel()

	for _, root := range []string{"/etc", "..", "../shared/icons", "lib/../../outside"} {
		t.Run(root, func(t *testing.T) {
			t.Parallel()

			adapter, err := NewSVGCatalogueAdapter(openTestReadOnlySandbox(t, t.TempDir()), WithSVGProjectRoots("lib", root))

			require.ErrorIs(t, err, errSVGProjectRootOutsideSandbox)
			assert.ErrorContains(t, err, root)
			assert.Nil(t, adapter)
		})
	}
}
