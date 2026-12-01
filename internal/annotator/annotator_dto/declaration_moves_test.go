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
	"testing"

	"github.com/stretchr/testify/assert"

	"piko.sh/piko/internal/ast/ast_domain"
)

func TestVirtualComponent_SourcePosition(t *testing.T) {
	t.Parallel()

	component := &VirtualComponent{
		Source: &ParsedComponent{Script: &ParsedScript{ScriptStartLocation: ast_domain.Location{Line: 21, Column: 33}}},
		DeclarationSourceMap: DeclarationSourceMap{
			{Line: 9, Column: 2}:  {Line: 10, Column: 5},
			{Line: 3, Column: 6}:  {Line: 1, Column: 15},
			{Line: 12, Column: 6}: {Line: 14, Column: 6},
		},
	}
	testCases := []struct {
		name                 string
		line, column         int
		wantLine, wantColumn int
	}{
		{name: "a declared name maps to its script line and column", line: 9, column: 2, wantLine: 30, wantColumn: 5},
		{name: "a name on the script's first line starts after the opening tag", line: 3, column: 6, wantLine: 21, wantColumn: 47},
		{name: "a position that declares nothing is offset by the script start", line: 5, column: 3, wantLine: 25, wantColumn: 3},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			line, column := component.SourcePosition(testCase.line, testCase.column)
			assert.Equal(t, testCase.wantLine, line)
			assert.Equal(t, testCase.wantColumn, column)
		})
	}
}

func TestVirtualModule_RelocateDeclaration(t *testing.T) {
	t.Parallel()

	module := &VirtualModule{DeclarationMoves: map[string]DeclarationMoves{
		"card.go": {{Line: 14, Column: 6}: {Line: 18, Column: 6}},
	}}
	testCases := []struct {
		module               *VirtualModule
		name, path           string
		wantLine, wantColumn int
	}{
		{name: "a moved declaration is found where it is now", module: module, path: "card.go", wantLine: 18, wantColumn: 6},
		{name: "another file keeps the position", module: module, path: "page.go", wantLine: 14, wantColumn: 6},
		{name: "a module without moves keeps the position", path: "card.go", wantLine: 14, wantColumn: 6},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			line, column := testCase.module.RelocateDeclaration(testCase.path, 14, 6)
			assert.Equal(t, testCase.wantLine, line)
			assert.Equal(t, testCase.wantColumn, column)
		})
	}
}
