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

package lsp_domain

import (
	"cmp"
	"maps"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
)

// moduleAnalysisState stores the committed editor analysis for one Go module.
type moduleAnalysisState struct {
	// snapshot holds the module's current editor snapshot, shared with the module's
	// documents.
	snapshot *editorModuleSnapshot

	// moduleCtx is the module context of the newest commit.
	moduleCtx *ModuleContext

	// pathTokens records the newest delta token for each path written since the last full
	// commit.
	pathTokens map[string]uint64

	// generation is the build generation of the newest committed analysis.
	generation uint64

	// token is the analysis token of the newest commit.
	token uint64

	// fullToken identifies the newest full commit, which supersedes analyses started
	// earlier.
	fullToken uint64

	// changeBase records the last source-index version covered by an analysis, or zero
	// before the first.
	changeBase uint64

	// hasInitialBuild records that a full analysis has committed for the module.
	hasInitialBuild bool
}

// apply merges an analysis into the module snapshot without modifying older snapshots.
//
// An out-of-order analysis can supply paths that later deltas did not touch. It is
// discarded if a newer full commit superseded it or its type build differs from the
// current snapshot.
//
// The caller holds the workspace write lock.
//
// Takes moduleCtx (*ModuleContext) which is the analysed module.
// Takes analysis (*annotator_dto.EditorAnalysis) which is the full analysis or delta.
// Takes token (uint64) which is the analysis token.
//
// Returns *annotator_dto.EditorAnalysis which is the module's current snapshot after the
// call.
// Returns bool which is false when the analysis is nil or superseded.
func (s *moduleAnalysisState) apply(
	moduleCtx *ModuleContext,
	analysis *annotator_dto.EditorAnalysis,
	token uint64,
) (*annotator_dto.EditorAnalysis, bool) {
	base := s.snapshot.Load()
	if analysis == nil {
		return base, false
	}
	if token >= s.token {
		snapshot := applyEditorAnalysis(base, analysis)
		s.recordWrittenPaths(analysis, token)
		s.token = token
		s.moduleCtx = moduleCtx
		s.generation = snapshot.Generation
		s.snapshot.current.Store(snapshot)
		return snapshot, true
	}
	if token < s.fullToken || base == nil || !sameTypeBuild(base, analysis) {
		return base, false
	}
	snapshot := mergeOlderEditorAnalysis(base, analysis, s.pathsWrittenAfter(token))
	s.recordWrittenPaths(analysis, token)
	s.snapshot.current.Store(snapshot)
	return snapshot, true
}

// retainComponents drops unselected component trees from a copy of the snapshot.
// Diagnostics, the virtual module, reverse dependencies and type facts remain available.
//
// The caller holds the workspace write lock.
//
// Takes keep (func(path string) bool) which selects the component paths to retain.
//
// Returns *annotator_dto.EditorAnalysis which is the module's current snapshot after the
// call.
func (s *moduleAnalysisState) retainComponents(keep func(path string) bool) *annotator_dto.EditorAnalysis {
	current := s.snapshot.Load()
	if current == nil {
		return nil
	}
	dropped := false
	for path := range current.Components {
		if !keep(path) {
			dropped = true
			break
		}
	}
	if !dropped {
		return current
	}
	retained := *current
	retained.Components = make(map[string]*annotator_dto.EditorComponent)
	for path, component := range current.Components {
		if keep(path) {
			retained.Components[path] = component
		}
	}
	s.snapshot.current.Store(&retained)
	return &retained
}

// recordWrittenPaths records each component and diagnostic path a delta wrote. A full
// analysis clears path records for older deltas.
//
// Takes analysis (*annotator_dto.EditorAnalysis) which is the applied analysis.
// Takes token (uint64) which is its analysis token.
func (s *moduleAnalysisState) recordWrittenPaths(analysis *annotator_dto.EditorAnalysis, token uint64) {
	if !analysis.IsDelta {
		s.fullToken = token
		s.hasInitialBuild = true
		maps.DeleteFunc(s.pathTokens, func(_ string, pathToken uint64) bool {
			return pathToken <= token
		})
		return
	}
	if s.pathTokens == nil {
		s.pathTokens = make(map[string]uint64, len(analysis.Components)+len(analysis.DiagnosticPaths))
	}
	for path := range analysis.Components {
		s.pathTokens[path] = max(s.pathTokens[path], token)
	}
	for path := range analysis.DiagnosticPaths {
		s.pathTokens[path] = max(s.pathTokens[path], token)
	}
}

// pathsWrittenAfter returns the source paths a delta newer than token wrote.
//
// Takes token (uint64) which is the token of the analysis being merged.
//
// Returns map[string]bool which holds the paths, or nil when there are none.
func (s *moduleAnalysisState) pathsWrittenAfter(token uint64) map[string]bool {
	var paths map[string]bool
	for path, pathToken := range s.pathTokens {
		if pathToken <= token {
			continue
		}
		if paths == nil {
			paths = make(map[string]bool)
		}
		paths[path] = true
	}
	return paths
}

// mergeOlderEditorAnalysis fills paths untouched by newer deltas with the older
// analysis's components and diagnostics. The merged snapshot keeps the base's module-wide
// facts and leaves both inputs untouched.
//
// Takes base (*annotator_dto.EditorAnalysis) which is the module's current snapshot.
// Takes analysis (*annotator_dto.EditorAnalysis) which is the older full analysis or
// delta.
// Takes newerPaths (map[string]bool) which holds the paths a newer delta wrote.
//
// Returns *annotator_dto.EditorAnalysis which is the merged snapshot.
func mergeOlderEditorAnalysis(
	base, analysis *annotator_dto.EditorAnalysis,
	newerPaths map[string]bool,
) *annotator_dto.EditorAnalysis {
	var components map[string]*annotator_dto.EditorComponent
	var diagnostics *annotator_dto.DiagnosticsBySource
	if analysis.IsDelta {
		components = make(map[string]*annotator_dto.EditorComponent, len(base.Components)+len(analysis.Components))
		maps.Copy(components, base.Components)
		maps.Copy(components, analysis.Components)
		diagnostics = base.Diagnostics.Replace(analysis.DiagnosticPaths, analysis.Diagnostics)
	} else {
		components = maps.Clone(analysis.Components)
		if components == nil {
			components = make(map[string]*annotator_dto.EditorComponent, len(newerPaths))
		}
		diagnostics = analysis.Diagnostics
	}
	kept := make([]*ast_domain.Diagnostic, 0, len(newerPaths))
	for path := range newerPaths {
		if component, ok := base.Components[path]; ok {
			components[path] = component
		} else {
			delete(components, path)
		}
		kept = append(kept, base.Diagnostics.For(path)...)
	}
	if len(newerPaths) > 0 {
		diagnostics = diagnostics.Replace(newerPaths, annotator_dto.IndexDiagnostics(kept))
	}
	return &annotator_dto.EditorAnalysis{
		Types:           base.Types,
		VirtualModule:   base.VirtualModule,
		Components:      components,
		ReverseDeps:     base.ReverseDeps,
		Diagnostics:     diagnostics,
		DiagnosticPaths: nil,
		ModuleRoot:      cmp.Or(base.ModuleRoot, analysis.ModuleRoot),
		Generation:      max(analysis.Generation, base.Generation),
		IsDelta:         false,
	}
}

// sameTypeBuild checks whether an older analysis can share the snapshot's type facts. An
// analysis without its own type facts uses the snapshot's.
//
// Takes base (*annotator_dto.EditorAnalysis) which is the module's current snapshot.
// Takes analysis (*annotator_dto.EditorAnalysis) which is the older analysis.
//
// Returns bool which is true when analysis has no type facts or the build keys match.
func sameTypeBuild(base, analysis *annotator_dto.EditorAnalysis) bool {
	switch {
	case analysis.Types == nil:
		return true
	case base.Types == nil:
		return false
	default:
		return analysis.Types.TypeFactsKey() == base.Types.TypeFactsKey()
	}
}
