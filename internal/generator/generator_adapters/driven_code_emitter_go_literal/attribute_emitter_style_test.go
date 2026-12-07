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

package driven_code_emitter_go_literal

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"piko.sh/piko/internal/ast/ast_domain"
)

func TestSelectResolveModulePathBytesHelper(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		want      string
		partCount int
		fixed     bool
	}{
		{partCount: 0, want: "", fixed: false},
		{partCount: 1, want: "", fixed: false},
		{partCount: 2, want: "ResolveModulePathBytes2Arena", fixed: true},
		{partCount: 3, want: "ResolveModulePathBytes3Arena", fixed: true},
		{partCount: 4, want: "ResolveModulePathBytes4Arena", fixed: true},
		{partCount: 5, want: "", fixed: false},
	}

	for _, testCase := range testCases {
		got, fixed := selectResolveModulePathBytesHelper(testCase.partCount)
		assert.Equalf(t, testCase.want, got, "partCount=%d", testCase.partCount)
		assert.Equalf(t, testCase.fixed, fixed, "partCount=%d", testCase.partCount)
	}
}

func TestCountTemplateLiteralParts(t *testing.T) {
	t.Parallel()

	template := &ast_domain.TemplateLiteral{Parts: []ast_domain.TemplateLiteralPart{
		{IsLiteral: true, Literal: "@/icons/"},
		{IsLiteral: false, Expression: &ast_domain.Identifier{Name: "name"}},
		{IsLiteral: true, Literal: ""},
		{IsLiteral: false, Expression: &ast_domain.Identifier{Name: "size"}},
		{IsLiteral: true, Literal: ".svg"},
	}}

	assert.Equal(t, 4, countTemplateLiteralParts(template), "empty literals are not emitted, so they are not counted")
}
