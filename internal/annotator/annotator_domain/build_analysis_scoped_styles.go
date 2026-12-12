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
	"context"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
)

// scopedStyleKey identifies one style block of one component by the component's hashed
// name, which is also its scope ID, and the block's index, so a partial expanded into
// many pages and annotated on its own is scoped once per run.
type scopedStyleKey struct {
	// hashedName is the component's hashed name and scope ID.
	hashedName string

	// blockIndex is the block's index among the component's style blocks.
	blockIndex int
}

// scopedStyleResult is one style block scoped to its component.
type scopedStyleResult struct {
	// err is the scoping error, if any.
	err error

	// css is the scoped CSS.
	css string

	// diagnostics holds the shared scoping diagnostics. Callers clone them before use.
	diagnostics []*ast_domain.Diagnostic

	// importedPaths lists the stylesheets the block pulled in via @import.
	importedPaths []string

	// selectorFilter conservatively describes which elements in the scope can match a
	// surviving scoped rule from this block.
	selectorFilter annotator_dto.ScopeSelectorFilter

	// styledScopeApplied is true when at least one surviving CSS rule targets the scope.
	styledScopeApplied bool
}

// scopedStyleRequest describes one style block to scope.
type scopedStyleRequest struct {
	// processor scopes the CSS.
	processor *CSSProcessor

	// reader reads imported stylesheets.
	reader FSReaderPort

	// component owns the style block. Its template is only read.
	component *annotator_dto.ParsedComponent

	// hashedName is the component's hashed name and scope ID.
	hashedName string

	// content is the block's CSS.
	content string

	// startLocation is where the block's content starts in the component's source.
	startLocation ast_domain.Location

	// blockIndex is the block's index among the component's style blocks.
	blockIndex int
}

// scopedStyle scopes a style block to its component once per run.
//
// Shared scoping continues if its first caller cancels. A nil receiver scopes the block
// directly under the caller's context.
//
// Takes request (scopedStyleRequest) which describes the block.
//
// Returns scopedStyleResult which holds the CSS, imports, diagnostics and any error.
// Memoised results share their slices.
func (a *buildAnalysisContext) scopedStyle(ctx context.Context, request scopedStyleRequest) scopedStyleResult {
	if a == nil {
		return scopeStyleBlock(ctx, request)
	}
	key := scopedStyleKey{hashedName: request.hashedName, blockIndex: request.blockIndex}
	result, computed, err := a.scopedStyles.get(ctx, key, func() scopedStyleResult {
		return scopeStyleBlock(context.WithoutCancel(ctx), request)
	})
	if computed {
		a.scopedStyleComputations.Add(1)
	}
	if err != nil {
		return scopedStyleResult{
			err:                err,
			css:                "",
			diagnostics:        nil,
			importedPaths:      nil,
			selectorFilter:     annotator_dto.ScopeSelectorFilter{},
			styledScopeApplied: false,
		}
	}
	return result
}

// scopeStyleBlock scopes one style block, recording the stylesheets it imports.
//
// Scoping reads only the template's root elements, so callers can pass a shared template.
//
// Takes request (scopedStyleRequest) which describes the block.
//
// Returns scopedStyleResult which holds the scoped CSS, diagnostics and imports.
func scopeStyleBlock(ctx context.Context, request scopedStyleRequest) scopedStyleResult {
	recorder := newRecordingFSReader(request.reader)
	css := request.content
	summary, diagnostics, err := request.processor.processAndScopeWithFilter(ctx, &processAndScopeParams{
		template:      request.component.Template,
		cssBlock:      &css,
		scopeID:       request.hashedName,
		sourcePath:    request.component.SourcePath,
		startLocation: request.startLocation,
		fsReader:      recorder,
	})
	return scopedStyleResult{
		err:                err,
		css:                css,
		diagnostics:        diagnostics,
		importedPaths:      recorder.recordedPaths(),
		selectorFilter:     summary.selectorFilter,
		styledScopeApplied: summary.styledScopeApplied,
	}
}

// cloneDiagnostics copies each diagnostic so a caller may change its copies.
//
// Takes diagnostics ([]*ast_domain.Diagnostic) which are the shared diagnostics.
//
// Returns []*ast_domain.Diagnostic which holds the copies, or nil when there are none.
func cloneDiagnostics(diagnostics []*ast_domain.Diagnostic) []*ast_domain.Diagnostic {
	if len(diagnostics) == 0 {
		return nil
	}
	clones := make([]*ast_domain.Diagnostic, len(diagnostics))
	for i, diagnostic := range diagnostics {
		clones[i] = diagnostic.Clone()
	}
	return clones
}
