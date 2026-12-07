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

package annotator_domain

import (
	"go/parser"
	"go/token"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestHasPrimitiveQueryProps(t *testing.T) {
	t.Parallel()

	assert.False(t, hasPrimitiveQueryProps(nil))

	testCases := []struct {
		name   string
		source string
		want   bool
	}{
		{
			name: "non-pointer primitive query prop",
			source: `package p
type Props struct {
	Page int ` + "`query:\"page\"`" + `
}
`,
			want: true,
		},
		{
			name: "string query prop alongside prop tag",
			source: `package p
type Props struct {
	Query string ` + "`prop:\"query\" query:\"q\"`" + `
}
`,
			want: true,
		},
		{
			name: "pointer-only query prop is excluded",
			source: `package p
type Props struct {
	Q *string ` + "`query:\"q\"`" + `
}
`,
			want: false,
		},
		{
			name: "slice-only query prop is excluded",
			source: `package p
type Props struct {
	Tags []string ` + "`query:\"tags\"`" + `
}
`,
			want: false,
		},
		{
			name: "empty query tag value is excluded",
			source: `package p
type Props struct {
	Page int ` + "`query:\"\"`" + `
}
`,
			want: false,
		},
		{
			name: "unnamed embedded field is excluded",
			source: `package p
type Props struct {
	string ` + "`query:\"s\"`" + `
}
`,
			want: false,
		},
		{
			name: "no query tags",
			source: `package p
type Props struct {
	Title string
}
`,
			want: false,
		},
		{
			name: "different struct name is ignored",
			source: `package p
type Other struct {
	Page int ` + "`query:\"page\"`" + `
}
`,
			want: false,
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			file, err := parser.ParseFile(token.NewFileSet(), "component.go", testCase.source, 0)
			require.NoError(t, err)
			assert.Equal(t, testCase.want, hasPrimitiveQueryProps(file))
		})
	}
}

func TestModuleVirtualiser_RecordsHasPrimitiveQueryProps(t *testing.T) {
	t.Parallel()

	const moduleName = "example.com/query-props-app"
	baseDir := t.TempDir()
	harness := newVirtualiserTestHarness(t, moduleName, baseDir)

	withQueryPath := filepath.Join(baseDir, "partials", "search.pk")
	withoutQueryPath := filepath.Join(baseDir, "partials", "static.pk")

	harness.addComponent(withQueryPath, `package search
type Props struct {
	Page int `+"`query:\"page\"`"+`
}
`)
	harness.addComponent(withoutQueryPath, `package static
type Props struct {
	Title string
}
`)

	virtualiser := NewModuleVirtualiser(harness.resolver, harness.pathsConfig)

	for range 2 {
		result, err := virtualiser.Virtualise(t.Context(), harness.graph, harness.originalGoFiles, harness.makeEntryPoints())
		require.NoError(t, err)

		withQueryComp := result.ComponentsByHash[buildAliasFromPath(withQueryPath)]
		require.NotNil(t, withQueryComp)
		assert.True(t, withQueryComp.HasPrimitiveQueryProps)

		withoutQueryComp := result.ComponentsByHash[buildAliasFromPath(withoutQueryPath)]
		require.NotNil(t, withoutQueryComp)
		assert.False(t, withoutQueryComp.HasPrimitiveQueryProps)
	}
}
