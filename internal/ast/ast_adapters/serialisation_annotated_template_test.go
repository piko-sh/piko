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

package ast_adapters

import (
	goast "go/ast"
	goparser "go/parser"
	"reflect"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/ast/ast_test/annotationparity"
)

func annotatedCorpusTemplate(t *testing.T) *ast_domain.TemplateAST {
	t.Helper()
	tree, err := ast_domain.Parse(t.Context(), corruptionTestTemplate, "annotated.pk", nil)
	require.NoError(t, err)
	typeExpression, err := goparser.ParseExpr("map[string][]*Item")
	require.NoError(t, err)
	counter := 0
	tree.Walk(func(node *ast_domain.TemplateNode) bool {
		ast_domain.WalkNodeExpressions(node, func(expression ast_domain.Expression) {
			ast_domain.VisitExpression(expression, func(inner ast_domain.Expression) bool {
				counter++
				inner.SetGoAnnotation(&ast_domain.GoGeneratorAnnotation{
					ResolvedType: &ast_domain.ResolvedTypeInfo{
						TypeExpression:       typeExpression,
						PackageAlias:         "models",
						CanonicalPackagePath: "example.com/models",
					},
					BaseCodeGenVarName: new("state"),
					PartialInfo:        nestedPartialInfo(counter),
					Stringability:      counter % 3,
					IsStatic:           counter%2 == 0,
				})
				return true
			})
		})
		node.SetTimelineDirectives(map[string]*ast_domain.Directive{
			"hidden": {Type: ast_domain.DirectiveTimeline, Arg: "hidden", RawExpression: "state.Hidden"},
		})
		return true
	})
	require.Positive(t, counter)
	return tree
}

func nestedPartialInfo(counter int) *ast_domain.PartialInvocationInfo {
	inner := &ast_domain.PartialInvocationInfo{
		InvocationKey: "inner",
		PartialAlias:  "badge",
		PassedProps: map[string]ast_domain.PropValue{
			"label": {Expression: &ast_domain.StringLiteral{Value: "x"}, GoFieldName: "Label"},
		},
	}
	return &ast_domain.PartialInvocationInfo{
		InvocationKey:      "outer",
		PartialAlias:       "card",
		PartialPackageName: "partials_card",
		PassedProps: map[string]ast_domain.PropValue{
			"item": {
				Expression: &ast_domain.Identifier{
					Name:          "item",
					GoAnnotations: &ast_domain.GoGeneratorAnnotation{PartialInfo: inner, SourceInvocationKey: new("outer")},
				},
				InvokerAnnotation: &ast_domain.GoGeneratorAnnotation{PartialInfo: inner, Stringability: counter},
				GoFieldName:       "Item",
				IsLoopDependent:   true,
			},
			"title": {Expression: &ast_domain.StringLiteral{Value: "t"}, GoFieldName: "Title"},
		},
		InvokerInvocationKey: "page",
	}
}

func annotatedCorpus(t *testing.T) AnnotatedTemplate {
	t.Helper()
	return AnnotatedTemplate{
		AST: annotatedCorpusTemplate(t),
		Diagnostics: []*ast_domain.Diagnostic{
			ast_domain.NewDiagnosticWithCode(ast_domain.Warning, "unused", "state.X", "T001", ast_domain.Location{Line: 3, Column: 4}, "a.pk"),
		},
		Invocations: []*ast_domain.PartialInvocationInfo{nestedPartialInfo(1), nestedPartialInfo(2)},
	}
}

func TestAnnotatedTemplate_RoundTripLosesNothing(t *testing.T) {
	original := annotatedCorpus(t)
	encoded, err := EncodeAnnotatedTemplate(original)
	require.NoError(t, err)

	decoded, err := DecodeAnnotatedTemplate(t.Context(), encoded)
	require.NoError(t, err)

	assert.Empty(t, annotationparity.Difference(original, decoded))
	assert.Equal(t, ast_domain.SerialiseASTToGoFileContent(original.AST, "test"), ast_domain.SerialiseASTToGoFileContent(decoded.AST, "test"))
}

func TestAnnotatedTemplate_TypeExpressionsKeepTheirQualification(t *testing.T) {
	typeExpression, err := goparser.ParseExpr("Props")
	require.NoError(t, err)
	node := &ast_domain.TemplateNode{
		NodeType: ast_domain.NodeElement,
		TagName:  "div",
		GoAnnotations: &ast_domain.GoGeneratorAnnotation{
			ResolvedType: &ast_domain.ResolvedTypeInfo{TypeExpression: typeExpression, PackageAlias: "partials_header"},
		},
	}
	encoded, err := EncodeAnnotatedTemplate(AnnotatedTemplate{AST: &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{node}}})
	require.NoError(t, err)

	decoded, err := DecodeAnnotatedTemplate(t.Context(), encoded)
	require.NoError(t, err)

	assert.Empty(t, annotationparity.Difference(node, decoded.AST.RootNodes[0]))
}

func TestAnnotatedTemplate_RefusesNonPersistedAnnotationFields(t *testing.T) {
	for _, testCase := range []struct {
		annotation *ast_domain.GoGeneratorAnnotation
		name       string
	}{
		{name: "DynamicCollectionInfo", annotation: &ast_domain.GoGeneratorAnnotation{DynamicCollectionInfo: struct{}{}}},
		{name: "StaticCollectionLiteral", annotation: &ast_domain.GoGeneratorAnnotation{StaticCollectionLiteral: goast.NewIdent("x")}},
		{name: "StaticCollectionData", annotation: &ast_domain.GoGeneratorAnnotation{StaticCollectionData: []any{1}}},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			template := annotatedCorpus(t)
			template.AST.RootNodes[0].Children[0].GoAnnotations = testCase.annotation

			_, err := EncodeAnnotatedTemplate(template)

			require.ErrorIs(t, err, ErrNonPersistedAnnotation)
			assert.ErrorContains(t, err, testCase.name)
		})
	}
}

func TestAnnotatedTemplate_EncodeASTStillAcceptsNonPersistedFields(t *testing.T) {
	tree := annotatedCorpusTemplate(t)
	tree.RootNodes[0].GoAnnotations = &ast_domain.GoGeneratorAnnotation{StaticCollectionData: []any{1}}

	_, err := EncodeAST(tree)

	require.NoError(t, err)
}

func TestAnnotatedTemplate_CorruptDataIsAnError(t *testing.T) {
	encoded, err := EncodeAnnotatedTemplate(annotatedCorpus(t))
	require.NoError(t, err)

	_, err = DecodeAnnotatedTemplate(t.Context(), nil)
	require.Error(t, err)

	_, err = DecodeAnnotatedTemplate(t.Context(), encoded[:len(encoded)/2])
	require.Error(t, err)

	foreign := slices.Clone(encoded)
	foreign[0] ^= 0xff
	_, err = DecodeAnnotatedTemplate(t.Context(), foreign)
	require.ErrorIs(t, err, errASTSchemaVersionMismatch)

	for position := 32; position < len(encoded); position += 61 {
		flipped := slices.Clone(encoded)
		flipped[position] ^= 0x5a
		assert.NotPanics(t, func() {
			_, _ = DecodeAnnotatedTemplate(t.Context(), flipped)
		})
	}
}

func TestGoGeneratorAnnotationFieldsArePersistedOrListed(t *testing.T) {
	persisted := []string{
		"EffectiveKeyExpression", "ParentTypeName", "BaseCodeGenVarName", "GeneratedSourcePath",
		"DynamicAttributeOrigins", "ResolvedType", "Symbol", "PartialInfo", "PropDataSource",
		"OriginalSourcePath", "OriginalPackageAlias", "FieldTag", "SourceInvocationKey", "Srcset",
		"Stringability", "IsStatic", "NeedsCSRF", "NeedsRuntimeSafetyCheck", "IsStructurallyStatic",
		"IsPointerToStringable", "IsCollectionCall", "IsHybridCollection", "IsMapAccess",
		"IsTypeInstantiation", "IsFullyPrerenderable", "CollectionKind",
	}
	nonPersisted := []string{"DynamicCollectionInfo", "StaticCollectionLiteral", "StaticCollectionData"}
	annotationType := reflect.TypeFor[ast_domain.GoGeneratorAnnotation]()
	fields := make([]string, 0, annotationType.NumField())
	for field := range annotationType.Fields() {
		fields = append(fields, field.Name)
	}

	assert.ElementsMatch(t, fields, slices.Concat(persisted, nonPersisted),
		"a new GoGeneratorAnnotation field must be persisted in template_ast.fbs or listed as not persisted")
}

func TestAnnotatedTemplate_SharedAnnotationsStaySharedAndShrinkTheEncoding(t *testing.T) {
	t.Parallel()

	shared := &ast_domain.GoGeneratorAnnotation{BaseCodeGenVarName: new("state"), Stringability: 1, IsStatic: true}
	sharedTree := func() *ast_domain.TemplateAST {
		tree, err := ast_domain.Parse(t.Context(), corruptionTestTemplate, "shared.pk", nil)
		require.NoError(t, err)
		tree.Walk(func(node *ast_domain.TemplateNode) bool {
			ast_domain.WalkNodeExpressions(node, func(expression ast_domain.Expression) {
				ast_domain.VisitExpression(expression, func(inner ast_domain.Expression) bool {
					inner.SetGoAnnotation(shared)
					return true
				})
			})
			return true
		})
		return tree
	}
	distinctAnnotations := func(tree *ast_domain.TemplateAST) (slots int, distinct int) {
		seen := map[*ast_domain.GoGeneratorAnnotation]bool{}
		tree.Walk(func(node *ast_domain.TemplateNode) bool {
			ast_domain.WalkNodeExpressions(node, func(expression ast_domain.Expression) {
				ast_domain.VisitExpression(expression, func(inner ast_domain.Expression) bool {
					if annotation := inner.GetGoAnnotation(); annotation != nil {
						slots++
						seen[annotation] = true
					}
					return true
				})
			})
			return true
		})
		return slots, len(seen)
	}
	original := sharedTree()
	originalSlots, originalDistinct := distinctAnnotations(original)
	require.Greater(t, originalSlots, 1)
	require.Equal(t, 1, originalDistinct)

	encoded, err := EncodeAnnotatedTemplate(AnnotatedTemplate{AST: original})
	require.NoError(t, err)
	decoded, err := DecodeAnnotatedTemplate(t.Context(), encoded)
	require.NoError(t, err)

	decodedSlots, decodedDistinct := distinctAnnotations(decoded.AST)
	assert.Equal(t, originalSlots, decodedSlots)
	assert.Equal(t, originalDistinct, decodedDistinct, "slots sharing an annotation share it again after a decode")
	assert.Empty(t, annotationparity.Difference(original, decoded.AST))
}
