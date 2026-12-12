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
	goast "go/ast"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/inspector/inspector_dto"
)

func TestStreamValueText_MatchesTreeStringConversion(t *testing.T) {
	t.Parallel()

	sliceType := &ast_domain.ResolvedTypeInfo{TypeExpression: &goast.ArrayType{Elt: goast.NewIdent("string")}}
	namedType := &ast_domain.ResolvedTypeInfo{TypeExpression: &goast.SelectorExpr{X: goast.NewIdent("pkg"), Sel: goast.NewIdent("Status")}}
	pointerType := &ast_domain.ResolvedTypeInfo{TypeExpression: &goast.StarExpr{X: &goast.SelectorExpr{X: goast.NewIdent("pkg"), Sel: goast.NewIdent("Status")}}}

	testCases := []struct {
		annotation *ast_domain.GoGeneratorAnnotation
		name       string
		wantStatic bool
	}{
		{name: "slice via JSON", annotation: &ast_domain.GoGeneratorAnnotation{ResolvedType: sliceType, Stringability: int(inspector_dto.StringableViaJSON)}, wantStatic: true},
		{name: "named type via Stringer", annotation: &ast_domain.GoGeneratorAnnotation{ResolvedType: namedType, Stringability: int(inspector_dto.StringableViaStringer)}, wantStatic: true},
		{name: "named type via MarshalText", annotation: &ast_domain.GoGeneratorAnnotation{ResolvedType: namedType, Stringability: int(inspector_dto.StringableViaTextMarshaler)}, wantStatic: true},
		{name: "maths type via MustString", annotation: &ast_domain.GoGeneratorAnnotation{ResolvedType: namedType, Stringability: int(inspector_dto.StringableViaPikoFormatter)}, wantStatic: true},
		{name: "pointer to stringable", annotation: &ast_domain.GoGeneratorAnnotation{ResolvedType: pointerType, Stringability: int(inspector_dto.StringableViaStringer), IsPointerToStringable: true}, wantStatic: true},
		{name: "primitive keeps the runtime formatter", annotation: &ast_domain.GoGeneratorAnnotation{ResolvedType: namedType, Stringability: int(inspector_dto.StringablePrimitive)}, wantStatic: false},
		{name: "unknown stringability keeps the runtime formatter", annotation: &ast_domain.GoGeneratorAnnotation{ResolvedType: namedType}, wantStatic: false},
		{name: "missing annotation keeps the runtime formatter", annotation: nil, wantStatic: false},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			em := &emitter{ctx: NewEmitterContext()}
			expressions := newExpressionEmitter(em, nil, &stringConverter{})
			builder := &astBuilder{emitter: em, expressionEmitter: expressions}

			streamText, isStatic := builder.streamValueText(goast.NewIdent("value"), testCase.annotation)
			require.Equal(t, testCase.wantStatic, isStatic)
			if !isStatic {
				assert.Nil(t, streamText)
				return
			}
			treeText := expressions.valueToString(goast.NewIdent("value"), testCase.annotation)
			assert.Equal(t, renderGoExpr(t, treeText), renderGoExpr(t, streamText))
		})
	}
}
