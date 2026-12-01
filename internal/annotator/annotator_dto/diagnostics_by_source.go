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
	"maps"
	"slices"

	"piko.sh/piko/internal/ast/ast_domain"
)

// DiagnosticsBySource indexes diagnostics by their source path. Replace returns a new
// index.
type DiagnosticsBySource struct {
	// byPath holds diagnostics by their source path.
	byPath map[string][]*ast_domain.Diagnostic

	// unsourced holds diagnostics without a source path.
	unsourced []*ast_domain.Diagnostic
}

// IndexDiagnostics builds the index of a list of diagnostics.
//
// Takes diagnostics ([]*ast_domain.Diagnostic) which is the list, kept in its order per
// path.
//
// Returns *DiagnosticsBySource which is the index.
func IndexDiagnostics(diagnostics []*ast_domain.Diagnostic) *DiagnosticsBySource {
	index := &DiagnosticsBySource{byPath: make(map[string][]*ast_domain.Diagnostic), unsourced: nil}
	for _, diagnostic := range diagnostics {
		if diagnostic == nil {
			continue
		}
		if diagnostic.SourcePath == "" {
			index.unsourced = append(index.unsourced, diagnostic)
			continue
		}
		index.byPath[diagnostic.SourcePath] = append(index.byPath[diagnostic.SourcePath], diagnostic)
	}
	return index
}

// For returns the diagnostics of one source path.
//
// Takes path (string) which is the source path.
//
// Returns []*ast_domain.Diagnostic which must be treated as read-only.
func (d *DiagnosticsBySource) For(path string) []*ast_domain.Diagnostic {
	if d == nil {
		return nil
	}
	return d.byPath[path]
}

// Unsourced returns the diagnostics without a source path.
//
// Returns []*ast_domain.Diagnostic which must be treated as read-only.
func (d *DiagnosticsBySource) Unsourced() []*ast_domain.Diagnostic {
	if d == nil {
		return nil
	}
	return d.unsourced
}

// Replace returns an index in which the given paths take their diagnostics from fresh and
// every other path keeps its own.
//
// Takes paths (map[string]bool) which lists the source paths that were re-derived.
// Takes fresh (*DiagnosticsBySource) which holds the re-derived diagnostics.
//
// Returns *DiagnosticsBySource which is a new index. Neither input is modified.
func (d *DiagnosticsBySource) Replace(paths map[string]bool, fresh *DiagnosticsBySource) *DiagnosticsBySource {
	merged := &DiagnosticsBySource{byPath: make(map[string][]*ast_domain.Diagnostic), unsourced: nil}
	if d != nil {
		maps.Copy(merged.byPath, d.byPath)
		merged.unsourced = d.unsourced
	}
	for path := range paths {
		delete(merged.byPath, path)
	}
	if fresh != nil {
		for path, diagnostics := range fresh.byPath {
			merged.byPath[path] = append(merged.byPath[path], diagnostics...)
		}
		merged.unsourced = append(slices.Clip(merged.unsourced), fresh.unsourced...)
	}
	return merged
}
