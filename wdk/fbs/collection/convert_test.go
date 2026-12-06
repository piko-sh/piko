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

package collection

import (
	"testing"

	flatbuffers "github.com/google/flatbuffers/go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	coll_fb "piko.sh/piko/internal/collection/collection_schema/collection_schema_gen"
)

func TestConvertCollection_ReportsMetadataPerItem(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name          string
		metadataJSON  string
		wantMetadata  any
		wantErrorText bool
	}{
		{name: "valid metadata is decoded", metadataJSON: `{"title":"Hello"}`, wantMetadata: map[string]any{"title": "Hello"}},
		{name: "malformed metadata is reported on the item", metadataJSON: `{"title":`, wantMetadata: nil, wantErrorText: true},
		{name: "an item without metadata has neither metadata nor an error", metadataJSON: "", wantMetadata: nil},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			collection, err := ConvertCollection(buildCollection(t, "/posts/hello", tc.metadataJSON))
			require.NoError(t, err)
			require.Len(t, collection.Items, 1)

			item := collection.Items[0]
			assert.Equal(t, "/posts/hello", item.Route)
			assert.Equal(t, tc.wantMetadata, item.Metadata)
			if tc.wantErrorText {
				assert.NotEmpty(t, item.MetadataError)
				return
			}
			assert.Empty(t, item.MetadataError)
		})
	}
}

func buildCollection(t *testing.T, route, metadataJSON string) []byte {
	t.Helper()

	builder := flatbuffers.NewBuilder(256)
	routeOffset := builder.CreateString(route)
	var metadataOffset flatbuffers.UOffsetT
	if metadataJSON != "" {
		metadataOffset = builder.CreateByteVector([]byte(metadataJSON))
	}

	coll_fb.ContentItemFBStart(builder)
	coll_fb.ContentItemFBAddRoute(builder, routeOffset)
	if metadataJSON != "" {
		coll_fb.ContentItemFBAddMetadataJson(builder, metadataOffset)
	}
	item := coll_fb.ContentItemFBEnd(builder)

	coll_fb.StaticCollectionFBStartItemsVector(builder, 1)
	builder.PrependUOffsetT(item)
	items := builder.EndVector(1)

	coll_fb.StaticCollectionFBStart(builder)
	coll_fb.StaticCollectionFBAddItems(builder, items)
	builder.Finish(coll_fb.StaticCollectionFBEnd(builder))

	return builder.FinishedBytes()
}
