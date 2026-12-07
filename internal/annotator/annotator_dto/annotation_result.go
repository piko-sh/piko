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

package annotator_dto

import (
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/pagecontract/pagecontract_dto"
	"piko.sh/piko/internal/sfcparser"
)

// AnnotationResult holds the output of template annotation, including the annotated AST,
// extracted styles, asset references, and analysis metadata used by the LSP for
// context-aware intelligence features.
type AnnotationResult struct {
	// EditorScopes holds scope frames for a retained editor tree and is nil otherwise.
	EditorScopes *EditorScopeFrames

	// EntryPointStyleBlocks contains the style blocks from the entry point component being
	// analysed (the file being edited), with their original position information for LSP
	// colour picker ranges.
	//
	// Only populated for the entry point component, not for imported partials.
	EntryPointStyleBlocks []sfcparser.Style

	// AnnotatedAST is the parsed template with type and code generation annotations applied.
	// It is nil when TreeReleased is set.
	AnnotatedAST *ast_domain.TemplateAST

	// ModalFacts records modal declarations and selectors when page annotation finishes and
	// is nil for other components.
	ModalFacts *PageModalFacts

	// SrcsetVariants maps image source paths to the variants referenced by the template, or
	// is nil when none are referenced.
	SrcsetVariants map[string][]string

	// VirtualModule holds the complete Go module structure. It provides access to the
	// component graph and hash mappings needed for dependency lookups.
	VirtualModule *VirtualModule

	// StyleBlock is the combined CSS content from the component tree.
	StyleBlock string

	// ClientScript contains the client-side JavaScript/TypeScript code extracted from the PK
	// file's <script> block (without type="application/go"), transpiled and served
	// separately for client-side interactivity.
	//
	// Empty if no client script block is present.
	ClientScript string

	// ClientScriptFacts records which components behind the annotated template have a client
	// script, for event handler emission.
	ClientScriptFacts ClientScriptFacts

	// AssetRefs holds the asset references found in the template.
	AssetRefs []pagecontract_dto.AssetRef

	// CustomTags lists the names of custom tags that this component may use.
	CustomTags []string

	// UniqueInvocations holds the partial invocations found during template expansion.
	UniqueInvocations []*PartialInvocation

	// AssetDependencies lists the static assets that this component needs.
	AssetDependencies []*StaticAssetDependency

	// SitemapImageURLs lists the root-relative serve URLs of images this component opted
	// into its image sitemap via the `sitemap` marker attribute.
	SitemapImageURLs []string

	// ImportedStylePaths lists the absolute paths of external stylesheet files this
	// component pulled in via CSS @import during expansion. The interpreted-mode build
	// watches these files and folds their contents into the build input hash, so editing an
	// imported stylesheet triggers a rebuild even though the .pk source itself is unchanged.
	ImportedStylePaths []string

	// CheckedAssets lists the static asset files whose existence the annotation checked, in
	// the order checked, so a cached result can be verified against the files.
	CheckedAssets []AssetCheck

	// ScopedCSSSummary records which component scopes actually received scoped CSS rules.
	ScopedCSSSummary ScopedCSSSummary

	// Identity identifies the annotation that produced this result, including copies made
	// after tree release. Zero denotes a result annotated outside this process.
	Identity uint64

	// UsesCaptcha indicates the template contains a piko:captcha element and needs captcha
	// provider scripts loaded at runtime.
	UsesCaptcha bool

	// SitemapNoindex indicates the template carries a p-noindex attribute. As well as
	// keeping the page out of the sitemap, the generated code defaults the page's robots
	// rule to "noindex" so the rendered response carries the directive a crawler acts on.
	SitemapNoindex bool

	// TreeReleased is true when the annotation run released the annotated tree and the
	// editor scope frames once the component's events were delivered, because the request's
	// tree retention did not keep them. The result keeps every other fact.
	TreeReleased bool
}
