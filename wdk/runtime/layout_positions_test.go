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

package runtime

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/fonts"
	"piko.sh/piko/internal/layouter/layouter_domain"
	"piko.sh/piko/internal/pagecontract/pagecontract_adapters"
	"piko.sh/piko/internal/pagecontract/pagecontract_dto"
	"piko.sh/piko/internal/render/render_domain"
	"piko.sh/piko/internal/templater/templater_domain"
	"piko.sh/piko/internal/templater/templater_dto"
)

func TestExtractLayoutPositions_ReportsManifestProblems(t *testing.T) {
	t.Parallel()

	emptyManifestDirectory := t.TempDir()
	writeEmptyManifest(t, emptyManifestDirectory)

	testCases := []struct {
		name         string
		manifestPath string
		requestPath  string
		wantErr      string
	}{
		{
			name:         "a missing manifest directory",
			manifestPath: filepath.Join(t.TempDir(), "absent", "manifest.bin"),
			requestPath:  "/",
			wantErr:      "opening manifest directory",
		},
		{
			name:         "a directory without a manifest",
			manifestPath: filepath.Join(t.TempDir(), "manifest.bin"),
			requestPath:  "/",
			wantErr:      "loading manifest",
		},
		{
			name:         "a page the manifest does not contain",
			manifestPath: filepath.Join(emptyManifestDirectory, "manifest.bin"),
			requestPath:  "/missing",
			wantErr:      "page entry not found",
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			config := LayoutPositionConfig{}
			config.ManifestPath = testCase.manifestPath
			config.RequestPath = testCase.requestPath

			positions, err := ExtractLayoutPositions(context.Background(), config)

			require.Error(t, err)
			assert.Contains(t, err.Error(), testCase.wantErr)
			assert.Nil(t, positions)
		})
	}
}

func writeEmptyManifest(t *testing.T, directory string) {
	t.Helper()

	manifest := &pagecontract_dto.Manifest{}
	manifest.Pages = map[string]pagecontract_dto.ManifestPageEntry{}
	manifest.Partials = map[string]pagecontract_dto.ManifestPartialEntry{}
	manifest.Emails = map[string]pagecontract_dto.ManifestEmailEntry{}
	encoded, err := pagecontract_adapters.EncodeManifest(manifest)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(directory, "manifest.bin"), encoded, 0o600))
}

func TestMaterialiseDirectBodyAST_ParsesDirectBodyIntoRootNodes(t *testing.T) {
	t.Parallel()

	tree := ast_domain.GetTemplateAST()
	tree.SetDirectBody(func(ec *ast_domain.DirectEmitContext) {
		ec.Buf = append(ec.Buf, `<div data-layout-id="hero"><span>Title</span></div>`...)
	}, nil)

	parsed, err := materialiseDirectBodyAST(t.Context(), render_domain.NewRenderOrchestrator(nil, nil, nil, nil), tree, "/main")
	require.NoError(t, err)
	require.NotNil(t, parsed)
	require.Len(t, parsed.RootNodes, 1)
	assert.Equal(t, "div", parsed.RootNodes[0].TagName)
	layoutID, ok := parsed.RootNodes[0].GetAttribute("data-layout-id")
	assert.True(t, ok)
	assert.Equal(t, "hero", layoutID)

	plainTree := &ast_domain.TemplateAST{
		RootNodes: []*ast_domain.TemplateNode{ast_domain.NewElementNode("section", nil, nil)},
	}
	same, err := materialiseDirectBodyAST(t.Context(), render_domain.NewRenderOrchestrator(nil, nil, nil, nil), plainTree, "/plain")
	require.NoError(t, err)
	assert.Same(t, plainTree, same)
}

type recordingBodyRenderer struct {
	pageIDs []string
}

func (r *recordingBodyRenderer) RenderDirectBodyToString(_ context.Context, template *ast_domain.TemplateAST, pageID string) (string, error) {
	r.pageIDs = append(r.pageIDs, pageID)
	ast_domain.PutTree(template)
	return `<p data-layout-id="rendered">from the app renderer</p>`, nil
}

func TestMaterialiseDirectBodyAST_UsesTheConfiguredRenderer(t *testing.T) {
	t.Parallel()

	renderer := &recordingBodyRenderer{}
	tree := ast_domain.GetTemplateAST()
	tree.SetDirectBody(func(ec *ast_domain.DirectEmitContext) { ec.Buf = append(ec.Buf, "<p>bare</p>"...) }, nil)

	parsed, err := materialiseDirectBodyAST(t.Context(), layoutBodyRenderer(LayoutPositionConfig{BodyRenderer: renderer}), tree, "/main")

	require.NoError(t, err)
	assert.Equal(t, []string{"/main"}, renderer.pageIDs)
	layoutID, ok := parsed.RootNodes[0].GetAttribute("data-layout-id")
	assert.True(t, ok)
	assert.Equal(t, "rendered", layoutID)
}

func TestLayoutBodyRenderer_FallsBackToABareRendererOutsideAnApp(t *testing.T) {
	t.Parallel()

	renderer := layoutBodyRenderer(LayoutPositionConfig{})

	assert.NotNil(t, renderer)
}

const (
	layoutTestPackagePath = "piko.sh/piko/wdk/runtime/layout_positions_test/pages/main"
	layoutTestBody        = `<div data-layout-id="hero"><p>Hello layout</p><section data-layout-id="inner"><span>Inner text</span></section></div>`
)

func registerLayoutTestPage(t *testing.T) {
	t.Helper()

	templater_domain.RegisterASTFunc(layoutTestPackagePath, func(r *templater_dto.RequestData, _ any) (*ast_domain.TemplateAST, templater_dto.InternalMetadata, []*pagecontract_dto.RuntimeDiagnostic) {
		tree, err := ast_domain.ParseWithOptions(r.Context(), layoutTestBody, "main", nil, &ast_domain.ParseOptions{
			RawMode:                true,
			DecodeStaticAttributes: true,
			PreserveRawText:        true,
		})
		if err != nil {
			return nil, templater_dto.InternalMetadata{}, nil
		}
		return tree, templater_dto.InternalMetadata{}, nil
	})
}

func writeLayoutTestManifest(t *testing.T, pageKey string) string {
	t.Helper()

	directory := t.TempDir()
	manifest := &pagecontract_dto.Manifest{}
	manifest.Pages = map[string]pagecontract_dto.ManifestPageEntry{
		pageKey: {
			PackagePath:        layoutTestPackagePath,
			OriginalSourcePath: pageKey,
			RoutePatterns: map[string]string{
				"": "/main",
			},
			StyleBlock: "div { width: 400px; } section { height: 40px; }",
		},
	}
	manifest.Partials = map[string]pagecontract_dto.ManifestPartialEntry{}
	manifest.Emails = map[string]pagecontract_dto.ManifestEmailEntry{}
	manifestPath := filepath.Join(directory, "manifest.bin")
	encoded, err := pagecontract_adapters.EncodeManifest(manifest)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(manifestPath, encoded, 0o600))
	return manifestPath
}

func TestExtractLayoutPositions_ReturnsPositionsForTaggedElements(t *testing.T) {
	t.Parallel()

	registerLayoutTestPage(t)

	testCases := []struct {
		name        string
		pageKey     string
		requestPath string
		paginate    bool
	}{
		{name: "a page found by its manifest key", pageKey: "/main", requestPath: "/main"},
		{name: "a page found by its route converted to a page key", pageKey: "pages/main.pk", requestPath: "/main"},
		{name: "a paginated page", pageKey: "pages/main.pk", requestPath: "/main", paginate: true},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			config := LayoutPositionConfig{
				ManifestPath:   writeLayoutTestManifest(t, testCase.pageKey),
				RequestPath:    testCase.requestPath,
				AttributeName:  "data-layout-id",
				FontData:       fonts.NotoSansRegularTTF,
				ViewportWidth:  800,
				ViewportHeight: 600,
				Paginate:       testCase.paginate,
				PageWidthPx:    800,
				PageHeightPx:   1100,
				PageMarginPx:   20,
			}

			positions, err := ExtractLayoutPositions(t.Context(), config)
			require.NoError(t, err)

			require.Contains(t, positions, "hero")
			require.Contains(t, positions, "inner")
			hero := positions["hero"]
			inner := positions["inner"]
			assert.InDelta(t, 400, hero.Width, 0.5)
			assert.InDelta(t, 40, inner.Height, 0.5)
			assert.Greater(t, inner.Y, hero.Y)
			require.Len(t, hero.TextRects, 1, "the hero keeps its own text run and skips the tagged child")
			assert.Greater(t, hero.TextRects[0].Width, 0.0)
			require.Len(t, inner.TextRects, 1)
			assert.Zero(t, hero.PageIndex)
		})
	}
}

func TestExtractLayoutPositions_RejectsUnusableFontData(t *testing.T) {
	t.Parallel()

	registerLayoutTestPage(t)

	config := LayoutPositionConfig{
		ManifestPath:   writeLayoutTestManifest(t, "pages/main.pk"),
		RequestPath:    "/main",
		AttributeName:  "data-layout-id",
		FontData:       []byte("not a font"),
		ViewportWidth:  800,
		ViewportHeight: 600,
	}

	positions, err := ExtractLayoutPositions(t.Context(), config)

	require.Error(t, err)
	assert.Contains(t, err.Error(), "creating font metrics")
	assert.Nil(t, positions)
}

func TestFindPageEntryByRoute_MapsTheRootPathToTheIndexPage(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name        string
		requestPath string
		wantKey     string
	}{
		{name: "the root path", requestPath: "/", wantKey: "pages/index.pk"},
		{name: "an empty path", requestPath: "", wantKey: "pages/index.pk"},
		{name: "a nested path", requestPath: "/blog/post", wantKey: "pages/blog/post.pk"},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			store := &recordingManifestStore{}

			_, found := findPageEntryByRoute(store, testCase.requestPath)

			assert.False(t, found)
			assert.Equal(t, []string{testCase.wantKey}, store.requestedKeys)
		})
	}
}

type recordingManifestStore struct {
	templater_domain.ManifestStoreView
	requestedKeys []string
}

func (s *recordingManifestStore) GetPageEntry(key string) (templater_domain.PageEntryView, bool) {
	s.requestedKeys = append(s.requestedKeys, key)
	return nil, false
}

func TestHasLayoutIDAttribute_ReportsTrackedBoxes(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		box  *layouter_domain.LayoutBox
		name string
		want bool
	}{
		{name: "a box without a source node", box: &layouter_domain.LayoutBox{}, want: false},
		{
			name: "a box whose node has no layout id",
			box:  &layouter_domain.LayoutBox{SourceNode: ast_domain.NewElementNode("div", nil, nil)},
			want: false,
		},
		{
			name: "a box whose node has a layout id",
			box: &layouter_domain.LayoutBox{SourceNode: ast_domain.NewElementNode("div", []ast_domain.HTMLAttribute{
				{Name: "data-layout-id", Value: "tracked"},
			}, nil)},
			want: true,
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, testCase.want, hasLayoutIDAttribute(testCase.box))
		})
	}
}
