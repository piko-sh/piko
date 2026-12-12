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

package templater_dto

import (
	"context"
	"net/http"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/daemon/daemon_dto"
	"piko.sh/piko/internal/testutil/allocbudget"
)

func TestCookieAccumulator_Add_GetCookies(t *testing.T) {
	t.Parallel()

	acc := NewCookieAccumulator()

	cookie1 := &http.Cookie{Name: "session", Value: "abc123"}
	cookie2 := &http.Cookie{Name: "pref", Value: "dark"}

	acc.Add(cookie1)
	acc.Add(cookie2)

	cookies := acc.GetCookies()
	require.Len(t, cookies, 2)
	assert.Equal(t, "session", cookies[0].Name)
	assert.Equal(t, "abc123", cookies[0].Value)
	assert.Equal(t, "pref", cookies[1].Name)
	assert.Equal(t, "dark", cookies[1].Value)
}

func TestCookieAccumulator_Drain_ReturnsOnlyCookiesAddedSinceTheLastDrain(t *testing.T) {
	t.Parallel()

	acc := NewCookieAccumulator()
	acc.Add(&http.Cookie{Name: "run"})

	first := acc.Drain()
	require.Len(t, first, 1)
	assert.Equal(t, "run", first[0].Name)
	assert.Empty(t, acc.Drain(), "a second drain returns nothing")

	acc.Add(&http.Cookie{Name: "body"})
	second := acc.Drain()
	require.Len(t, second, 1)
	assert.Equal(t, "body", second[0].Name)
	assert.Equal(t, "run", first[0].Name, "a drained slice is not reused")
}

func TestCookieAccumulator_Add_NilCookie(t *testing.T) {
	t.Parallel()

	acc := NewCookieAccumulator()
	acc.Add(nil)

	cookies := acc.GetCookies()
	assert.Empty(t, cookies)
}

func TestCookieAccumulator_GetCookies_Empty(t *testing.T) {
	t.Parallel()

	acc := NewCookieAccumulator()
	cookies := acc.GetCookies()
	assert.Empty(t, cookies)
	assert.NotNil(t, cookies)
}

func TestCookieAccumulator_GetCookies_DefensiveCopy(t *testing.T) {
	t.Parallel()

	acc := NewCookieAccumulator()
	acc.Add(&http.Cookie{Name: "a", Value: "1"})

	cookies1 := acc.GetCookies()
	cookies2 := acc.GetCookies()

	cookies1[0] = &http.Cookie{Name: "mutated", Value: "x"}
	assert.Equal(t, "a", cookies2[0].Name)
}

func TestCookieAccumulator_ConcurrentAccess(t *testing.T) {
	t.Parallel()

	acc := NewCookieAccumulator()
	const numGoroutines = 50

	var waitGroup sync.WaitGroup

	for index := range numGoroutines {
		waitGroup.Go(func() {
			acc.Add(&http.Cookie{
				Name:  "cookie",
				Value: "value",
			})
			_ = index
		})
	}

	waitGroup.Wait()

	cookies := acc.GetCookies()
	assert.Len(t, cookies, numGoroutines)
}

func TestCookieAccumulator_ContextRoundTrip(t *testing.T) {
	t.Parallel()

	acc := NewCookieAccumulator()
	acc.Add(&http.Cookie{Name: "test", Value: "value"})

	ctx := WithCookieAccumulator(t.Context(), acc)
	retrieved := CookieAccumulatorFromContext(ctx)

	require.NotNil(t, retrieved)
	assert.Same(t, acc, retrieved)

	cookies := retrieved.GetCookies()
	require.Len(t, cookies, 1)
	assert.Equal(t, "test", cookies[0].Name)
}

func TestCookieAccumulatorFromContext_NilContext(t *testing.T) {
	t.Parallel()

	acc := CookieAccumulatorFromContext(nil)
	assert.Nil(t, acc)
}

func TestCookieAccumulatorFromContext_NoAccumulator(t *testing.T) {
	t.Parallel()

	acc := CookieAccumulatorFromContext(t.Context())
	assert.Nil(t, acc)
}

func TestCookieAccumulator_PoolReuseAndReset(t *testing.T) {
	t.Parallel()

	accumulator := GetCookieAccumulator()
	require.NotNil(t, accumulator)

	accumulator.Add(&http.Cookie{Name: "session", Value: "abc"})
	accumulator.Add(&http.Cookie{Name: "theme", Value: "dark"})
	require.Len(t, accumulator.cookies, 2)
	previousCap := cap(accumulator.cookies)

	PutCookieAccumulator(accumulator)

	assert.Empty(t, accumulator.cookies)
	assert.Equal(t, previousCap, cap(accumulator.cookies),
		"small backing arrays should be kept across pooled reuse")
	fullSlice := accumulator.cookies[:cap(accumulator.cookies)]
	for index, slot := range fullSlice {
		assert.Nil(t, slot, "backing slice slot %d should be cleared on reset", index)
	}
}

func TestCookieAccumulator_PoolDropsOversizedBackingSlice(t *testing.T) {
	t.Parallel()

	accumulator := GetCookieAccumulator()
	for range maxPooledCookieCapacity + 1 {
		accumulator.Add(&http.Cookie{Name: "cookie", Value: "value"})
	}
	require.Greater(t, cap(accumulator.cookies), maxPooledCookieCapacity)

	PutCookieAccumulator(accumulator)

	assert.Nil(t, accumulator.cookies, "oversized backing slice must be dropped on reset")
	assert.Zero(t, cap(accumulator.cookies))
}

func TestPutCookieAccumulator_NilIsNoOp(t *testing.T) {
	t.Parallel()

	assert.NotPanics(t, func() {
		PutCookieAccumulator(nil)
	})
}

func TestCookieAccumulatorFromContext_ViaPikoRequestCtx(t *testing.T) {
	t.Parallel()

	carrier := daemon_dto.AcquirePikoRequestCtx()
	defer daemon_dto.ReleasePikoRequestCtx(carrier)

	accumulator := GetCookieAccumulator()
	defer PutCookieAccumulator(accumulator)

	ctx := daemon_dto.WithPikoRequestCtx(t.Context(), carrier)

	t.Run("returns accumulator attached to PikoRequestCtx", func(t *testing.T) {
		carrier.CookieAccumulator = accumulator
		carrier.CookieAccumulatorGeneration = accumulator.Generation()
		defer func() { carrier.CookieAccumulator = nil }()

		retrieved := CookieAccumulatorFromContext(ctx)
		assert.Same(t, accumulator, retrieved)
	})

	t.Run("falls back to standalone context key when carrier field is nil", func(t *testing.T) {
		fallback := NewCookieAccumulator()
		ctxWithFallback := WithCookieAccumulator(ctx, fallback)

		retrieved := CookieAccumulatorFromContext(ctxWithFallback)
		assert.Same(t, fallback, retrieved)
	})

	t.Run("ignores wrong type stored on carrier and falls back to nil", func(t *testing.T) {
		carrier.CookieAccumulator = "not-an-accumulator"
		defer func() { carrier.CookieAccumulator = nil }()

		assert.Nil(t, CookieAccumulatorFromContext(ctx))
	})
}

func TestCookieAccumulator_PoolZeroAllocs(t *testing.T) {
	allocbudget.SkipIfUnmeasurable(t)

	warm := GetCookieAccumulator()
	PutCookieAccumulator(warm)

	poolAllocs := testing.AllocsPerRun(100, func() {
		accumulator := GetCookieAccumulator()
		PutCookieAccumulator(accumulator)
	})
	assert.Zero(t, poolAllocs, "GetCookieAccumulator/PutCookieAccumulator should not allocate after warmup")

	carrier := daemon_dto.AcquirePikoRequestCtx()
	defer daemon_dto.ReleasePikoRequestCtx(carrier)
	ctx := daemon_dto.WithPikoRequestCtx(t.Context(), carrier)

	matched := true
	attachAllocs := testing.AllocsPerRun(100, func() {
		accumulator := GetCookieAccumulator()
		carrier.CookieAccumulator = accumulator
		carrier.CookieAccumulatorGeneration = accumulator.Generation()
		retrieved := CookieAccumulatorFromContext(ctx)
		if retrieved != accumulator {
			matched = false
		}
		carrier.CookieAccumulator = nil
		PutCookieAccumulator(accumulator)
	})
	assert.True(t, matched, "expected retrieved accumulator to match attached instance")
	assert.Zero(t, attachAllocs, "attaching and reading CookieAccumulator via PikoRequestCtx should not allocate")
}

func TestCookieAccumulatorFromContext_IgnoresAnAccumulatorReturnedToThePool(t *testing.T) {
	t.Parallel()

	accumulator := GetCookieAccumulator()
	ctx := WithCookieAccumulator(context.Background(), accumulator)
	require.Same(t, accumulator, CookieAccumulatorFromContext(ctx))

	PutCookieAccumulator(accumulator)

	assert.Nil(t, CookieAccumulatorFromContext(ctx), "a finished request's context must not reach a reused accumulator")
}

func TestAddCookieFromContext_AddsToTheAttachedAccumulator(t *testing.T) {
	t.Parallel()

	accumulator := GetCookieAccumulator()
	defer PutCookieAccumulator(accumulator)
	ctx := WithCookieAccumulator(t.Context(), accumulator)

	assert.True(t, AddCookieFromContext(ctx, &http.Cookie{Name: "session", Value: "a"}))
	cookies := accumulator.GetCookies()
	require.Len(t, cookies, 1)
	assert.Equal(t, "session", cookies[0].Name)
}

func TestAddCookieFromContext_DropsWhenThereIsNoAccumulator(t *testing.T) {
	t.Parallel()

	assert.False(t, AddCookieFromContext(t.Context(), &http.Cookie{Name: "session"}))
	ctx := WithCookieAccumulator(t.Context(), NewCookieAccumulator())
	assert.False(t, AddCookieFromContext(ctx, nil))
}

func TestAddCookieFromContext_DropsAfterTheAccumulatorWasReused(t *testing.T) {
	t.Parallel()

	accumulator := NewCookieAccumulator()
	staleCtx := WithCookieAccumulator(t.Context(), accumulator)

	accumulator.reset()
	freshCtx := WithCookieAccumulator(t.Context(), accumulator)

	assert.False(t, AddCookieFromContext(staleCtx, &http.Cookie{Name: "other-user"}))
	assert.True(t, AddCookieFromContext(freshCtx, &http.Cookie{Name: "this-user"}))

	cookies := accumulator.GetCookies()
	require.Len(t, cookies, 1)
	assert.Equal(t, "this-user", cookies[0].Name)
}

func TestAddCookieFromContext_CarrierWithAStaleGenerationIsDropped(t *testing.T) {
	t.Parallel()

	carrier := daemon_dto.AcquirePikoRequestCtx()
	defer daemon_dto.ReleasePikoRequestCtx(carrier)
	ctx := daemon_dto.WithPikoRequestCtx(t.Context(), carrier)

	accumulator := NewCookieAccumulator()
	carrier.CookieAccumulator = accumulator
	carrier.CookieAccumulatorGeneration = accumulator.Generation()
	defer func() { carrier.CookieAccumulator = nil }()

	accumulator.reset()

	assert.False(t, AddCookieFromContext(ctx, &http.Cookie{Name: "late"}))
	assert.Nil(t, CookieAccumulatorFromContext(ctx))
	assert.Empty(t, accumulator.GetCookies())
}

func TestAddCookieFromContext_NeverReachesTheNextOwnerWhenRacingAReset(t *testing.T) {
	t.Parallel()

	const rounds = 200
	for range rounds {
		accumulator := NewCookieAccumulator()
		staleCtx := WithCookieAccumulator(t.Context(), accumulator)

		var group sync.WaitGroup
		group.Go(func() {
			_ = AddCookieFromContext(staleCtx, &http.Cookie{Name: "stale"})
		})
		group.Go(func() {
			accumulator.reset()
		})
		group.Wait()

		for _, cookie := range accumulator.Drain() {
			assert.NotEqual(t, "stale", cookie.Name, "a cookie from a finished request reached the next owner")
		}
	}
}
