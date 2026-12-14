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

package search_adapters

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/periwinkle/wire"
	"piko.sh/piko/internal/search/search_dto"
)

func TestPeriwinkleIndexEncoder_ChecksFramesAgainstReaderLimits(t *testing.T) {
	t.Cleanup(searchIndexDefault.Reset)

	index := &search_dto.BuiltIndex{
		Mode:      search_dto.SearchModeFast,
		Terms:     []search_dto.BuiltTerm{{Text: "alpha"}, {Text: "beta"}},
		VocabSize: 2,
	}

	encoded, err := NewPeriwinkleIndexEncoder().EncodeIndex(index)
	require.NoError(t, err)

	searchIndexDefault.Set(FrameLimits{MaxIndexBytes: 64}.verifyLimits())
	_, err = NewPeriwinkleIndexEncoder().EncodeIndex(index)
	require.ErrorIs(t, err, wire.ErrLimitExceeded)

	reader := NewPeriwinkleIndexReader()
	require.Error(t, reader.LoadIndex(encoded))

	searchIndexDefault.Set(FrameLimits{}.verifyLimits())
	reader = NewPeriwinkleIndexReader()
	require.NoError(t, reader.LoadIndex(encoded))
	assert.Equal(t, search_dto.SearchModeFast, reader.GetMode())
}

func TestEncodeIndex_SortsPostings(t *testing.T) {
	index := &search_dto.BuiltIndex{
		Mode:           search_dto.SearchModeFast,
		Language:       "english",
		TotalDocuments: 2,
		VocabSize:      1,
		Terms: []search_dto.BuiltTerm{{
			Text: "search",
			IDF:  1.5,
			Postings: []search_dto.BuiltPosting{
				{DocumentID: 1, TermFrequency: 1},
				{DocumentID: 0, TermFrequency: 2},
			},
		}},
		Documents: []search_dto.BuiltDocument{{Route: "/a"}, {Route: "/b"}},
	}

	t.Run("periwinkle sorts postings", func(t *testing.T) {
		blob, err := NewPeriwinkleIndexEncoder().EncodeIndex(index)
		require.NoError(t, err)
		reader := NewPeriwinkleIndexReader()
		require.NoError(t, reader.LoadIndex(blob))
		postings, _, err := reader.GetTermPostings("search")
		require.NoError(t, err)
		require.Len(t, postings, 2)
		assert.Equal(t, uint32(0), postings[0].DocumentID)
		assert.Equal(t, uint32(1), postings[1].DocumentID)
	})

	t.Run("periwinkle rejects duplicate postings", func(t *testing.T) {
		duplicate := *index
		duplicate.Terms = []search_dto.BuiltTerm{{
			Text:     "search",
			Postings: []search_dto.BuiltPosting{{DocumentID: 1}, {DocumentID: 1}},
		}}
		_, err := NewPeriwinkleIndexEncoder().EncodeIndex(&duplicate)
		require.ErrorIs(t, err, wire.ErrUnsorted)
	})
}
