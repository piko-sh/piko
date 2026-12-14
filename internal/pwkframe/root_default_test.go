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

package pwkframe

import (
	"sync"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/periwinkle/wire"
)

func TestRootDefaultRegistersNothingUntilFirstUse(t *testing.T) {
	t.Parallel()

	calls := 0
	_ = NewRootDefault(func(*wire.VerifyLimits) { calls++ }, cachePreset)

	assert.Zero(t, calls, "creating a default registers nothing")
}

func TestRootDefaultEnsureRegistersThePresetOnce(t *testing.T) {
	t.Parallel()

	var applied []*wire.VerifyLimits
	root := NewRootDefault(func(limits *wire.VerifyLimits) { applied = append(applied, limits) }, cachePreset)

	root.Ensure()
	root.Ensure()

	require.Len(t, applied, 1)
	assert.True(t, applied[0].RequireChecksum, "an unconfigured root enforces its preset")
	assert.True(t, applied[0].RequireFingerprint)
	assert.True(t, root.Limits().RequireChecksum)
}

func TestRootDefaultEnsureKeepsConfiguredLimits(t *testing.T) {
	t.Parallel()

	var applied *wire.VerifyLimits
	root := NewRootDefault(func(limits *wire.VerifyLimits) { applied = limits }, cachePreset)
	root.Set(PersistedLimits(wire.WithMaxBytes(4096)))

	root.Ensure()

	assert.Equal(t, uint64(4096), applied.MaxBytes)
	assert.False(t, applied.RequireFingerprint, "the preset never replaces configured limits")
}

func TestRootDefaultWithoutAPresetUsesTheStandardLimits(t *testing.T) {
	t.Parallel()

	root := NewRootDefault(func(*wire.VerifyLimits) {}, nil)
	assert.Equal(t, new(wire.DefaultVerifyLimits()), root.Limits())

	empty := NewRootDefault(func(*wire.VerifyLimits) {}, func() *wire.VerifyLimits { return nil })
	assert.Equal(t, new(wire.DefaultVerifyLimits()), empty.Limits())
}

func TestRootDefaultSetPassesACopyWithoutScratch(t *testing.T) {
	t.Parallel()

	var applied *wire.VerifyLimits
	root := NewRootDefault(func(limits *wire.VerifyLimits) { applied = limits }, nil)
	limits := CacheLimits(wire.WithMaxBytes(4096), wire.WithVerifyScratch(new(wire.VerifyScratch)))

	root.Set(limits)

	require.NotNil(t, applied)
	assert.Nil(t, applied.Scratch)
	assert.Equal(t, uint64(4096), applied.MaxBytes)
	assert.NotSame(t, limits, applied)
	assert.Equal(t, uint64(4096), root.Limits().MaxBytes)
	assert.True(t, root.Limits().RequireFingerprint)
}

func TestRootDefaultSetNilRestoresThePreset(t *testing.T) {
	t.Parallel()

	var applied *wire.VerifyLimits
	root := NewRootDefault(func(limits *wire.VerifyLimits) { applied = limits }, cachePreset)
	root.Set(PersistedLimits(wire.WithMaxBytes(4096)))

	root.Set(nil)

	assert.True(t, applied.RequireFingerprint)
	assert.Equal(t, CacheLimits().MaxBytes, root.Limits().MaxBytes)
}

func TestRootDefaultResetReturnsToTheUnconfiguredState(t *testing.T) {
	t.Parallel()

	applied := new(wire.VerifyLimits)
	root := NewRootDefault(func(limits *wire.VerifyLimits) { applied = limits }, cachePreset)
	root.Set(PersistedLimits())

	root.Reset()
	assert.Nil(t, applied, "the generated default returns to the standard limits")

	root.Ensure()
	assert.True(t, applied.RequireFingerprint, "the next use registers the preset again")
}

func TestRootDefaultLimitsAppliesOptionsToACopy(t *testing.T) {
	t.Parallel()

	root := NewRootDefault(func(*wire.VerifyLimits) {}, nil)
	root.Set(CacheLimits(wire.WithMaxBytes(4096)))
	scratch := new(wire.VerifyScratch)

	limits := root.Limits(wire.WithVerifyScratch(scratch), nil)
	limits.MaxBytes = 1

	assert.Same(t, scratch, limits.Scratch)
	assert.Equal(t, uint64(4096), root.Limits().MaxBytes)
	assert.Nil(t, root.Limits().Scratch)
}

func TestRootDefaultEnsureIsSafeForConcurrentUse(t *testing.T) {
	t.Parallel()

	var calls atomic.Int32
	root := NewRootDefault(func(*wire.VerifyLimits) { calls.Add(1) }, cachePreset)
	var group sync.WaitGroup
	for range 32 {
		group.Go(root.Ensure)
	}
	group.Wait()

	assert.Equal(t, int32(1), calls.Load())
}

func TestRootDefaultCurrentReturnsTheRegisteredLimitsByValue(t *testing.T) {
	root := NewRootDefault(func(*wire.VerifyLimits) {}, cachePreset)
	current := root.Current()
	current.MaxBytes = 1

	assert.True(t, current.RequireFingerprint)
	assert.Equal(t, CacheLimits().MaxBytes, root.Current().MaxBytes)
	assert.Zero(t, testing.AllocsPerRun(10, func() { _ = root.Current() }))
}

func BenchmarkRootDefaultEnsure(b *testing.B) {
	root := NewRootDefault(func(*wire.VerifyLimits) {}, cachePreset)
	root.Ensure()
	b.ReportAllocs()
	for b.Loop() {
		root.Ensure()
	}
}

func cachePreset() *wire.VerifyLimits {
	return CacheLimits()
}
