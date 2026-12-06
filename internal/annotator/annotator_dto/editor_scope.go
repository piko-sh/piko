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
	"piko.sh/piko/internal/symboltable"
)

// EditorScope describes the symbols, Go package and file used to resolve expressions at a
// template node.
type EditorScope struct {
	// Symbols is the symbol table in scope at the node.
	Symbols *symboltable.Table

	// CurrentGoFullPackagePath is the import path of the Go package the node resolves in.
	CurrentGoFullPackagePath string

	// CurrentGoSourcePath is the virtual Go file the node resolves in.
	CurrentGoSourcePath string
}

// EditorScopeFrameKey identifies a component scope and, for a partial, its invocation.
type EditorScopeFrameKey struct {
	// Component is the hashed name of the component.
	Component string

	// InvocationKey is the partial invocation's key, or empty for a component's own root
	// context.
	InvocationKey string
}

// EditorScopeFrames holds what an annotated component's editor scopes are computed from.
//
// It keeps the symbols each package context of the tree defines (the component's own
// context, each partial invocation and each component whose slotted content the tree
// holds), keyed by explicit identity. Loop variables and the nesting of contexts come
// from the annotated tree itself, so nothing here refers to a template node.
//
// Frames are written while the component is annotated and read-only afterwards.
type EditorScopeFrames struct {
	// frames maps each context to its scope. Each scope's symbol table holds only the
	// symbols the context defines and has no parent.
	frames map[EditorScopeFrameKey]*EditorScope

	// root identifies the component's own context, where the tree starts.
	root EditorScopeFrameKey
}

// NewEditorScopeFrames creates the frames of a component whose own context is root.
//
// Takes root (EditorScopeFrameKey) which identifies the component's own context.
// Takes scope (*EditorScope) which is that context's scope.
//
// Returns *EditorScopeFrames which holds the root frame.
func NewEditorScopeFrames(root EditorScopeFrameKey, scope *EditorScope) *EditorScopeFrames {
	return &EditorScopeFrames{
		frames: map[EditorScopeFrameKey]*EditorScope{root: scope},
		root:   root,
	}
}

// Record keeps the scope of a context. The first scope recorded for a key stands, since
// every occurrence of one context defines the same symbols.
//
// Takes key (EditorScopeFrameKey) which identifies the context.
// Takes scope (*EditorScope) which is the context's scope.
func (f *EditorScopeFrames) Record(key EditorScopeFrameKey, scope *EditorScope) {
	if _, recorded := f.frames[key]; recorded {
		return
	}
	f.frames[key] = scope
}

// Root returns the scope of the component's own context.
//
// Returns *EditorScope which is the root frame's scope.
func (f *EditorScopeFrames) Root() *EditorScope {
	return f.frames[f.root]
}

// Frame returns the scope recorded for a context.
//
// Takes key (EditorScopeFrameKey) which identifies the context.
//
// Returns *EditorScope which is the context's scope.
// Returns bool which is false when no scope was recorded for the key.
func (f *EditorScopeFrames) Frame(key EditorScopeFrameKey) (*EditorScope, bool) {
	scope, ok := f.frames[key]
	return scope, ok
}

// Len returns the number of recorded frames.
//
// Returns int which counts the frames.
func (f *EditorScopeFrames) Len() int {
	return len(f.frames)
}
