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
	"testing"

	"github.com/stretchr/testify/assert"

	"piko.sh/goastutil"
)

func TestQualifyTypeExpressionMatchesRenderingWithAnAlias(t *testing.T) {
	t.Parallel()

	typeStrings := []string{
		"User", "*User", "[]User", "[4]*User", "map[Key][]*Value", "chan<- Event", "<-chan Event",
		"(User)", "func(x User, y int) (Result, error)", "func(...Item)", "interface{ Get() User }",
		"struct{ Name string; Owner *User `json:\"owner\"` }", "Box[User]", "Pair[Key, []Value]",
		"string", "error", "any", "T", "dto.User", "map[string]dto.User", "*Page[T]",
	}
	for _, typeString := range typeStrings {
		expression := ParseTypeExpression(typeString)
		before := goastutil.ASTToTypeString(expression)
		want := goastutil.ASTToTypeString(expression, "models")

		got := goastutil.ASTToTypeString(qualifyTypeExpression(expression, "models"))

		assert.Equal(t, want, got, typeString)
		assert.Equal(t, before, goastutil.ASTToTypeString(expression), "the input is left unchanged: %s", typeString)
	}
}

func TestQualifyTypeExpressionQualifiesEveryNameThatIsNotPredeclared(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		typeString string
		want       string
	}{
		{typeString: "int", want: "int"},
		{typeString: "comparable", want: "comparable"},
		{typeString: "[]error", want: "[]error"},
		{typeString: "User", want: "models.User"},
		{typeString: "slice", want: "models.slice"},
		{typeString: "map[function]slice", want: "map[models.function]models.slice"},
	}
	for _, testCase := range testCases {
		got := goastutil.ASTToTypeString(qualifyTypeExpression(ParseTypeExpression(testCase.typeString), "models"))

		assert.Equal(t, testCase.want, got, testCase.typeString)
	}
}
