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

package annotationparity

import (
	goast "go/ast"
	"testing"

	"github.com/stretchr/testify/assert"
)

type parityNode struct {
	Expression goast.Expr
	Value      any
	Labels     map[string]int
	Next       *parityNode
	Callback   func()
	Name       string
	hidden     string
	Children   []*parityNode
}

func TestDifference_EqualValuesHaveNoDifference(t *testing.T) {
	t.Parallel()

	original := &parityNode{
		Name:       "root",
		Expression: &goast.StarExpr{X: goast.NewIdent("Item")},
		Value:      3,
		Labels:     map[string]int{"b": 2, "a": 1},
		Children:   []*parityNode{{Name: "child"}},
		Callback:   func() {},
		hidden:     "original",
	}
	reloaded := &parityNode{
		Name:       "root",
		Expression: &goast.StarExpr{X: &goast.Ident{Name: "Item", NamePos: 42}},
		Value:      float64(3),
		Labels:     map[string]int{"a": 1, "b": 2},
		Children:   []*parityNode{{Name: "child", Children: []*parityNode{}}},
		hidden:     "reloaded",
	}

	assert.Empty(t, Difference(original, reloaded))
	assert.Empty(t, Difference(nil, nil))
}

func TestDifference_NamesThePathOfTheFirstDifference(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		original *parityNode
		reloaded *parityNode
		name     string
		want     string
	}{
		{name: "scalar field", original: &parityNode{Name: "a"}, reloaded: &parityNode{Name: "b"}, want: "$.Name: a versus b"},
		{name: "slice length", original: &parityNode{Children: []*parityNode{{}}}, reloaded: &parityNode{}, want: "$.Children: length 1 versus 0"},
		{name: "nested element", original: &parityNode{Children: []*parityNode{{Name: "x"}}}, reloaded: &parityNode{Children: []*parityNode{{Name: "y"}}}, want: "$.Children[0].Name: x versus y"},
		{name: "nil pointer", original: &parityNode{Next: &parityNode{}}, reloaded: &parityNode{}, want: "$.Next: nil versus non-nil (original nil: false)"},
		{name: "map size", original: &parityNode{Labels: map[string]int{"a": 1}}, reloaded: &parityNode{}, want: "$.Labels: 1 entries versus 0"},
		{name: "map key", original: &parityNode{Labels: map[string]int{"a": 1}}, reloaded: &parityNode{Labels: map[string]int{"b": 1}}, want: "$.Labels[a]: missing after the round trip"},
		{name: "map value", original: &parityNode{Labels: map[string]int{"a": 1}}, reloaded: &parityNode{Labels: map[string]int{"a": 2}}, want: "$.Labels[a]: 1 versus 2"},
		{name: "interface nil", original: &parityNode{Value: 1}, reloaded: &parityNode{}, want: "$.Value: nil versus non-nil (original nil: false)"},
		{name: "interface number", original: &parityNode{Value: 1}, reloaded: &parityNode{Value: 1.5}, want: "$.Value: 1 versus 1.5"},
		{name: "interface type", original: &parityNode{Value: "1"}, reloaded: &parityNode{Value: 1}, want: "$.Value: type string versus int"},
		{name: "go expression", original: &parityNode{Expression: goast.NewIdent("A")}, reloaded: &parityNode{Expression: goast.NewIdent("B")}, want: "$.Expression: A versus B"},
		{name: "nil go expression", original: &parityNode{Expression: (*goast.Ident)(nil)}, reloaded: &parityNode{Expression: goast.NewIdent("B")}, want: "$.Expression: <nil> versus B"},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, testCase.want, Difference(testCase.original, testCase.reloaded))
		})
	}
}

func TestDifference_ReportsAMissingSide(t *testing.T) {
	t.Parallel()

	assert.Equal(t, "$: one side is missing", Difference(nil, &parityNode{}))
}

func TestDifference_ComparesCyclicValuesOnce(t *testing.T) {
	t.Parallel()

	original := &parityNode{Name: "loop"}
	original.Next = original
	reloaded := &parityNode{Name: "loop"}
	reloaded.Next = reloaded

	assert.Empty(t, Difference(original, reloaded))
}

func TestDifference_StopsBeyondTheDepthBound(t *testing.T) {
	t.Parallel()

	deep := func() *parityNode {
		root := &parityNode{}
		current := root
		for range maxDifferenceDepth + 1 {
			current.Next = &parityNode{}
			current = current.Next
		}
		return root
	}

	assert.Contains(t, Difference(deep(), deep()), "nested beyond the comparison bound")
}
