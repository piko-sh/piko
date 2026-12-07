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

package generator_domain

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/midend/midend_dto"
)

type fakeSVGCatalogueLoader struct {
	snapshot     *midend_dto.SVGCatalogueSnapshot
	digests      map[string]string
	err          error
	staticPaths  []string
	dynamicDirs  []string
	calls        int
	projectCalls int
}

func (f *fakeSVGCatalogueLoader) LoadSnapshot(
	_ context.Context,
	staticPaths []string,
	dynamicDirs []string,
) (*midend_dto.SVGCatalogueSnapshot, map[string]string, error) {
	f.calls++
	f.staticPaths = append([]string(nil), staticPaths...)
	f.dynamicDirs = append([]string(nil), dynamicDirs...)
	return f.snapshot, f.digests, f.err
}

func (f *fakeSVGCatalogueLoader) LoadProjectSnapshot(
	_ context.Context,
	staticPaths []string,
	dynamicDirs []string,
) (*midend_dto.SVGCatalogueSnapshot, map[string]string, error) {
	f.projectCalls++
	f.staticPaths = append([]string(nil), staticPaths...)
	f.dynamicDirs = append([]string(nil), dynamicDirs...)
	return f.snapshot, f.digests, f.err
}

func TestPageOutputScope_KeyOfWithSVGs_InvalidatesPerComponent(t *testing.T) {
	t.Parallel()

	scope := productionScope()
	component := pageComponent("index")

	baseNoSVG, ok := scope.keyOf("entry-1", component)
	require.True(t, ok)

	staticV1, ok := scope.keyOfWithSVGs("entry-1", component, map[string]string{
		"@/lib/icons/email.svg": "sha256:aaa",
	})
	require.True(t, ok)
	assert.NotEqual(t, baseNoSVG, staticV1, "adding an SVG digest must change the page output key")

	staticV2, ok := scope.keyOfWithSVGs("entry-1", component, map[string]string{
		"@/lib/icons/email.svg": "sha256:bbb",
	})
	require.True(t, ok)
	assert.NotEqual(t, staticV1, staticV2, "editing a referenced static SVG must invalidate the key")

	dynamicV1, ok := scope.keyOfWithSVGs("entry-1", component, map[string]string{
		"@/lib/icons/email.svg": "sha256:aaa",
		"@/lib/icons/":          "sha256:dir1",
	})
	require.True(t, ok)

	dynamicV2, ok := scope.keyOfWithSVGs("entry-1", component, map[string]string{
		"@/lib/icons/email.svg": "sha256:aaa",
		"@/lib/icons/":          "sha256:dir2",
	})
	require.True(t, ok)
	assert.NotEqual(t, dynamicV1, dynamicV2, "changing a dynamic SVG directory digest must invalidate the key")

	sameDynamicV1, ok := scope.keyOfWithSVGs("entry-1", component, map[string]string{
		"@/lib/icons/":          "sha256:dir1",
		"@/lib/icons/email.svg": "sha256:aaa",
	})
	require.True(t, ok)
	assert.Equal(t, dynamicV1, sameDynamicV1, "digest map iteration order must not affect the key")
}

func TestCollectTemplateSVGReferences(t *testing.T) {
	t.Parallel()

	literalBindNode := &ast_domain.TemplateNode{
		NodeType: ast_domain.NodeElement,
		TagName:  ast_domain.TagPikoSVG,
	}
	literalBindNode.SetDynamicAttributes([]ast_domain.DynamicAttribute{
		{
			Name:       "src",
			Expression: &ast_domain.StringLiteral{Value: "@/lib/icons/literal.svg"},
		},
	})

	binaryBindNode := &ast_domain.TemplateNode{
		NodeType: ast_domain.NodeElement,
		TagName:  ast_domain.TagPikoSVG,
	}
	binaryBindNode.SetDynamicAttributes([]ast_domain.DynamicAttribute{
		{
			Name: "src",
			Expression: &ast_domain.BinaryExpression{
				Left:     &ast_domain.StringLiteral{Value: "@/lib/icons/"},
				Operator: "+",
				Right:    &ast_domain.Identifier{Name: "iconName"},
			},
		},
	})

	templateLitNode := &ast_domain.TemplateNode{
		NodeType: ast_domain.NodeElement,
		TagName:  ast_domain.TagPikoSVG,
	}
	templateLitNode.SetDynamicAttributes([]ast_domain.DynamicAttribute{
		{
			Name: "src",
			Expression: &ast_domain.TemplateLiteral{
				Parts: []ast_domain.TemplateLiteralPart{
					{IsLiteral: true, Literal: "@/assets/brand/"},
					{IsLiteral: false, Expression: &ast_domain.Identifier{Name: "slug"}},
				},
			},
		},
	})

	template := &ast_domain.TemplateAST{
		RootNodes: []*ast_domain.TemplateNode{
			{
				NodeType: ast_domain.NodeElement,
				TagName:  "div",
				Children: []*ast_domain.TemplateNode{
					{
						NodeType: ast_domain.NodeElement,
						TagName:  ast_domain.TagPikoSVG,
						Attributes: []ast_domain.HTMLAttribute{
							{Name: "src", Value: "@/lib/icons/email.svg"},
						},
					},
					literalBindNode,
					binaryBindNode,
					templateLitNode,
				},
			},
		},
	}

	staticPaths, dynamicDirs, needsProject := collectTemplateSVGReferences(template)
	assert.Equal(t, []string{"@/lib/icons/email.svg", "@/lib/icons/literal.svg"}, staticPaths)
	assert.Equal(t, []string{"@/lib/icons/", "@/assets/brand/"}, dynamicDirs)
	assert.False(t, needsProject)

	varBindNode := &ast_domain.TemplateNode{
		NodeType: ast_domain.NodeElement,
		TagName:  ast_domain.TagPikoSVG,
	}
	varBindNode.SetDynamicAttributes([]ast_domain.DynamicAttribute{
		{
			Name:       "src",
			Expression: &ast_domain.Identifier{Name: "src"},
		},
	})
	varTemplate := &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{varBindNode}}
	_, _, needsProject = collectTemplateSVGReferences(varTemplate)
	assert.True(t, needsProject, "plain variable :src must request the whole-project SVG catalogue")

	loader := &fakeSVGCatalogueLoader{
		snapshot: &midend_dto.SVGCatalogueSnapshot{
			DynamicDirectories: map[string]midend_dto.SVGDynamicDirectoryEntry{
				midend_dto.SVGProjectDirectoryPrefix: {
					DirectoryPrefix: midend_dto.SVGProjectDirectoryPrefix,
					HelperName:      midend_dto.SVGProjectHelperName,
				},
			},
		},
		digests: map[string]string{"svg_project": "sha256:proj"},
	}
	snapshot, digests, err := loadComponentSVGCatalogue(t.Context(), loader, newSVGLimitWarnings(), varTemplate)
	require.NoError(t, err)
	assert.NotNil(t, snapshot)
	assert.Equal(t, map[string]string{"svg_project": "sha256:proj"}, digests)
	assert.Equal(t, 0, loader.calls)
	assert.Equal(t, 1, loader.projectCalls)
}

func TestLoadComponentSVGCatalogue_HandlesDisabledTruncatedAndFatalErrors(t *testing.T) {
	t.Parallel()

	svgTemplate := &ast_domain.TemplateAST{
		RootNodes: []*ast_domain.TemplateNode{
			{
				NodeType: ast_domain.NodeElement,
				TagName:  ast_domain.TagPikoSVG,
				Attributes: []ast_domain.HTMLAttribute{
					{Name: "src", Value: "@/lib/icons/star.svg"},
				},
			},
		},
	}

	t.Run("disabled loader skips template walk", func(t *testing.T) {
		t.Parallel()
		snapshot, digests, err := loadComponentSVGCatalogue(t.Context(), disabledSVGCatalogueLoader(), newSVGLimitWarnings(), svgTemplate)
		require.NoError(t, err)
		assert.Nil(t, snapshot)
		assert.Nil(t, digests)
	})

	t.Run("truncated partial snapshot falls back gracefully", func(t *testing.T) {
		t.Parallel()
		partial := &midend_dto.SVGCatalogueSnapshot{
			Assets:    map[string]midend_dto.SVGAssetEntry{},
			Truncated: true,
		}
		loader := &fakeSVGCatalogueLoader{
			snapshot: partial,
			digests:  map[string]string{"@/lib/icons/star.svg": "sha256:abc"},
			err:      errors.New("entry limit exceeded"),
		}
		snapshot, digests, err := loadComponentSVGCatalogue(t.Context(), loader, newSVGLimitWarnings(), svgTemplate)
		require.NoError(t, err)
		assert.Same(t, partial, snapshot)
		assert.Equal(t, map[string]string{
			"@/lib/icons/star.svg": "sha256:abc",
			svgTruncatedDigestKey:  "true",
		}, digests)
		assert.Equal(t, 1, loader.calls)
	})

	t.Run("non-truncated error fails loudly", func(t *testing.T) {
		t.Parallel()
		sentinel := errors.New("path traversal")
		loader := &fakeSVGCatalogueLoader{err: sentinel}
		snapshot, digests, err := loadComponentSVGCatalogue(t.Context(), loader, newSVGLimitWarnings(), svgTemplate)
		require.ErrorIs(t, err, sentinel)
		assert.Nil(t, snapshot)
		assert.Nil(t, digests)
	})
}

func TestSVGLimitWarnings_ReportsEachLimitOnce(t *testing.T) {
	t.Parallel()

	warnings := newSVGLimitWarnings()

	assert.True(t, warnings.firstReport(fmt.Errorf("loaded 10 entries: %w", ErrSVGCatalogueEntriesExceeded)))
	assert.False(t, warnings.firstReport(fmt.Errorf("loaded 12 entries: %w", ErrSVGCatalogueEntriesExceeded)),
		"the same limit with a different message is not reported again")
	assert.True(t, warnings.firstReport(fmt.Errorf("read 99 bytes: %w", ErrSVGCatalogueTotalBytesExceeded)))
	assert.True(t, warnings.firstReport(errors.New("some other limit")))
	assert.False(t, warnings.firstReport(errors.New("yet another limit")),
		"limits without a known sentinel share one record")
}

func TestSVGLimitWarnings_NilRecordAlwaysReports(t *testing.T) {
	t.Parallel()

	var warnings *svgLimitWarnings

	assert.True(t, warnings.firstReport(ErrSVGCatalogueEntriesExceeded))
	assert.True(t, warnings.firstReport(ErrSVGCatalogueEntriesExceeded))
}

func TestDynamicSVGCollector_RecordsAndSnapshots(t *testing.T) {
	t.Parallel()

	collector := newDynamicSVGCollector()
	assert.Nil(t, collector.snapshot())

	collector.record(&midend_dto.SVGCatalogueSnapshot{
		DynamicDirectories: map[string]midend_dto.SVGDynamicDirectoryEntry{
			"@/lib/icons/": {
				DirectoryPrefix: "@/lib/icons/",
				HelperName:      "LookupSVG_lib_icons",
			},
		},
	})
	snapshot := collector.snapshot()
	require.NotNil(t, snapshot)
	assert.Contains(t, snapshot.DynamicDirectories, "@/lib/icons/")
}
