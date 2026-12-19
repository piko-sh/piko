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

package collection_dto

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestEncodedItems(t *testing.T) {
	t.Parallel()

	items := EncodedItems{
		{Slug: "alpha", Metadata: map[string]any{"title": "A"}},
		{Slug: "beta"},
	}

	assert.Equal(t, 2, items.Len())
	assert.Equal(t, "beta", items.Item(1).Slug)
	metadata, err := items.Metadata(0)
	assert.NoError(t, err)
	assert.Equal(t, map[string]any{"title": "A"}, metadata)
	metadata, err = items.Metadata(1)
	assert.NoError(t, err)
	assert.Nil(t, metadata)

	index, found := items.Find("beta")
	assert.True(t, found)
	assert.Equal(t, 1, index)

	_, found = items.Find("gamma")
	assert.False(t, found)
}

func TestEncodedItemsItemMetadata(t *testing.T) {
	t.Parallel()

	readErr := errors.New("unreadable")
	items := EncodedItems{
		{Slug: "a", Metadata: map[string]any{"title": "A"}},
		{Slug: "b", MetadataErr: readErr},
	}

	metadata, err := items.ItemMetadata(0)
	require.NoError(t, err)
	title, found := metadata.LookupString("title")
	require.True(t, found)
	assert.Equal(t, "A", title)

	_, err = items.ItemMetadata(1)
	require.ErrorIs(t, err, readErr)
}
