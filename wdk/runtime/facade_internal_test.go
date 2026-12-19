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

package runtime

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/collection/collection_adapters"
	"piko.sh/piko/internal/collection/collection_domain"
	"piko.sh/piko/internal/collection/collection_dto"
	"piko.sh/piko/internal/search/search_domain"
)

var (
	errUnknownDocument = errors.New("unknown document")
)

type slugIndexReader struct {
	search_domain.IndexReaderPort
	documents map[uint32]search_domain.DocMetadataInfo
}

func (r slugIndexReader) GetDocMetadata(documentID uint32) (search_domain.DocMetadataInfo, error) {
	metadata, ok := r.documents[documentID]
	if !ok {
		return search_domain.DocMetadataInfo{}, errUnknownDocument
	}
	return metadata, nil
}

type hydratedPage struct {
	Title string
}

func TestHydrateSearchResultsLooksItemsUpBySlug(t *testing.T) {
	t.Parallel()

	const collectionName = "facade-internal-hydrate-by-slug"
	blob, err := collection_adapters.NewPeriwinkleEncoder().EncodeCollection([]collection_dto.ContentItem{
		{ID: "1", Slug: "guides/install", Metadata: map[string]any{"Title": "Install"}},
	})
	require.NoError(t, err)
	collection_domain.RegisterStaticCollectionBlob(t.Context(), collectionName, blob)

	reader := slugIndexReader{documents: map[uint32]search_domain.DocMetadataInfo{
		7: {Route: "/docs/guides/install", Slug: "guides/install", DocumentID: 7},
	}}
	results := hydrateSearchResults[hydratedPage](t.Context(), []search_domain.QueryResult{
		{DocumentID: 7, Score: 2.5},
		{DocumentID: 99, Score: 1},
	}, reader, collectionName)

	require.Len(t, results, 1, "the unknown document is skipped")
	assert.Equal(t, "Install", results[0].Item.Title)
	assert.Equal(t, uint32(7), results[0].DocumentID)
	assert.InDelta(t, 2.5, results[0].Score, 1e-9)
}
