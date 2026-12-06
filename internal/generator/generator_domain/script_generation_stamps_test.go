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

package generator_domain

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type stampedStore struct {
	stamps  *ScriptGenerationStamps
	scripts map[string]string
	fail    map[string]bool
	mu      sync.Mutex
}

type heldScripts struct {
	err     error
	held    map[string]struct{}
	lookups [][]string
	mu      sync.Mutex
}

func (h *heldScripts) UnchangedScripts(_ context.Context, scripts []CompiledScript) (map[string]struct{}, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	ids := make([]string, 0, len(scripts))
	unchanged := map[string]struct{}{}
	for _, script := range scripts {
		ids = append(ids, script.ID)
		if _, found := h.held[script.ID]; found {
			unchanged[script.ID] = struct{}{}
		}
	}
	h.lookups = append(h.lookups, ids)
	return unchanged, h.err
}

func newStampedStore() *stampedStore {
	return &stampedStore{stamps: NewScriptGenerationStamps(), scripts: map[string]string{}, fail: map[string]bool{}}
}

func (s *stampedStore) store(ctx context.Context, generation uint64, scripts ...CompiledScript) error {
	return s.stamps.Store(ctx, generation, scripts, &heldScripts{}, func(_ context.Context, script CompiledScript) error {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.fail[script.ID] {
			return errors.New("upsert failed")
		}
		s.scripts[script.ID] = string(script.Code)
		return nil
	})
}

func script(id, code string) CompiledScript {
	return CompiledScript{ID: id, Code: []byte(code)}
}

func TestScriptGenerationStamps_AnOlderGenerationNeverOverwritesANewerOne(t *testing.T) {
	t.Parallel()

	store := newStampedStore()
	require.NoError(t, store.store(t.Context(), 3, script("pk-js/a.js", "a3")))
	require.NoError(t, store.store(t.Context(), 2, script("pk-js/a.js", "a2"), script("pk-js/b.js", "b2")))

	assert.Equal(t, map[string]string{"pk-js/a.js": "a3", "pk-js/b.js": "b2"}, store.scripts,
		"the older generation stores only the script no newer generation stored")
	assert.Equal(t, uint64(3), store.stamps.Generation("pk-js/a.js"))
	assert.Equal(t, uint64(2), store.stamps.Generation("pk-js/b.js"))

	require.NoError(t, store.store(t.Context(), 3, script("pk-js/a.js", "a3 again")))
	assert.Equal(t, "a3 again", store.scripts["pk-js/a.js"], "the same generation may store again")

	require.NoError(t, store.store(t.Context(), 4, script("pk-js/a.js", "a4")))
	assert.Equal(t, "a4", store.scripts["pk-js/a.js"])
}

func TestScriptGenerationStamps_RefusesGenerationZero(t *testing.T) {
	t.Parallel()

	store := newStampedStore()

	require.ErrorIs(t, store.store(t.Context(), 0, script("pk-js/a.js", "a")), errUnnumberedGeneration)
	assert.Empty(t, store.scripts)
}

func TestScriptGenerationStamps_AFailedStoreIsNotStamped(t *testing.T) {
	t.Parallel()

	store := newStampedStore()
	store.fail["pk-js/a.js"] = true

	err := store.store(t.Context(), 5, script("pk-js/a.js", "a5"), script("pk-js/b.js", "b5"))

	require.ErrorContains(t, err, "pk-js/a.js")
	assert.Zero(t, store.stamps.Generation("pk-js/a.js"))
	assert.Equal(t, map[string]string{"pk-js/b.js": "b5"}, store.scripts, "every script after a failure is still attempted")
	assert.Equal(t, uint64(5), store.stamps.Generation("pk-js/b.js"))

	delete(store.fail, "pk-js/a.js")
	require.NoError(t, store.store(t.Context(), 4, script("pk-js/a.js", "a4")))
	assert.Equal(t, "a4", store.scripts["pk-js/a.js"], "an unstamped ID accepts any generation")
}

func TestScriptGenerationStamps_SkipsScriptsWithoutAnID(t *testing.T) {
	t.Parallel()

	store := newStampedStore()

	require.NoError(t, store.store(t.Context(), 1, CompiledScript{}))
	assert.Empty(t, store.scripts)
}

func TestScriptGenerationStamps_ConcurrentGenerationsKeepTheNewest(t *testing.T) {
	t.Parallel()

	store := newStampedStore()
	var wg sync.WaitGroup
	for generation := uint64(1); generation <= 32; generation++ {
		wg.Go(func() {
			assert.NoError(t, store.store(t.Context(), generation, script("pk-js/a.js", string(rune('a'+generation)))))
		})
	}
	wg.Wait()

	assert.Equal(t, uint64(32), store.stamps.Generation("pk-js/a.js"))
	assert.Equal(t, string(rune('a'+32)), store.scripts["pk-js/a.js"])
}

func TestScriptGenerationStamps_JoinsEveryFailure(t *testing.T) {
	t.Parallel()

	store := newStampedStore()
	store.fail["pk-js/a.js"] = true
	store.fail["pk-js/c.js"] = true

	err := store.store(t.Context(), 2, script("pk-js/a.js", "a"), script("pk-js/b.js", "b"), script("pk-js/c.js", "c"))

	require.ErrorContains(t, err, "pk-js/a.js")
	require.ErrorContains(t, err, "pk-js/c.js")
	assert.Equal(t, map[string]string{"pk-js/b.js": "b"}, store.scripts)
}

func TestScriptGenerationStamps_GenerationDoesNotWaitForAStore(t *testing.T) {
	t.Parallel()

	stamps := NewScriptGenerationStamps()
	read := make(chan uint64, 1)

	err := stamps.Store(t.Context(), 1, []CompiledScript{script("pk-js/a.js", "a")}, &heldScripts{}, func(context.Context, CompiledScript) error {
		go func() { read <- stamps.Generation("pk-js/a.js") }()
		select {
		case generation := <-read:
			assert.Zero(t, generation)
		case <-time.After(10 * time.Second):
			assert.Fail(t, "Generation waited for a store in progress")
		}
		return nil
	})

	require.NoError(t, err)
	assert.Equal(t, uint64(1), stamps.Generation("pk-js/a.js"))
}

func TestScriptGenerationStamps_StoresOnlyChangedCode(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		later      CompiledScript
		generation uint64
		wantStored bool
	}{
		{name: "the same code in a newer generation is only stamped", later: script("pk-js/a.js", "a"), generation: 2, wantStored: false},
		{name: "changed code in a newer generation is stored", later: script("pk-js/a.js", "a changed"), generation: 2, wantStored: true},
		{name: "the same code in the same generation is only stamped", later: script("pk-js/a.js", "a"), generation: 1, wantStored: false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			stamps := NewScriptGenerationStamps()
			stores := 0
			count := func(context.Context, CompiledScript) error {
				stores++
				return nil
			}
			require.NoError(t, stamps.Store(t.Context(), 1, []CompiledScript{script("pk-js/a.js", "a")}, &heldScripts{}, count))

			require.NoError(t, stamps.Store(t.Context(), tc.generation, []CompiledScript{tc.later}, &heldScripts{}, count))

			assert.Equal(t, tc.wantStored, stores == 2)
			assert.Equal(t, tc.generation, stamps.Generation("pk-js/a.js"))
		})
	}
}

func TestScriptGenerationStamps_AFailedStoreIsStoredAgainWithTheSameCode(t *testing.T) {
	t.Parallel()

	store := newStampedStore()
	store.fail["pk-js/a.js"] = true
	require.Error(t, store.store(t.Context(), 1, script("pk-js/a.js", "a")))
	store.fail["pk-js/a.js"] = false

	require.NoError(t, store.store(t.Context(), 2, script("pk-js/a.js", "a")))

	assert.Equal(t, "a", store.scripts["pk-js/a.js"])
}

func TestScriptGenerationStamps_SkipsScriptsTheSinkAlreadyHolds(t *testing.T) {
	t.Parallel()

	tests := []struct {
		lookupErr   error
		held        map[string]struct{}
		name        string
		wantStored  []string
		wantLookups int
	}{
		{
			name:        "a fresh process stores nothing the sink holds unchanged",
			held:        map[string]struct{}{"pk-js/a.js": {}, "pk-js/b.js": {}},
			wantStored:  nil,
			wantLookups: 1,
		},
		{
			name:        "a changed or missing script is stored",
			held:        map[string]struct{}{"pk-js/a.js": {}},
			wantStored:  []string{"pk-js/b.js"},
			wantLookups: 1,
		},
		{
			name:        "a failed lookup stores every script",
			held:        map[string]struct{}{"pk-js/a.js": {}},
			lookupErr:   errors.New("registry unavailable"),
			wantStored:  []string{"pk-js/a.js", "pk-js/b.js"},
			wantLookups: 1,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			stamps := NewScriptGenerationStamps()
			held := &heldScripts{held: tc.held, err: tc.lookupErr}
			var stored []string
			record := func(_ context.Context, script CompiledScript) error {
				stored = append(stored, script.ID)
				return nil
			}
			scripts := []CompiledScript{script("pk-js/a.js", "a"), script("pk-js/b.js", "b"), script("", "no id")}

			require.NoError(t, stamps.Store(t.Context(), 1, scripts, held, record))
			require.NoError(t, stamps.Store(t.Context(), 2, scripts, held, record))

			assert.Equal(t, tc.wantStored, stored, "the second generation stores nothing: its code is stamped")
			assert.Len(t, held.lookups, tc.wantLookups, "one lookup per generation with scripts left to store")
			assert.Equal(t, []string{"pk-js/a.js", "pk-js/b.js"}, held.lookups[0], "one lookup covers every script left to store")
			assert.Equal(t, uint64(2), stamps.Generation("pk-js/a.js"))
			assert.Equal(t, uint64(2), stamps.Generation("pk-js/b.js"))
		})
	}
}

func TestScriptGenerationStamps_ACancelledLookupStoresNothing(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithCancelCause(t.Context())
	cause := errors.New("build superseded")
	cancel(cause)
	stores := 0

	err := NewScriptGenerationStamps().Store(ctx, 1, []CompiledScript{script("pk-js/a.js", "a")},
		&heldScripts{err: context.Canceled}, func(context.Context, CompiledScript) error {
			stores++
			return nil
		})

	require.ErrorIs(t, err, cause)
	assert.Zero(t, stores)
}
