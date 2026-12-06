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
	"maps"
	"slices"

	"piko.sh/piko/internal/annotator/annotator_dto"
)

// moduleStateLocked returns a module's analysis state, creating it on first use.
//
// The caller holds the workspace write lock.
//
// Takes moduleRoot (string) which identifies the module.
//
// Returns *moduleAnalysisState which is the module's state.
func (w *workspace) moduleStateLocked(moduleRoot string) *moduleAnalysisState {
	if w.modules == nil {
		w.modules = make(map[string]*moduleAnalysisState)
	}
	state, ok := w.modules[moduleRoot]
	if !ok {
		state = &moduleAnalysisState{
			snapshot:        newEditorModuleSnapshot(nil),
			moduleCtx:       nil,
			pathTokens:      nil,
			generation:      0,
			token:           0,
			fullToken:       0,
			changeBase:      0,
			hasInitialBuild: false,
		}
		w.modules[moduleRoot] = state
	}
	return state
}

// hasModuleBaseResult reports whether a module has a full analysis to apply targeted
// deltas to.
//
// Takes moduleRoot (string) which identifies the module.
//
// Returns bool which is true after the module's first full analysis.
//
// Concurrency: Safe for concurrent use. Takes a read lock.
func (w *workspace) hasModuleBaseResult(moduleRoot string) bool {
	w.mu.RLock()
	defer w.mu.RUnlock()
	state, ok := w.modules[moduleRoot]
	return ok && state.hasInitialBuild && state.snapshot.Load() != nil
}

// moduleReverseDependencies returns a module's reverse dependency map.
//
// Takes moduleRoot (string) which identifies the module.
//
// Returns map[string][]string which is read-only and nil when the module has no state.
//
// Concurrency: Safe for concurrent use. Takes a read lock.
func (w *workspace) moduleReverseDependencies(moduleRoot string) map[string][]string {
	w.mu.RLock()
	defer w.mu.RUnlock()
	if state, ok := w.modules[moduleRoot]; ok {
		if snapshot := state.snapshot.Load(); snapshot != nil {
			return snapshot.ReverseDeps
		}
	}
	return nil
}

// moduleTypeFacts returns the type facts of each module's current snapshot, in module
// root order.
//
// Returns []annotator_dto.TypeFacts which omits modules without facts.
//
// Concurrency: Safe for concurrent use. Takes a read lock.
func (w *workspace) moduleTypeFacts() []annotator_dto.TypeFacts {
	w.mu.RLock()
	defer w.mu.RUnlock()
	roots := slices.Sorted(maps.Keys(w.modules))
	facts := make([]annotator_dto.TypeFacts, 0, len(roots))
	for _, root := range roots {
		if snapshot := w.modules[root].snapshot.Load(); snapshot != nil && snapshot.Types != nil {
			facts = append(facts, snapshot.Types)
		}
	}
	return facts
}
