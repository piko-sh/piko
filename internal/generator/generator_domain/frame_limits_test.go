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
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/periwinkle/wire"

	"piko.sh/piko/internal/generator/generator_schema/generation_state_pwk"
)

func TestUnconfiguredGenerationStateEnforcesItsPreset(t *testing.T) {
	resetFrameLimits()
	t.Cleanup(resetFrameLimits)

	unsealed, err := generation_state_pwk.EncodeGenerationRecord(nil, &generation_state_pwk.GenerationRecord{Generation: 3},
		wire.WithEncodeLimits(wire.VerifyLimits{}))
	require.NoError(t, err)
	_, err = generation_state_pwk.OpenGenerationRecord(unsealed, new(wire.DefaultVerifyLimits()))
	require.NoError(t, err, "the standard limits accept a record without a checksum")

	_, err = decodeGenerationRecord(unsealed)
	require.ErrorIs(t, err, errGenerationRecordInvalid, "an unconfigured package still requires a checksum")

	resetFrameLimits()
	assert.Equal(t, uint32(DefaultMaxPageOutputRecords), pageOutputLedgerDefault.Limits().MaxSliceLength)
	assert.Equal(t, uint64(DefaultMaxJournalBytes), commitJournalDefault.Limits().MaxBytes)
}

func TestConfigureFrameLimitsRaisesTheReaderCeilings(t *testing.T) {
	t.Cleanup(resetFrameLimits)

	ConfigureFrameLimits(FrameLimits{MaxJournalBytes: 1 << 30, MaxPageOutputRecords: 1 << 20, MaxJournalEntries: 1 << 20})

	assert.Equal(t, uint32(1<<20), pageOutputLedgerDefault.Limits().MaxSliceLength)
	assert.Equal(t, uint32(1<<20), commitJournalDefault.Limits().MaxSliceLength)
	assert.Equal(t, uint64(1<<30), commitJournalDefault.Limits().MaxBytes)
	assert.True(t, generationRecordDefault.Limits().RequireChecksum)
}

func resetFrameLimits() {
	pageOutputLedgerDefault.Reset()
	commitJournalDefault.Reset()
	generationRecordDefault.Reset()
}
