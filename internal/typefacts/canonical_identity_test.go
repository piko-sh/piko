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

package typefacts

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCanonicalIdentity(t *testing.T) {
	testCases := []struct {
		name      string
		plain     string
		canonical string
		identity  string
		known     bool
	}{
		{name: "predeclared type is its own identity", plain: "int", canonical: "", identity: "int", known: true},
		{name: "unqualified composite is its own identity", plain: "map[string][]int", canonical: "", identity: "map[string][]int", known: true},
		{name: "qualified type uses its canonical form", plain: "models.User", canonical: "example.org/app/models.User", identity: "example.org/app/models.User", known: true},
		{name: "composite qualified type uses its canonical form", plain: "map[m.Key][]*m.User", canonical: "map[example.org/m.Key][]*example.org/m.User", identity: "map[example.org/m.Key][]*example.org/m.User", known: true},
		{name: "variadic qualified type keeps its prefix", plain: "func(...m.User)", canonical: "func(...example.org/m.User)", identity: "func(...example.org/m.User)", known: true},
		{name: "qualified type without canonical form is unknown", plain: "models.User", canonical: "", identity: "", known: false},
		{name: "stale canonical form of a pointer is rejected", plain: "models.User", canonical: "*example.org/app/models.User", identity: "", known: false},
		{name: "canonical form of another name is rejected", plain: "models.User", canonical: "example.org/app/models.Account", identity: "", known: false},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			identity, known := CanonicalIdentity(testCase.plain, testCase.canonical)
			assert.Equal(t, testCase.known, known)
			assert.Equal(t, testCase.identity, identity)
		})
	}
}

func TestUnqualified(t *testing.T) {
	testCases := []struct {
		input    string
		expected string
	}{
		{input: "int", expected: "int"},
		{input: "example.org/app/models.User", expected: "User"},
		{input: "map[example.org/a.X][]b.Y", expected: "map[X][]Y"},
		{input: "func(...m.User) (*n.Result, error)", expected: "func(...User) (*Result, error)"},
		{input: "<-chan time.Time", expected: "<-chan Time"},
		{input: "m.Box[n.Item]", expected: "Box[Item]"},
	}

	for _, testCase := range testCases {
		t.Run(testCase.input, func(t *testing.T) {
			assert.Equal(t, testCase.expected, unqualified(testCase.input))
		})
	}
}

func TestSameShape(t *testing.T) {
	assert.True(t, SameShape("[]models.User", "[]example.org/models.User"))
	assert.False(t, SameShape("[]models.User", "example.org/models.User"))
}

func TestAppendQualifiedKeys(t *testing.T) {
	testCases := []struct {
		name      string
		canonical string
		expected  []TypeKey
	}{
		{name: "predeclared", canonical: "int", expected: []TypeKey{}},
		{name: "named", canonical: "example.org/a.X", expected: []TypeKey{{PackagePath: "example.org/a", Name: "X"}}},
		{
			name:      "composite",
			canonical: "map[example.org/a.X][]*gopkg.in/yaml.v3.Node",
			expected:  []TypeKey{{PackagePath: "example.org/a", Name: "X"}, {PackagePath: "gopkg.in/yaml.v3", Name: "Node"}},
		},
		{
			name:      "function with named parameter",
			canonical: "func(item example.org/a.X) ...example.org/b.Y",
			expected:  []TypeKey{{PackagePath: "example.org/a", Name: "X"}, {PackagePath: "example.org/b", Name: "Y"}},
		},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			keys, ok := AppendQualifiedKeys([]TypeKey{}, testCase.canonical)
			require.True(t, ok)
			assert.Equal(t, testCase.expected, keys)
		})
	}
}

func TestCanonicalCollectionParts(t *testing.T) {
	testCases := []struct {
		canonical string
		key       string
		element   string
		ok        bool
	}{
		{canonical: "[]example.org/a.X", element: "example.org/a.X", ok: true},
		{canonical: "*[4]int", element: "int", ok: true},
		{canonical: "map[example.org/a.K[int]][]example.org/b.V", key: "example.org/a.K[int]", element: "[]example.org/b.V", ok: true},
		{canonical: "example.org/a.Box[example.org/b.V]", ok: false},
		{canonical: "map[string", ok: false},
	}
	for _, testCase := range testCases {
		t.Run(testCase.canonical, func(t *testing.T) {
			key, element, ok := CanonicalCollectionParts(testCase.canonical)
			require.Equal(t, testCase.ok, ok)
			assert.Equal(t, testCase.key, key)
			assert.Equal(t, testCase.element, element)
		})
	}
}

func TestCanonicalTypeArguments(t *testing.T) {
	arguments, ok := CanonicalTypeArguments("*example.org/a.Pair[example.org/b.K, map[string][]example.org/c.V[int, bool]]")
	require.True(t, ok)
	assert.Equal(t, []string{"example.org/b.K", "map[string][]example.org/c.V[int, bool]"}, arguments)

	_, ok = CanonicalTypeArguments("[]example.org/a.X")
	assert.False(t, ok)
	_, ok = CanonicalTypeArguments("example.org/a.X")
	assert.False(t, ok)
}

func TestSubstituteCanonical(t *testing.T) {
	arguments := map[string]string{"T": "example.org/b.V", "K": "string"}
	assert.Equal(t, "map[string][]*example.org/b.V", SubstituteCanonical("map[K][]*T", arguments))
	assert.Equal(t, "func(...example.org/b.V) example.org/a.T", SubstituteCanonical("func(...T) example.org/a.T", arguments))
	assert.Equal(t, "int", SubstituteCanonical("int", arguments))
}

func TestSubstituteCanonicalKeepsNamesThatShareAParameterName(t *testing.T) {
	arguments := map[string]string{"T": "int"}
	assert.Equal(t, "struct{T int; U int}", SubstituteCanonical("struct{T T; U T}", arguments))
	assert.Equal(t, "interface{T() int}", SubstituteCanonical("interface{T() T}", arguments))
	assert.Equal(t, "func(T int) int", SubstituteCanonical("func(T T) T", arguments))
	assert.Equal(t, "chan int", SubstituteCanonical("chan T", arguments))
}
