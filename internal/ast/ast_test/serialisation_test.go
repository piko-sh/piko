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

package ast_test

import (
	"context"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/stretchr/testify/require"
	"piko.sh/goastutil"
	"piko.sh/piko/internal/ast/ast_adapters"
	"piko.sh/piko/internal/ast/ast_domain"
)

func TestEncodingRoundTrip(t *testing.T) {

	complexAST := createComplexTestAST()
	ultraComplexAST := createUltraComplexTestAST()

	testCases := []struct {
		ast  *ast_domain.TemplateAST
		name string
	}{
		{
			name: "Simple AST with text interpolation",
			ast:  mustParse(t, `<div class="simple">Hello {{ name }}!</div>`),
		},
		{
			name: "Complex AST with most features",
			ast:  complexAST,
		},
		{
			name: "Ultra-Complex AST with deep nesting and all types",
			ast:  ultraComplexAST,
		},
		{
			name: "Nil AST",
			ast:  nil,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			if tc.ast == nil {

				decodedNil, errNil := ast_adapters.DecodeAST(context.Background(), nil)
				require.Error(t, errNil)
				require.Nil(t, decodedNil)

				decodedEmpty, errEmpty := ast_adapters.DecodeAST(context.Background(), []byte{})
				require.Error(t, errEmpty)
				require.Nil(t, decodedEmpty)
				return
			}

			basePath, err := filepath.Abs(".")
			require.NoError(t, err)
			sanitisedOriginal, sanitiseErr := ast_domain.SanitiseForEncoding(tc.ast, basePath)
			require.NoError(t, sanitiseErr)
			require.NotNil(t, sanitisedOriginal)

			data, err := ast_adapters.EncodeAST(sanitisedOriginal)
			require.NoError(t, err, "Encoding failed")
			require.NotEmpty(t, data, "Encoded data should not be empty")

			roundTrippedAST, err := ast_adapters.DecodeAST(context.Background(), data)
			require.NoError(t, err, "Decoding failed")
			require.NotNil(t, roundTrippedAST, "Decoded AST should not be nil")

			assertASTsAreEqual(t, sanitisedOriginal, roundTrippedAST)
		})
	}
}

func assertASTsAreEqual(t *testing.T, expected, actual *ast_domain.TemplateAST) {
	t.Helper()
	require.NotNil(t, expected)
	require.NotNil(t, actual)

	require.Equal(t, expected.Tidied, actual.Tidied, "Tidied flag mismatch")

	expectedPath := ""
	if expected.SourcePath != nil {
		expectedPath = *expected.SourcePath
	}
	actualPath := ""
	if actual.SourcePath != nil {
		actualPath = *actual.SourcePath
	}
	require.Equal(t, expectedPath, actualPath, "SFCSourcePath mismatch")

	require.Len(t, actual.RootNodes, len(expected.RootNodes), "RootNodes length mismatch")
	for i := range expected.RootNodes {
		path := "RootNodes[" + strconv.Itoa(i) + "]"
		assertNodesAreEqual(t, expected.RootNodes[i], actual.RootNodes[i], path)
	}

	require.Nil(t, actual.Diagnostics, "Decoded AST should have a nil Diagnostics slice")
}

func assertNodesAreEqual(t *testing.T, expected, actual *ast_domain.TemplateNode, path string) {
	t.Helper()
	if expected == nil {
		require.Nil(t, actual, "Expected node was nil, but actual was not at path: %s", path)
		return
	}
	require.NotNil(t, actual, "Actual node was nil, but expected was not at path: %s", path)

	require.Equal(t, expected.NodeType, actual.NodeType, "NodeType mismatch at %s", path)
	require.Equal(t, expected.TagName, actual.TagName, "TagName mismatch at %s", path)
	require.Equal(t, expected.Location, actual.Location, "Location mismatch at %s", path)
	require.Equal(t, expected.TextContent, actual.TextContent, "TextContent mismatch at %s", path)
	require.Equal(t, expected.InnerHTML, actual.InnerHTML, "InnerHTML mismatch at %s", path)
	require.Equal(t, expected.IsContentEditable, actual.IsContentEditable, "IsContentEditable mismatch at %s", path)

	assertExprsAreEqual(t, expected.Key, actual.Key, path+".Key")

	require.Len(t, actual.Attributes, len(expected.Attributes), "Attributes length mismatch at %s", path)
	for i := range expected.Attributes {
		require.Equal(t, expected.Attributes[i], actual.Attributes[i], "Attribute mismatch at %s.Attributes[%d]", path, i)
	}
	require.Len(t, actual.DynamicAttributes(), len(expected.DynamicAttributes()), "DynamicAttributes length mismatch at %s", path)
	for i := range expected.DynamicAttributes() {
		assertDynamicAttributesAreEqual(t, &expected.DynamicAttributes()[i], &actual.DynamicAttributes()[i], path+".DynamicAttributes["+strconv.Itoa(i)+"]")
	}
	require.Len(t, actual.RichText(), len(expected.RichText()), "RichText length mismatch at %s", path)
	for i := range expected.RichText() {
		assertTextPartsAreEqual(t, &expected.RichText()[i], &actual.RichText()[i], path+".RichText["+strconv.Itoa(i)+"]")
	}
	require.Len(t, actual.Directives(), len(expected.Directives()), "Directives length mismatch at %s", path)
	for i := range expected.Directives() {
		assertDirectivesAreEqual(t, &expected.Directives()[i], &actual.Directives()[i], path+".Directives["+strconv.Itoa(i)+"]")
	}

	assertDirectivesAreEqual(t, expected.GetDirective(ast_domain.DirectiveIf), actual.GetDirective(ast_domain.DirectiveIf), path+".DirIf")
	assertDirectivesAreEqual(t, expected.GetDirective(ast_domain.DirectiveElseIf), actual.GetDirective(ast_domain.DirectiveElseIf), path+".DirElseIf")
	assertDirectivesAreEqual(t, expected.GetDirective(ast_domain.DirectiveElse), actual.GetDirective(ast_domain.DirectiveElse), path+".DirElse")
	assertDirectivesAreEqual(t, expected.GetDirective(ast_domain.DirectiveFor), actual.GetDirective(ast_domain.DirectiveFor), path+".DirFor")
	assertDirectivesAreEqual(t, expected.GetDirective(ast_domain.DirectiveShow), actual.GetDirective(ast_domain.DirectiveShow), path+".DirShow")
	assertDirectivesAreEqual(t, expected.GetDirective(ast_domain.DirectiveModel), actual.GetDirective(ast_domain.DirectiveModel), path+".DirModel")
	assertDirectivesAreEqual(t, expected.GetDirective(ast_domain.DirectiveRef), actual.GetDirective(ast_domain.DirectiveRef), path+".DirRef")
	assertDirectivesAreEqual(t, expected.GetDirective(ast_domain.DirectiveMemo), actual.GetDirective(ast_domain.DirectiveMemo), path+".DirMemo")
	assertDirectivesAreEqual(t, expected.GetDirective(ast_domain.DirectiveClass), actual.GetDirective(ast_domain.DirectiveClass), path+".DirClass")
	assertDirectivesAreEqual(t, expected.GetDirective(ast_domain.DirectiveStyle), actual.GetDirective(ast_domain.DirectiveStyle), path+".DirStyle")
	assertDirectivesAreEqual(t, expected.GetDirective(ast_domain.DirectiveText), actual.GetDirective(ast_domain.DirectiveText), path+".DirText")
	assertDirectivesAreEqual(t, expected.GetDirective(ast_domain.DirectiveHTML), actual.GetDirective(ast_domain.DirectiveHTML), path+".DirHTML")
	assertDirectivesAreEqual(t, expected.GetDirective(ast_domain.DirectiveKey), actual.GetDirective(ast_domain.DirectiveKey), path+".DirKey")
	assertDirectivesAreEqual(t, expected.GetDirective(ast_domain.DirectiveContext), actual.GetDirective(ast_domain.DirectiveContext), path+".DirContext")
	assertDirectivesAreEqual(t, expected.GetDirective(ast_domain.DirectiveScaffold), actual.GetDirective(ast_domain.DirectiveScaffold), path+".DirScaffold")
	assertExprsAreEqual(t, expected.Key, actual.Key, path+".Key")

	require.Equal(t, len(expected.OnEvents()), len(actual.OnEvents()), "OnEvents map length mismatch at %s", path)
	for k, v := range expected.OnEvents() {
		require.Contains(t, actual.OnEvents(), k, "Missing key '%s' in OnEvents map at %s", k, path)
		require.Len(t, actual.OnEvents()[k], len(v), "Directive slice length mismatch for OnEvents key '%s' at %s", k, path)
		for i := range v {
			assertDirectivesAreEqual(t, &v[i], &actual.OnEvents()[k][i], path+".OnEvents["+k+"]["+strconv.Itoa(i)+"]")
		}
	}
	require.Equal(t, len(expected.CustomEvents()), len(actual.CustomEvents()), "CustomEvents map length mismatch at %s", path)
	for k, v := range expected.CustomEvents() {
		require.Contains(t, actual.CustomEvents(), k)
		require.Len(t, actual.CustomEvents()[k], len(v))
		for i := range v {
			assertDirectivesAreEqual(t, &v[i], &actual.CustomEvents()[k][i], path+".CustomEvents["+k+"]["+strconv.Itoa(i)+"]")
		}
	}
	require.Equal(t, len(expected.Binds()), len(actual.Binds()), "Binds map length mismatch at %s", path)
	for k, v := range expected.Binds() {
		require.Contains(t, actual.Binds(), k)
		assertDirectivesAreEqual(t, v, actual.Binds()[k], path+".Binds["+k+"]")
	}

	assertGoAnnotationsAreEqual(t, expected.GoAnnotations, actual.GoAnnotations, path+".GoAnnotations")
	require.Equal(t, expected.RuntimeAnnotations, actual.RuntimeAnnotations, "RuntimeAnnotations mismatch at %s", path)

	require.Len(t, actual.Children, len(expected.Children), "Children length mismatch at %s", path)
	for i := range expected.Children {
		assertNodesAreEqual(t, expected.Children[i], actual.Children[i], path+".Children["+strconv.Itoa(i)+"]")
	}
}

func assertDirectivesAreEqual(t *testing.T, expected, actual *ast_domain.Directive, path string) {
	t.Helper()
	if expected == nil {
		require.Nil(t, actual, "Expected directive was nil, but actual was not at path: %s", path)
		return
	}
	require.NotNil(t, actual, "Actual directive was nil, but expected was not at path: %s", path)

	require.Equal(t, expected.Type, actual.Type, "Directive.Type mismatch at %s", path)
	require.Equal(t, expected.Arg, actual.Arg, "Directive.Arg mismatch at %s", path)
	require.Equal(t, expected.Modifier, actual.Modifier, "Directive.Modifier mismatch at %s", path)
	require.Equal(t, expected.RawExpression, actual.RawExpression, "Directive.RawExpression mismatch at %s", path)
	require.Equal(t, expected.Location, actual.Location, "Directive.Location mismatch at %s", path)
	require.Equal(t, expected.NameLocation, actual.NameLocation, "Directive.NameLocation mismatch at %s", path)
	assertExprsAreEqual(t, expected.Expression, actual.Expression, path+".Expression")
	assertExprsAreEqual(t, expected.ChainKey, actual.ChainKey, path+".ChainKey")
	assertGoAnnotationsAreEqual(t, expected.GoAnnotations, actual.GoAnnotations, path+".GoAnnotations")
}

func assertDynamicAttributesAreEqual(t *testing.T, expected, actual *ast_domain.DynamicAttribute, path string) {
	t.Helper()

	require.Equal(t, expected.Name, actual.Name, "DynamicAttribute.Name mismatch at %s", path)
	require.Equal(t, expected.RawExpression, actual.RawExpression, "DynamicAttribute.RawExpression mismatch at %s", path)
	require.Equal(t, expected.Location, actual.Location, "DynamicAttribute.Location mismatch at %s", path)
	require.Equal(t, expected.NameLocation, actual.NameLocation, "DynamicAttribute.NameLocation mismatch at %s", path)
	assertExprsAreEqual(t, expected.Expression, actual.Expression, path+".Expression")
	assertGoAnnotationsAreEqual(t, expected.GoAnnotations, actual.GoAnnotations, path+".GoAnnotations")
}

func assertTextPartsAreEqual(t *testing.T, expected, actual *ast_domain.TextPart, path string) {
	t.Helper()
	require.Equal(t, expected.IsLiteral, actual.IsLiteral, "TextPart.IsLiteral mismatch at %s", path)
	require.Equal(t, expected.Literal, actual.Literal, "TextPart.Literal mismatch at %s", path)
	require.Equal(t, expected.RawExpression, actual.RawExpression, "TextPart.RawExpression mismatch at %s", path)
	require.Equal(t, expected.Location, actual.Location, "TextPart.Location mismatch at %s", path)
	assertExprsAreEqual(t, expected.Expression, actual.Expression, path+".Expression")
	assertGoAnnotationsAreEqual(t, expected.GoAnnotations, actual.GoAnnotations, path+".GoAnnotations")
}

func assertExprsAreEqual(t *testing.T, expected, actual ast_domain.Expression, path string) {
	t.Helper()
	if expected == nil {
		require.Nil(t, actual, "Expected expression was nil, but actual was not at path: %s", path)
		return
	}
	require.NotNil(t, actual, "Actual expression was nil, but expected was not at path: %s", path)

	require.IsType(t, expected, actual, "Expression type mismatch at %s", path)
	require.Equal(t, expected.String(), actual.String(), "Expression string mismatch at %s", path)

	switch exp := expected.(type) {
	case *ast_domain.BinaryExpression:
		act, ok := actual.(*ast_domain.BinaryExpression)
		require.True(t, ok, "Expected *ast_domain.BinaryExpression at %s", path)
		assertExprsAreEqual(t, exp.Left, act.Left, path+".Left")
		assertExprsAreEqual(t, exp.Right, act.Right, path+".Right")
	case *ast_domain.CallExpression:
		act, ok := actual.(*ast_domain.CallExpression)
		require.True(t, ok, "Expected *ast_domain.CallExpression at %s", path)
		assertExprsAreEqual(t, exp.Callee, act.Callee, path+".Callee")
		require.Len(t, act.Args, len(exp.Args), "CallExpression.Args length mismatch at %s", path)
		for i := range exp.Args {
			assertExprsAreEqual(t, exp.Args[i], act.Args[i], path+".Args["+strconv.Itoa(i)+"]")
		}

	case *ast_domain.ObjectLiteral:
		act, ok := actual.(*ast_domain.ObjectLiteral)
		require.True(t, ok, "Expected *ast_domain.ObjectLiteral at %s", path)
		require.Len(t, act.Pairs, len(exp.Pairs))
		for k, v := range exp.Pairs {
			require.Contains(t, act.Pairs, k)
			assertExprsAreEqual(t, v, act.Pairs[k], path+".Pairs["+k+"]")
		}
	}

	assertGoAnnotationsAreEqual(t, expected.GetGoAnnotation(), actual.GetGoAnnotation(), path+".GoAnnotation")
}

func assertGoAnnotationsAreEqual(t *testing.T, expected, actual *ast_domain.GoGeneratorAnnotation, path string) {
	t.Helper()
	if expected == nil {
		require.Nil(t, actual, "Expected GoAnnotation was nil, but actual was not at path: %s", path)
		return
	}
	require.NotNil(t, actual, "Actual GoAnnotation was nil, but expected was not at path: %s", path)

	require.Equal(t, expected.NeedsCSRF, actual.NeedsCSRF, "NeedsCSRF mismatch at %s", path)
	require.Equal(t, expected.IsStatic, actual.IsStatic, "IsStatic mismatch at %s", path)
	require.Equal(t, expected.IsStructurallyStatic, actual.IsStructurallyStatic, "IsStructurallyStatic mismatch at %s", path)
	require.Equal(t, expected.Stringability, actual.Stringability, "Stringability mismatch at %s", path)

	require.Equal(t, expected.BaseCodeGenVarName, actual.BaseCodeGenVarName, "BaseCodeGenVarName mismatch at %s", path)
	require.Equal(t, expected.OriginalPackageAlias, actual.OriginalPackageAlias, "OriginalPackageAlias mismatch at %s", path)
	require.Equal(t, expected.OriginalSourcePath, actual.OriginalSourcePath, "OriginalSourcePath mismatch at %s", path)

	require.Equal(t, expected.DynamicAttributeOrigins, actual.DynamicAttributeOrigins, "DynamicAttributeOrigins mismatch at %s", path)

	assertResolvedTypeInfosAreEqual(t, expected.ResolvedType, actual.ResolvedType, path+".ResolvedType")
	require.Equal(t, expected.Symbol, actual.Symbol, "Symbol mismatch at %s", path)
	assertPropDataSourcesAreEqual(t, expected.PropDataSource, actual.PropDataSource, path+".PropDataSource")
	assertPartialInvocationInfosAreEqual(t, expected.PartialInfo, actual.PartialInfo, path+".PartialInfo")
}

func assertResolvedTypeInfosAreEqual(t *testing.T, expected, actual *ast_domain.ResolvedTypeInfo, path string) {
	t.Helper()
	if expected == nil {
		require.Nil(t, actual, "Expected ResolvedTypeInfo was nil, but actual was not at path: %s", path)
		return
	}
	require.NotNil(t, actual, "Actual ResolvedTypeInfo was nil, but expected was not at path: %s", path)

	require.Equal(t, expected.PackageAlias, actual.PackageAlias, "PackageAlias mismatch at %s", path)

	expectedTypeString := goastutil.ASTToTypeString(expected.TypeExpression, expected.PackageAlias)
	actualTypeString := goastutil.ASTToTypeString(actual.TypeExpression, actual.PackageAlias)
	require.Equal(t, expectedTypeString, actualTypeString, "ResolvedType.TypeExpr string mismatch at %s", path)
}

func assertPropDataSourcesAreEqual(t *testing.T, expected, actual *ast_domain.PropDataSource, path string) {
	t.Helper()
	if expected == nil {
		require.Nil(t, actual, "Expected PropDataSource was nil, but actual was not at path: %s", path)
		return
	}
	require.NotNil(t, actual, "Actual PropDataSource was nil, but expected was not at path: %s", path)

	require.Equal(t, expected.BaseCodeGenVarName, actual.BaseCodeGenVarName, "BaseCodeGenVarName mismatch at %s", path)
	assertResolvedTypeInfosAreEqual(t, expected.ResolvedType, actual.ResolvedType, path+".ResolvedType")
	require.Equal(t, expected.Symbol, actual.Symbol, "Symbol mismatch at %s", path)
}

func assertPartialInvocationInfosAreEqual(t *testing.T, expected, actual *ast_domain.PartialInvocationInfo, path string) {
	t.Helper()
	if expected == nil {
		require.Nil(t, actual, "Expected PartialInvocationInfo was nil, but actual was not at path: %s", path)
		return
	}
	require.NotNil(t, actual, "Actual PartialInvocationInfo was nil, but expected was not at path: %s", path)

	require.Equal(t, expected.InvocationKey, actual.InvocationKey, "InvocationKey mismatch at %s", path)
	require.Equal(t, expected.PartialAlias, actual.PartialAlias, "PartialAlias mismatch at %s", path)
	require.Equal(t, expected.PartialPackageName, actual.PartialPackageName, "PartialPackageName mismatch at %s", path)
	require.Equal(t, expected.InvokerPackageAlias, actual.InvokerPackageAlias, "InvokerPackageAlias mismatch at %s", path)
	require.Equal(t, expected.Location, actual.Location, "Location mismatch at %s", path)

	require.Equal(t, len(expected.RequestOverrides), len(actual.RequestOverrides), "RequestOverrides map length mismatch at %s", path)
	for k, expectedVal := range expected.RequestOverrides {
		actualVal, ok := actual.RequestOverrides[k]
		require.True(t, ok, "Missing key '%s' in RequestOverrides map at %s", k, path)
		assertPropValuesAreEqual(t, &expectedVal, &actualVal, path+".RequestOverrides["+k+"]")
	}

	require.Equal(t, len(expected.PassedProps), len(actual.PassedProps), "PassedProps map length mismatch at %s", path)
	for k, expectedVal := range expected.PassedProps {
		actualVal, ok := actual.PassedProps[k]
		require.True(t, ok, "Missing key '%s' in PassedProps map at %s", k, path)
		assertPropValuesAreEqual(t, &expectedVal, &actualVal, path+".PassedProps["+k+"]")
	}
}

func assertPropValuesAreEqual(t *testing.T, expected, actual *ast_domain.PropValue, path string) {
	t.Helper()
	if expected == nil {
		require.Nil(t, actual, "Expected PropValue was nil, but actual was not at path: %s", path)
		return
	}
	require.NotNil(t, actual, "Actual PropValue was nil, but expected was not at path: %s", path)

	require.Equal(t, expected.GoFieldName, actual.GoFieldName, "GoFieldName mismatch at %s", path)
	require.Equal(t, expected.Location, actual.Location, "Location mismatch at %s", path)
	assertExprsAreEqual(t, expected.Expression, actual.Expression, path+".Expression")
	assertGoAnnotationsAreEqual(t, expected.InvokerAnnotation, actual.InvokerAnnotation, path+".InvokerAnnotation")
}

func TestSerialisation_MemoDirectiveRoundTrip(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name   string
		source string
	}{
		{
			name:   "single dependency",
			source: `<li p-for="row in state.Rows" p-key="row.ID" p-memo="row"></li>`,
		},
		{
			name:   "array of dependencies",
			source: `<li p-for="row in state.Rows" p-key="row.ID" p-memo="[row, state.Flag]"></li>`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			basePath, err := filepath.Abs(".")
			require.NoError(t, err)
			original, sanitiseErr := ast_domain.SanitiseForEncoding(mustParse(t, tc.source), basePath)
			require.NoError(t, sanitiseErr)
			require.NotNil(t, original.RootNodes[0].GetDirective(ast_domain.DirectiveMemo), "the parse must produce a memo directive to round-trip")

			data, err := ast_adapters.EncodeAST(original)
			require.NoError(t, err)

			decoded, err := ast_adapters.DecodeAST(context.Background(), data)
			require.NoError(t, err)
			require.NotEmpty(t, decoded.RootNodes)

			require.NotNil(t, decoded.RootNodes[0].GetDirective(ast_domain.DirectiveMemo), "DirMemo must survive the flatbuffer round-trip")
			assertASTsAreEqual(t, original, decoded)
		})
	}
}

func TestSerialisation_EveryDirectiveSlotRoundTrips(t *testing.T) {
	t.Parallel()

	expression := func(name string) ast_domain.Expression {
		return &ast_domain.Identifier{Name: name}
	}
	directive := func(kind ast_domain.DirectiveType, name string) *ast_domain.Directive {
		return &ast_domain.Directive{Type: kind, Expression: expression(name)}
	}
	rawDirective := func(kind ast_domain.DirectiveType, raw string) *ast_domain.Directive {
		return &ast_domain.Directive{Type: kind, RawExpression: raw}
	}

	node := (&ast_domain.TemplateNode{
		NodeType: ast_domain.NodeElement,
		TagName:  "li",
	}).SetDirective(ast_domain.DirectiveIf, directive(ast_domain.DirectiveIf, "showIf")).SetDirective(ast_domain.DirectiveElseIf, directive(ast_domain.DirectiveElseIf, "showElseIf")).SetDirective(ast_domain.DirectiveElse, directive(ast_domain.DirectiveElse, "showElse")).SetDirective(ast_domain.DirectiveFor, directive(ast_domain.DirectiveFor, "rows")).SetDirective(ast_domain.DirectiveShow, directive(ast_domain.DirectiveShow, "visible")).SetDirective(ast_domain.DirectiveKey, directive(ast_domain.DirectiveKey, "rowID")).SetDirective(ast_domain.DirectiveMemo, directive(ast_domain.DirectiveMemo, "row")).SetDirective(ast_domain.DirectiveContext, directive(ast_domain.DirectiveContext, "scope")).SetDirective(ast_domain.DirectiveModel, directive(ast_domain.DirectiveModel, "value")).SetDirective(ast_domain.DirectiveRef, rawDirective(ast_domain.DirectiveRef, "rowRef")).SetDirective(ast_domain.DirectiveSlot, rawDirective(ast_domain.DirectiveSlot, "header")).SetDirective(ast_domain.DirectiveClass, directive(ast_domain.DirectiveClass, "classes")).SetDirective(ast_domain.DirectiveStyle, directive(ast_domain.DirectiveStyle, "styles")).SetDirective(ast_domain.DirectiveText, directive(ast_domain.DirectiveText, "label")).SetDirective(ast_domain.DirectiveHTML, directive(ast_domain.DirectiveHTML, "body")).SetDirective(ast_domain.DirectiveScaffold, rawDirective(ast_domain.DirectiveScaffold, "true"))

	sourcePath := "everything.pkc"
	original := &ast_domain.TemplateAST{
		SourcePath: &sourcePath,
		RootNodes:  []*ast_domain.TemplateNode{node},
	}

	data, err := ast_adapters.EncodeAST(original)
	require.NoError(t, err)
	require.NotEmpty(t, data)

	decoded, err := ast_adapters.DecodeAST(context.Background(), data)
	require.NoError(t, err)
	require.Len(t, decoded.RootNodes, 1)

	assertASTsAreEqual(t, original, decoded)

	decodedNode := decoded.RootNodes[0]
	for name, got := range map[string]*ast_domain.Directive{
		"DirIf":       decodedNode.GetDirective(ast_domain.DirectiveIf),
		"DirElseIf":   decodedNode.GetDirective(ast_domain.DirectiveElseIf),
		"DirElse":     decodedNode.GetDirective(ast_domain.DirectiveElse),
		"DirFor":      decodedNode.GetDirective(ast_domain.DirectiveFor),
		"DirShow":     decodedNode.GetDirective(ast_domain.DirectiveShow),
		"DirKey":      decodedNode.GetDirective(ast_domain.DirectiveKey),
		"DirMemo":     decodedNode.GetDirective(ast_domain.DirectiveMemo),
		"DirContext":  decodedNode.GetDirective(ast_domain.DirectiveContext),
		"DirModel":    decodedNode.GetDirective(ast_domain.DirectiveModel),
		"DirRef":      decodedNode.GetDirective(ast_domain.DirectiveRef),
		"DirSlot":     decodedNode.GetDirective(ast_domain.DirectiveSlot),
		"DirClass":    decodedNode.GetDirective(ast_domain.DirectiveClass),
		"DirStyle":    decodedNode.GetDirective(ast_domain.DirectiveStyle),
		"DirText":     decodedNode.GetDirective(ast_domain.DirectiveText),
		"DirHTML":     decodedNode.GetDirective(ast_domain.DirectiveHTML),
		"DirScaffold": decodedNode.GetDirective(ast_domain.DirectiveScaffold),
	} {
		require.NotNilf(t, got, "%s was dropped by the round-trip", name)
	}
}

type unencodableExpression struct{}

func (unencodableExpression) String() string { return "unencodable" }

func (e unencodableExpression) TransformIdentifiers(func(string) string) ast_domain.Expression {
	return e
}

func (e unencodableExpression) Clone() ast_domain.Expression { return e }

func (unencodableExpression) GetRelativeLocation() ast_domain.Location {
	return ast_domain.Location{}
}

func (unencodableExpression) SetLocation(ast_domain.Location, int) {}

func (unencodableExpression) GetGoAnnotation() *ast_domain.GoGeneratorAnnotation { return nil }

func (unencodableExpression) SetGoAnnotation(*ast_domain.GoGeneratorAnnotation) {}

func (unencodableExpression) GetSourceLength() int { return 0 }

func TestSerialisation_DirectiveEncodeFailureNamesTheSlot(t *testing.T) {
	t.Parallel()

	cases := []struct {
		apply    func(*ast_domain.TemplateNode, *ast_domain.Directive)
		name     string
		wantSlot string
	}{
		{
			name: "DirIf",
			apply: func(node *ast_domain.TemplateNode, d *ast_domain.Directive) {
				node.SetDirective(ast_domain.DirectiveIf, d)
			},
			wantSlot: "DirIf",
		},
		{
			name: "DirElseIf",
			apply: func(node *ast_domain.TemplateNode, d *ast_domain.Directive) {
				node.SetDirective(ast_domain.DirectiveElseIf, d)
			},
			wantSlot: "DirElseIf",
		},
		{
			name: "DirElse",
			apply: func(node *ast_domain.TemplateNode, d *ast_domain.Directive) {
				node.SetDirective(ast_domain.DirectiveElse, d)
			},
			wantSlot: "DirElse",
		},
		{
			name: "DirFor",
			apply: func(node *ast_domain.TemplateNode, d *ast_domain.Directive) {
				node.SetDirective(ast_domain.DirectiveFor, d)
			},
			wantSlot: "DirFor",
		},
		{
			name: "DirShow",
			apply: func(node *ast_domain.TemplateNode, d *ast_domain.Directive) {
				node.SetDirective(ast_domain.DirectiveShow, d)
			},
			wantSlot: "DirShow",
		},
		{
			name: "DirKey",
			apply: func(node *ast_domain.TemplateNode, d *ast_domain.Directive) {
				node.SetDirective(ast_domain.DirectiveKey, d)
			},
			wantSlot: "DirKey",
		},
		{
			name: "DirMemo",
			apply: func(node *ast_domain.TemplateNode, d *ast_domain.Directive) {
				node.SetDirective(ast_domain.DirectiveMemo, d)
			},
			wantSlot: "DirMemo",
		},
		{
			name: "DirContext",
			apply: func(node *ast_domain.TemplateNode, d *ast_domain.Directive) {
				node.SetDirective(ast_domain.DirectiveContext, d)
			},
			wantSlot: "DirContext",
		},
		{
			name: "DirModel",
			apply: func(node *ast_domain.TemplateNode, d *ast_domain.Directive) {
				node.SetDirective(ast_domain.DirectiveModel, d)
			},
			wantSlot: "DirModel",
		},
		{
			name: "DirRef",
			apply: func(node *ast_domain.TemplateNode, d *ast_domain.Directive) {
				node.SetDirective(ast_domain.DirectiveRef, d)
			},
			wantSlot: "DirRef",
		},
		{
			name: "DirSlot",
			apply: func(node *ast_domain.TemplateNode, d *ast_domain.Directive) {
				node.SetDirective(ast_domain.DirectiveSlot, d)
			},
			wantSlot: "DirSlot",
		},
		{
			name: "DirClass",
			apply: func(node *ast_domain.TemplateNode, d *ast_domain.Directive) {
				node.SetDirective(ast_domain.DirectiveClass, d)
			},
			wantSlot: "DirClass",
		},
		{
			name: "DirStyle",
			apply: func(node *ast_domain.TemplateNode, d *ast_domain.Directive) {
				node.SetDirective(ast_domain.DirectiveStyle, d)
			},
			wantSlot: "DirStyle",
		},
		{
			name: "DirText",
			apply: func(node *ast_domain.TemplateNode, d *ast_domain.Directive) {
				node.SetDirective(ast_domain.DirectiveText, d)
			},
			wantSlot: "DirText",
		},
		{
			name: "DirHTML",
			apply: func(node *ast_domain.TemplateNode, d *ast_domain.Directive) {
				node.SetDirective(ast_domain.DirectiveHTML, d)
			},
			wantSlot: "DirHTML",
		},
		{
			name: "DirScaffold",
			apply: func(node *ast_domain.TemplateNode, d *ast_domain.Directive) {
				node.SetDirective(ast_domain.DirectiveScaffold, d)
			},
			wantSlot: "DirScaffold",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			node := &ast_domain.TemplateNode{NodeType: ast_domain.NodeElement, TagName: "li"}
			tc.apply(node, &ast_domain.Directive{Expression: unencodableExpression{}})

			sourcePath := "broken.pkc"
			_, err := ast_adapters.EncodeAST(&ast_domain.TemplateAST{
				SourcePath: &sourcePath,
				RootNodes:  []*ast_domain.TemplateNode{node},
			})

			require.Error(t, err)
			require.ErrorContains(t, err, tc.wantSlot, "the failing directive slot must be named in the error")
		})
	}
}
