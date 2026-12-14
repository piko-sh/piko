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

package schema

import (
	"errors"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"

	"piko.sh/periwinkle/wire"
)

func TestPresets(t *testing.T) {
	testCases := []struct {
		limits                 *wire.VerifyLimits
		name                   string
		wantRequireChecksum    bool
		wantRequireFingerprint bool
	}{
		{name: "persisted", limits: PersistedLimits(), wantRequireChecksum: true, wantRequireFingerprint: false},
		{name: "network", limits: NetworkLimits(), wantRequireChecksum: true, wantRequireFingerprint: false},
		{name: "cache", limits: CacheLimits(), wantRequireChecksum: true, wantRequireFingerprint: true},
		{name: "build output", limits: BuildOutputLimits(), wantRequireChecksum: true, wantRequireFingerprint: true},
		{name: "embedded", limits: EmbeddedLimits(), wantRequireChecksum: false, wantRequireFingerprint: false},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			assert.Equal(t, testCase.wantRequireChecksum, testCase.limits.RequireChecksum)
			assert.Equal(t, testCase.wantRequireFingerprint, testCase.limits.RequireFingerprint)
			assert.True(t, testCase.limits.VerifyChecksum)
			assert.NotZero(t, testCase.limits.MaxBytes)
		})
	}
}

func TestNetworkLimitsCapFrameAndStringSize(t *testing.T) {
	limits := NetworkLimits()

	assert.Equal(t, uint64(16<<20), limits.MaxBytes)
	assert.Equal(t, uint32(1<<20), limits.MaxStringBytes)
}

func TestPresetOptionsApplyLast(t *testing.T) {
	limits := PersistedLimits(wire.WithMaxBytes(1024), wire.WithRequireChecksum(false))

	assert.Equal(t, uint64(1024), limits.MaxBytes)
	assert.False(t, limits.RequireChecksum)
}

func TestIsTruncated(t *testing.T) {
	assert.True(t, IsTruncated(nil, wire.ErrTruncated))
	assert.True(t, IsTruncated([]byte{1, 2}, errors.New("short")))
	assert.False(t, IsTruncated(make([]byte, wire.HeaderSize), wire.ErrChecksumMismatch))
}

func TestIsSchemaMismatch(t *testing.T) {
	assert.True(t, IsSchemaMismatch(fmt.Errorf("open order: %w", wire.ErrSchemaMismatch)))
	assert.True(t, IsSchemaMismatch(wire.ErrUnsupportedVersion))
	assert.True(t, IsSchemaMismatch(wire.ErrInvalidMagic))
	assert.False(t, IsSchemaMismatch(wire.ErrChecksumMismatch))
	assert.False(t, IsSchemaMismatch(nil))
}
