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
	"math"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/registry/registry_dto"
)

func newFullArtefact() *registry_dto.ArtefactMeta {
	created := time.Unix(1_700_000_000, 0)
	updated := time.Unix(1_700_000_600, 0)
	duration := 6.006
	zeroDuration := 0.0

	tags := registry_dto.Tags{}
	tags.SetByName("mimeType", "image/webp")
	tags.SetByName("custom-b", "2")
	tags.SetByName("custom-a", "1")

	parameters := registry_dto.ProfileParams{}
	parameters.SetByName("width", "640")
	parameters.SetByName("x-extra", "yes")

	resultingTags := registry_dto.Tags{}
	resultingTags.SetByName("role", "thumbnail")

	return &registry_dto.ArtefactMeta{
		CreatedAt:  created,
		UpdatedAt:  updated,
		ID:         "assets/images/hero.png",
		SourcePath: "assets/images/hero.png",
		DesiredProfiles: []registry_dto.NamedProfile{{
			Name: "thumb",
			Profile: registry_dto.DesiredProfile{
				Priority:       registry_dto.PriorityNeed,
				CapabilityName: "image-transform",
				Params:         parameters,
				ResultingTags:  resultingTags,
				DependsOn:      registry_dto.DependenciesFromSlice([]string{"source"}),
			},
		}},
		ActualVariants: []registry_dto.Variant{
			{
				CreatedAt:        created,
				MetadataTags:     tags,
				SRIHash:          "sha384-abc",
				Origin:           registry_dto.VariantOriginBuild,
				StorageKey:       "blobs/source",
				MimeType:         "image/png",
				VariantID:        "source",
				ContentHash:      "hash-source",
				Status:           registry_dto.VariantStatusReady,
				StorageBackendID: "local",
				BuildRelease:     "rel-1",
				BuildHash:        "build-hash",
				InputFingerprint: "",
				SizeBytes:        4096,
				Producer:         registry_dto.ProducerBuild,
				Kind:             registry_dto.KindSource,
			},
			{
				CreatedAt:        created,
				MetadataTags:     registry_dto.Tags{},
				StorageKey:       "blobs/thumb",
				MimeType:         "video/mp4",
				VariantID:        "thumb",
				ContentHash:      "hash-thumb",
				Status:           registry_dto.VariantStatusPending,
				StorageBackendID: "local",
				InputFingerprint: "fingerprint",
				Transform: registry_dto.VariantTransform{
					ParentVariantID:   "source",
					ParentContentHash: "hash-source",
					CapabilityName:    "image-transform",
					Params:            parameters,
					CapabilityVersion: 3,
				},
				Chunks: []registry_dto.VariantChunk{
					{
						CreatedAt:        created,
						DurationSeconds:  &duration,
						ChunkID:          "chunk-0",
						StorageKey:       "blobs/thumb/0",
						StorageBackendID: "local",
						ContentHash:      "hash-chunk-0",
						MimeType:         "video/mp2t",
						SizeBytes:        100,
						SequenceNumber:   0,
					},
					{
						CreatedAt:        created,
						DurationSeconds:  &zeroDuration,
						ChunkID:          "chunk-1",
						StorageKey:       "blobs/thumb/1",
						StorageBackendID: "local",
						MimeType:         "video/mp2t",
						SizeBytes:        50,
						SequenceNumber:   1,
					},
					{
						CreatedAt:        created,
						DurationSeconds:  nil,
						ChunkID:          "chunk-2",
						StorageKey:       "blobs/thumb/2",
						StorageBackendID: "local",
						MimeType:         "video/mp2t",
						SizeBytes:        25,
						SequenceNumber:   2,
					},
				},
				SizeBytes: 175,
				Producer:  registry_dto.ProducerRuntime,
				Kind:      registry_dto.KindDerived,
			},
		},
	}
}

func TestEncodeDecodeArtefactMeta_RoundTrip(t *testing.T) {
	t.Parallel()

	original := newFullArtefact()
	encoded, err := EncodeArtefactMeta(original)
	require.NoError(t, err)

	decoded, err := DecodeArtefactMeta(encoded)
	require.NoError(t, err)

	expected := original.Clone()
	expected.Status = registry_dto.VariantStatusReady
	expected.ActualVariants[1].Transform.Params = original.ActualVariants[1].Transform.Params.Clone()
	assert.Equal(t, expected, decoded)
}

func TestEncodeArtefactMeta_EmptyArtefact(t *testing.T) {
	t.Parallel()

	encoded, err := EncodeArtefactMeta(&registry_dto.ArtefactMeta{ID: "empty"})
	require.NoError(t, err)
	decoded, err := DecodeArtefactMeta(encoded)
	require.NoError(t, err)

	assert.Equal(t, "empty", decoded.ID)
	assert.Nil(t, decoded.ActualVariants)
	assert.Nil(t, decoded.DesiredProfiles)
	assert.Equal(t, registry_dto.VariantStatusPending, decoded.Status)
}

func TestEncodeArtefactMeta_RejectsNil(t *testing.T) {
	t.Parallel()

	encoded, err := EncodeArtefactMeta(nil)
	require.ErrorIs(t, err, ErrNilArtefactMeta)
	assert.Nil(t, encoded)

	canonical, err := encodeCanonicalArtefactMeta(nil)
	require.ErrorIs(t, err, ErrNilArtefactMeta)
	assert.Nil(t, canonical)

	sum, err := DigestArtefactMeta(nil)
	require.ErrorIs(t, err, ErrNilArtefactMeta)
	assert.Zero(t, sum)
}

func TestDigestArtefactMeta_RejectsInvalidUTF8(t *testing.T) {
	t.Parallel()

	_, err := DigestArtefactMeta(&registry_dto.ArtefactMeta{ID: "bad\xff"})
	require.Error(t, err)
}

func TestDigestArtefactMeta_IgnoresReleaseIDAndStatus(t *testing.T) {
	t.Parallel()

	first := newFullArtefact()
	first.ReleaseID = "rel-1"
	first.Status = registry_dto.VariantStatusReady

	second := newFullArtefact()
	second.ReleaseID = ""
	second.Status = registry_dto.VariantStatusPending

	firstSum, err := DigestArtefactMeta(first)
	require.NoError(t, err)
	secondSum, err := DigestArtefactMeta(second)
	require.NoError(t, err)
	assert.Equal(t, firstSum, secondSum)
}

func TestEncodeArtefactMeta_RejectsInvalidUTF8(t *testing.T) {
	t.Parallel()

	_, err := EncodeArtefactMeta(&registry_dto.ArtefactMeta{ID: "bad\xff"})
	require.Error(t, err)

	_, err = encodeCanonicalArtefactMeta(&registry_dto.ArtefactMeta{ID: "bad\xff"})
	require.Error(t, err)
}

func TestEncodeArtefactMeta_ClampsOutOfRangeEnums(t *testing.T) {
	t.Parallel()

	artefact := &registry_dto.ArtefactMeta{
		ID: "enum",
		ActualVariants: []registry_dto.Variant{{
			VariantID: "source",
			Producer:  registry_dto.VariantProducer(200),
			Kind:      registry_dto.VariantKind(201),
		}},
	}
	encoded, err := EncodeArtefactMeta(artefact)
	require.NoError(t, err)
	decoded, err := DecodeArtefactMeta(encoded)
	require.NoError(t, err)

	assert.Equal(t, registry_dto.ProducerUnknown, decoded.ActualVariants[0].Producer)
	assert.Equal(t, registry_dto.KindUnknown, decoded.ActualVariants[0].Kind)
}

func TestCanonicalArtefactMeta_IsDeterministicAndUnchecksummed(t *testing.T) {
	t.Parallel()

	first, err := encodeCanonicalArtefactMeta(newFullArtefact())
	require.NoError(t, err)
	second, err := encodeCanonicalArtefactMeta(newFullArtefact())
	require.NoError(t, err)
	assert.Equal(t, first, second)

	stored, err := EncodeArtefactMeta(newFullArtefact())
	require.NoError(t, err)
	assert.NotEqual(t, first, stored, "the stored form carries a checksum the canonical form omits")

	_, err = DecodeArtefactMeta(first)
	require.Error(t, err, "a stored row must carry a checksum")
}

func TestEncodeArtefactMeta_RejectsValuesTheSchemaCannotStore(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		mutate func(artefact *registry_dto.ArtefactMeta)
		name   string
	}{
		{name: "status", mutate: func(artefact *registry_dto.ArtefactMeta) {
			artefact.ActualVariants[0].Status = "FAILED"
		}},
		{name: "origin", mutate: func(artefact *registry_dto.ArtefactMeta) {
			artefact.ActualVariants[0].Origin = "elsewhere"
		}},
		{name: "priority", mutate: func(artefact *registry_dto.ArtefactMeta) {
			artefact.DesiredProfiles[0].Profile.Priority = "MAYBE"
		}},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			artefact := newFullArtefact()
			testCase.mutate(artefact)
			_, err := EncodeArtefactMeta(artefact)
			require.ErrorIs(t, err, ErrArtefactMetaUnknownValue)
			_, err = encodeCanonicalArtefactMeta(artefact)
			require.ErrorIs(t, err, ErrArtefactMetaUnknownValue)
			_, err = DigestArtefactMeta(artefact)
			require.ErrorIs(t, err, ErrArtefactMetaUnknownValue)
		})
	}
}

func TestEncodeArtefactMeta_RejectsSequenceNumberOutOfRange(t *testing.T) {
	t.Parallel()

	for _, sequence := range []int{math.MaxInt32 + 1, math.MinInt32 - 1} {
		artefact := newFullArtefact()
		artefact.ActualVariants[1].Chunks[0].SequenceNumber = sequence
		_, err := EncodeArtefactMeta(artefact)
		require.ErrorIs(t, err, ErrArtefactMetaOutOfRange)
	}
}

func TestArtefactMetaRecordCount_CountsEveryLevel(t *testing.T) {
	t.Parallel()

	assert.Equal(t, 15, artefactMetaRecordCount(newFullArtefact()))
	assert.Zero(t, artefactMetaRecordCount(&registry_dto.ArtefactMeta{}))
}
