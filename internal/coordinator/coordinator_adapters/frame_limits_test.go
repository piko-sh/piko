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

package coordinator_adapters

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/periwinkle/wire"
	"piko.sh/piko/internal/coordinator/coordinator_schema/annotation_entry_pwk"
)

func TestUnconfiguredAnnotationEntriesEnforceTheirPreset(t *testing.T) {
	annotationEntryDefault.Reset()
	t.Cleanup(annotationEntryDefault.Reset)
	codec := newTestEntryCodec(t, false)

	unsealed := wire.ApplyEncodeOptions(wire.WithEncodeLimits(wire.VerifyLimits{}))
	data := encodeTestEntryRecordWith(t, codec, unsealed, func(*annotation_entry_pwk.AnnotationEntry) {})

	_, err := codec.decodeFacts(t.Context(), data, testBuildIdentity, testEntryKey)
	require.ErrorIs(t, err, errAnnotationEntryInvalid, "an unconfigured package still requires a checksum")

	limits := annotationEntryDefault.Limits()
	assert.True(t, limits.RequireFingerprint)
	assert.Equal(t, uint64(defaultMaxAnnotationEntryBytes), limits.MaxBytes)
	assert.Equal(t, uint32(maxPersistedPureSummaryDepth+1), limits.MaxDepth)
}
