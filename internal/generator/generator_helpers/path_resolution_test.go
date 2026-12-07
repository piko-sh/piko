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

package generator_helpers

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/ast/ast_domain"
)

func TestResolveModulePath(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name       string
		path       string
		moduleName string
		want       string
	}{
		{
			name:       "non-alias path returned unchanged",
			path:       "partials/card.pk",
			moduleName: "mymodule",
			want:       "partials/card.pk",
		},
		{
			name:       "alias path with module resolved",
			path:       "@/partials/card.pk",
			moduleName: "test_resolve_1",
			want:       "test_resolve_1/partials/card.pk",
		},
		{
			name:       "alias path with empty module returned unchanged",
			path:       "@/partials/card.pk",
			moduleName: "",
			want:       "@/partials/card.pk",
		},
		{
			name:       "just the prefix",
			path:       "@/",
			moduleName: "test_resolve_2",
			want:       "test_resolve_2/",
		},
		{
			name:       "path without @ prefix",
			path:       "regular/path",
			moduleName: "test_resolve_3",
			want:       "regular/path",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			got := ResolveModulePath(tc.path, tc.moduleName)
			assert.Equal(t, tc.want, got)
		})
	}

	t.Run("cache hit returns same result", func(t *testing.T) {
		t.Parallel()

		first := ResolveModulePath("@/components/button.pk", "test_cache_module")
		second := ResolveModulePath("@/components/button.pk", "test_cache_module")
		assert.Equal(t, first, second)
		assert.Equal(t, "test_cache_module/components/button.pk", first)
	})

	t.Run("different paths same module", func(t *testing.T) {
		t.Parallel()

		a := ResolveModulePath("@/a.pk", "test_multi_path")
		b := ResolveModulePath("@/b.pk", "test_multi_path")
		assert.Equal(t, "test_multi_path/a.pk", a)
		assert.Equal(t, "test_multi_path/b.pk", b)
	})
}

func TestResolveModulePathBytesArena(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name       string
		moduleName string
		parts      []string
	}{
		{name: "alias in first piece", moduleName: "example.com/app", parts: []string{"@/lib/icons/", "home.svg"}},
		{name: "no alias", moduleName: "example.com/app", parts: []string{"/static/", "logo.png"}},
		{name: "empty module name", moduleName: "", parts: []string{"@/lib/", "a.svg"}},
		{name: "alias split across pieces", moduleName: "m", parts: []string{"@", "/lib/", "b.svg"}},
		{name: "alias after empty piece", moduleName: "example.com/app", parts: []string{"", "@/x/", "c.svg"}},
		{name: "only the alias", moduleName: "example.com/app", parts: []string{"@/", ""}},
		{name: "single character module", moduleName: "m", parts: []string{"@/a", "b"}},
		{name: "four pieces", moduleName: "example.com/app", parts: []string{"@/", "a/", "b/", "c.svg"}},
		{name: "all empty", moduleName: "example.com/app", parts: []string{"", ""}},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			arena := ast_domain.GetArena()
			defer ast_domain.PutArena(arena)

			want := ResolveModulePath(strings.Join(testCase.parts, ""), testCase.moduleName)
			got := resolveModulePathBytesArenaByCount(t, arena, testCase.moduleName, testCase.parts)
			assert.Equal(t, want, string(*got))
		})
	}

	t.Run("nil arena falls back to shared byte buffer pool", func(t *testing.T) {
		t.Parallel()

		got2 := ResolveModulePathBytes2Arena(nil, "example.com/app", "@/icons/", "home.svg")
		assert.Equal(t, "example.com/app/icons/home.svg", string(*got2))
		ast_domain.PutByteBuf(got2)

		got3 := ResolveModulePathBytes3Arena(nil, "example.com/app", "@", "/icons/", "star.svg")
		assert.Equal(t, "example.com/app/icons/star.svg", string(*got3))
		ast_domain.PutByteBuf(got3)

		got4 := ResolveModulePathBytes4Arena(nil, "example.com/app", "@/", "a/", "b/", "c.svg")
		assert.Equal(t, "example.com/app/a/b/c.svg", string(*got4))
		ast_domain.PutByteBuf(got4)
	})
}

func resolveModulePathBytesArenaByCount(t *testing.T, arena *ast_domain.RenderArena, moduleName string, parts []string) *[]byte {
	t.Helper()

	switch len(parts) {
	case 2:
		return ResolveModulePathBytes2Arena(arena, moduleName, parts[0], parts[1])
	case 3:
		return ResolveModulePathBytes3Arena(arena, moduleName, parts[0], parts[1], parts[2])
	case 4:
		return ResolveModulePathBytes4Arena(arena, moduleName, parts[0], parts[1], parts[2], parts[3])
	default:
		require.Failf(t, "unsupported part count", "no fixed-arity helper takes %d parts", len(parts))
		return nil
	}
}
