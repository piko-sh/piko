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
	"path/filepath"

	"piko.sh/piko/internal/annotator/annotator_dto"
)

// EditorAnalysisScope names the module and the build an editor analysis is assembled for.
type EditorAnalysisScope struct {
	// ModuleRoot is the absolute root of the analysed module.
	ModuleRoot string

	// Generation is the build generation that served the result.
	Generation uint64

	// IsDelta is true when the result re-annotated only targeted components.
	IsDelta bool
}

// AssembleEditorAnalysis builds a full editor snapshot or a targeted update.
//
// Components with retained trees are indexed by their graph source paths. Released
// components still contribute diagnostics and facts. Targeted updates identify
// diagnostics from re-annotated components and their inlined dependencies.
//
// Takes result (*annotator_dto.ProjectAnnotationResult) which is the editor build's
// result, or nil.
// Takes scope (EditorAnalysisScope) which names the module and generation.
//
// Returns *annotator_dto.EditorAnalysis which is the assembled analysis, or nil for a nil
// result.
func AssembleEditorAnalysis(result *annotator_dto.ProjectAnnotationResult, scope EditorAnalysisScope) *annotator_dto.EditorAnalysis {
	if result == nil {
		return nil
	}
	var graph *annotator_dto.ComponentGraph
	if result.VirtualModule != nil {
		graph = result.VirtualModule.Graph
	}
	analysis := &annotator_dto.EditorAnalysis{
		Types:           result.Types,
		VirtualModule:   result.VirtualModule,
		Components:      editorComponents(result, graph),
		ReverseDeps:     nil,
		Diagnostics:     annotator_dto.IndexDiagnostics(result.AllDiagnostics),
		DiagnosticPaths: nil,
		ModuleRoot:      scope.ModuleRoot,
		Generation:      scope.Generation,
		IsDelta:         scope.IsDelta,
	}
	if graph != nil {
		analysis.ReverseDeps = annotator_dto.BuildReverseDependencyMapFromGraph(graph, scope.ModuleRoot)
	}
	if scope.IsDelta {
		analysis.DiagnosticPaths = rederivedDiagnosticPaths(result, graph, analysis.ReverseDeps, scope.ModuleRoot)
	}
	return analysis
}

// editorComponents lists a result's annotated components by source path, leaving out
// those whose tree the run released.
//
// Takes result (*annotator_dto.ProjectAnnotationResult) which holds the annotations.
// Takes graph (*annotator_dto.ComponentGraph) which maps hashed names to paths, or nil.
//
// Returns map[string]*annotator_dto.EditorComponent which holds one entry per annotated
// component the graph maps to a path.
func editorComponents(
	result *annotator_dto.ProjectAnnotationResult,
	graph *annotator_dto.ComponentGraph,
) map[string]*annotator_dto.EditorComponent {
	components := make(map[string]*annotator_dto.EditorComponent, len(result.ComponentResults))
	if graph == nil {
		return components
	}
	for hashedName, annotation := range result.ComponentResults {
		sourcePath, ok := graph.HashedNameToPath[hashedName]
		if !ok || annotation == nil || annotation.TreeReleased || graph.PathToHashedName[sourcePath] != hashedName {
			continue
		}
		components[sourcePath] = &annotator_dto.EditorComponent{
			Annotation: annotation,
			SourcePath: sourcePath,
			HashedName: hashedName,
		}
	}
	return components
}

// rederivedDiagnosticPaths lists the re-annotated components and their transitive imports
// whose diagnostics the update replaces.
//
// Takes result (*annotator_dto.ProjectAnnotationResult) which holds the re-annotated
// components.
// Takes graph (*annotator_dto.ComponentGraph) which lists every component, or nil.
// Takes reverseDeps (map[string][]string) which maps a module-relative path to its
// importers.
// Takes moduleRoot (string) which is the base for module-relative source paths.
//
// Returns map[string]bool which contains the absolute source paths, or is empty if graph
// is nil.
func rederivedDiagnosticPaths(
	result *annotator_dto.ProjectAnnotationResult,
	graph *annotator_dto.ComponentGraph,
	reverseDeps map[string][]string,
	moduleRoot string,
) map[string]bool {
	paths := make(map[string]bool, len(result.ComponentResults))
	if graph == nil {
		return paths
	}
	sources := make([]string, 0, len(result.ComponentResults))
	for hashedName := range result.ComponentResults {
		if sourcePath, ok := graph.HashedNameToPath[hashedName]; ok {
			paths[sourcePath] = true
			sources = append(sources, moduleRelativePath(moduleRoot, sourcePath))
		}
	}
	reached := transitiveImports(reverseDeps, sources)
	for _, component := range graph.Components {
		if component != nil && reached[moduleRelativePath(moduleRoot, component.SourcePath)] {
			paths[component.SourcePath] = true
		}
	}
	return paths
}

// transitiveImports finds every path reachable through imports from the source paths.
//
// Takes reverseDeps (map[string][]string) which maps a module-relative path to its
// importers.
// Takes sources ([]string) which are the module-relative paths to start from.
//
// Returns map[string]bool which holds the sources and every path they reach.
func transitiveImports(reverseDeps map[string][]string, sources []string) map[string]bool {
	imports := make(map[string][]string, len(reverseDeps))
	for imported, importers := range reverseDeps {
		for _, importer := range importers {
			imports[importer] = append(imports[importer], imported)
		}
	}
	reached := make(map[string]bool, len(sources))
	queue := make([]string, 0, len(sources))
	for _, source := range sources {
		if !reached[source] {
			reached[source] = true
			queue = append(queue, source)
		}
	}
	for len(queue) > 0 {
		current := queue[0]
		queue = queue[1:]
		for _, imported := range imports[current] {
			if !reached[imported] {
				reached[imported] = true
				queue = append(queue, imported)
			}
		}
	}
	return reached
}

// moduleRelativePath converts an absolute source path to a slash-separated path relative
// to the module root.
//
// Takes moduleRoot (string) which is the module root.
// Takes sourcePath (string) which is the absolute path.
//
// Returns string which is the relative path, or the slashed source path when it cannot be
// made relative or lies outside the root.
func moduleRelativePath(moduleRoot, sourcePath string) string {
	relative, err := filepath.Rel(moduleRoot, sourcePath)
	if err != nil || !filepath.IsLocal(relative) {
		return filepath.ToSlash(sourcePath)
	}
	return filepath.ToSlash(relative)
}
