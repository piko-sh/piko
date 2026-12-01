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

package optimisation

import (
	goast "go/ast"
	"testing"

	"github.com/stretchr/testify/assert"

	"piko.sh/piko/internal/ast/ast_domain"
)

func TestGetAnnotationFromOperatorExpr(t *testing.T) {
	t.Parallel()

	expectedAnn := &ast_domain.GoGeneratorAnnotation{
		Stringability: 42,
	}

	testCases := []struct {
		expression ast_domain.Expression
		name       string
		wantNil    bool
	}{
		{
			name: "BinaryExpr with GoAnnotations",
			expression: &ast_domain.BinaryExpression{
				Operator:      ast_domain.OpPlus,
				Left:          &ast_domain.IntegerLiteral{Value: 1},
				Right:         &ast_domain.IntegerLiteral{Value: 2},
				GoAnnotations: expectedAnn,
			},
			wantNil: false,
		},
		{
			name: "UnaryExpr with GoAnnotations",
			expression: &ast_domain.UnaryExpression{
				Operator:      ast_domain.OpNeg,
				Right:         &ast_domain.IntegerLiteral{Value: 1},
				GoAnnotations: expectedAnn,
			},
			wantNil: false,
		},
		{
			name: "TernaryExpr with GoAnnotations",
			expression: &ast_domain.TernaryExpression{
				Condition:     &ast_domain.BooleanLiteral{Value: true},
				Consequent:    &ast_domain.IntegerLiteral{Value: 1},
				Alternate:     &ast_domain.IntegerLiteral{Value: 2},
				GoAnnotations: expectedAnn,
			},
			wantNil: false,
		},
		{
			name: "MemberExpr with GoAnnotations",
			expression: &ast_domain.MemberExpression{
				Base:          &ast_domain.Identifier{Name: "obj"},
				Property:      &ast_domain.Identifier{Name: "field"},
				GoAnnotations: expectedAnn,
			},
			wantNil: false,
		},
		{
			name: "IndexExpr with GoAnnotations",
			expression: &ast_domain.IndexExpression{
				Base:          &ast_domain.Identifier{Name: "arr"},
				Index:         &ast_domain.IntegerLiteral{},
				GoAnnotations: expectedAnn,
			},
			wantNil: false,
		},
		{
			name: "CallExpr with GoAnnotations",
			expression: &ast_domain.CallExpression{
				Callee:        &ast_domain.Identifier{Name: "fn"},
				GoAnnotations: expectedAnn,
			},
			wantNil: false,
		},
		{
			name:       "unsupported type returns nil",
			expression: &ast_domain.StringLiteral{Value: "hello"},
			wantNil:    true,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			result := getAnnotationFromOperatorExpr(tc.expression)

			if tc.wantNil {
				assert.Nil(t, result, "Expected nil for %s", tc.name)
			} else {
				assert.NotNil(t, result, "Expected non-nil annotation for %s", tc.name)
				assert.Same(t, expectedAnn, result, "Should return the exact same annotation pointer")
			}
		})
	}
}

func TestGetEffectiveKeyExpression(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		want ast_domain.Expression
		node *ast_domain.TemplateNode
		name string
	}{
		{
			name: "nil GoAnnotations returns node Key",
			node: &ast_domain.TemplateNode{
				GoAnnotations: nil,
				Key:           &ast_domain.StringLiteral{Value: "structural-key"},
			},
			want: &ast_domain.StringLiteral{Value: "structural-key"},
		},
		{
			name: "nil EffectiveKeyExpression returns node Key",
			node: &ast_domain.TemplateNode{
				GoAnnotations: &ast_domain.GoGeneratorAnnotation{},
				Key:           &ast_domain.StringLiteral{Value: "structural-key"},
			},
			want: &ast_domain.StringLiteral{Value: "structural-key"},
		},
		{
			name: "EffectiveKeyExpression overrides node Key",
			node: func() *ast_domain.TemplateNode {
				overrideExpr := &ast_domain.Identifier{Name: "dynamicKey"}
				return &ast_domain.TemplateNode{
					GoAnnotations: &ast_domain.GoGeneratorAnnotation{
						EffectiveKeyExpression: overrideExpr,
					},
					Key: &ast_domain.StringLiteral{Value: "structural-key"},
				}
			}(),
			want: &ast_domain.Identifier{Name: "dynamicKey"},
		},
		{
			name: "nil Key with nil GoAnnotations returns nil",
			node: &ast_domain.TemplateNode{},
			want: nil,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			result := getEffectiveKeyExpression(tc.node)

			if tc.want == nil {
				assert.Nil(t, result)
			} else {
				assert.Equal(t, tc.want, result)
			}
		})
	}
}

func TestGetAnnotationFromLiteralExpr(t *testing.T) {
	t.Parallel()

	expectedAnn := &ast_domain.GoGeneratorAnnotation{
		Stringability: 1,
	}

	testCases := []struct {
		expression ast_domain.Expression
		name       string
		wantNil    bool
	}{
		{
			name: "StringLiteral",
			expression: &ast_domain.StringLiteral{
				Value:         "hello",
				GoAnnotations: expectedAnn,
			},
			wantNil: false,
		},
		{
			name: "IntegerLiteral",
			expression: &ast_domain.IntegerLiteral{
				Value:         42,
				GoAnnotations: expectedAnn,
			},
			wantNil: false,
		},
		{
			name: "FloatLiteral",
			expression: &ast_domain.FloatLiteral{
				Value:         3.14,
				GoAnnotations: expectedAnn,
			},
			wantNil: false,
		},
		{
			name: "BooleanLiteral",
			expression: &ast_domain.BooleanLiteral{
				Value:         true,
				GoAnnotations: expectedAnn,
			},
			wantNil: false,
		},
		{
			name: "NilLiteral",
			expression: &ast_domain.NilLiteral{
				GoAnnotations: expectedAnn,
			},
			wantNil: false,
		},
		{
			name: "DecimalLiteral",
			expression: &ast_domain.DecimalLiteral{
				Value:         "123.45",
				GoAnnotations: expectedAnn,
			},
			wantNil: false,
		},
		{
			name: "BigIntLiteral",
			expression: &ast_domain.BigIntLiteral{
				Value:         "99999999999999999999",
				GoAnnotations: expectedAnn,
			},
			wantNil: false,
		},
		{
			name: "DateTimeLiteral",
			expression: &ast_domain.DateTimeLiteral{
				Value:         "2024-01-01T00:00:00Z",
				GoAnnotations: expectedAnn,
			},
			wantNil: false,
		},
		{
			name: "DateLiteral",
			expression: &ast_domain.DateLiteral{
				Value:         "2024-01-01",
				GoAnnotations: expectedAnn,
			},
			wantNil: false,
		},
		{
			name: "TimeLiteral",
			expression: &ast_domain.TimeLiteral{
				Value:         "12:00:00",
				GoAnnotations: expectedAnn,
			},
			wantNil: false,
		},
		{
			name: "DurationLiteral",
			expression: &ast_domain.DurationLiteral{
				Value:         "5s",
				GoAnnotations: expectedAnn,
			},
			wantNil: false,
		},
		{
			name: "RuneLiteral",
			expression: &ast_domain.RuneLiteral{
				Value:         'A',
				GoAnnotations: expectedAnn,
			},
			wantNil: false,
		},
		{
			name:       "unsupported type returns nil",
			expression: &ast_domain.Identifier{Name: "x"},
			wantNil:    true,
		},
		{
			name: "CallExpr returns nil (not a literal)",
			expression: &ast_domain.CallExpression{
				Callee:        &ast_domain.Identifier{Name: "fn"},
				GoAnnotations: expectedAnn,
			},
			wantNil: true,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			result := getAnnotationFromLiteralExpr(tc.expression)

			if tc.wantNil {
				assert.Nil(t, result, "Expected nil for %s", tc.name)
			} else {
				assert.NotNil(t, result, "Expected non-nil annotation for %s", tc.name)
				assert.Same(t, expectedAnn, result, "Should return the exact same annotation pointer")
			}
		})
	}
}

func TestIsBoolType(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		typeExpr goast.Expr
		name     string
		want     bool
	}{
		{
			name:     "bool ident",
			typeExpr: goast.NewIdent("bool"),
			want:     true,
		},
		{
			name:     "int ident",
			typeExpr: goast.NewIdent("int"),
			want:     false,
		},
		{
			name:     "string ident",
			typeExpr: goast.NewIdent("string"),
			want:     false,
		},
		{
			name:     "pointer to bool is not bool type",
			typeExpr: &goast.StarExpr{X: goast.NewIdent("bool")},
			want:     false,
		},
		{
			name:     "nil type expr",
			typeExpr: nil,
			want:     false,
		},
		{
			name:     "selector expr pkg.bool is not bool",
			typeExpr: &goast.SelectorExpr{X: goast.NewIdent("pkg"), Sel: goast.NewIdent("bool")},
			want:     false,
		},
		{
			name:     "map type",
			typeExpr: &goast.MapType{Key: goast.NewIdent("string"), Value: goast.NewIdent("bool")},
			want:     false,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			got := IsBoolType(tc.typeExpr)

			assert.Equal(t, tc.want, got, "IsBoolType(%v) = %v, want %v", tc.typeExpr, got, tc.want)
		})
	}
}

func BenchmarkIsBoolType(b *testing.B) {
	typeExpr := goast.NewIdent("bool")

	b.ResetTimer()
	for b.Loop() {
		_ = IsBoolType(typeExpr)
	}
}

func TestNodeHasPartialAttribute(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name       string
		attributes []ast_domain.HTMLAttribute
		want       bool
	}{
		{
			name:       "no attributes",
			attributes: nil,
			want:       false,
		},
		{
			name: "attribute named partial",
			attributes: []ast_domain.HTMLAttribute{
				{Name: "partial", Value: "my-partial"},
			},
			want: true,
		},
		{
			name: "attribute named class only",
			attributes: []ast_domain.HTMLAttribute{
				{Name: "class", Value: "container"},
			},
			want: false,
		},
		{
			name: "multiple attributes including partial",
			attributes: []ast_domain.HTMLAttribute{
				{Name: "id", Value: "main"},
				{Name: "partial", Value: "header"},
				{Name: "class", Value: "wrapper"},
			},
			want: true,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			node := &ast_domain.TemplateNode{
				Attributes: tc.attributes,
			}

			got := nodeHasPartialAttribute(node)
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestShouldUseWidthDescriptors(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name   string
		srcset []ast_domain.ResponsiveVariantMetadata
		want   bool
	}{
		{
			name:   "all variants have width returns true",
			srcset: []ast_domain.ResponsiveVariantMetadata{{Width: 100}, {Width: 200}},
			want:   true,
		},
		{
			name:   "one variant missing width returns false",
			srcset: []ast_domain.ResponsiveVariantMetadata{{Width: 100}, {Width: 0}},
			want:   false,
		},
		{
			name:   "empty slice returns true",
			srcset: []ast_domain.ResponsiveVariantMetadata{},
			want:   true,
		},
		{
			name:   "single variant with width returns true",
			srcset: []ast_domain.ResponsiveVariantMetadata{{Width: 320}},
			want:   true,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := shouldUseWidthDescriptors(tc.srcset)
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestBuildSrcsetValue(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name                string
		want                string
		srcset              []ast_domain.ResponsiveVariantMetadata
		useWidthDescriptors bool
	}{
		{
			name: "width descriptors",
			srcset: []ast_domain.ResponsiveVariantMetadata{
				{URL: "/img/sm.jpg", Width: 320, Density: "1x"},
				{URL: "/img/lg.jpg", Width: 640, Density: "2x"},
			},
			useWidthDescriptors: true,
			want:                "/img/sm.jpg 320w, /img/lg.jpg 640w",
		},
		{
			name: "density descriptors",
			srcset: []ast_domain.ResponsiveVariantMetadata{
				{URL: "/img/sm.jpg", Width: 0, Density: "1x"},
				{URL: "/img/lg.jpg", Width: 0, Density: "2x"},
			},
			useWidthDescriptors: false,
			want:                "/img/sm.jpg 1x, /img/lg.jpg 2x",
		},
		{
			name:                "empty srcset",
			srcset:              []ast_domain.ResponsiveVariantMetadata{},
			useWidthDescriptors: true,
			want:                "",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := buildSrcsetValue(tc.srcset, tc.useWidthDescriptors)
			assert.Equal(t, tc.want, got)
		})
	}
}
