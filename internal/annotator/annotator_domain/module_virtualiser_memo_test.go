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
	"path/filepath"
	"reflect"
	"slices"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func memoTestHarness(t *testing.T, scripts map[string]string) *virtualiserTestHarness {
	t.Helper()
	h := newVirtualiserTestHarness(t, "my-module", "/project")
	for name, script := range scripts {
		path := filepath.Join("/project", "pages", name)
		h.addComponent(path, script)
		h.graph.AllSourceContents[path] = []byte(script)
	}
	return h
}

func TestVirtualisationMemoRewritesOnlyChangedComponents(t *testing.T) {
	t.Parallel()

	scripts := map[string]string{"a.pk": "package main\n\nvar A = 1\n", "b.pk": "package main\n\nvar B = 1\n"}
	memo := newVirtualisationMemo(16, 0)

	first := memoTestHarness(t, scripts)
	firstModule, err := NewModuleVirtualiser(first.resolver, first.pathsConfig, withVirtualisationMemo(memo)).
		Virtualise(t.Context(), first.graph, first.originalGoFiles, first.makeEntryPoints())
	require.NoError(t, err)
	require.Equal(t, uint64(2), memo.rewrites.Stats().Misses)

	second := memoTestHarness(t, scripts)
	secondModule, err := NewModuleVirtualiser(second.resolver, second.pathsConfig, withVirtualisationMemo(memo)).
		Virtualise(t.Context(), second.graph, second.originalGoFiles, second.makeEntryPoints())
	require.NoError(t, err)
	assert.Equal(t, uint64(2), memo.rewrites.Stats().Misses, "an unchanged build rewrites nothing")
	assert.Equal(t, firstModule.SourceOverlay, secondModule.SourceOverlay, "memoised overlays are byte-identical")

	scripts["b.pk"] = "package main\n\nvar B = 2\n"
	third := memoTestHarness(t, scripts)
	thirdModule, err := NewModuleVirtualiser(third.resolver, third.pathsConfig, withVirtualisationMemo(memo)).
		Virtualise(t.Context(), third.graph, third.originalGoFiles, third.makeEntryPoints())
	require.NoError(t, err)
	assert.Equal(t, uint64(3), memo.rewrites.Stats().Misses, "a body edit rewrites one component")

	fresh := memoTestHarness(t, scripts)
	freshModule, err := NewModuleVirtualiser(fresh.resolver, fresh.pathsConfig).
		Virtualise(t.Context(), fresh.graph, fresh.originalGoFiles, fresh.makeEntryPoints())
	require.NoError(t, err)
	assert.Equal(t, freshModule.SourceOverlay, thirdModule.SourceOverlay, "the memo never changes the virtual files")
}

func TestVirtualisationMemoIsSafeAcrossConcurrentBuilds(t *testing.T) {
	t.Parallel()

	scripts := map[string]string{"a.pk": "package main\n\nvar A = 1\n", "b.pk": "package main\n\nvar B = 1\n"}
	memo := newVirtualisationMemo(16, 0)
	var wg sync.WaitGroup
	for range 8 {
		h := memoTestHarness(t, scripts)
		wg.Go(func() {
			_, err := NewModuleVirtualiser(h.resolver, h.pathsConfig, withVirtualisationMemo(memo)).
				Virtualise(t.Context(), h.graph, h.originalGoFiles, h.makeEntryPoints())
			assert.NoError(t, err)
		})
	}
	wg.Wait()
}

func TestVirtualisationMemoIsBounded(t *testing.T) {
	t.Parallel()

	memo := newVirtualisationMemo(2, 0)
	for _, key := range []string{"a", "b", "c"} {
		memo.store(t.Context(), key, &virtualisedComponent{})
	}

	_, keptOldest := memo.lookup("a")
	_, keptNewest := memo.lookup("c")
	assert.False(t, keptOldest)
	assert.True(t, keptNewest)
}

func TestVirtualisationMemoIsBoundedInBytes(t *testing.T) {
	t.Parallel()

	memo := newVirtualisationMemo(16, 0)
	perEntry := defaultVirtualisationMemoBytes / 3
	printed := make([]byte, perEntry/(1+syntaxBytesPerSourceByte))
	for _, key := range []string{"a", "b", "c", "d"} {
		memo.store(t.Context(), key, &virtualisedComponent{printed: printed})
	}
	memo.store(t.Context(), "huge", &virtualisedComponent{printed: make([]byte, defaultVirtualisationMemoBytes)})

	_, keptOldest := memo.lookup("a")
	_, keptNewest := memo.lookup("d")
	_, keptHuge := memo.lookup("huge")
	assert.False(t, keptOldest, "the least recently used rewrite goes once the bytes are full")
	assert.True(t, keptNewest)
	assert.False(t, keptHuge, "a rewrite larger than the whole bound is refused")
	assert.LessOrEqual(t, memo.rewrites.Stats().Bytes, int64(defaultVirtualisationMemoBytes))
}

func TestVirtualisationKeyCoversEveryContextInput(t *testing.T) {
	t.Parallel()

	keyed := []string{"graph", "virtualModule", "resolver", "defaultRenderComponents"}
	exempt := []string{"originalGoFiles", "pathsConfig", "entryPoints", "memo", "printed"}
	contextType := reflect.TypeFor[virtualisationContext]()
	fields := make([]string, 0, contextType.NumField())
	for field := range contextType.Fields() {
		fields = append(fields, field.Name)
	}

	assert.ElementsMatch(t, slices.Concat(keyed, exempt), fields,
		"a new virtualisation input must be added to virtualisationKey or listed as exempt with the reason it does not reach the rewriter")
}
