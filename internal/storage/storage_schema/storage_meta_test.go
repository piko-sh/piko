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

package storage_schema_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/periwinkle/wire"
	"piko.sh/piko/internal/storage/storage_schema"
	"piko.sh/piko/internal/storage/storage_schema/storage_meta_pwk"
)

const (
	pinnedV1CompatibilityID uint64 = 0x7d685f560a52f79b
)

func TestStorageMetaV1CompatibilityIDIsPinned(t *testing.T) {
	t.Parallel()

	assert.Equal(t, pinnedV1CompatibilityID, storage_meta_pwk.ExpectedObjectMetadataV1SchemaCompatibilityID,
		"storage_meta/v1_init.pwk changed incompatibly; add a new lineage revision instead")
	assert.Equal(t, pinnedV1CompatibilityID, storage_meta_pwk.ExpectedTransformerChainV1SchemaCompatibilityID,
		"the transformer chain root shares the storage_meta revision identity")
}

func TestObjectMetadata_RoundTrip(t *testing.T) {
	t.Parallel()

	metadata := map[string]string{"content-type": "text/plain", "owner": "Größe"}
	encoded, err := storage_schema.EncodeObjectMetadata(metadata)
	require.NoError(t, err)

	decoded, err := storage_schema.DecodeObjectMetadata(encoded)
	require.NoError(t, err)
	assert.Equal(t, metadata, decoded)
}

func TestObjectMetadata_Errors(t *testing.T) {
	t.Parallel()

	_, err := storage_schema.DecodeObjectMetadata(nil)
	require.ErrorIs(t, err, storage_schema.ErrEmptyMetadata)

	_, err = storage_schema.DecodeObjectMetadata([]byte(`{"old":"json sidecar"}`))
	require.Error(t, err, "data that is not a sidecar frame is rejected")

	oversized := map[string]string{"big": strings.Repeat("x", int(storage_schema.DefaultMaxObjectMetadataBytes))}
	_, err = storage_schema.EncodeObjectMetadata(oversized)
	require.ErrorIs(t, err, wire.ErrLimitExceeded, "the encoder applies the reader's limit")

	unchecked, err := storage_meta_pwk.EncodeObjectMetadata(nil, &storage_meta_pwk.ObjectMetadata{Entries: oversized},
		wire.WithChecksum(true), wire.WithEncodeLimits(wire.DefaultVerifyLimits()))
	require.NoError(t, err)
	_, err = storage_schema.DecodeObjectMetadata(unchecked)
	require.ErrorIs(t, err, wire.ErrLimitExceeded)

	unsealed, err := storage_meta_pwk.EncodeObjectMetadata(nil,
		&storage_meta_pwk.ObjectMetadata{Entries: map[string]string{"a": "b"}},
		wire.WithEncodeLimits(wire.VerifyLimits{}))
	require.NoError(t, err)
	_, err = storage_schema.DecodeObjectMetadata(unsealed)
	require.Error(t, err, "a frame without a checksum is rejected")

	empty, err := storage_schema.EncodeObjectMetadata(nil)
	require.NoError(t, err)
	decoded, err := storage_schema.DecodeObjectMetadata(empty)
	require.NoError(t, err)
	assert.Nil(t, decoded)
}

func TestTransformerChain_RoundTrip(t *testing.T) {
	t.Parallel()

	text, err := storage_schema.EncodeTransformerChain([]string{"zstd", "encrypt"})
	require.NoError(t, err)

	names, err := storage_schema.DecodeTransformerChain(text, 64)
	require.NoError(t, err)
	assert.Equal(t, []string{"zstd", "encrypt"}, names)
}

func TestTransformerChain_Errors(t *testing.T) {
	t.Parallel()

	_, err := storage_schema.DecodeTransformerChain("", 64)
	require.ErrorIs(t, err, storage_schema.ErrEmptyMetadata)

	_, err = storage_schema.DecodeTransformerChain(`["zstd"]`, 64)
	require.Error(t, err, "the old JSON form is rejected")

	_, err = storage_schema.DecodeTransformerChain(strings.Repeat("A", 64<<10), 64)
	require.ErrorIs(t, err, storage_schema.ErrMetadataTooLarge)

	text, err := storage_schema.EncodeTransformerChain([]string{"a", "b", "c"})
	require.NoError(t, err)
	_, err = storage_schema.DecodeTransformerChain(text, 2)
	require.ErrorIs(t, err, storage_schema.ErrMetadataTooLarge, "the name limit applies")

	_, err = storage_schema.EncodeTransformerChain([]string{"\xff"})
	require.Error(t, err)

	_, err = storage_schema.DecodeTransformerChain("AAAA", 2)
	require.Error(t, err)
}

func TestUnconfiguredStorageMetadataEnforcesItsPreset(t *testing.T) {
	storage_schema.ResetFrameLimits()
	t.Cleanup(storage_schema.ResetFrameLimits)

	unsealed, err := storage_meta_pwk.EncodeObjectMetadata(nil,
		&storage_meta_pwk.ObjectMetadata{Entries: map[string]string{"a": "b"}},
		wire.WithEncodeLimits(wire.VerifyLimits{}))
	require.NoError(t, err)
	_, err = storage_meta_pwk.OpenObjectMetadataLatest(unsealed, new(wire.DefaultVerifyLimits()))
	require.NoError(t, err, "the standard limits accept a frame without a checksum")
	_, err = storage_schema.DecodeObjectMetadata(unsealed)
	require.Error(t, err, "an unconfigured package still requires a checksum")

	oversized := map[string]string{"big": strings.Repeat("x", int(storage_schema.DefaultMaxObjectMetadataBytes))}
	_, err = storage_schema.EncodeObjectMetadata(oversized)
	require.ErrorIs(t, err, wire.ErrLimitExceeded)

	storage_schema.ResetFrameLimits()
	_, err = storage_schema.EncodeTransformerChain(make([]string, 2000))
	require.ErrorIs(t, err, wire.ErrLimitExceeded, "the transformer chain preset applies without configuration")

	storage_schema.ConfigureFrameLimits(storage_schema.FrameLimits{})
	_, err = storage_schema.DecodeObjectMetadata(unsealed)
	require.Error(t, err)
}

func TestConfigureFrameLimitsAppliesTheConfiguredSizes(t *testing.T) {
	storage_schema.ResetFrameLimits()
	t.Cleanup(storage_schema.ResetFrameLimits)

	storage_schema.ConfigureFrameLimits(storage_schema.FrameLimits{MaxObjectMetadataBytes: 256, MaxTransformerChainBytes: 64})

	_, err := storage_schema.EncodeObjectMetadata(map[string]string{"big": strings.Repeat("x", 512)})
	require.ErrorIs(t, err, wire.ErrLimitExceeded)
	_, err = storage_schema.EncodeTransformerChain([]string{strings.Repeat("n", 128)})
	require.ErrorIs(t, err, wire.ErrLimitExceeded)
	_, err = storage_schema.DecodeTransformerChain(strings.Repeat("A", 128), 64)
	require.ErrorIs(t, err, storage_schema.ErrMetadataTooLarge, "the configured chain size applies before decoding")
}
