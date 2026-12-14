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
	"fmt"
	"iter"
	"math"
	"sync"

	"piko.sh/periwinkle/wire"
	"piko.sh/periwinkle/wire/digest"
	"piko.sh/piko/internal/pwkframe"
	"piko.sh/piko/internal/registry/registry_dto"
	"piko.sh/piko/internal/registry/registry_schema/artefact_meta_pwk"
)

const (
	// maxPooledArtefactMetaBytes caps the encoded frame size whose builder is returned to
	// the pool, so one large artefact does not retain a large scratch allocation forever.
	maxPooledArtefactMetaBytes = 4 << 20

	// maxPooledArtefactMetaDigestItems caps the records, at every level, that a pooled
	// builder may have held after computing a logical digest.
	maxPooledArtefactMetaDigestItems = 4096
)

var (
	// ErrNilArtefactMeta is returned when a caller passes a nil artefact to an encoder or
	// digester.
	ErrNilArtefactMeta = errors.New("artefact metadata is nil")

	// ErrArtefactMetaOutOfRange is returned when a number does not fit its schema field.
	ErrArtefactMetaOutOfRange = errors.New("artefact metadata value is out of range")

	// artefactMetaDigestDomain scopes pwkd1-sha256 artefact digests to this schema type.
	artefactMetaDigestDomain = []byte("piko.registry.artefact_meta")

	// artefactMetaBuilderPool lends each encode a builder for exclusive use.
	artefactMetaBuilderPool = sync.Pool{
		New: func() any {
			return new(artefact_meta_pwk.ArtefactMetadataBuilder)
		},
	}

	// storedArtefactMetaEncodeOptions seals a stored row with a CRC32C checksum. The encoder
	// checks it against the limits registered for readers.
	storedArtefactMetaEncodeOptions = wire.ApplyEncodeOptions(
		wire.WithChecksum(true),
		wire.WithInvalidUTF8(wire.UTF8Reject),
	)

	// canonicalArtefactMetaEncodeOptions writes the canonical encoding, without a checksum,
	// within the limits readers apply.
	canonicalArtefactMetaEncodeOptions = wire.ApplyEncodeOptions(
		wire.WithChecksum(false),
		wire.WithInvalidUTF8(wire.UTF8Reject),
		wire.WithEncodeLimits(*pwkframe.PersistedLimits(wire.WithRequireChecksum(false))),
	)
)

// EncodeArtefactMeta encodes a checksummed payload for a registry row.
//
// ReleaseID belongs in a separate column. Readers derive Status from the variants.
//
// Takes artefact (*registry_dto.ArtefactMeta) which holds the metadata to serialise.
//
// Returns []byte which is the encoded frame, owned by the caller.
// Returns error for a nil artefact, invalid UTF-8, an unknown enum value, a chunk
// sequence number outside the int32 range or a frame over the reader limits.
func EncodeArtefactMeta(artefact *registry_dto.ArtefactMeta) ([]byte, error) {
	if artefact == nil {
		return nil, ErrNilArtefactMeta
	}
	artefactMetaDefault.Ensure()
	encoded, err := encodeArtefactMetaRecord(artefact, storedArtefactMetaEncodeOptions)
	if err != nil {
		return nil, fmt.Errorf("encoding artefact metadata %q: %w", artefact.ID, err)
	}
	return encoded, nil
}

// encodeCanonicalArtefactMeta produces deterministic bytes for a content digest.
//
// The encoding omits the checksum and fingerprint salt. Tags and parameters use a fixed
// order independent of map insertion order. Use EncodeArtefactMeta for stored rows, which
// require a checksum.
//
// Takes artefact (*registry_dto.ArtefactMeta) which holds the metadata to serialise.
//
// Returns []byte which is the canonical encoding.
// Returns error for a nil artefact, invalid UTF-8, an unknown enum value, a chunk
// sequence number outside the int32 range or a frame over the reader limits.
func encodeCanonicalArtefactMeta(artefact *registry_dto.ArtefactMeta) ([]byte, error) {
	if artefact == nil {
		return nil, ErrNilArtefactMeta
	}
	encoded, err := encodeArtefactMetaRecord(artefact, canonicalArtefactMetaEncodeOptions)
	if err != nil {
		return nil, fmt.Errorf("encoding canonical artefact metadata %q: %w", artefact.ID, err)
	}
	return encoded, nil
}

// DigestArtefactMeta computes the logical pwkd1-sha256 digest of an artefact.
//
// The digest ignores ReleaseID, Status and the insertion order of tags and parameters.
// A zero chunk duration produces a different digest from an unknown duration.
//
// Takes artefact (*registry_dto.ArtefactMeta) which holds the metadata to hash.
//
// Returns digest.Digest which is the logical value digest.
// Returns error for a nil artefact, invalid UTF-8, an unknown enum value or a chunk
// sequence number outside the int32 range.
func DigestArtefactMeta(artefact *registry_dto.ArtefactMeta) (digest.Digest, error) {
	if artefact == nil {
		return digest.Digest{}, ErrNilArtefactMeta
	}
	builder := acquireArtefactMetaBuilder()
	record, err := buildArtefactMetaRecord(builder, artefact)
	if err != nil {
		return digest.Digest{}, fmt.Errorf("digesting artefact metadata %q: %w", artefact.ID, err)
	}

	digester := digest.AcquireDigesterFor(artefactMetaDigestDomain, wire.DefaultMaxDepth)
	record.DigestTo(digester)
	sum, err := digester.Sum()
	digest.ReleaseDigester(digester)

	if err == nil && artefactMetaRecordCount(artefact) <= maxPooledArtefactMetaDigestItems {
		builder.Reset()
		artefactMetaBuilderPool.Put(builder)
	}
	if err != nil {
		return digest.Digest{}, fmt.Errorf("digesting artefact metadata %q: %w", artefact.ID, err)
	}
	return sum, nil
}

// encodeArtefactMetaRecord builds and encodes the metadata records in a pooled builder.
//
// Takes artefact (*registry_dto.ArtefactMeta) which holds the metadata to serialise.
// Takes options (wire.EncodeOptions) which selects the checksum.
//
// Returns []byte which is the encoded frame, owned by the caller.
// Returns error when a string is not valid UTF-8, a value has no schema member, or the
// frame exceeds the reader limits.
func encodeArtefactMetaRecord(artefact *registry_dto.ArtefactMeta, options wire.EncodeOptions) ([]byte, error) {
	builder := acquireArtefactMetaBuilder()
	record, err := buildArtefactMetaRecord(builder, artefact)
	if err != nil {
		return nil, err
	}
	encoded, err := builder.EncodeWithOptions(nil, record, options)
	if err == nil && len(encoded) <= maxPooledArtefactMetaBytes {
		builder.Reset()
		artefactMetaBuilderPool.Put(builder)
	}
	return encoded, err
}

// acquireArtefactMetaBuilder takes an empty builder from the pool.
//
// Returns *artefact_meta_pwk.ArtefactMetadataBuilder which the caller owns until
// returning the builder to the pool.
func acquireArtefactMetaBuilder() *artefact_meta_pwk.ArtefactMetadataBuilder {
	builder, ok := artefactMetaBuilderPool.Get().(*artefact_meta_pwk.ArtefactMetadataBuilder)
	if !ok {
		return new(artefact_meta_pwk.ArtefactMetadataBuilder)
	}
	builder.Reset()
	return builder
}

// artefactMetaRecordCount counts the records a builder holds for an artefact, at every
// level.
//
// Takes artefact (*registry_dto.ArtefactMeta) which is the converted artefact.
//
// Returns int which counts variants, chunks, profiles, tags, parameters and dependencies.
func artefactMetaRecordCount(artefact *registry_dto.ArtefactMeta) int {
	count := len(artefact.ActualVariants) + len(artefact.DesiredProfiles)
	for index := range artefact.ActualVariants {
		variant := &artefact.ActualVariants[index]
		count += len(variant.Chunks) + variant.MetadataTags.Len() + variant.Transform.Params.Len()
	}
	for index := range artefact.DesiredProfiles {
		profile := &artefact.DesiredProfiles[index].Profile
		count += profile.Params.Len() + profile.ResultingTags.Len() + profile.DependsOn.Len()
	}
	return count
}

// buildArtefactMetaRecord converts artefact metadata into the generated root record.
//
// Takes builder (*artefact_meta_pwk.ArtefactMetadataBuilder) which holds the records
// until its next encode or reset.
// Takes artefact (*registry_dto.ArtefactMeta) which holds the metadata to convert.
//
// Returns *artefact_meta_pwk.ArtefactMetadata which is ready to encode.
// Returns error when a value has no schema member or does not fit its field.
func buildArtefactMetaRecord(builder *artefact_meta_pwk.ArtefactMetadataBuilder, artefact *registry_dto.ArtefactMeta) (*artefact_meta_pwk.ArtefactMetadata, error) {
	record := builder.NewArtefactMetadata()
	*record = artefact_meta_pwk.ArtefactMetadata{
		ID:         artefact.ID,
		SourcePath: artefact.SourcePath,
		CreatedAt:  artefact.CreatedAt.Unix(),
		UpdatedAt:  artefact.UpdatedAt.Unix(),
		Variants:   nil,
		Profiles:   nil,
	}
	if len(artefact.ActualVariants) > 0 {
		record.Variants = builder.MakeVariants(len(artefact.ActualVariants))
		for index := range artefact.ActualVariants {
			variant, err := buildVariantRecord(builder, &artefact.ActualVariants[index])
			if err != nil {
				return nil, fmt.Errorf("variant %q: %w", artefact.ActualVariants[index].VariantID, err)
			}
			record.Variants[index] = variant
		}
	}
	if len(artefact.DesiredProfiles) > 0 {
		record.Profiles = builder.MakeDesiredProfiles(len(artefact.DesiredProfiles))
		for index := range artefact.DesiredProfiles {
			profile, err := buildDesiredProfileRecord(builder, &artefact.DesiredProfiles[index])
			if err != nil {
				return nil, fmt.Errorf("profile %q: %w", artefact.DesiredProfiles[index].Name, err)
			}
			record.Profiles[index] = profile
		}
	}
	return record, nil
}

// buildVariantRecord converts a variant into its generated record.
//
// Takes builder (*artefact_meta_pwk.ArtefactMetadataBuilder) which holds the records.
// Takes variant (*registry_dto.Variant) which is the variant to convert.
//
// Returns artefact_meta_pwk.Variant which holds the same fields, with the transform
// absent for a source variant.
// Returns error when the status or origin has no schema member or a chunk sequence number
// does not fit.
func buildVariantRecord(builder *artefact_meta_pwk.ArtefactMetadataBuilder, variant *registry_dto.Variant) (artefact_meta_pwk.Variant, error) {
	status, err := variantStatuses.toRecord(variant.Status)
	if err != nil {
		return artefact_meta_pwk.Variant{}, err
	}
	origin, err := variantOrigins.toRecord(variant.Origin)
	if err != nil {
		return artefact_meta_pwk.Variant{}, err
	}
	record := artefact_meta_pwk.Variant{
		Transform:        buildVariantTransformRecord(builder, &variant.Transform),
		VariantID:        variant.VariantID,
		StorageBackendID: variant.StorageBackendID,
		StorageKey:       variant.StorageKey,
		MIMEType:         variant.MimeType,
		ContentHash:      variant.ContentHash,
		BuildRelease:     variant.BuildRelease,
		BuildHash:        variant.BuildHash,
		InputFingerprint: variant.InputFingerprint,
		SRIHash:          variant.SRIHash,
		MetadataTags:     buildKeyValueRecords(builder, &variant.MetadataTags),
		Chunks:           nil,
		SizeBytes:        variant.SizeBytes,
		CreatedAt:        variant.CreatedAt.Unix(),
		Status:           status,
		Origin:           origin,
		Producer:         producerToRecord(variant.Producer),
		Kind:             kindToRecord(variant.Kind),
	}
	if len(variant.Chunks) > 0 {
		record.Chunks = builder.MakeVariantChunks(len(variant.Chunks))
		for index := range variant.Chunks {
			chunk, err := buildVariantChunkRecord(&variant.Chunks[index])
			if err != nil {
				return artefact_meta_pwk.Variant{}, err
			}
			record.Chunks[index] = chunk
		}
	}
	return record, nil
}

// buildVariantTransformRecord converts a variant's derivation recipe into its generated
// record.
//
// Takes builder (*artefact_meta_pwk.ArtefactMetadataBuilder) which holds the record.
// Takes transform (*registry_dto.VariantTransform) which is the recipe to convert.
//
// Returns *artefact_meta_pwk.VariantTransform which holds the same fields, or nil when
// the transform is zero, as it is for a source variant.
func buildVariantTransformRecord(builder *artefact_meta_pwk.ArtefactMetadataBuilder, transform *registry_dto.VariantTransform) *artefact_meta_pwk.VariantTransform {
	if transform.IsZero() {
		return nil
	}
	record := builder.NewVariantTransform()
	*record = artefact_meta_pwk.VariantTransform{
		ParentVariantID:   transform.ParentVariantID,
		ParentContentHash: transform.ParentContentHash,
		CapabilityName:    transform.CapabilityName,
		Parameters:        buildKeyValueRecords(builder, &transform.Params),
		CapabilityVersion: transform.CapabilityVersion,
	}
	return record
}

// buildVariantChunkRecord converts a variant chunk into its generated record.
//
// Takes chunk (*registry_dto.VariantChunk) which is the chunk to convert.
//
// Returns artefact_meta_pwk.VariantChunk which shares the duration pointer with chunk.
// Returns error which wraps ErrArtefactMetaOutOfRange for a sequence number outside
// the int32 range.
func buildVariantChunkRecord(chunk *registry_dto.VariantChunk) (artefact_meta_pwk.VariantChunk, error) {
	if chunk.SequenceNumber < math.MinInt32 || chunk.SequenceNumber > math.MaxInt32 {
		return artefact_meta_pwk.VariantChunk{}, fmt.Errorf("%w: chunk %q sequence number %d does not fit in 32 bits",
			ErrArtefactMetaOutOfRange, chunk.ChunkID, chunk.SequenceNumber)
	}
	return artefact_meta_pwk.VariantChunk{
		DurationSeconds:  chunk.DurationSeconds,
		ChunkID:          chunk.ChunkID,
		StorageKey:       chunk.StorageKey,
		StorageBackendID: chunk.StorageBackendID,
		ContentHash:      chunk.ContentHash,
		MIMEType:         chunk.MimeType,
		SizeBytes:        chunk.SizeBytes,
		CreatedAt:        chunk.CreatedAt.Unix(),
		SequenceNumber:   int32(chunk.SequenceNumber),
	}, nil
}

// buildDesiredProfileRecord converts a named profile into its generated record.
//
// Takes builder (*artefact_meta_pwk.ArtefactMetadataBuilder) which holds the records.
// Takes profile (*registry_dto.NamedProfile) which is the profile to convert.
//
// Returns artefact_meta_pwk.DesiredProfile which holds the same fields.
// Returns error when the priority has no schema member.
func buildDesiredProfileRecord(builder *artefact_meta_pwk.ArtefactMetadataBuilder, profile *registry_dto.NamedProfile) (artefact_meta_pwk.DesiredProfile, error) {
	priority, err := profilePriorities.toRecord(profile.Profile.Priority)
	if err != nil {
		return artefact_meta_pwk.DesiredProfile{}, err
	}
	record := artefact_meta_pwk.DesiredProfile{
		Name:           profile.Name,
		CapabilityName: profile.Profile.CapabilityName,
		Parameters:     buildKeyValueRecords(builder, &profile.Profile.Params),
		ResultingTags:  buildKeyValueRecords(builder, &profile.Profile.ResultingTags),
		DependsOn:      nil,
		Priority:       priority,
	}
	if count := profile.Profile.DependsOn.Len(); count > 0 {
		record.DependsOn = builder.MakeStrings(count)
		for index := range count {
			record.DependsOn[index] = profile.Profile.DependsOn.Get(index)
		}
	}
	return record, nil
}

// buildKeyValueRecords writes the pairs of a tag or parameter set into builder records.
//
// System tags or known parameters come first. Custom entries follow in name order.
//
// Takes builder (*artefact_meta_pwk.ArtefactMetadataBuilder) which holds the records.
// Takes pairs (keyValueSet) which is the tag or parameter set to convert.
//
// Returns []artefact_meta_pwk.KeyValue which holds one record per pair, or nil when the
// set is empty.
func buildKeyValueRecords(builder *artefact_meta_pwk.ArtefactMetadataBuilder, pairs keyValueSet) []artefact_meta_pwk.KeyValue {
	count := pairs.Len()
	if count == 0 {
		return nil
	}
	return fillKeyValueRecords(builder.MakeKeyValues(count), pairs.All())
}

// fillKeyValueRecords writes key-value pairs into records in the order they are yielded.
//
// Takes records ([]artefact_meta_pwk.KeyValue) which has room for every pair.
// Takes pairs (iter.Seq2[string, string]) which yields the pairs.
//
// Returns []artefact_meta_pwk.KeyValue which holds the pairs written, never more than
// records holds.
func fillKeyValueRecords(records []artefact_meta_pwk.KeyValue, pairs iter.Seq2[string, string]) []artefact_meta_pwk.KeyValue {
	count := 0
	for key, value := range pairs {
		if count == len(records) {
			break
		}
		records[count] = artefact_meta_pwk.KeyValue{Key: key, Value: value}
		count++
	}
	return records[:count:count]
}
