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

package pwkschema

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSourcesReturnsSharedFiles(t *testing.T) {
	t.Parallel()

	texts, err := Sources(AssetRefPath, LocationPath)
	require.NoError(t, err)
	require.Len(t, texts, 2)
	assert.Contains(t, texts[AssetRefPath], "type AssetReference record")
	assert.Contains(t, texts[LocationPath], "type Location struct")
}

func TestSourcesWithNoPaths(t *testing.T) {
	t.Parallel()

	texts, err := Sources()
	require.NoError(t, err)
	assert.Empty(t, texts)
}

func TestSourcesRejectsUnknownPaths(t *testing.T) {
	t.Parallel()

	for _, importPath := range []string{
		"internal/pwkschema/_shared/missing.pwk",
		"internal/other/_shared/asset_ref.pwk",
		"internal/pwkschema/../pwkschema/_shared/asset_ref.pwk",
		"internal/pwkschema/_shared//asset_ref.pwk",
		"internal/pwkschema/doc.go",
		"",
	} {
		_, err := Sources(importPath)
		require.ErrorIs(t, err, ErrUnknownImport, importPath)
	}
}
