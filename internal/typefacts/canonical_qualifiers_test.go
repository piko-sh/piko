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

	"piko.sh/piko/internal/testutil/allocbudget"
)

func TestAppendQualifiedKeysMatchesTheQualifiedNameSplit(t *testing.T) {
	t.Parallel()

	inputs := []string{
		"", "int", "example.com/models.User", "*example.com/models.User", "[]map[string]example.com/a.B",
		"func(x example.com/a.A, ...example.com/b.B) (example.com/c.C, error)", "chan<- example.com/a.Event",
		"example.com/box.Box[example.com/a.Item, int]", "struct{ Name string; Owner *example.com/a.User }",
		"map[example.com/k.Key]example.com/v.Value", "interface{ Get() example.com/a.User }", "badqualifier.",
	}
	for _, input := range inputs {
		want := []TypeKey{}
		wantOK := true
		for _, qualifiedName := range qualifiedNames(input) {
			packagePath, name, ok := splitQualifiedName(qualifiedName)
			if !ok {
				want, wantOK = nil, false
				break
			}
			want = append(want, TypeKey{PackagePath: packagePath, Name: name})
		}
		got, ok := AppendQualifiedKeys([]TypeKey{}, input)
		assert.Equal(t, wantOK, ok, input)
		assert.Equal(t, want, got, input)
	}
}

func TestAppendQualifiedKeysIntoABufferAllocatesNothing(t *testing.T) {
	testCases := []struct {
		name      string
		canonical string
		keys      int
	}{
		{name: "a predeclared type", canonical: "int", keys: 0},
		{name: "a named type", canonical: "*example.com/models.User", keys: 1},
		{name: "a map of named types", canonical: "map[example.com/k.Key][]example.com/v.Value", keys: 2},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			var buffer [4]TypeKey
			keys, ok := AppendQualifiedKeys(buffer[:0], testCase.canonical)
			require.True(t, ok)
			require.Len(t, keys, testCase.keys)

			allocbudget.Assert(t, allocbudget.Budget{Allocs: 0, Bytes: 0}, func() {
				_, _ = AppendQualifiedKeys(buffer[:0], testCase.canonical)
			})
		})
	}
}

func TestQualifierPaths(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name      string
		plain     string
		canonical string
		expected  map[string]string
		ok        bool
	}{
		{name: "named", plain: "models.User", canonical: "example.org/models.User", expected: map[string]string{"models": "example.org/models"}, ok: true},
		{name: "aliased import", plain: "*m.User", canonical: "*example.org/models.User", expected: map[string]string{"m": "example.org/models"}, ok: true},
		{name: "map of two packages", plain: "map[a.X]b.Y", canonical: "map[example.org/a.X]example.org/b.Y", expected: map[string]string{"a": "example.org/a", "b": "example.org/b"}, ok: true},
		{name: "generic instance", plain: "box.Box[m.User]", canonical: "example.org/box.Box[example.org/models.User]", expected: map[string]string{"box": "example.org/box", "m": "example.org/models"}, ok: true},
		{name: "variadic", plain: "...m.User", canonical: "...example.org/models.User", expected: map[string]string{"m": "example.org/models"}, ok: true},
		{name: "dotted module path", plain: "yaml.Node", canonical: "gopkg.in/yaml.v3.Node", expected: map[string]string{"yaml": "gopkg.in/yaml.v3"}, ok: true},
		{name: "function with names", plain: "func(name string) m.User", canonical: "func(name string) example.org/models.User", expected: map[string]string{"m": "example.org/models"}, ok: true},
		{name: "predeclared", plain: "[]int", canonical: "[]int", expected: map[string]string{}, ok: true},
		{name: "same alias two paths", plain: "map[m.X]m.Y", canonical: "map[example.org/a.X]example.org/b.Y", ok: false},
		{name: "different shape", plain: "m.User", canonical: "int", ok: false},
		{name: "different names", plain: "m.User", canonical: "example.org/models.Account", ok: false},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			paths, ok := QualifierPaths(testCase.plain, testCase.canonical)
			require.Equal(t, testCase.ok, ok)
			if testCase.ok {
				assert.Equal(t, testCase.expected, paths)
			}
		})
	}
}
