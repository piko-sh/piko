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

package analysis

import (
	goast "go/ast"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/midend/midend_dto"
)

func TestIsBoolResolvedTypeAndObjectMapValueTypeName(t *testing.T) {
	t.Parallel()

	assert.False(t, isBoolResolvedType(nil))
	assert.True(t, isBoolResolvedType(&ast_domain.ResolvedTypeInfo{CanonicalTypeString: "bool"}))
	assert.False(t, isBoolResolvedType(&ast_domain.ResolvedTypeInfo{CanonicalTypeString: "string"}))
	assert.True(t, isBoolResolvedType(&ast_domain.ResolvedTypeInfo{TypeExpression: goast.NewIdent("bool")}))
	assert.False(t, isBoolResolvedType(&ast_domain.ResolvedTypeInfo{TypeExpression: goast.NewIdent("int")}))
	assert.False(t, isBoolResolvedType(&ast_domain.ResolvedTypeInfo{TypeExpression: &goast.StarExpr{X: goast.NewIdent("bool")}}))

	valueType, ok := ObjectMapValueTypeName(&ast_domain.ResolvedTypeInfo{CanonicalTypeString: "map[string]bool"})
	require.True(t, ok)
	assert.Equal(t, "bool", valueType)

	valueType, ok = ObjectMapValueTypeName(&ast_domain.ResolvedTypeInfo{
		TypeExpression: &goast.MapType{Key: goast.NewIdent("string"), Value: goast.NewIdent("string")},
	})
	require.True(t, ok)
	assert.Equal(t, "string", valueType)

	_, ok = ObjectMapValueTypeName(&ast_domain.ResolvedTypeInfo{
		TypeExpression: &goast.MapType{Key: goast.NewIdent("int"), Value: goast.NewIdent("bool")},
	})
	assert.False(t, ok)

	_, ok = ObjectMapValueTypeName(&ast_domain.ResolvedTypeInfo{CanonicalTypeString: "*map[string]bool"})
	assert.False(t, ok)
}

func TestAnnotationFromExpressionAndWrittenHelpers(t *testing.T) {
	t.Parallel()

	annotation := &ast_domain.GoGeneratorAnnotation{Stringability: 7}
	assert.Nil(t, AnnotationFromExpression(nil))
	assert.Same(t, annotation, AnnotationFromExpression(&ast_domain.BinaryExpression{GoAnnotations: annotation}))
	assert.Same(t, annotation, AnnotationFromExpression(&ast_domain.StringLiteral{GoAnnotations: annotation}))
	assert.Same(t, annotation, AnnotationFromExpression(&ast_domain.Identifier{GoAnnotations: annotation}))
	assert.Same(t, annotation, AnnotationFromExpression(&ast_domain.ObjectLiteral{GoAnnotations: annotation}))

	node := ast_domain.NewElementNode("div", nil, nil)
	dynamicExpression := &ast_domain.Identifier{Name: "cls"}
	node.SetDirective(ast_domain.DirectiveClass, &ast_domain.Directive{
		Type:       ast_domain.DirectiveClass,
		Expression: midend_dto.NewStaticMerge("card", dynamicExpression),
	})
	staticClass, dynamicClass := WrittenClass(node)
	assert.Equal(t, "card", staticClass)
	require.NotNil(t, dynamicClass)
	assert.Same(t, dynamicExpression, *dynamicClass)

	showOnly := ast_domain.NewElementNode("div", nil, nil)
	showOnly.SetDirective(ast_domain.DirectiveStyle, &ast_domain.Directive{
		Type:       ast_domain.DirectiveStyle,
		Expression: midend_dto.NewStaticMerge("color: red", nil),
	})
	staticStyle, dynamicStyle := WrittenStyle(showOnly)
	assert.Equal(t, "color: red", staticStyle)
	assert.Nil(t, dynamicStyle)
}

func TestAnnotationFromExpressionAllTypes(t *testing.T) {
	t.Parallel()

	annotation := &ast_domain.GoGeneratorAnnotation{IsStatic: true}
	expressions := []ast_domain.Expression{
		&ast_domain.MemberExpression{GoAnnotations: annotation},
		&ast_domain.IndexExpression{GoAnnotations: annotation},
		&ast_domain.UnaryExpression{GoAnnotations: annotation},
		&ast_domain.CallExpression{GoAnnotations: annotation},
		&ast_domain.TernaryExpression{GoAnnotations: annotation},
		&ast_domain.IntegerLiteral{GoAnnotations: annotation},
		&ast_domain.FloatLiteral{GoAnnotations: annotation},
		&ast_domain.BooleanLiteral{GoAnnotations: annotation},
		&ast_domain.NilLiteral{GoAnnotations: annotation},
		&ast_domain.DecimalLiteral{GoAnnotations: annotation},
		&ast_domain.BigIntLiteral{GoAnnotations: annotation},
		&ast_domain.DateTimeLiteral{GoAnnotations: annotation},
		&ast_domain.DateLiteral{GoAnnotations: annotation},
		&ast_domain.TimeLiteral{GoAnnotations: annotation},
		&ast_domain.DurationLiteral{GoAnnotations: annotation},
		&ast_domain.RuneLiteral{GoAnnotations: annotation},
		&ast_domain.TemplateLiteral{GoAnnotations: annotation},
		&ast_domain.ArrayLiteral{GoAnnotations: annotation},
	}
	for _, expression := range expressions {
		assert.Same(t, annotation, AnnotationFromExpression(expression))
	}
}

func TestSrcsetDescriptorAndValueHelpers(t *testing.T) {
	t.Parallel()

	variants := []ast_domain.ResponsiveVariantMetadata{
		{URL: "/a.webp", Width: 320, Density: "1x"},
		{URL: "/b.webp", Width: 640, Density: "2x"},
	}
	assert.True(t, shouldUseWidthDescriptors(variants))
	assert.Equal(t, "/a.webp 320w, /b.webp 640w", buildSrcsetValue(variants, true))
	assert.Equal(t, "/a.webp 1x, /b.webp 2x", buildSrcsetValue(variants, false))
	assert.Empty(t, buildSrcsetValue(nil, true))
	assert.False(t, shouldUseWidthDescriptors([]ast_domain.ResponsiveVariantMetadata{{URL: "/a.webp", Density: "1x"}}))
}

func TestDeclaresCachePolicy(t *testing.T) {
	t.Parallel()

	assert.False(t, DeclaresCachePolicy(nil))
	assert.False(t, DeclaresCachePolicy(&annotator_dto.VirtualComponent{}))
	assert.False(t, DeclaresCachePolicy(&annotator_dto.VirtualComponent{
		Source: &annotator_dto.ParsedComponent{Script: &annotator_dto.ParsedScript{HasCachePolicy: false}},
	}))
	assert.True(t, DeclaresCachePolicy(&annotator_dto.VirtualComponent{
		Source: &annotator_dto.ParsedComponent{Script: &annotator_dto.ParsedScript{HasCachePolicy: true}},
	}))
}
