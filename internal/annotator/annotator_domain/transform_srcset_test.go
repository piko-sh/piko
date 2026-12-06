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

package annotator_domain

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/config"
)

func TestGenerateVariantKey(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name     string
		variant  *annotator_dto.StaticAssetDependency
		expected string
	}{
		{
			name: "width and format specified",
			variant: &annotator_dto.StaticAssetDependency{
				TransformationParams: map[string]string{
					"width":  "300px",
					"format": "avif",
				},
			},
			expected: "image_w300_avif",
		},
		{
			name: "width without px suffix",
			variant: &annotator_dto.StaticAssetDependency{
				TransformationParams: map[string]string{
					"width":  "600",
					"format": "webp",
				},
			},
			expected: "image_w600_webp",
		},
		{
			name: "format defaults to webp when empty",
			variant: &annotator_dto.StaticAssetDependency{
				TransformationParams: map[string]string{
					"width": "200px",
				},
			},
			expected: "image_w200_webp",
		},
		{
			name: "empty width",
			variant: &annotator_dto.StaticAssetDependency{
				TransformationParams: map[string]string{
					"format": "png",
				},
			},
			expected: "image_w_png",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			result := generateVariantKey(tc.variant)
			assert.Equal(t, tc.expected, result)
		})
	}
}

func TestGenerateAssetURL(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name     string
		variant  *annotator_dto.StaticAssetDependency
		config   AnnotatorPathsConfig
		expected string
	}{
		{
			name: "custom artefact serve path",
			variant: &annotator_dto.StaticAssetDependency{
				SourcePath: "images/hero.jpg",
				TransformationParams: map[string]string{
					"width":  "300px",
					"format": "webp",
				},
			},
			config: AnnotatorPathsConfig{
				ArtefactServePath: "/custom/assets",
			},
			expected: "/custom/assets/images/hero.jpg?v=image_w300_webp",
		},
		{
			name: "default artefact serve path when empty",
			variant: &annotator_dto.StaticAssetDependency{
				SourcePath: "img/logo.png",
				TransformationParams: map[string]string{
					"width":  "100",
					"format": "avif",
				},
			},
			config:   AnnotatorPathsConfig{},
			expected: "/_piko/assets/img/logo.png?v=image_w100_avif",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			result := generateAssetURL(tc.variant, tc.config)
			assert.Equal(t, tc.expected, result)
		})
	}
}

func TestBuildSrcsetMetadata(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name     string
		variants []*annotator_dto.StaticAssetDependency
		config   AnnotatorPathsConfig
		expected []ast_domain.ResponsiveVariantMetadata
	}{
		{
			name:     "empty variants",
			variants: nil,
			config:   AnnotatorPathsConfig{},
			expected: []ast_domain.ResponsiveVariantMetadata{},
		},
		{
			name: "single variant with px suffix",
			variants: []*annotator_dto.StaticAssetDependency{
				{
					SourcePath: "hero.jpg",
					TransformationParams: map[string]string{
						"width":    "400px",
						"height":   "300px",
						"_density": "2x",
						"format":   "webp",
					},
				},
			},
			config: AnnotatorPathsConfig{},
			expected: []ast_domain.ResponsiveVariantMetadata{
				{
					Width:      400,
					Height:     300,
					Density:    "2x",
					VariantKey: "image_w400_webp",
					URL:        "/_piko/assets/hero.jpg?v=image_w400_webp",
				},
			},
		},
		{
			name: "sorts by width then density",
			variants: []*annotator_dto.StaticAssetDependency{
				{
					SourcePath: "hero.jpg",
					TransformationParams: map[string]string{
						"width":    "800px",
						"_density": "2x",
						"format":   "webp",
					},
				},
				{
					SourcePath: "hero.jpg",
					TransformationParams: map[string]string{
						"width":    "400px",
						"_density": "1x",
						"format":   "webp",
					},
				},
				{
					SourcePath: "hero.jpg",
					TransformationParams: map[string]string{
						"width":    "400px",
						"_density": "2x",
						"format":   "webp",
					},
				},
			},
			config: AnnotatorPathsConfig{},
			expected: []ast_domain.ResponsiveVariantMetadata{
				{
					Width:      400,
					Height:     0,
					Density:    "1x",
					VariantKey: "image_w400_webp",
					URL:        "/_piko/assets/hero.jpg?v=image_w400_webp",
				},
				{
					Width:      400,
					Height:     0,
					Density:    "2x",
					VariantKey: "image_w400_webp",
					URL:        "/_piko/assets/hero.jpg?v=image_w400_webp",
				},
				{
					Width:      800,
					Height:     0,
					Density:    "2x",
					VariantKey: "image_w800_webp",
					URL:        "/_piko/assets/hero.jpg?v=image_w800_webp",
				},
			},
		},
		{
			name: "density defaults to x1 when empty",
			variants: []*annotator_dto.StaticAssetDependency{
				{
					SourcePath: "icon.png",
					TransformationParams: map[string]string{
						"width":  "50",
						"format": "webp",
					},
				},
			},
			config: AnnotatorPathsConfig{},
			expected: []ast_domain.ResponsiveVariantMetadata{
				{
					Width:      50,
					Height:     0,
					Density:    "x1",
					VariantKey: "image_w50_webp",
					URL:        "/_piko/assets/icon.png?v=image_w50_webp",
				},
			},
		},
		{
			name: "non-numeric width treated as zero",
			variants: []*annotator_dto.StaticAssetDependency{
				{
					SourcePath: "banner.jpg",
					TransformationParams: map[string]string{
						"width":    "auto",
						"height":   "invalid",
						"_density": "1x",
						"format":   "webp",
					},
				},
			},
			config: AnnotatorPathsConfig{},
			expected: []ast_domain.ResponsiveVariantMetadata{
				{
					Width:      0,
					Height:     0,
					Density:    "1x",
					VariantKey: "image_wauto_webp",
					URL:        "/_piko/assets/banner.jpg?v=image_wauto_webp",
				},
			},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			result := buildSrcsetMetadata(tc.variants, tc.config)
			assert.Equal(t, tc.expected, result)
		})
	}
}

func TestApplyNodeSrcset(t *testing.T) {
	t.Parallel()

	densityVariant := func(assetType, width, density string) *annotator_dto.StaticAssetDependency {
		params := map[string]string{"width": width, "format": "webp"}
		if density != "" {
			params[transformKeyDensity] = density
		}
		return &annotator_dto.StaticAssetDependency{SourcePath: "hero.jpg", AssetType: assetType, TransformationParams: params}
	}

	testCases := []struct {
		name       string
		variants   []*annotator_dto.StaticAssetDependency
		wantWidths []int
	}{
		{name: "no variants leaves no srcset", variants: nil, wantWidths: nil},
		{
			name:       "variants without density leave no srcset",
			variants:   []*annotator_dto.StaticAssetDependency{densityVariant("img", "400", "")},
			wantWidths: nil,
		},
		{
			name:       "non-image variants leave no srcset",
			variants:   []*annotator_dto.StaticAssetDependency{densityVariant("picture", "400", "x1")},
			wantWidths: nil,
		},
		{
			name: "density variants are sorted by width",
			variants: []*annotator_dto.StaticAssetDependency{
				densityVariant("img", "800", "x2"),
				densityVariant("img", "400", "x1"),
			},
			wantWidths: []int{400, 800},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			node := &ast_domain.TemplateNode{NodeType: ast_domain.NodeElement, TagName: "piko:img"}

			applyNodeSrcset(node, tc.variants, AnnotatorPathsConfig{})

			if tc.wantWidths == nil {
				assert.Nil(t, node.GoAnnotations)
				return
			}
			require.NotNil(t, node.GoAnnotations)
			widths := make([]int, 0, len(node.GoAnnotations.Srcset))
			for _, entry := range node.GoAnnotations.Srcset {
				widths = append(widths, entry.Width)
			}
			assert.Equal(t, tc.wantWidths, widths)
		})
	}
}

func TestClearNodeSrcset(t *testing.T) {
	t.Parallel()

	node := &ast_domain.TemplateNode{
		GoAnnotations: &ast_domain.GoGeneratorAnnotation{Srcset: []ast_domain.ResponsiveVariantMetadata{{Density: "x2"}}},
	}
	clearNodeSrcset(node)
	assert.Nil(t, node.GoAnnotations.Srcset)

	assert.NotPanics(t, func() { clearNodeSrcset(&ast_domain.TemplateNode{}) })
}

func TestRecordCollectedAsset_NodeReceivesOnlyItsOwnVariants(t *testing.T) {
	t.Parallel()

	collection := &assetCollectionContext{
		assetsConfig: &config.AssetsConfig{},
		pathsConfig:  AnnotatorPathsConfig{ArtefactServePath: "/assets"},
	}
	first := &ast_domain.TemplateNode{NodeType: ast_domain.NodeElement, TagName: "piko:img"}
	second := &ast_domain.TemplateNode{NodeType: ast_domain.NodeElement, TagName: "piko:img"}

	collection.recordCollectedAsset(first, &annotator_dto.StaticAssetDependency{
		SourcePath: "hero.jpg", AssetType: "img",
		TransformationParams: map[string]string{"width": "100", transformKeyDensities: "x1 x2", transformKeyResponsive: "true"},
	})
	collection.recordCollectedAsset(second, &annotator_dto.StaticAssetDependency{
		SourcePath: "hero.jpg", AssetType: "img",
		TransformationParams: map[string]string{"width": "300", transformKeyDensities: "x1", transformKeyResponsive: "true"},
	})

	assert.Len(t, collection.dependencies, 3)
	require.NotNil(t, first.GoAnnotations)
	require.Len(t, first.GoAnnotations.Srcset, 2)
	assert.Equal(t, 100, first.GoAnnotations.Srcset[0].Width)
	assert.Equal(t, 200, first.GoAnnotations.Srcset[1].Width)
	assert.Equal(t, "/assets/hero.jpg?v=image_w100_webp", first.GoAnnotations.Srcset[0].URL)
	require.NotNil(t, second.GoAnnotations)
	require.Len(t, second.GoAnnotations.Srcset, 1)
	assert.Equal(t, 300, second.GoAnnotations.Srcset[0].Width)
}

func TestRecordCollectedAsset_NonResponsiveDependencyPassesThrough(t *testing.T) {
	t.Parallel()

	collection := &assetCollectionContext{assetsConfig: &config.AssetsConfig{}}
	node := &ast_domain.TemplateNode{NodeType: ast_domain.NodeElement, TagName: "piko:img"}
	dependency := &annotator_dto.StaticAssetDependency{
		SourcePath: "hero.jpg", AssetType: "img", TransformationParams: map[string]string{"width": "300"},
	}

	collection.recordCollectedAsset(node, dependency)

	assert.Equal(t, []*annotator_dto.StaticAssetDependency{dependency}, collection.dependencies)
	assert.Nil(t, node.GoAnnotations)
}
