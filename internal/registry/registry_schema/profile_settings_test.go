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
	"iter"
	"maps"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/piko/internal/registry/registry_dto"
)

func TestProfileSettings_RoundTrip(t *testing.T) {
	t.Parallel()

	var profile registry_dto.DesiredProfile
	profile.Params.SetByName("width", "640")
	profile.Params.SetByName("custom", "yes")
	profile.ResultingTags.SetByName("type", "image")
	profile.DependsOn.Add("source")
	profile.DependsOn.Add("minified")

	encoded, err := EncodeProfileSettings(&profile)
	require.NoError(t, err)

	var decoded registry_dto.DesiredProfile
	require.NoError(t, DecodeProfileSettings(encoded, &decoded))

	assert.Equal(t, collectPairs(profile.Params.All()), collectPairs(decoded.Params.All()))
	assert.Equal(t, collectPairs(profile.ResultingTags.All()), collectPairs(decoded.ResultingTags.All()))
	require.Equal(t, 2, decoded.DependsOn.Len())
	assert.Equal(t, "source", decoded.DependsOn.Get(0))
	assert.Equal(t, "minified", decoded.DependsOn.Get(1))
}

func TestProfileSettings_EmptyProfileRoundTrips(t *testing.T) {
	t.Parallel()

	encoded, err := EncodeProfileSettings(&registry_dto.DesiredProfile{})
	require.NoError(t, err)

	var decoded registry_dto.DesiredProfile
	require.NoError(t, DecodeProfileSettings(encoded, &decoded))
	assert.Zero(t, decoded.Params.Len())
	assert.True(t, decoded.DependsOn.IsEmpty())
}

func TestProfileSettings_Errors(t *testing.T) {
	t.Parallel()

	_, err := EncodeProfileSettings(nil)
	require.ErrorIs(t, err, ErrNilProfile)

	var profile registry_dto.DesiredProfile
	profile.ResultingTags.SetByName("bad", "\xff")
	_, err = EncodeProfileSettings(&profile)
	require.Error(t, err)

	require.ErrorIs(t, DecodeProfileSettings(nil, &profile), ErrProfileSettingsEmpty)
	require.ErrorIs(t, DecodeProfileSettings([]byte("not a frame"), &profile), ErrArtefactMetaTruncated)
}

func collectPairs(pairs iter.Seq2[string, string]) map[string]string {
	return maps.Collect(pairs)
}
