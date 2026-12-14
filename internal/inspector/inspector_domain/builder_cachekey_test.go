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

package inspector_domain

import (
	"testing"

	"github.com/cespare/xxhash/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/inspector/inspector_dto"
)

func TestHashSourceContentsSeparatesPathsFromContents(t *testing.T) {
	t.Parallel()

	digest := func(contents map[string][]byte) uint64 {
		hasher := xxhash.New()
		require.NoError(t, hashSourceContents(hasher, contents))
		return hasher.Sum64()
	}

	assert.NotEqual(t, digest(map[string][]byte{"a": []byte("bc")}), digest(map[string][]byte{"ab": []byte("c")}))
	assert.NotEqual(t, digest(map[string][]byte{"a": []byte("b"), "c": nil}), digest(map[string][]byte{"a": []byte("bc")}))
	assert.Equal(t, digest(map[string][]byte{"a": []byte("b"), "c": []byte("d")}), digest(map[string][]byte{"c": []byte("d"), "a": []byte("b")}))
}

func TestGenerateCacheKeyFollowsTheGoSourceDigest(t *testing.T) {
	t.Parallel()

	request := func(digest string) *inspector_dto.TypeBuildRequest {
		return &inspector_dto.TypeBuildRequest{
			Overlay:        map[string][]byte{"/p/virtual.go": []byte("package p")},
			Universe:       inspector_dto.UniverseKey{ModuleRoot: "/p", Fingerprint: "u"},
			GoSourceDigest: digest,
			Config:         inspector_dto.Config{BaseDir: "/p"},
		}
	}

	first, err := generateCacheKey(t.Context(), request("one"), nil)
	require.NoError(t, err)
	same, err := generateCacheKey(t.Context(), request("one"), nil)
	require.NoError(t, err)
	edited, err := generateCacheKey(t.Context(), request("two"), nil)
	require.NoError(t, err)

	assert.Equal(t, first, same)
	assert.NotEqual(t, first, edited, "a user Go file edit outside the overlay still changes the key")
}
