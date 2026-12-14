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

package schemagen_domain

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestScanImports(t *testing.T) {
	content := "package order\n\nschema order\n\nimport \"a.pwk\"\n  import alias_1 \"b.pwk\"\nimportant \"c.pwk\"\nimport x\nimport \"unterminated\n\n@root\nimport \"after.pwk\"\n"

	assert.Equal(t, []importDeclaration{
		{path: "a.pwk", line: 5, column: 1},
		{path: "b.pwk", line: 6, column: 3},
	}, scanImports([]byte(content)))
	assert.Nil(t, scanImports(nil))
}

func TestNewImportedFiles_TracesTransitiveImports(t *testing.T) {
	entry := []byte("import \"left.pwk\"\nimport \"right.pwk\"\n")
	files := map[string][]byte{
		"left.pwk":  []byte("import \"base.pwk\"\n"),
		"right.pwk": []byte("import \"base.pwk\"\n"),
		"base.pwk":  []byte("type Base struct {}\n"),
	}

	imported := newImportedFiles(entry, files)

	origin, found := imported.origin("base.pwk")
	assert.True(t, found)
	assert.Equal(t, 1, origin.line)
	origin, _ = imported.origin("right.pwk")
	assert.Equal(t, 2, origin.line)
	_, found = imported.origin("other.pwk")
	assert.False(t, found)
	_, found = imported.origin("")
	assert.False(t, found)
	assert.Equal(t, []string{"base.pwk", "left.pwk", "right.pwk"}, imported.paths())
	assert.Equal(t, files, imported.contents())

	var none *importedFiles
	assert.Nil(t, newImportedFiles(entry, nil))
	assert.Nil(t, none.paths())
	assert.Nil(t, none.contents())
	_, found = none.origin("base.pwk")
	assert.False(t, found)
}
