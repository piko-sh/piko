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

package quickpackages

import (
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	digestSource = `package api

import "io"

// Limit is exported.
const Limit = 4

type Reader struct {
	Source io.Reader ` + "`json:\"source\"`" + `
	inner  detail
}

type detail struct{ count int }

type Shape interface {
	Area() float64
}

type Box[T any] struct{ Value T }

func (r *Reader) Read(buffer []byte) (int, error) {
	return r.Source.Read(buffer)
}

func Make() *Reader {
	return &Reader{}
}

func helper() int {
	return 1
}
`
)

func digestOf(t *testing.T, source string) string {
	t.Helper()
	fileSet := token.NewFileSet()
	file, err := parser.ParseFile(fileSet, "api.go", source, parser.SkipObjectResolution)
	require.NoError(t, err)
	config := types.Config{Importer: importer.Default()}
	pkg, err := config.Check("example.com/api", fileSet, []*ast.File{file}, nil)
	require.NoError(t, err)
	digest := apiDigest(fileSet, pkg)
	require.NotEmpty(t, digest)
	return digest
}

func TestAPIDigestIgnoresBodyEditsThatMoveNoDeclaration(t *testing.T) {
	base := digestOf(t, digestSource)
	assert.Equal(t, base, digestOf(t, strings.Replace(digestSource, "return &Reader{}", "return &Reader{Source: nil, inner: detail{count: 12345}}", 1)))
	assert.Equal(t, base, digestOf(t, strings.Replace(digestSource, "return 1\n}\n", "return 100000\n}\n", 1)))
}

func TestAPIDigestFollowsWhatImportersSee(t *testing.T) {
	base := digestOf(t, digestSource)
	edits := map[string][2]string{
		"a line shift moves later declarations":     {"return r.Source.Read(buffer)", "\n\treturn r.Source.Read(buffer)"},
		"a column shift moves a declaration":        {"func Make()", "func  Make()"},
		"a signature change":                        {"func Make() *Reader", "func Make(size int) *Reader"},
		"a struct tag change":                       {"`json:\"source\"`", "`json:\"from\"`"},
		"a constant value change":                   {"const Limit = 4", "const Limit = 5"},
		"an unexported type reached from an export": {"struct{ count int }", "struct{ count int64 }"},
		"an interface method change":                {"Area() float64", "Area() int"},
		"a method result rename":                    {"(int, error) {", "(count int, err error) {"},
	}
	for name, edit := range edits {
		t.Run(name, func(t *testing.T) {
			edited := strings.Replace(digestSource, edit[0], edit[1], 1)
			require.NotEqual(t, digestSource, edited)
			assert.NotEqual(t, base, digestOf(t, edited))
		})
	}
}

func TestAPIDigestIgnoresUnexportedDeclarationsNoExportReaches(t *testing.T) {
	base := digestOf(t, digestSource)
	assert.Equal(t, base, digestOf(t, strings.Replace(digestSource, "func helper() int {", "func helper() int64 {", 1)))
}

func TestAPIDigestOfNoPackageIsEmpty(t *testing.T) {
	assert.Empty(t, apiDigest(token.NewFileSet(), nil))
}
