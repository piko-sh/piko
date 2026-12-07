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

package driven_code_emitter_go_stream

import (
	goast "go/ast"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/generator/generator_dto"
	"piko.sh/piko/internal/midend/midend_dto"
)

func TestEmitStreamBody_ValueTextEmitterFormatsStringableValues(t *testing.T) {
	t.Parallel()

	stringable := &ast_domain.GoGeneratorAnnotation{Stringability: 1}
	program := &midend_dto.StreamProgram{
		Ops: []midend_dto.StreamOp{
			{Kind: midend_dto.OpWriteExpr, Format: midend_dto.ExprFormatAny, Expr: &ast_domain.Identifier{Name: "tags"}, ExprAnnotation: stringable},
			{Kind: midend_dto.OpWriteExpr, Format: midend_dto.ExprFormatAny, Expr: &ast_domain.Identifier{Name: "plain"}},
		},
	}

	var seen []*ast_domain.GoGeneratorAnnotation
	output, err := NewStreamEmitter().EmitStreamBody(t.Context(), program, withTestEmitters(&StreamEmitOptions{
		Request: generator_dto.GenerateRequest{PackageName: "page_value_text"},
		ValueTextEmitter: func(expr goast.Expr, annotation *ast_domain.GoGeneratorAnnotation) (goast.Expr, bool) {
			seen = append(seen, annotation)
			if annotation != stringable {
				return nil, false
			}
			return &goast.CallExpr{Fun: ident("treeText"), Args: []goast.Expr{expr}}, true
		},
	}))
	require.NoError(t, err)

	source := renderDeclsSource(t, output.Decls)
	assert.Contains(t, source, "AppendHTMLEscaped(")
	assert.Contains(t, source, "treeText(tags)")
	assert.Contains(t, source, "AppendValueEscaped(")
	assert.NotContains(t, source, "treeText(plain)")
	assert.Len(t, seen, 2)
}

func TestEmitStreamBody_NamedMapLoopSortsKeysAtRuntime(t *testing.T) {
	t.Parallel()

	namedMap := &ast_domain.GoGeneratorAnnotation{
		ResolvedType:   &ast_domain.ResolvedTypeInfo{TypeExpression: &goast.SelectorExpr{X: ident("pkg"), Sel: ident("Scores")}},
		CollectionKind: ast_domain.CollectionMap,
	}
	program := &midend_dto.StreamProgram{
		Ops: []midend_dto.StreamOp{
			{Kind: midend_dto.OpForBegin, MetaIndex: 0},
			{Kind: midend_dto.OpWriteExpr, Format: midend_dto.ExprFormatEscapedString, Expr: &ast_domain.Identifier{Name: "name"}},
			{Kind: midend_dto.OpForEnd},
		},
		ForMetas: []midend_dto.StreamForMeta{{
			Iterable:           &ast_domain.Identifier{Name: "scores"},
			IterableAnnotation: namedMap,
			IndexVar:           "name",
			IsMap:              true,
		}},
	}

	output, err := NewStreamEmitter().EmitStreamBody(t.Context(), program, withTestEmitters(&StreamEmitOptions{
		Request: generator_dto.GenerateRequest{PackageName: "page_named_map"},
	}))
	require.NoError(t, err)

	source := renderDeclsSource(t, output.Decls)
	assert.Contains(t, source, "SortedMapKeys(")
	assert.Contains(t, source, "range ")
}

func TestEmitStreamBody_UnsupportedEventCalleeReportsADiagnostic(t *testing.T) {
	t.Parallel()

	directive := &ast_domain.Directive{
		Type:     ast_domain.DirectiveOn,
		Modifier: "action",
		Expression: &ast_domain.CallExpression{
			Callee: &ast_domain.MemberExpression{Base: &ast_domain.Identifier{Name: "handlers"}, Property: &ast_domain.Identifier{Name: "save"}},
		},
	}
	program := &midend_dto.StreamProgram{
		Ops:       []midend_dto.StreamOp{{Kind: midend_dto.OpEventAttrDynamic, MetaIndex: 0, Name: "p-on:click"}},
		AttrMetas: []midend_dto.StreamAttrMeta{{Name: "p-on:click", EventDirective: directive}},
	}

	output, err := NewStreamEmitter().EmitStreamBody(t.Context(), program, withTestEmitters(&StreamEmitOptions{
		Request: generator_dto.GenerateRequest{PackageName: "page_event_callee"},
	}))
	require.NoError(t, err)
	require.Len(t, output.Diagnostics, 1)
	assert.Contains(t, output.Diagnostics[0].Message, "Callee for .action modifier must be a simple identifier")
}
