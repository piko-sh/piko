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

package registry_domain_test

import (
	"bytes"
	"io"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/registry/registry_adapters"
	"piko.sh/piko/internal/registry/registry_domain"
	"piko.sh/piko/internal/registry/registry_dto"
)

func TestContentHash_MatchesTheHashAnUpsertRecords(t *testing.T) {
	t.Parallel()

	data := []byte("const x = 1;")
	testCases := []struct {
		source func() io.Reader
		name   string
	}{
		{name: "a seekable source", source: func() io.Reader { return bytes.NewReader(data) }},
		{name: "a streamed source", source: func() io.Reader { return io.MultiReader(bytes.NewReader(data)) }},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			service := registry_domain.NewRegistryService(
				registry_adapters.NewMockMetadataStore(),
				map[string]registry_domain.BlobStore{"local_disk_cache": registry_adapters.NewMockBlobStore()},
				nil,
				nil,
			)
			profiles := []registry_dto.NamedProfile{{Name: "minified"}}

			artefact, err := service.UpsertArtefact(t.Context(), "pk-js/pages/a.js", "pk/a.js", tc.source(), "local_disk_cache", profiles)
			require.NoError(t, err)

			require.Len(t, artefact.ActualVariants, 1)
			assert.Equal(t, artefact.ActualVariants[0].ContentHash, registry_domain.ContentHash(data))
			assert.True(t, registry_domain.HoldsUnchangedSource(artefact, data, profiles))
		})
	}
}

func TestHoldsUnchangedSource(t *testing.T) {
	t.Parallel()

	data := []byte("const x = 1;")
	profiles := []registry_dto.NamedProfile{{Name: "minified"}, {Name: "gzip"}}
	artefact := &registry_dto.ArtefactMeta{
		ID:              "pk-js/pages/a.js",
		DesiredProfiles: profiles,
		ActualVariants: []registry_dto.Variant{
			{VariantID: "minified", ContentHash: registry_domain.ContentHash([]byte("minified"))},
			{VariantID: "source", ContentHash: registry_domain.ContentHash(data)},
		},
	}
	withoutSource := &registry_dto.ArtefactMeta{ID: "pk-js/pages/a.js", DesiredProfiles: profiles}

	testCases := []struct {
		artefact *registry_dto.ArtefactMeta
		name     string
		data     []byte
		profiles []registry_dto.NamedProfile
		want     bool
	}{
		{name: "the same content and profiles", artefact: artefact, data: data, profiles: profiles, want: true},
		{name: "changed content", artefact: artefact, data: []byte("const x = 2;"), profiles: profiles, want: false},
		{name: "changed profiles", artefact: artefact, data: data, profiles: profiles[:1], want: false},
		{name: "no stored artefact", artefact: nil, data: data, profiles: profiles, want: false},
		{name: "no source variant", artefact: withoutSource, data: data, profiles: profiles, want: false},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, registry_domain.HoldsUnchangedSource(tc.artefact, tc.data, tc.profiles))
		})
	}
}
