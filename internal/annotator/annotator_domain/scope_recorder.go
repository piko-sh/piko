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
	"piko.sh/piko/internal/annotator/annotator_dto"
)

// scopeRecorder records the symbols of each package context the semantic analysis of a
// component enters, from which the editor computes any node's scope on demand. A nil
// recorder records nothing, which is what build and development requests use.
type scopeRecorder struct {
	// frames holds the symbols of each package context the walk entered.
	frames *annotator_dto.EditorScopeFrames
}

// newScopeRecorder returns a recorder when scopes are wanted, or nil.
//
// Takes recordScopes (bool) which is true for editor requests.
//
// Returns *scopeRecorder which is nil when nothing is recorded.
func newScopeRecorder(recordScopes bool) *scopeRecorder {
	if !recordScopes {
		return nil
	}
	return &scopeRecorder{frames: nil}
}

// recordRoot records the component's own context, where the tree starts.
//
// Takes component (string) which is the component's hashed name.
// Takes analysis (*AnalysisContext) which is the populated root context.
func (r *scopeRecorder) recordRoot(component string, analysis *AnalysisContext) {
	if r == nil {
		return
	}
	r.frames = annotator_dto.NewEditorScopeFrames(annotator_dto.EditorScopeFrameKey{Component: component, InvocationKey: ""}, frameScope(analysis))
}

// recordFrame records the symbols a package context defines, once per context.
//
// Takes key (annotator_dto.EditorScopeFrameKey) which identifies the context.
// Takes analysis (*AnalysisContext) which is the freshly populated context.
func (r *scopeRecorder) recordFrame(key annotator_dto.EditorScopeFrameKey, analysis *AnalysisContext) {
	if r == nil || r.frames == nil {
		return
	}
	if _, recorded := r.frames.Frame(key); recorded {
		return
	}
	r.frames.Record(key, frameScope(analysis))
}

// finish returns the recorded frames.
//
// Returns *annotator_dto.EditorScopeFrames which is nil for a nil recorder.
func (r *scopeRecorder) finish() *annotator_dto.EditorScopeFrames {
	if r == nil {
		return nil
	}
	return r.frames
}

// frameScope copies the symbols a context defines itself, without the enclosing
// contexts', with the context's package and file.
//
// Takes analysis (*AnalysisContext) which is the populated context.
//
// Returns *annotator_dto.EditorScope which owns a parentless copy of the symbols.
func frameScope(analysis *AnalysisContext) *annotator_dto.EditorScope {
	symbols := NewSymbolTable(nil)
	symbols.DefineCurrentScopeOf(analysis.Symbols)
	return &annotator_dto.EditorScope{
		Symbols:                  symbols,
		CurrentGoFullPackagePath: analysis.CurrentGoFullPackagePath,
		CurrentGoSourcePath:      analysis.CurrentGoSourcePath,
	}
}
