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

// EditorAnalysis holds an immutable full snapshot or targeted update for one module.
//
// An update includes only re-annotated components and the source paths whose diagnostics
// it replaces.
type EditorAnalysis struct {
	// Types is the handle on the type facts the analysis was produced from, or nil when no
	// type build ran.
	Types TypeFacts `json:"-"`

	// VirtualModule is the module's virtual Go structure, including its component graph and
	// action manifest.
	VirtualModule *VirtualModule

	// Components maps an absolute component source path to its annotated component.
	Components map[string]*EditorComponent

	// ReverseDeps maps a component's module-relative path to the module-relative paths of
	// the components that import it.
	ReverseDeps map[string][]string

	// Diagnostics indexes the analysis's diagnostics by source path.
	Diagnostics *DiagnosticsBySource

	// DiagnosticPaths lists the absolute paths whose diagnostics a targeted update replaces,
	// including inlined components. A full analysis leaves it nil.
	DiagnosticPaths map[string]bool

	// ModuleRoot is the absolute root of the module the analysis covers.
	ModuleRoot string

	// Generation is the coordinator's build generation the analysis was served from.
	Generation uint64

	// IsDelta is true when the analysis covers only targeted components.
	IsDelta bool
}

// EditorComponent is one annotated component of an editor analysis.
type EditorComponent struct {
	// Annotation is the component's annotation result, holding its annotated AST, its editor
	// scopes and its style blocks.
	Annotation *AnnotationResult

	// SourcePath is the component's absolute source path.
	SourcePath string

	// HashedName is the component's hashed name in the component graph.
	HashedName string
}

// Component returns the analysed component of a source path.
//
// Takes sourcePath (string) which is the component's absolute source path.
//
// Returns *EditorComponent which is the component, or nil when the analysis holds none
// for the path.
func (a *EditorAnalysis) Component(sourcePath string) *EditorComponent {
	if a == nil {
		return nil
	}
	return a.Components[sourcePath]
}

// ModuleComponentCount returns the number of components in the analysed module, whether
// or not the analysis kept their annotated trees.
//
// Returns int which counts the virtual module's components, or the analysis's components
// when it has no virtual module.
func (a *EditorAnalysis) ModuleComponentCount() int {
	if a == nil {
		return 0
	}
	if a.VirtualModule != nil && a.VirtualModule.ComponentsByHash != nil {
		return len(a.VirtualModule.ComponentsByHash)
	}
	return len(a.Components)
}
