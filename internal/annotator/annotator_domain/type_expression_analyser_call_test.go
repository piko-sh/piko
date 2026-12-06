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
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/goastutil"
	"piko.sh/piko/internal/ast/ast_domain"
)

func TestMarkTypeInstantiation_AnnotatesEachTypeArgument(t *testing.T) {
	t.Parallel()

	key := &ast_domain.Identifier{Name: "string", GoAnnotations: &ast_domain.GoGeneratorAnnotation{BaseCodeGenVarName: new("pageData")}}
	value := &ast_domain.Identifier{Name: "int"}
	callee := &ast_domain.IndexExpression{
		Base:    &ast_domain.Identifier{Name: "Pair"},
		Index:   key,
		Indices: []ast_domain.Expression{key, value},
	}
	sourcePath := "pages/main.pk"

	typeArguments := typeArgumentExpressions(callee)
	require.Len(t, typeArguments, 2)

	markTypeInstantiation(callee, typeArguments, &sourcePath)

	require.NotNil(t, callee.GetGoAnnotation())
	assert.True(t, callee.GetGoAnnotation().IsTypeInstantiation)
	for position, expected := range []string{"string", "int"} {
		annotation := callee.Indices[position].GetGoAnnotation()
		require.NotNil(t, annotation)
		require.NotNil(t, annotation.ResolvedType)
		assert.Equal(t, expected, goastutil.ASTToTypeString(annotation.ResolvedType.TypeExpression))
		assert.Nil(t, annotation.BaseCodeGenVarName)
		assert.Equal(t, &sourcePath, annotation.OriginalSourcePath)
	}
}

func TestTypeArgumentExpressions_SingleIndex(t *testing.T) {
	t.Parallel()

	callee := &ast_domain.IndexExpression{
		Base:  &ast_domain.Identifier{Name: "Describe"},
		Index: &ast_domain.Identifier{Name: "int"},
	}

	typeArguments := typeArgumentExpressions(callee)
	require.Len(t, typeArguments, 1)
	assert.Equal(t, "int", goastutil.ASTToTypeString(typeArguments[0]))
	assert.Empty(t, typeArgumentExpressions(&ast_domain.IndexExpression{Base: &ast_domain.Identifier{Name: "Describe"}}))
}
