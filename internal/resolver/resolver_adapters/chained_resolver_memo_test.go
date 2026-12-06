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

package resolver_adapters

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/resolver/resolver_domain"
)

type countingResolver struct {
	resolver_domain.MockResolver
	calls atomic.Int64
}

func newCountingResolver(resolve func(importPath, containingFilePath string) (string, error)) *countingResolver {
	counting := &countingResolver{}
	counting.ResolvePKPathFunc = func(_ context.Context, importPath, containingFilePath string) (string, error) {
		counting.calls.Add(1)
		return resolve(importPath, containingFilePath)
	}
	counting.DetectLocalModuleFunc = func(context.Context) error { return nil }
	return counting
}

func TestChainedResolver_ResolvePKPath_RemembersSuccessfulResolutions(t *testing.T) {
	t.Parallel()

	local := newCountingResolver(func(importPath, _ string) (string, error) { return "/abs/" + importPath, nil })
	chain := NewChainedResolver(local)

	for range 3 {
		path, err := chain.ResolvePKPath(t.Context(), "app/partials/card.pk", "/abs/app/pages/a.pk")
		require.NoError(t, err)
		assert.Equal(t, "/abs/app/partials/card.pk", path)
		path, err = chain.ResolvePKPath(t.Context(), "app/partials/card.pk", "/abs/app/pages/b.pk")
		require.NoError(t, err)
		assert.Equal(t, "/abs/app/partials/card.pk", path)
	}

	assert.Equal(t, int64(1), local.calls.Load(), "a module path resolves the same from every file")
}

func TestChainedResolver_ResolvePKPath_KeysAliasesByTheImportingDirectory(t *testing.T) {
	t.Parallel()

	local := newCountingResolver(func(importPath, containingFilePath string) (string, error) {
		return containingFilePath + ":" + importPath, nil
	})
	chain := NewChainedResolver(local)

	first, err := chain.ResolvePKPath(t.Context(), "@/partials/card.pk", "/one/pages/a.pk")
	require.NoError(t, err)
	sameDirectory, err := chain.ResolvePKPath(t.Context(), "@/partials/card.pk", "/one/pages/b.pk")
	require.NoError(t, err)
	otherModule, err := chain.ResolvePKPath(t.Context(), "@/partials/card.pk", "/two/pages/a.pk")
	require.NoError(t, err)

	assert.Equal(t, first, sameDirectory, "files of one directory share the alias's module")
	assert.Equal(t, "/two/pages/a.pk:@/partials/card.pk", otherModule)
	assert.Equal(t, int64(2), local.calls.Load())
}

func TestChainedResolver_ResolvePKPath_ResolvesFailuresAndRemoteComponentsAgain(t *testing.T) {
	t.Parallel()

	failing := newCountingResolver(func(string, string) (string, error) { return "", errors.New("not listed yet") })
	chain := NewChainedResolver(failing)
	for range 2 {
		_, err := chain.ResolvePKPath(t.Context(), "example.com/lib/card.pk", "")
		require.Error(t, err)
		_, _ = chain.ResolvePKPath(t.Context(), "https://example.com/card.pk", "")
	}

	assert.Equal(t, int64(4), failing.calls.Load())
}

func TestChainedResolver_DetectLocalModule_ForgetsResolutions(t *testing.T) {
	t.Parallel()

	local := newCountingResolver(func(importPath, _ string) (string, error) { return "/abs/" + importPath, nil })
	chain := NewChainedResolver(local)

	_, err := chain.ResolvePKPath(t.Context(), "app/card.pk", "")
	require.NoError(t, err)
	require.NoError(t, chain.DetectLocalModule(t.Context()))
	_, err = chain.ResolvePKPath(t.Context(), "app/card.pk", "")
	require.NoError(t, err)

	assert.Equal(t, int64(2), local.calls.Load())
}

func TestResolvedPKPaths_EmptiesWhenFull(t *testing.T) {
	t.Parallel()

	memo := &resolvedPKPaths{}
	for index := range maxResolvedPKPaths + 1 {
		memo.put(resolvedPKPathKey{importPath: string(rune(index)), containingDirectory: ""}, "/p")
	}

	assert.Len(t, memo.paths, 1, "a full memo starts again rather than growing")
}
