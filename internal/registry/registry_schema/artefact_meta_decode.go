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
	"time"

	"piko.sh/periwinkle/wire"
	"piko.sh/piko/internal/pwkframe"
	"piko.sh/piko/internal/registry/registry_dto"
	"piko.sh/piko/internal/registry/registry_schema/artefact_meta_pwk"
)

var (
	// ErrArtefactMetaEmpty is returned when an artefact row holds no payload.
	ErrArtefactMetaEmpty = errors.New("artefact metadata payload is empty")

	// ErrArtefactMetaTruncated is returned when an artefact payload was cut short.
	ErrArtefactMetaTruncated = errors.New("artefact metadata payload is truncated")

	// ErrArtefactMetaSchemaMismatch identifies incompatible metadata that needs
	// republishing.
	ErrArtefactMetaSchemaMismatch = errors.New("artefact metadata schema version mismatch")

	// ErrCorruptArtefactMeta reports other verification failures, including checksum
	// mismatches.
	ErrCorruptArtefactMeta = errors.New("artefact metadata payload is corrupt")
)

// DecodeArtefactMeta verifies a checksummed payload and decodes it into owned metadata.
//
// The caller can reuse the input buffer immediately. ReleaseID stays empty for the caller
// to fill from its column. Status is derived from the variants.
//
// Takes data ([]byte) which holds the encoded frame.
//
// Returns *registry_dto.ArtefactMeta which is the decoded metadata.
// Returns error which is ErrArtefactMetaEmpty for empty input or wraps
// ErrArtefactMetaTruncated, ErrArtefactMetaSchemaMismatch or ErrCorruptArtefactMeta
// when verification fails.
func DecodeArtefactMeta(data []byte) (*registry_dto.ArtefactMeta, error) {
	if len(data) == 0 {
		return nil, ErrArtefactMetaEmpty
	}
	artefactMetaDefault.Ensure()
	view, err := artefact_meta_pwk.OpenArtefactMetadataLatest(data, nil)
	if err != nil {
		return nil, describeArtefactMetaOpenError(data, err)
	}
	return convertArtefactMetaView(&view), nil
}

// describeArtefactMetaOpenError distinguishes incompatible metadata from truncated or
// corrupt payloads.
//
// Takes data ([]byte) which is the payload that failed to open.
// Takes err (error) which is the verification failure from Periwinkle.
//
// Returns error which wraps ErrArtefactMetaTruncated, ErrArtefactMetaSchemaMismatch or
// ErrCorruptArtefactMeta, together with err.
func describeArtefactMetaOpenError(data []byte, err error) error {
	switch {
	case pwkframe.IsTruncated(data, err):
		return fmt.Errorf("%w: %w", ErrArtefactMetaTruncated, err)
	case pwkframe.IsSchemaMismatch(err):
		return fmt.Errorf("%w (republish required): %w", ErrArtefactMetaSchemaMismatch, err)
	default:
		return fmt.Errorf("%w: %w", ErrCorruptArtefactMeta, err)
	}
}

// convertArtefactMetaView computes the artefact status and copies the string table for
// the decoded metadata.
//
// Takes view (*artefact_meta_pwk.ArtefactMetadataView) which is the verified root.
//
// Returns *registry_dto.ArtefactMeta which owns the decoded metadata.
func convertArtefactMetaView(view *artefact_meta_pwk.ArtefactMetadataView) *registry_dto.ArtefactMeta {
	stringSlab := view.CloneStringSlab()
	artefact := &registry_dto.ArtefactMeta{
		CreatedAt:       time.Unix(view.CreatedAt(), 0),
		UpdatedAt:       time.Unix(view.UpdatedAt(), 0),
		ID:              stringSlab.Pinned(view.IDReference()),
		ReleaseID:       "",
		SourcePath:      stringSlab.Pinned(view.SourcePathReference()),
		Status:          "",
		DesiredProfiles: nil,
		ActualVariants:  nil,
	}
	if count := view.VariantsLen(); count > 0 {
		artefact.ActualVariants = make([]registry_dto.Variant, count)
		for index := range count {
			artefact.ActualVariants[index] = convertVariantView(view.VariantsAt(index), stringSlab)
		}
	}
	if count := view.ProfilesLen(); count > 0 {
		artefact.DesiredProfiles = make([]registry_dto.NamedProfile, count)
		for index := range count {
			artefact.DesiredProfiles[index] = convertDesiredProfileView(view.ProfilesAt(index), stringSlab)
		}
	}
	artefact.Status = artefact.ComputeStatus()
	return artefact
}

// convertVariantView converts a variant view into a DTO variant.
//
// Takes view (artefact_meta_pwk.VariantView) which is the verified variant.
// Takes stringSlab (wire.DetachedStrings) which is the copied string table.
//
// Returns registry_dto.Variant which holds the same fields, with a zero transform when
// the variant carries none.
func convertVariantView(view artefact_meta_pwk.VariantView, stringSlab wire.DetachedStrings) registry_dto.Variant {
	variant := registry_dto.Variant{
		CreatedAt:        time.Unix(view.CreatedAt(), 0),
		MetadataTags:     registry_dto.Tags{},
		SRIHash:          stringSlab.Pinned(view.SRIHashReference()),
		Origin:           variantOrigins.fromRecord(view.Origin()),
		StorageKey:       stringSlab.Pinned(view.StorageKeyReference()),
		MimeType:         stringSlab.Pinned(view.MIMETypeReference()),
		VariantID:        stringSlab.Pinned(view.VariantIDReference()),
		ContentHash:      stringSlab.Pinned(view.ContentHashReference()),
		Status:           variantStatuses.fromRecord(view.Status()),
		StorageBackendID: stringSlab.Pinned(view.StorageBackendIDReference()),
		BuildRelease:     stringSlab.Pinned(view.BuildReleaseReference()),
		BuildHash:        stringSlab.Pinned(view.BuildHashReference()),
		InputFingerprint: stringSlab.Pinned(view.InputFingerprintReference()),
		Transform:        registry_dto.VariantTransform{},
		Chunks:           nil,
		SizeBytes:        view.SizeBytes(),
		Producer:         producerFromRecord(view.Producer()),
		Kind:             kindFromRecord(view.Kind()),
	}
	if transform, ok := view.Transform(); ok {
		variant.Transform = convertVariantTransformView(transform, stringSlab)
	}
	for index := range view.MetadataTagsLen() {
		tag := view.MetadataTagsAt(index)
		variant.MetadataTags.SetByName(stringSlab.Pinned(tag.KeyReference()), stringSlab.Pinned(tag.ValueReference()))
	}
	if count := view.ChunksLen(); count > 0 {
		variant.Chunks = make([]registry_dto.VariantChunk, count)
		for index := range count {
			variant.Chunks[index] = convertVariantChunkView(view.ChunksAt(index), stringSlab)
		}
	}
	return variant
}

// convertVariantTransformView converts a derivation recipe view into a DTO transform.
//
// Takes view (artefact_meta_pwk.VariantTransformView) which is the verified recipe.
// Takes stringSlab (wire.DetachedStrings) which is the copied string table.
//
// Returns registry_dto.VariantTransform which holds the same fields.
func convertVariantTransformView(view artefact_meta_pwk.VariantTransformView, stringSlab wire.DetachedStrings) registry_dto.VariantTransform {
	transform := registry_dto.VariantTransform{
		ParentVariantID:   stringSlab.Pinned(view.ParentVariantIDReference()),
		ParentContentHash: stringSlab.Pinned(view.ParentContentHashReference()),
		CapabilityName:    stringSlab.Pinned(view.CapabilityNameReference()),
		Params:            registry_dto.ProfileParams{},
		CapabilityVersion: view.CapabilityVersion(),
	}
	for index := range view.ParametersLen() {
		parameter := view.ParametersAt(index)
		transform.Params.SetByName(stringSlab.Pinned(parameter.KeyReference()), stringSlab.Pinned(parameter.ValueReference()))
	}
	return transform
}

// convertVariantChunkView converts a chunk view into a DTO chunk.
//
// Takes view (artefact_meta_pwk.VariantChunkView) which is the verified chunk.
// Takes stringSlab (wire.DetachedStrings) which is the copied string table.
//
// Returns registry_dto.VariantChunk which holds the same fields, with a nil duration when
// the chunk carries none.
func convertVariantChunkView(view artefact_meta_pwk.VariantChunkView, stringSlab wire.DetachedStrings) registry_dto.VariantChunk {
	chunk := registry_dto.VariantChunk{
		CreatedAt:        time.Unix(view.CreatedAt(), 0),
		DurationSeconds:  nil,
		ChunkID:          stringSlab.Pinned(view.ChunkIDReference()),
		StorageKey:       stringSlab.Pinned(view.StorageKeyReference()),
		StorageBackendID: stringSlab.Pinned(view.StorageBackendIDReference()),
		ContentHash:      stringSlab.Pinned(view.ContentHashReference()),
		MimeType:         stringSlab.Pinned(view.MIMETypeReference()),
		SizeBytes:        view.SizeBytes(),
		SequenceNumber:   int(view.SequenceNumber()),
	}
	if duration, ok := view.DurationSeconds(); ok {
		chunk.DurationSeconds = new(duration)
	}
	return chunk
}

// convertDesiredProfileView converts a profile view into a DTO named profile.
//
// Takes view (artefact_meta_pwk.DesiredProfileView) which is the verified profile.
// Takes stringSlab (wire.DetachedStrings) which is the copied string table.
//
// Returns registry_dto.NamedProfile which holds the same fields.
func convertDesiredProfileView(view artefact_meta_pwk.DesiredProfileView, stringSlab wire.DetachedStrings) registry_dto.NamedProfile {
	profile := registry_dto.NamedProfile{
		Name: stringSlab.Pinned(view.NameReference()),
		Profile: registry_dto.DesiredProfile{
			Priority:       profilePriorities.fromRecord(view.Priority()),
			CapabilityName: stringSlab.Pinned(view.CapabilityNameReference()),
			Params:         registry_dto.ProfileParams{},
			ResultingTags:  registry_dto.Tags{},
			DependsOn:      registry_dto.Dependencies{},
		},
	}
	for index := range view.ParametersLen() {
		parameter := view.ParametersAt(index)
		profile.Profile.Params.SetByName(stringSlab.Pinned(parameter.KeyReference()), stringSlab.Pinned(parameter.ValueReference()))
	}
	for index := range view.ResultingTagsLen() {
		tag := view.ResultingTagsAt(index)
		profile.Profile.ResultingTags.SetByName(stringSlab.Pinned(tag.KeyReference()), stringSlab.Pinned(tag.ValueReference()))
	}
	for index := range view.DependsOnLen() {
		profile.Profile.DependsOn.Add(stringSlab.Pinned(view.DependsOnReferenceAt(index)))
	}
	return profile
}
