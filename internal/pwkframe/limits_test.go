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
	"testing"

	"github.com/stretchr/testify/assert"
	"piko.sh/periwinkle/wire"
)

func TestNetworkLimits(t *testing.T) {
	t.Parallel()

	limits := NetworkLimits()

	assert.Equal(t, uint64(16<<20), limits.MaxBytes)
	assert.Equal(t, uint32(1<<20), limits.MaxStringBytes)
	assert.Equal(t, wire.DefaultVerifyLimits().MaxDepth, limits.MaxDepth)
	assert.True(t, limits.VerifyChecksum)
	assert.True(t, limits.RequireChecksum)
	assert.False(t, limits.RequireFingerprint, "an older client with a compatible schema must still be accepted")
}

func TestCacheLimits(t *testing.T) {
	t.Parallel()

	limits := CacheLimits()

	assert.True(t, limits.RequireChecksum)
	assert.True(t, limits.VerifyChecksum)
	assert.True(t, limits.RequireFingerprint)
	assert.Equal(t, wire.DefaultVerifyLimits().MaxBytes, limits.MaxBytes)
}

func TestPersistedLimits(t *testing.T) {
	t.Parallel()

	limits := PersistedLimits()

	assert.True(t, limits.RequireChecksum)
	assert.True(t, limits.VerifyChecksum)
	assert.False(t, limits.RequireFingerprint, "a row from an older, compatible schema must still open")
	assert.Equal(t, wire.VerifyCompatible, limits.Mode)
}

func TestLineagePresetsAcceptCompatibleRevisions(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		limits *wire.VerifyLimits
		name   string
	}{
		{name: "persisted", limits: PersistedLimits()},
		{name: "network", limits: NetworkLimits()},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, wire.VerifyCompatible, testCase.limits.Mode,
				"strict mode would reject frames from a writer that added @since fields")
			assert.False(t, testCase.limits.RequireFingerprint,
				"an exact fingerprint would reject frames from a writer that added @since fields")
		})
	}
}

func TestBuildOutputLimits(t *testing.T) {
	t.Parallel()

	limits := BuildOutputLimits()

	assert.True(t, limits.RequireChecksum)
	assert.True(t, limits.VerifyChecksum)
	assert.True(t, limits.RequireFingerprint)
	assert.Equal(t, wire.VerifyCompatible, limits.Mode)
	assert.Equal(t, wire.DefaultVerifyLimits().MaxBytes, limits.MaxBytes)
}

func TestBuildOutputLimitsMatchCacheLimits(t *testing.T) {
	t.Parallel()

	assert.Equal(t, CacheLimits(), BuildOutputLimits())
	assert.Equal(t, CacheLimits(wire.WithMaxBytes(1<<10)), BuildOutputLimits(wire.WithMaxBytes(1<<10)))
}

func TestEmbeddedLimits(t *testing.T) {
	t.Parallel()

	assert.Equal(t, new(wire.DefaultVerifyLimits()), EmbeddedLimits())
}

func TestPresetsApplyCallerOptionsLast(t *testing.T) {
	t.Parallel()

	assert.Equal(t, uint64(1<<20), NetworkLimits(wire.WithMaxBytes(1<<20)).MaxBytes)
	assert.False(t, CacheLimits(wire.WithRequireChecksum(false)).RequireChecksum)
	assert.Equal(t, uint64(1<<10), BuildOutputLimits(wire.WithMaxBytes(1<<10)).MaxBytes)
	assert.Equal(t, wire.VerifyStrictCanonical, EmbeddedLimits(wire.WithStrictCanonical()).Mode)
}
