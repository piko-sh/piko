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

package ast_domain

import (
	"runtime"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRenderArena_GetNodeReturnsAZeroedNodeAfterReset(t *testing.T) {
	t.Parallel()

	arena := GetArena()
	t.Cleanup(func() { PutArena(arena) })

	const dirtyNodes = 4
	for range dirtyNodes {
		node := arena.GetNode()
		node.TextContent = "dirty"
		node.SetRichText([]TextPart{literalPart("dirty")})
		node.TextContentWriter = writerWith(func(dw *DirectWriter) { dw.AppendString("dirty") })
	}

	arena.Reset()

	for range dirtyNodes {
		fresh := arena.GetNode()
		require.NotNil(t, fresh)
		assert.Equal(t, "", fresh.TextContent, "arena nodes must start with no static text")
		assert.Empty(t, fresh.RichText(), "arena nodes must start with no rich text")
		assert.Nil(t, fresh.TextContentWriter, "arena nodes must start with no writer")
	}
}

func TestGetArena_AbandonedOverflowArenaIsGarbageCollected(t *testing.T) {
	ResetArenaPool()
	t.Cleanup(ResetArenaPool)

	held := make([]*RenderArena, 0, arenaPoolMax())
	for range arenaPoolMax() {
		held = append(held, GetArena())
	}
	collected := make(chan struct{})
	func() {
		arena := GetArena()
		runtime.AddCleanup(arena, func(done chan struct{}) { close(done) }, collected)
	}()

	assert.Eventually(t, func() bool {
		runtime.GC()
		select {
		case <-collected:
			return true
		default:
			return false
		}
	}, 5*time.Second, 10*time.Millisecond, "an arena beyond the kept set that is never returned must be freed")
	for _, arena := range held {
		PutArena(arena)
	}
}

func TestGetArena_ManyUnreturnedArenasStayPooledType(t *testing.T) {
	t.Parallel()

	for range 64 {
		arena := GetArena()
		require.NotNil(t, arena)
		assert.False(t, arena.heapFallback, "the pool has no growth ceiling that forces untracked arenas")
	}
}

func TestPutArena_ReturnedArenaSurvivesGarbageCollection(t *testing.T) {
	ResetArenaPool()
	t.Cleanup(ResetArenaPool)

	collected := atomic.Bool{}
	func() {
		arena := GetArena()
		arena.GetNode()
		runtime.AddCleanup(arena, func(flag *atomic.Bool) { flag.Store(true) }, &collected)
		PutArena(arena)
	}()
	for range 5 {
		runtime.GC()
	}

	assert.False(t, collected.Load(), "a returned arena is kept across collections")
}

func TestNewArenaPool_BuildsAPersistentPool(t *testing.T) {
	t.Parallel()

	pool, err := newArenaPool()
	require.NoError(t, err, "RenderArena must embed stablepool.Link first for the persistent pool")
	assert.Positive(t, pool.Cap())
	assert.Equal(t, arenaPoolMax(), pool.MaxCap())
}

func TestArenaFootprintBytes_MatchesWhatAnArenaAllocates(t *testing.T) {
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	arena := new(RenderArena)
	initialiseArena(arena)
	runtime.ReadMemStats(&after)
	runtime.KeepAlive(arena)

	allocated := float64(after.TotalAlloc - before.TotalAlloc)
	assert.InDelta(t, allocated, float64(arenaFootprintBytes()), allocated*0.1,
		"the footprint the budget divides by must track what initialiseArena allocates")
}

func TestSetArenaRetainedBytes_CapsTheArenasThePoolKeeps(t *testing.T) {
	t.Cleanup(func() { SetArenaRetainedBytes(DefaultArenaRetainedBytes) })

	SetArenaRetainedBytes(3*arenaFootprintBytes() + 1)

	want := min(runtime.GOMAXPROCS(0)*arenasKeptPerProcessor, 3)
	assert.Equal(t, want, arenaPoolMax())
	PutArena(GetArena())
	pool := arenaPool.Load()
	require.NotNil(t, pool)
	assert.Equal(t, want, pool.MaxCap())
}

func TestSetArenaRetainedBytes_ABudgetBelowOneArenaTurnsPoolingOff(t *testing.T) {
	t.Cleanup(func() { SetArenaRetainedBytes(DefaultArenaRetainedBytes) })

	SetArenaRetainedBytes(arenaFootprintBytes() - 1)
	arena := GetArena()
	defer PutArena(arena)

	assert.Nil(t, arenaPool.Load())
	assert.True(t, arena.heapFallback, "without a pool every arena is left for the garbage collector")
	assert.NotNil(t, arena.GetNode())
}

func TestDefaultArenaRetainedBytes_KeepsAtLeastOneArena(t *testing.T) {
	t.Parallel()

	assert.GreaterOrEqual(t, DefaultArenaRetainedBytes/arenaFootprintBytes(), int64(1))
}

func TestGetArena_BuildsThePoolOnFirstUse(t *testing.T) {
	t.Cleanup(func() { SetArenaRetainedBytes(DefaultArenaRetainedBytes) })

	SetArenaRetainedBytes(DefaultArenaRetainedBytes)
	require.Nil(t, arenaPool.Load(), "setting the budget holds no arena until one is needed")

	arena := GetArena()
	defer PutArena(arena)

	assert.NotNil(t, arenaPool.Load())
	assert.False(t, arena.heapFallback)
}

func TestRenderArena_ResetShrinksSlabsLargerThanItsShare(t *testing.T) {
	t.Cleanup(func() { SetArenaRetainedBytes(DefaultArenaRetainedBytes) })

	SetArenaRetainedBytes(DefaultArenaRetainedBytes)
	share := arenaSlabShare.Load()
	require.Positive(t, share)
	arena := new(RenderArena)
	initialiseArena(arena)

	for range initialNodeCount * 4 {
		arena.GetNode()
	}
	grown := arena.slabBytes()
	arena.Reset()
	if grown <= share {
		assert.Equal(t, grown, arena.slabBytes(), "a grown slab within the share is kept")
	}

	for arena.slabBytes() <= share {
		for range len(arena.nodes) + 1 {
			arena.GetNode()
		}
	}
	arena.Reset()

	assert.LessOrEqual(t, arena.slabBytes(), share, "a slab past the share is shrunk back")
}

func TestLoadArenaPool_DoesNotRetryAFailedBuild(t *testing.T) {
	ResetArenaPool()
	t.Cleanup(ResetArenaPool)

	arenaPoolBuildFailed.Store(true)
	assert.Nil(t, loadArenaPool(), "a recorded build failure falls back to unpooled arenas without retrying")
	arena := GetArena()
	require.NotNil(t, arena)
	assert.True(t, arena.heapFallback)
	PutArena(arena)

	ResetArenaPool()
	assert.False(t, arenaPoolBuildFailed.Load(), "resetting the pool lets the next GetArena try again")
}
