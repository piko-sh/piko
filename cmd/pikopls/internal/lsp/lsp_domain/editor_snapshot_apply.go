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
	"sync/atomic"

	"piko.sh/piko/internal/annotator/annotator_dto"
)

// editorModuleSnapshot shares a module's current immutable analysis among its documents.
// Commits replace the snapshot atomically.
type editorModuleSnapshot struct {
	// current is the module's latest committed snapshot.
	current atomic.Pointer[annotator_dto.EditorAnalysis]
}

// newEditorModuleSnapshot creates a module snapshot holder.
//
// Takes initial (*annotator_dto.EditorAnalysis) which is the first snapshot, or nil.
//
// Returns *editorModuleSnapshot which holds it.
func newEditorModuleSnapshot(initial *annotator_dto.EditorAnalysis) *editorModuleSnapshot {
	holder := &editorModuleSnapshot{}
	holder.current.Store(initial)
	return holder
}

// Load returns the module's current snapshot.
//
// Returns *annotator_dto.EditorAnalysis which is nil for a nil holder or before the first
// commit.
func (h *editorModuleSnapshot) Load() *annotator_dto.EditorAnalysis {
	if h == nil {
		return nil
	}
	return h.current.Load()
}

// applyEditorAnalysis returns a full analysis directly or merges a delta without
// modifying either input. A delta replaces its component paths and re-derived diagnostics
// and inherits missing module-wide facts from the base.
//
// Takes base (*annotator_dto.EditorAnalysis) which is the module's current snapshot, or
// nil.
// Takes analysis (*annotator_dto.EditorAnalysis) which is the analysis to apply.
//
// Returns *annotator_dto.EditorAnalysis which is the new snapshot.
func applyEditorAnalysis(base, analysis *annotator_dto.EditorAnalysis) *annotator_dto.EditorAnalysis {
	if base == nil || analysis == nil || !analysis.IsDelta {
		return analysis
	}
	components := maps.Clone(base.Components)
	if components == nil {
		components = make(map[string]*annotator_dto.EditorComponent, len(analysis.Components))
	}
	maps.Copy(components, analysis.Components)
	snapshot := &annotator_dto.EditorAnalysis{
		Types:           analysis.Types,
		VirtualModule:   analysis.VirtualModule,
		Components:      components,
		ReverseDeps:     analysis.ReverseDeps,
		Diagnostics:     base.Diagnostics.Replace(analysis.DiagnosticPaths, analysis.Diagnostics),
		DiagnosticPaths: nil,
		ModuleRoot:      cmp.Or(analysis.ModuleRoot, base.ModuleRoot),
		Generation:      max(analysis.Generation, base.Generation),
		IsDelta:         false,
	}
	inheritMissingFromBase(snapshot, base)
	return snapshot
}

// inheritMissingFromBase copies missing type facts, the virtual module and reverse
// dependencies from the previous snapshot.
//
// Takes snapshot (*annotator_dto.EditorAnalysis) which is the snapshot being assembled.
// Takes base (*annotator_dto.EditorAnalysis) which is the module's previous snapshot.
func inheritMissingFromBase(snapshot, base *annotator_dto.EditorAnalysis) {
	if snapshot.Types == nil {
		snapshot.Types = base.Types
	}
	if snapshot.VirtualModule == nil {
		snapshot.VirtualModule = base.VirtualModule
	}
	if snapshot.ReverseDeps == nil {
		snapshot.ReverseDeps = base.ReverseDeps
	}
}
