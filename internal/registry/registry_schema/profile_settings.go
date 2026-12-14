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

	"piko.sh/piko/internal/registry/registry_dto"
	"piko.sh/piko/internal/registry/registry_schema/artefact_meta_pwk"
)

var (
	// ErrNilProfile is returned when EncodeProfileSettings receives a nil profile.
	ErrNilProfile = errors.New("desired profile is nil")

	// ErrProfileSettingsEmpty is returned when a profile row holds no payload.
	ErrProfileSettingsEmpty = errors.New("profile settings payload is empty")
)

// keyValueSet is a tag or parameter set that yields its pairs in a fixed order.
type keyValueSet interface {
	// Len returns the number of pairs.
	//
	// Returns int which is the pair count.
	Len() int

	// All yields every pair in order.
	//
	// Returns iter.Seq2[string, string] which yields each key and value.
	All() iter.Seq2[string, string]
}

// EncodeProfileSettings encodes the parameters, resulting tags and dependencies of a
// desired profile for its registry row.
//
// Takes profile (*registry_dto.DesiredProfile) which holds the settings.
//
// Returns []byte which is the checksummed frame, owned by the caller.
// Returns error when profile is nil, a string is not valid UTF-8, or the frame exceeds
// the reader limits.
func EncodeProfileSettings(profile *registry_dto.DesiredProfile) ([]byte, error) {
	if profile == nil {
		return nil, ErrNilProfile
	}
	record := artefact_meta_pwk.ProfileSettings{
		Parameters:    keyValueRecords(&profile.Params),
		ResultingTags: keyValueRecords(&profile.ResultingTags),
		DependsOn:     nil,
	}
	if count := profile.DependsOn.Len(); count > 0 {
		record.DependsOn = make([]string, count)
		for index := range count {
			record.DependsOn[index] = profile.DependsOn.Get(index)
		}
	}
	profileSettingsDefault.Ensure()
	encoded, err := artefact_meta_pwk.EncodeProfileSettingsWithOptions(nil, &record, storedArtefactMetaEncodeOptions)
	if err != nil {
		return nil, fmt.Errorf("encoding profile settings: %w", err)
	}
	return encoded, nil
}

// DecodeProfileSettings verifies a stored frame and merges its settings into profile.
//
// Stored parameters and tags overwrite matching keys. Dependencies append to the
// existing list. A failed verification leaves profile unchanged.
//
// Takes data ([]byte) which holds the encoded frame.
// Takes profile (*registry_dto.DesiredProfile) which must be non-nil to receive settings.
//
// Returns error which is ErrProfileSettingsEmpty for empty input or wraps
// ErrArtefactMetaTruncated, ErrArtefactMetaSchemaMismatch or ErrCorruptArtefactMeta
// when verification fails.
func DecodeProfileSettings(data []byte, profile *registry_dto.DesiredProfile) error {
	if len(data) == 0 {
		return ErrProfileSettingsEmpty
	}
	profileSettingsDefault.Ensure()
	view, err := artefact_meta_pwk.OpenProfileSettingsLatest(data, nil)
	if err != nil {
		return describeArtefactMetaOpenError(data, err)
	}
	record := view.Decode()
	for _, parameter := range record.Parameters {
		profile.Params.SetByName(parameter.Key, parameter.Value)
	}
	for _, tag := range record.ResultingTags {
		profile.ResultingTags.SetByName(tag.Key, tag.Value)
	}
	for _, dependency := range record.DependsOn {
		profile.DependsOn.Add(dependency)
	}
	return nil
}

// keyValueRecords collects the pairs of a tag or parameter set into records in the order
// they are yielded.
//
// Takes pairs (keyValueSet) which is the set to convert.
//
// Returns []artefact_meta_pwk.KeyValue which holds the pairs, or nil when the set is
// empty.
func keyValueRecords(pairs keyValueSet) []artefact_meta_pwk.KeyValue {
	count := pairs.Len()
	if count == 0 {
		return nil
	}
	return fillKeyValueRecords(make([]artefact_meta_pwk.KeyValue, count), pairs.All())
}
