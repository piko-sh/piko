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
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
)

// clearNodeSrcset removes srcset data a node carries from an earlier collection, so
// collecting a reused AST again gives the same result as a first collection.
//
// Takes node (*ast_domain.TemplateNode) which is the asset node about to be collected.
func clearNodeSrcset(node *ast_domain.TemplateNode) {
	if node.GoAnnotations != nil {
		node.GoAnnotations.Srcset = nil
	}
}

// applyNodeSrcset sets a node's srcset from the variants its own dependency expanded
// into.
//
// A node never lists variants another node or component requested for the same source, so
// a flattened partial, a page and a scoped rebuild all give a node the same srcset.
//
// Only density variants of image assets take part, so a node without responsive
// attributes keeps no srcset.
//
// Takes node (*ast_domain.TemplateNode) which receives the srcset.
// Takes variants ([]*annotator_dto.StaticAssetDependency) which are the node's own
// expanded dependencies.
// Takes pathsConfig (AnnotatorPathsConfig) which provides the asset serve path.
func applyNodeSrcset(
	node *ast_domain.TemplateNode,
	variants []*annotator_dto.StaticAssetDependency,
	pathsConfig AnnotatorPathsConfig,
) {
	densityVariants := make([]*annotator_dto.StaticAssetDependency, 0, len(variants))
	for _, variant := range variants {
		if variant.AssetType == "img" && variant.TransformationParams[transformKeyDensity] != "" {
			densityVariants = append(densityVariants, variant)
		}
	}
	if len(densityVariants) == 0 {
		return
	}
	if node.GoAnnotations == nil {
		node.GoAnnotations = &ast_domain.GoGeneratorAnnotation{}
	}
	node.GoAnnotations.Srcset = buildSrcsetMetadata(densityVariants, pathsConfig)
}

// buildSrcsetMetadata constructs srcset metadata from asset dependencies. It extracts
// width, density, and transformation parameters for each variant.
//
// Takes variants ([]*annotator_dto.StaticAssetDependency) which provides the asset
// variants to process.
// Takes pathsConfig (AnnotatorPathsConfig) which specifies the path settings for URL
// generation.
//
// Returns []ast_domain.ResponsiveVariantMetadata which contains the processed metadata
// sorted by width, then by density, then by variant key, URL and height so the order is
// total and does not depend on the order the variants were collected in.
func buildSrcsetMetadata(
	variants []*annotator_dto.StaticAssetDependency,
	pathsConfig AnnotatorPathsConfig,
) []ast_domain.ResponsiveVariantMetadata {
	metadata := make([]ast_domain.ResponsiveVariantMetadata, 0, len(variants))

	for _, variant := range variants {
		metadata = append(metadata, ast_domain.ResponsiveVariantMetadata{
			Width:      pixelParam(variant.TransformationParams["width"]),
			Height:     pixelParam(variant.TransformationParams["height"]),
			Density:    cmp.Or(variant.TransformationParams[transformKeyDensity], "x1"),
			VariantKey: generateVariantKey(variant),
			URL:        generateAssetURL(variant, pathsConfig),
		})
	}

	slices.SortFunc(metadata, compareResponsiveVariantMetadata)

	return metadata
}

// pixelParam parses a transformation parameter written in pixels, such as "300" or
// "300px".
//
// Takes value (string) which is the parameter value.
//
// Returns int which is the number of pixels, or 0 when the value is empty or not a
// number.
func pixelParam(value string) int {
	if value == "" {
		return 0
	}
	parsed, err := strconv.Atoi(strings.TrimSuffix(value, "px"))
	if err != nil {
		return 0
	}
	return parsed
}

// compareResponsiveVariantMetadata orders srcset variants by width, density, key, URL,
// and height.
//
// Takes a (ast_domain.ResponsiveVariantMetadata) which is the first entry.
// Takes b (ast_domain.ResponsiveVariantMetadata) which is the second entry.
//
// Returns int which is negative when a sorts first, positive when b does, and zero when
// they are equal.
func compareResponsiveVariantMetadata(a, b ast_domain.ResponsiveVariantMetadata) int {
	return cmp.Or(
		cmp.Compare(a.Width, b.Width),
		cmp.Compare(a.Density, b.Density),
		cmp.Compare(a.VariantKey, b.VariantKey),
		cmp.Compare(a.URL, b.URL),
		cmp.Compare(a.Height, b.Height),
	)
}

// generateVariantKey creates a unique key for a variant that matches the registry's
// naming pattern. This key is used in the URL query parameter to request a specific
// variant.
//
// Takes variant (*annotator_dto.StaticAssetDependency) which contains the width and
// format settings for the image variant.
//
// Returns string which is the variant key in format "image_w{width}_{format}" matching
// the asset_pipeline.go profile naming pattern.
func generateVariantKey(variant *annotator_dto.StaticAssetDependency) string {
	width := variant.TransformationParams["width"]
	width = strings.TrimSuffix(width, "px")

	return fmt.Sprintf("image_w%s_%s", width, primaryFormat(variant.TransformationParams["format"]))
}

// primaryFormat selects the first listed format, defaulting to webp.
//
// Takes formats (string) which is the image's format attribute.
//
// Returns string which is the format of the srcset entries.
func primaryFormat(formats string) string {
	first, _, _ := strings.Cut(formats, ",")
	return cmp.Or(strings.TrimSpace(first), "webp")
}

// generateAssetURL creates the URL for serving a specific variant of an asset. The URL
// format is: {servePath}/{artefactID}?v={profileName}, so the asset server can look up
// the artefact and serve the correct variant.
//
// Takes variant (*annotator_dto.StaticAssetDependency) which specifies the asset variant
// to create a URL for.
// Takes pathsConfig (AnnotatorPathsConfig) which provides the asset serving path.
//
// Returns string which is the complete URL for serving the asset variant.
func generateAssetURL(variant *annotator_dto.StaticAssetDependency, pathsConfig AnnotatorPathsConfig) string {
	assetServePath := cmp.Or(pathsConfig.ArtefactServePath, "/_piko/assets")

	return fmt.Sprintf("%s/%s?v=%s", assetServePath, variant.SourcePath, generateVariantKey(variant))
}
