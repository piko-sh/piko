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

//go:build !js

package daemon_frontend

import (
	"crypto/sha1"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// The release build embeds only packed maps. Comparing every file against its
// authored bytes catches a stale pack even if the frontend was built piecemeal.
func TestPackedFrameworkSourceMaps(t *testing.T) {
	files, err := filepath.Glob("built/*.map")
	require.NoError(t, err)
	require.NotEmpty(t, files)
	assets := NewFrameworkAssets(false, Stable)
	require.NoError(t, assets.InitAssetStore(t.Context()))
	for _, file := range files {
		t.Run(filepath.Base(file), func(t *testing.T) {
			source, err := os.ReadFile(file)
			require.NoError(t, err)
			_, found := assets.GetAsset(t.Context(), file+".gz")
			require.False(t, found, "the stored copy is private")
			require.Equal(t, file, assets.DetermineBestAssetPath(t.Context(), file, "br, gzip"))
			identity, ok := assets.GetAsset(t.Context(), file)
			require.True(t, ok)
			require.Empty(t, identity.Encoding)
			require.Equal(t, source, identity.Content)
			require.Equal(t, fmt.Sprintf(`"%x"`, sha1.Sum(source)), identity.ETag)
			cached, ok := assets.GetAsset(t.Context(), file)
			require.True(t, ok)
			require.Same(t, identity, cached)
		})
	}
}

// Check that adding another file type to a browser build cannot silently omit it from a
// binary. Raw maps have a packed representation, all other runtime files are embedded.
func TestBuiltFrameworkFilesAreAvailable(t *testing.T) {
	files, err := os.ReadDir("built")
	require.NoError(t, err)
	for _, file := range files {
		name := "built/" + file.Name()
		if strings.HasSuffix(name, ".map") {
			name += ".gz"
		}
		_, err := fs.Stat(EmbeddedFrontendTemplates, name)
		require.NoError(t, err, "embed the framework asset %s", name)
	}
}
