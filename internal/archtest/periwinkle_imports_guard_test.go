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

package archtest

import (
	"bufio"
	"bytes"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	embeddedImportsFunction = "Imports"
)

var (
	schemaImportLine = regexp.MustCompile(`^\s*import\s`)
)

func TestPersistedLineagesDoNotImport(t *testing.T) {
	t.Parallel()

	repositoryRoot := mustFindModuleRoot(t)
	for schema := range readListedPeriwinkleSchemas(t, repositoryRoot) {
		if strings.HasSuffix(schema, ".pwk") {
			continue
		}
		directory := filepath.Join(repositoryRoot, filepath.FromSlash(schema))
		entries, err := os.ReadDir(directory)
		require.NoError(t, err, "reading %s", schema)
		for _, entry := range entries {
			if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".pwk") {
				continue
			}
			assert.False(t, schemaImports(t, filepath.Join(directory, entry.Name())),
				"%s/%s imports another schema; a lineage revision must hold every declaration itself",
				schema, entry.Name())
		}
	}
}

func TestImportingSchemasEmbedTheirImports(t *testing.T) {
	t.Parallel()

	repositoryRoot := mustFindModuleRoot(t)
	referenced := readInspectReferences(t, repositoryRoot)
	for schema := range readListedPeriwinkleSchemas(t, repositoryRoot) {
		if !strings.HasSuffix(schema, ".pwk") || !schemaImports(t, filepath.Join(repositoryRoot, filepath.FromSlash(schema))) {
			continue
		}
		imports := embeddedSchemaSource{importPath: pikoModulePath + "/" + path.Dir(schema), function: embeddedImportsFunction}
		if _, pending := inspectPendingSchemas[schema]; pending {
			continue
		}
		_, registered := referenced[imports]
		assert.True(t, registered,
			"%s imports shared schema files, but %s does not pass %s.%s to piko inspect",
			schema, inspectCommandDirectory, imports.importPath, imports.function)
	}
}

func schemaImports(t *testing.T, schemaPath string) bool {
	t.Helper()

	content, err := os.ReadFile(schemaPath)
	require.NoError(t, err, "reading %s", schemaPath)
	scanner := bufio.NewScanner(bytes.NewReader(content))
	for scanner.Scan() {
		if schemaImportLine.MatchString(scanner.Text()) {
			return true
		}
	}
	require.NoError(t, scanner.Err(), "reading %s", schemaPath)
	return false
}
