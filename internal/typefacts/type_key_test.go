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

func TestTypeKeyString(t *testing.T) {
	t.Parallel()

	assert.Equal(t, "int", TypeKey{PackagePath: "", Name: "int"}.String())
	assert.Equal(t, "piko.sh/piko/wdk/maths.Decimal", TypeKey{PackagePath: MathsPackagePath, Name: "Decimal"}.String())
}

func TestKeyOfCanonical(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name      string
		canonical string
		expected  TypeKey
		ok        bool
	}{
		{name: "named", canonical: "example.org/app/models.User", expected: TypeKey{PackagePath: "example.org/app/models", Name: "User"}, ok: true},
		{name: "dotted module path", canonical: "gopkg.in/yaml.v3.Node", expected: TypeKey{PackagePath: "gopkg.in/yaml.v3", Name: "Node"}, ok: true},
		{name: "hyphenated path", canonical: "github.com/some-org/lib.Thing", expected: TypeKey{PackagePath: "github.com/some-org/lib", Name: "Thing"}, ok: true},
		{name: "generic instance", canonical: "example.org/box.Box[example.org/a.X]", expected: TypeKey{PackagePath: "example.org/box", Name: "Box"}, ok: true},
		{name: "predeclared", canonical: "int", expected: TypeKey{PackagePath: "", Name: "int"}, ok: true},
		{name: "type parameter", canonical: "T", ok: false},
		{name: "pointer", canonical: "*example.org/a.X", ok: false},
		{name: "slice", canonical: "[]example.org/a.X", ok: false},
		{name: "map", canonical: "map[example.org/a.X]example.org/b.Y", ok: false},
		{name: "receive channel", canonical: "<-chan int", ok: false},
		{name: "function", canonical: "func(int) string", ok: false},
		{name: "empty", canonical: "", ok: false},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			key, ok := KeyOfCanonical(testCase.canonical)
			require.Equal(t, testCase.ok, ok)
			assert.Equal(t, testCase.expected, key)
		})
	}
}
