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

package search_adapters

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/periwinkle/wire"
	"piko.sh/piko/internal/search/search_schema/search_index_pwk"
)

func TestFrameLimits_Normalised(t *testing.T) {
	t.Parallel()

	defaults := FrameLimits{
		MaxIndexBytes:  defaultIndexMaxBytes,
		MaxRecords:     defaultIndexMaxRecords,
		MaxStrings:     defaultIndexMaxStrings,
		MaxPrefixTerms: defaultMaxPrefixTerms,
	}
	assert.Equal(t, defaults, FrameLimits{}.normalised())
	assert.Equal(t, defaults, FrameLimits{MaxIndexBytes: -1, MaxRecords: -1, MaxStrings: -1, MaxPrefixTerms: -1}.normalised())

	custom := FrameLimits{MaxIndexBytes: 10, MaxRecords: 20, MaxStrings: 30, MaxPrefixTerms: 40}
	assert.Equal(t, custom, custom.normalised())
}

func TestFrameLimits_VerifyLimitsRequireChecksum(t *testing.T) {
	t.Parallel()

	limits := FrameLimits{}.verifyLimits()
	assert.Equal(t, uint64(defaultIndexMaxBytes), limits.MaxBytes)
	assert.True(t, limits.RequireChecksum)
}

func TestInspectionVerifyLimits_KeepSizesWithoutChecksum(t *testing.T) {
	t.Parallel()

	limits := InspectionVerifyLimits()
	assert.Equal(t, uint64(defaultIndexMaxBytes), limits.MaxBytes)
	assert.Equal(t, uint64(defaultIndexMaxRecords), limits.MaxRecordsTotal)
	assert.Equal(t, uint32(defaultIndexMaxStrings), limits.MaxStrings)
	assert.False(t, limits.RequireChecksum)
}

func TestUnconfiguredSearchIndexEnforcesItsPreset(t *testing.T) {
	searchIndexDefault.Reset()
	t.Cleanup(searchIndexDefault.Reset)

	unsealed, err := search_index_pwk.EncodeSearchIndex(nil, &search_index_pwk.SearchIndex{}, wire.WithEncodeLimits(wire.VerifyLimits{}))
	require.NoError(t, err)
	_, err = search_index_pwk.OpenSearchIndex(unsealed, new(wire.DefaultVerifyLimits()))
	require.NoError(t, err, "the standard limits accept an index without a checksum")

	require.Error(t, NewPeriwinkleIndexReader().LoadIndex(unsealed), "an unconfigured package still requires a checksum")
	limits := searchIndexDefault.Current()
	assert.True(t, limits.RequireFingerprint)
	assert.Equal(t, uint64(defaultIndexMaxRecords), limits.MaxRecordsTotal)
}
