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

package daemon_frontend

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestFrameworkURLsRespectHostAndDistMount(t *testing.T) {
	stable := NewFrameworkAssetsAt(true, Stable, "/static")
	normal := NewFrameworkAssetsAt(false, ContentAddressed, "/static")
	minified := NewFrameworkAssetsAt(true, ContentAddressed, "/static")
	require.Empty(t, stable.ImportMap())
	require.Equal(t, CoreServeURL, stable.PageURL(CoreServeURL))
	require.NotEqual(t, normal.PageCacheKey(), minified.PageCacheKey())
	require.NotEqual(t, stable.PageCacheKey(), minified.PageCacheKey())
	require.Equal(t, minified.PageCacheKey(), NewFrameworkAssetsAt(true, ContentAddressed, "/static").PageCacheKey())
	for _, a := range []*FrameworkAssets{normal, minified} {
		var m struct{ Imports map[string]string }
		require.NoError(t, json.Unmarshal([]byte(a.ImportMap()), &m))
		target := m.Imports[CoreServeURL]
		require.True(t, strings.HasPrefix(target, "/static/ppframework.core."))
		p, immutable := a.Resolve(strings.TrimPrefix(target, "/static/"))
		require.True(t, immutable)
		require.Equal(t, a.ServedAssetPath(CoreAssetPath), p)
	}
}
