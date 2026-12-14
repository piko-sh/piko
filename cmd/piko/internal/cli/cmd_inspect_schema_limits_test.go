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

package cli

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/periwinkle/wire"
)

func TestSchemaLimitsSet(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		check      func(t *testing.T, limits schemaLimits)
		name       string
		assignment string
		wantErr    bool
	}{
		{
			name:       "verification limit",
			assignment: "slice-length=5000000",
			check: func(t *testing.T, limits schemaLimits) {
				assert.Equal(t, map[string]uint64{"slice-length": 5_000_000}, limits.verify)
			},
		},
		{
			name:       "frame bytes",
			assignment: "bytes=1024",
			check: func(t *testing.T, limits schemaLimits) {
				assert.Equal(t, uint64(1024), limits.frameBytes)
			},
		},
		{
			name:       "json bytes",
			assignment: "json-bytes=2048",
			check: func(t *testing.T, limits schemaLimits) {
				assert.Equal(t, uint64(2048), limits.jsonBytes)
			},
		},
		{name: "missing equals sign", assignment: "slice-length", wantErr: true},
		{name: "unknown key", assignment: "colour=1", wantErr: true},
		{name: "removed key", assignment: "generated-file-bytes=1", wantErr: true},
		{name: "zero", assignment: "strings=0", wantErr: true},
		{name: "not a number", assignment: "strings=lots", wantErr: true},
		{name: "too large for the field", assignment: "sections=70000", wantErr: true},
		{name: "frame too large", assignment: "bytes=999999999999999", wantErr: true},
		{name: "json too large", assignment: "json-bytes=99999999999", wantErr: true},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			var limits schemaLimits
			err := limits.set(testCase.assignment)
			if testCase.wantErr {
				require.ErrorIs(t, err, errInspectInvalidLimit)
				assert.False(t, limits.isSet())
				return
			}
			require.NoError(t, err)
			assert.True(t, limits.isSet())
			testCase.check(t, limits)
		})
	}
}

func TestSchemaLimitsDefaults(t *testing.T) {
	t.Parallel()

	var limits schemaLimits
	assert.Equal(t, schemaInspectMaxFrameBytes, limits.frameLimit())
	assert.Equal(t, int(schemaInspectMaxJSONBytes), limits.jsonLimit())
	expected := wire.DefaultVerifyLimits(wire.WithMaxBytes(schemaInspectMaxFrameBytes))
	assert.Equal(t, &expected, limits.verifyLimits())
}

func TestSchemaLimitsMapEveryKeyToItsField(t *testing.T) {
	t.Parallel()

	var limits schemaLimits
	for key := range schemaVerifyLimitFields {
		require.NoError(t, limits.set(key+"=7"))
	}
	require.NoError(t, limits.set("bytes=4096"))
	verify := limits.verifyLimits()

	assert.Equal(t, uint64(4096), verify.MaxBytes)
	assert.Equal(t, uint64(7), verify.MaxRecordsTotal)
	assert.Equal(t, uint32(7), verify.MaxStrings)
	assert.Equal(t, uint32(7), verify.MaxBlobs)
	assert.Equal(t, uint32(7), verify.MaxDepth)
	assert.Equal(t, uint32(7), verify.MaxDAGNodes)
	assert.Equal(t, uint64(7), verify.MaxDAGExpandedPaths)
	assert.Equal(t, uint32(7), verify.MaxRecordStride)
	assert.Equal(t, uint32(7), verify.MaxStringBytes)
	assert.Equal(t, uint32(7), verify.MaxBlobBytes)
	assert.Equal(t, uint32(7), verify.MaxSliceLength)
	assert.Equal(t, uint16(7), verify.MaxSections)
	assert.True(t, verify.VerifyChecksum)
}

func TestSchemaLimitKeysListsEveryKey(t *testing.T) {
	t.Parallel()

	keys := schemaLimitKeys()
	assert.Len(t, keys, len(schemaVerifyLimitFields)+2)
	assert.Contains(t, keys, schemaLimitFrameBytes)
	assert.Contains(t, keys, schemaLimitJSONBytes)
	assert.IsNonDecreasing(t, keys)
}
