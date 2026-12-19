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

package collection_adapters

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/periwinkle/wire"
	"piko.sh/piko/internal/collection/collection_schema/collection_pwk"
	"piko.sh/piko/internal/markdown/markdown_dto"
	"piko.sh/piko/internal/pwkvalue"
)

type taggedMetadata struct {
	Hidden  string `json:"-"`
	Renamed string `json:"renamed"`
	Empty   string `json:",omitempty"`
	private string
	Kept    int `json:"kept,omitempty"`
	Plain   bool
}

func TestEncodeItemMetadata_StoresStructsAsFieldMaps(t *testing.T) {
	t.Parallel()

	published := time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC)
	frame, err := encodeItemMetadata("guide", map[string]any{
		"Title":    "Guide",
		"Sections": []markdown_dto.SectionData{{Title: "Intro", Slug: "intro", Level: 2}},
		"Navigation": &markdown_dto.NavigationMetadata{Groups: map[string]*markdown_dto.NavGroupMetadata{
			"sidebar": {Section: "docs", Order: 3, Hidden: true},
		}},
		"Tagged":    taggedMetadata{Hidden: "x", Renamed: "r", Kept: 0, Plain: true, private: "p"},
		"Published": published,
		"Raw":       []byte{1, 2},
		"Missing":   (*markdown_dto.NavigationMetadata)(nil),
	})
	require.NoError(t, err)

	metadata := roundTripMetadata(t, frame)
	require.NotNil(t, metadata)
	require.NoError(t, err)

	assert.Equal(t, "Guide", metadata["Title"])
	assert.Equal(t, []any{map[string]any{"Title": "Intro", "Slug": "intro", "Level": int64(2)}}, metadata["Sections"])

	navigation, ok := metadata["Navigation"].(map[string]any)
	require.True(t, ok, "got %T", metadata["Navigation"])
	groups, ok := navigation["Groups"].(map[string]any)
	require.True(t, ok)
	sidebar, ok := groups["sidebar"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, "docs", sidebar["Section"])
	assert.Equal(t, int64(3), sidebar["Order"])
	assert.Equal(t, true, sidebar["Hidden"])

	assert.Equal(t, map[string]any{"renamed": "r", "Plain": true}, metadata["Tagged"])
	assert.True(t, published.Equal(metadata["Published"].(time.Time)))
	assert.Equal(t, []byte{1, 2}, metadata["Raw"])
	assert.Contains(t, metadata, "Missing")
	assert.Nil(t, metadata["Missing"])
}

func TestEncodeItemMetadata_NilMetadataHasNoValue(t *testing.T) {
	t.Parallel()

	frame, err := encodeItemMetadata("empty", nil)
	require.NoError(t, err)
	assert.Nil(t, frame)
}

func TestEncodeItemMetadata_NamesTheItemAndKey(t *testing.T) {
	t.Parallel()

	_, err := encodeItemMetadata("guides/start", map[string]any{"title": "ok", "callback": make(chan int)})
	require.ErrorIs(t, err, errMetadataUnsupported)
	require.ErrorIs(t, err, wire.ErrValueUnsupported)
	assert.Contains(t, err.Error(), `item "guides/start"`)
	assert.Contains(t, err.Error(), `key "callback"`)

	_, err = encodeItemMetadata("nested", map[string]any{"outer": map[string]any{"inner": func() {}}})
	require.ErrorIs(t, err, wire.ErrValueUnsupported)
	assert.Contains(t, err.Error(), `"inner"`)

	_, err = encodeItemMetadata("keys", map[string]any{"ids": map[int]string{1: "a"}})
	require.ErrorIs(t, err, wire.ErrValueUnsupported)
}

func TestEncodeItemMetadata_BoundsNesting(t *testing.T) {
	t.Parallel()

	type node struct {
		Next *node
	}
	root := &node{}
	current := root
	for range wire.DefaultValueMaxDepth + 2 {
		current.Next = &node{}
		current = current.Next
	}

	_, err := encodeItemMetadata("deep", map[string]any{"chain": root})
	require.ErrorIs(t, err, wire.ErrValueTooDeep)
	assert.True(t, strings.Contains(err.Error(), `"chain"`))
}

func TestNormaliseMetadataValue_ListsAndArrays(t *testing.T) {
	t.Parallel()

	value, err := encodeItemMetadata("lists", map[string]any{
		"array":   [2]markdown_dto.SectionData{{Title: "A"}, {Title: "B"}},
		"strings": []string{"x", "y"},
		"nilList": []markdown_dto.SectionData(nil),
		"nilMap":  map[string]markdown_dto.SectionData(nil),
	})
	require.NoError(t, err)

	metadata := roundTripMetadata(t, value)
	require.NotNil(t, metadata)
	require.NoError(t, err)
	array, ok := metadata["array"].([]any)
	require.True(t, ok)
	require.Len(t, array, 2)
	assert.Equal(t, []any{"x", "y"}, metadata["strings"])
	assert.Nil(t, metadata["nilList"])
	assert.Nil(t, metadata["nilMap"])
}

func roundTripMetadata(t *testing.T, metadata *wire.Value) map[string]any {
	t.Helper()

	decoded, err := DecodeItemMetadata(openSingleItem(t, metadata))
	require.NoError(t, err)
	return decoded
}

func TestEncodeItemMetadataCoversEveryKind(t *testing.T) {
	t.Parallel()

	when := time.Date(2026, 1, 2, 3, 4, 5, 0, time.FixedZone("", 3600))
	want := map[string]any{
		"null": nil, "bool": true, "int": int64(-1), "uint": uint64(1 << 63), "float": 1.5,
		"string": "s", "bytes": []byte{1}, "time": when, "list": []any{"a"}, "map": map[string]any{"k": "v"},
	}
	value, err := encodeItemMetadata("kinds", want)
	require.NoError(t, err)
	assert.Equal(t, want, roundTripMetadata(t, value))
}

func TestDecodeItemMetadataRejectsNonMaps(t *testing.T) {
	t.Parallel()

	view := openSingleItem(t, new(wire.StringValue("text")))
	_, err := DecodeItemMetadata(view)
	require.ErrorIs(t, err, pwkvalue.ErrNotMap)
	assert.Contains(t, err.Error(), `item "item"`)
}

func TestViewItemMetadataFillsTypedValues(t *testing.T) {
	t.Parallel()

	type post struct {
		Published time.Time `json:"published"`
		Title     string    `json:"title"`
		Tags      []string  `json:"tags"`
	}
	published := time.Date(2026, 3, 4, 0, 0, 0, 0, time.UTC)
	value, err := encodeItemMetadata("post", map[string]any{
		"Title": "Guide", "published": published, "tags": []string{"a"}, "url": "/guide",
	})
	require.NoError(t, err)
	metadata := viewItemMetadata{item: openSingleItem(t, value)}

	var got post
	require.NoError(t, metadata.Into(reflect.ValueOf(&got).Elem()))
	assert.Equal(t, post{Published: published, Title: "Guide", Tags: []string{"a"}}, got)

	url, found := metadata.LookupString("url")
	require.True(t, found)
	assert.Equal(t, "/guide", url)
	_, found = metadata.LookupString("missing")
	assert.False(t, found)
	_, found = metadata.LookupString("published")
	assert.False(t, found)

	var wrong struct{ Title int }
	err = metadata.Into(reflect.ValueOf(&wrong).Elem())
	require.Error(t, err)
	assert.Contains(t, err.Error(), `item "item"`)
}

func TestViewItemMetadataWithoutMetadata(t *testing.T) {
	t.Parallel()

	metadata := viewItemMetadata{item: openSingleItem(t, nil)}
	target := struct{ Title string }{Title: "kept"}
	require.NoError(t, metadata.Into(reflect.ValueOf(&target).Elem()))
	assert.Equal(t, "kept", target.Title)
	_, found := metadata.LookupString("Title")
	assert.False(t, found)
}

func openSingleItem(t *testing.T, metadata *wire.Value) collection_pwk.ContentItemView {
	t.Helper()

	staticCollectionDefault.Ensure()
	frame, err := collection_pwk.EncodeStaticCollection(nil, &collection_pwk.StaticCollection{
		Items: []collection_pwk.ContentItem{{Slug: "item", Metadata: metadata}},
	})
	require.NoError(t, err)
	view, err := collection_pwk.OpenStaticCollection(frame, nil)
	require.NoError(t, err)
	return view.ItemsAt(0)
}
