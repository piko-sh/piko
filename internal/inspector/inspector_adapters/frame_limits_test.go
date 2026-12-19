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

package inspector_adapters

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/periwinkle/wire"
)

func TestUnconfiguredTypeCacheEnforcesItsPreset(t *testing.T) {
	resetFrameLimits()
	t.Cleanup(resetFrameLimits)

	header := testHeader()
	unsealed, err := appendTypeCacheHeader(nil, header, wire.ApplyEncodeOptions(wire.WithEncodeLimits(wire.VerifyLimits{})))
	require.NoError(t, err)

	_, _, err = splitTypeCacheHeader(unsealed)
	require.Error(t, err, "an unconfigured package still requires a checksum")

	frame, err := EncodeTypeData(testTypeData())
	require.NoError(t, err)
	_, err = decodeTypeDataFrame(frame, nil)
	require.Error(t, err, "an embedded bundle without a checksum is not a cache frame")

	assert.True(t, typeDataDefault.Limits().RequireFingerprint)
	assert.Equal(t, uint64(defaultTypeCacheMaxFileBytes), typeDataDefault.Limits().MaxBytes)
	assert.Equal(t, uint32(maxTypeCacheHeaderStringBytes), typeCacheHeaderDefault.Limits().MaxStringBytes)
}

func TestConfigureFrameLimitsRaisesTheCacheFileCeiling(t *testing.T) {
	t.Cleanup(resetFrameLimits)

	ConfigureFrameLimits(FrameLimits{MaxFileBytes: 2 * defaultTypeCacheMaxFileBytes})

	assert.Equal(t, uint64(2*defaultTypeCacheMaxFileBytes), typeDataDefault.Limits().MaxBytes)
	assert.Equal(t, uint64(2*defaultTypeCacheMaxFileBytes), typeCacheHeaderDefault.Limits().MaxBytes)
}

func resetFrameLimits() {
	typeDataDefault.Reset()
	typeCacheHeaderDefault.Reset()
}
