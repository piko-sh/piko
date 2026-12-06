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

// DeclarationPosition is a 1-based line and byte column in a virtual Go file.
type DeclarationPosition struct {
	// Line is the 1-based line.
	Line int

	// Column is the 1-based byte column.
	Column int
}

// DeclarationSourceMap maps the position of a name a printed virtual Go file declares to
// the position of the same declaration in the component's script, relative to the
// script's first line. The printer lays the virtual file out afresh, so its lines and
// columns differ from the script's.
type DeclarationSourceMap map[DeclarationPosition]DeclarationPosition

// DeclarationMoves maps the position type introspection recorded for a declared name in
// one virtual Go file to where that name is declared now. A declaration that did not move
// has no entry.
//
// The key is the introspected position, which identifies the declaration uniquely, so a
// name declared twice, or declared as a method and a field, keeps one entry per
// declaration.
type DeclarationMoves map[DeclarationPosition]DeclarationPosition

// Relocate returns where a declaration introspection recorded at a position is declared
// now.
//
// Takes line (int) which is the recorded 1-based line.
// Takes column (int) which is the recorded 1-based column.
//
// Returns currentLine (int) which is the current line.
// Returns currentColumn (int) which is the current column. Both are unchanged when the
// declaration did not move.
func (m DeclarationMoves) Relocate(line, column int) (currentLine, currentColumn int) {
	current, moved := m[DeclarationPosition{Line: line, Column: column}]
	if !moved {
		return line, column
	}
	return current.Line, current.Column
}

// RelocateDeclaration returns where a declaration that introspection recorded in a
// virtual Go file is declared now, after the body-only edits this module absorbed.
//
// Takes virtualPath (string) which is the declaring file as introspection recorded it.
// Takes line (int) which is the recorded 1-based line.
// Takes column (int) which is the recorded 1-based column.
//
// Returns currentLine (int) which is the current line.
// Returns currentColumn (int) which is the current column. Both are unchanged for a nil
// module, another file or a declaration that did not move.
func (vm *VirtualModule) RelocateDeclaration(virtualPath string, line, column int) (currentLine, currentColumn int) {
	if vm == nil {
		return line, column
	}
	return vm.DeclarationMoves[virtualPath].Relocate(line, column)
}

// SourcePosition maps a position in the component's virtual Go file to its .pk file.
//
// A declared name maps exactly through the declaration source map. Any other position
// keeps its column and is offset by the script's start line.
//
// Takes line (int) which is the 1-based line in the virtual file.
// Takes column (int) which is the 1-based column in the virtual file.
//
// Returns sourceLine (int) which is the 1-based line in the .pk file.
// Returns sourceColumn (int) which is the 1-based column in the .pk file.
func (vc *VirtualComponent) SourcePosition(line, column int) (sourceLine, sourceColumn int) {
	scriptStart := vc.Source.Script.ScriptStartLocation
	scriptPosition, declared := vc.DeclarationSourceMap[DeclarationPosition{Line: line, Column: column}]
	if !declared {
		return int(scriptStart.Line) + line - 1, column
	}
	sourceColumn = scriptPosition.Column
	if scriptPosition.Line == 1 {
		sourceColumn += int(scriptStart.Column) - 1
	}
	return int(scriptStart.Line) + scriptPosition.Line - 1, sourceColumn
}
