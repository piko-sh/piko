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

package registry_schema

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/periwinkle/wire"
	"piko.sh/piko/internal/pwkframe"
	"piko.sh/piko/internal/pwkframe/pwkframetest"
	"piko.sh/piko/internal/registry/registry_dto"
	"piko.sh/piko/internal/registry/registry_schema/artefact_meta_pwk"
)

func TestDecodeArtefactMeta_DurationKeepsZeroDistinctFromAbsent(t *testing.T) {
	t.Parallel()

	encoded, err := EncodeArtefactMeta(newFullArtefact())
	require.NoError(t, err)
	decoded, err := DecodeArtefactMeta(encoded)
	require.NoError(t, err)

	chunks := decoded.ActualVariants[1].Chunks
	require.Len(t, chunks, 3)
	require.NotNil(t, chunks[0].DurationSeconds)
	assert.InDelta(t, 6.006, *chunks[0].DurationSeconds, 0)
	require.NotNil(t, chunks[1].DurationSeconds, "a zero duration must survive as zero, not as unknown")
	assert.Zero(t, *chunks[1].DurationSeconds)
	assert.Nil(t, chunks[2].DurationSeconds, "an unknown duration must stay unknown")
}

func TestDecodeArtefactMeta_SourceVariantHasZeroTransform(t *testing.T) {
	t.Parallel()

	encoded, err := EncodeArtefactMeta(newFullArtefact())
	require.NoError(t, err)
	decoded, err := DecodeArtefactMeta(encoded)
	require.NoError(t, err)

	assert.True(t, decoded.ActualVariants[0].Transform.IsZero())
	assert.False(t, decoded.ActualVariants[1].Transform.IsZero())
}

func TestDecodeArtefactMeta_OwnsItsStrings(t *testing.T) {
	t.Parallel()

	encoded, err := EncodeArtefactMeta(newFullArtefact())
	require.NoError(t, err)
	decoded, err := DecodeArtefactMeta(encoded)
	require.NoError(t, err)

	for index := range encoded {
		encoded[index] = 0xFF
	}

	assert.Equal(t, "assets/images/hero.png", decoded.ID, "a recycled row buffer must not change the DTO")
	assert.Equal(t, "blobs/thumb", decoded.ActualVariants[1].StorageKey)
	value, ok := decoded.ActualVariants[0].MetadataTags.GetByName("custom-a")
	require.True(t, ok)
	assert.Equal(t, "1", value)
}

func TestDecodeArtefactMeta_LaterDecodesLeaveEarlierResultsIntact(t *testing.T) {
	t.Parallel()

	source := newFullArtefact()
	encoded, err := EncodeArtefactMeta(source)
	require.NoError(t, err)
	first, err := DecodeArtefactMeta(encoded)
	require.NoError(t, err)

	other := newFullArtefact()
	other.ID = "assets/images/other.png"
	for variantIndex := range other.ActualVariants {
		variant := &other.ActualVariants[variantIndex]
		variant.StorageKey = "blobs/other"
		for chunkIndex := range variant.Chunks {
			variant.Chunks[chunkIndex].DurationSeconds = new(99.5)
		}
	}
	otherEncoded, err := EncodeArtefactMeta(other)
	require.NoError(t, err)
	for range 8 {
		_, err := DecodeArtefactMeta(otherEncoded)
		require.NoError(t, err)
	}

	assert.Equal(t, source.ID, first.ID)
	require.Len(t, first.ActualVariants, len(source.ActualVariants))
	for variantIndex := range source.ActualVariants {
		want := &source.ActualVariants[variantIndex]
		got := &first.ActualVariants[variantIndex]
		assert.Equal(t, want.StorageKey, got.StorageKey)
		require.Len(t, got.Chunks, len(want.Chunks))
		for chunkIndex := range want.Chunks {
			assert.Equal(t, want.Chunks[chunkIndex].DurationSeconds, got.Chunks[chunkIndex].DurationSeconds,
				"a pooled decoder must not share storage with an earlier result")
		}
	}
}

func TestDecodeArtefactMeta_ClassifiesFailures(t *testing.T) {
	t.Parallel()

	encoded, err := EncodeArtefactMeta(newFullArtefact())
	require.NoError(t, err)

	testCases := []struct {
		expected error
		name     string
		data     []byte
	}{
		{name: "nil", data: nil, expected: ErrArtefactMetaEmpty},
		{name: "empty", data: []byte{}, expected: ErrArtefactMetaEmpty},
		{name: "shorter than a header", data: encoded[:8], expected: ErrArtefactMetaTruncated},
		{name: "cut short", data: encoded[:len(encoded)-1], expected: ErrArtefactMetaTruncated},
		{name: "flatbuffers row", data: []byte{0x10, 0x00, 0x00, 0x00, 0x00, 0x00, 0x0a, 0x00, 0x0c, 0x00, 0x04, 0x00, 0x08, 0x00, 0x0a, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00}, expected: ErrArtefactMetaSchemaMismatch},
		{name: "damaged body", data: flipLastByte(encoded), expected: ErrCorruptArtefactMeta},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			decoded, decodeErr := DecodeArtefactMeta(testCase.data)
			require.Error(t, decodeErr)
			assert.Nil(t, decoded)
			assert.True(t, errors.Is(decodeErr, testCase.expected), "got %v", decodeErr)
		})
	}
}

func TestDecodeArtefactMeta_RejectsOtherSchema(t *testing.T) {
	t.Parallel()

	encoded, err := artefact_meta_pwk.EncodeArtefactMetadata(nil, &artefact_meta_pwk.ArtefactMetadata{ID: "salted"},
		wire.WithChecksum(true), wire.WithFingerprintSalt([]byte("another schema")))
	require.NoError(t, err)

	_, err = DecodeArtefactMeta(encoded)
	require.Error(t, err)
	assert.True(t, errors.Is(err, ErrArtefactMetaSchemaMismatch), "got %v", err)
}

func TestDecodeArtefactMeta_ByteFlipSweepNeverPanics(t *testing.T) {
	t.Parallel()

	stored, err := EncodeArtefactMeta(newFullArtefact())
	require.NoError(t, err)
	canonical, err := encodeCanonicalArtefactMeta(newFullArtefact())
	require.NoError(t, err)

	masks := []byte{0x01, 0x80, 0xFF}
	for index := range stored {
		for _, mask := range masks {
			mutated := append([]byte(nil), stored...)
			mutated[index] ^= mask
			assert.NotPanics(t, func() {
				_, _ = DecodeArtefactMeta(mutated)
			}, "stored frame, byte %d mask %#x", index, mask)
		}
	}
	for index := range canonical {
		for _, mask := range masks {
			mutated := append([]byte(nil), canonical...)
			mutated[index] ^= mask
			assert.NotPanics(t, func() {
				view, openErr := artefact_meta_pwk.OpenArtefactMetadataLatest(mutated, pwkframe.EmbeddedLimits())
				if openErr != nil {
					return
				}
				_ = convertArtefactMetaView(&view)
			}, "canonical frame, byte %d mask %#x", index, mask)
		}
	}
	for length := range len(stored) {
		assert.NotPanics(t, func() {
			_, _ = DecodeArtefactMeta(stored[:length])
		}, "truncated to %d bytes", length)
	}
}

func FuzzDecodeArtefactMeta(f *testing.F) {
	stored, err := EncodeArtefactMeta(newFullArtefact())
	require.NoError(f, err)
	canonical, err := encodeCanonicalArtefactMeta(newFullArtefact())
	require.NoError(f, err)
	unsealed, err := artefact_meta_pwk.EncodeArtefactMetadata(nil, &artefact_meta_pwk.ArtefactMetadata{ID: "unsealed"},
		wire.WithEncodeLimits(wire.VerifyLimits{}))
	require.NoError(f, err)
	pwkframetest.AddFuzzSeeds(f, stored, canonical, unsealed)
	f.Fuzz(func(t *testing.T, data []byte) {
		if opened, openErr := artefact_meta_pwk.OpenArtefactMetadataLatest(data, pwkframe.EmbeddedLimits()); openErr == nil {
			_ = opened.Decode()
		}
		decoded, decodeErr := DecodeArtefactMeta(data)
		if decodeErr != nil {
			require.Nil(t, decoded, "a failed decode returned a DTO")
			return
		}
		reencoded, encodeErr := EncodeArtefactMeta(decoded)
		require.NoError(t, encodeErr, "a decoded artefact failed to re-encode")
		_, err := DecodeArtefactMeta(reencoded)
		require.NoError(t, err, "a re-encoded artefact failed to decode")
	})
}

func flipLastByte(data []byte) []byte {
	mutated := append([]byte(nil), data...)
	mutated[len(mutated)-1] ^= 0xFF
	return mutated
}

func TestUnconfiguredRegistryMetadataEnforcesItsPreset(t *testing.T) {
	resetFrameLimits()
	t.Cleanup(resetFrameLimits)

	unsealed, err := artefact_meta_pwk.EncodeArtefactMetadata(nil, &artefact_meta_pwk.ArtefactMetadata{ID: "unsealed"},
		wire.WithEncodeLimits(wire.VerifyLimits{}))
	require.NoError(t, err)
	_, err = artefact_meta_pwk.OpenArtefactMetadataLatest(unsealed, new(wire.DefaultVerifyLimits()))
	require.NoError(t, err, "the standard limits accept a row without a checksum")

	_, err = DecodeArtefactMeta(unsealed)
	require.Error(t, err, "an unconfigured package still requires a checksum")

	resetFrameLimits()
	encoded, err := EncodeProfileSettings(&registry_dto.DesiredProfile{})
	require.NoError(t, err)
	header, err := wire.ParseHeader(encoded)
	require.NoError(t, err)
	assert.NotZero(t, header.Flags&wire.FlagHasChecksum, "an unconfigured encoder still seals the frame")
	assert.True(t, ArtefactMetaFrameLimits().RequireChecksum)
}

func resetFrameLimits() {
	artefactMetaDefault.Reset()
	profileSettingsDefault.Reset()
}

func TestArtefactMetaFrameLimitsCopiesTheRegisteredDefault(t *testing.T) {
	limits := ArtefactMetaFrameLimits(wire.WithMaxSliceLength(7))
	assert.Equal(t, artefactMetaDefault.Limits().RequireChecksum, limits.RequireChecksum)
	assert.Equal(t, uint32(7), limits.MaxSliceLength)
}
