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

package inspector_domain

import (
	goast "go/ast"
	"testing"

	"github.com/stretchr/testify/assert"
	"piko.sh/goastutil"
	"piko.sh/piko/internal/inspector/inspector_dto"
)

func TestFieldCanonicalTypeString(t *testing.T) {
	t.Parallel()

	declared := &goast.StarExpr{X: &goast.SelectorExpr{X: goast.NewIdent("m"), Sel: goast.NewIdent("User")}}
	field := &inspector_dto.Field{TypeString: "*m.User", CanonicalTypeString: "*example.org/models.User"}
	typeParameter := goast.NewIdent("T")

	testCases := []struct {
		field       *inspector_dto.Field
		declared    goast.Expr
		substituted goast.Expr
		name        string
		expected    string
	}{
		{name: "unsubstituted field keeps its canonical type", field: field, declared: declared, substituted: declared, expected: "*example.org/models.User"},
		{name: "equal substitution keeps its canonical type", field: field, declared: declared, substituted: &goast.StarExpr{X: &goast.SelectorExpr{X: goast.NewIdent("m"), Sel: goast.NewIdent("User")}}, expected: "*example.org/models.User"},
		{name: "substituted type parameter has no canonical type", field: &inspector_dto.Field{TypeString: "T", CanonicalTypeString: "T"}, declared: typeParameter, substituted: goast.NewIdent("int"), expected: ""},
		{name: "field without canonical type", field: &inspector_dto.Field{TypeString: "*m.User"}, declared: declared, substituted: declared, expected: ""},
		{name: "nil field", field: nil, declared: declared, substituted: declared, expected: ""},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, testCase.expected, fieldCanonicalTypeString(testCase.field, testCase.declared, testCase.substituted, nil))
		})
	}
}

func TestFieldCanonicalTypeString_SubstitutesCanonicalArguments(t *testing.T) {
	field := &inspector_dto.Field{Name: "Items", TypeString: "[]T", CanonicalTypeString: "[]T"}
	declared := goastutil.TypeStringToAST("[]T")
	substituted := goastutil.TypeStringToAST("[]dto.Member")

	assert.Equal(t, "[]example.org/dto.Member", fieldCanonicalTypeString(field, declared, substituted, map[string]string{"T": "example.org/dto.Member"}))
	assert.Empty(t, fieldCanonicalTypeString(field, declared, substituted, nil))
	assert.Empty(t, fieldCanonicalTypeString(field, declared, substituted, map[string]string{"T": "example.org/dto.Other"}))
}

func TestCanonicalArgumentsFor(t *testing.T) {
	box := &inspector_dto.Type{Name: "Box", TypeParams: []string{"T"}}
	inherited := map[string]string{"K": "string"}

	assert.Equal(t, map[string]string{"K": "string", "T": "example.org/dto.Member"}, canonicalArgumentsFor(inherited, box, "*example.org/fields.Box[example.org/dto.Member]"))
	assert.Equal(t, inherited, canonicalArgumentsFor(inherited, box, "example.org/fields.Box"))
}
