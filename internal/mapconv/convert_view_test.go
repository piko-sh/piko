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

package mapconv

import (
	"fmt"
	"net/netip"
	"reflect"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/periwinkle/wire"
	"piko.sh/piko/internal/collection/collection_schema/collection_pwk"
)

type benchAuthor struct {
	Name  string `json:"name"`
	Email string `json:"email"`
}

type benchPost struct {
	Published time.Time         `json:"published"`
	Author    benchAuthor       `json:"author"`
	Labels    map[string]string `json:"labels"`
	Weight    *int              `json:"weight"`
	Title     string            `json:"title"`
	Summary   string            `json:"summary"`
	URL       string            `json:"url"`
	Slug      string            `json:"slug"`
	Missing1  string            `json:"missing1"`
	Missing2  string            `json:"missing2"`
	Tags      []string          `json:"tags"`
	Score     float64           `json:"score"`
	Order     int               `json:"order"`
	Draft     bool              `json:"draft"`
}

func viewInto[T any](t *testing.T, item map[string]any) (T, error) {
	t.Helper()
	var target T
	err := IntoValueFromView(metadataView(t, item), reflect.ValueOf(&target).Elem())
	return target, err
}

func TestIntoValueFromView_MatchesTheMapPath(t *testing.T) {
	t.Parallel()

	published := time.Date(2026, 5, 1, 9, 30, 0, 0, time.FixedZone("BST", 3600))
	var post frontmatterPost
	require.NoError(t, IntoValueFromView(metadataView(t, frontmatterMetadata(published)), reflect.ValueOf(&post).Elem()))
	assertFrontmatter(t, published, &post)

	item := map[string]any{
		"Title": "Hello", "label": "news", "is_draft": true, "views": float64(42), "Ratio": int64(3),
		"Count": uint64(7), "Tags": []any{"a", "b"}, "Author": map[string]any{"name": "Ada"},
		"Authors": []any{map[string]any{"Name": "Bea"}}, "Scores": map[string]any{"title": 2},
		"Published": "2026-03-15", "Extra": "anything", "Ignored": "skipped", "Unknown": "skipped",
	}
	fromMap, err := convertInto[convertedPost](t, item)
	require.NoError(t, err)
	fromView, err := viewInto[convertedPost](t, item)
	require.NoError(t, err)
	assert.Equal(t, fromMap, fromView)
}

func TestIntoValueFromView_NullLeavesTargetUnchanged(t *testing.T) {
	t.Parallel()

	post := convertedPost{Title: "kept"}
	require.NoError(t, IntoValueFromView(wire.ValueView{}, reflect.ValueOf(&post).Elem()))
	assert.Equal(t, "kept", post.Title)

	got, err := viewInto[convertedPost](t, map[string]any{"Title": nil, "Author": nil, "Scores": map[string]any{"x": nil}})
	require.NoError(t, err)
	assert.Equal(t, convertedPost{Scores: map[string]float64{"x": 0}}, got)
}

func TestIntoValueFromView_ReportsMismatches(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		item     map[string]any
		name     string
		wantPath string
	}{
		{name: "string into int", item: map[string]any{"Views": "many"}, wantPath: "item.Views"},
		{name: "fraction into int", item: map[string]any{"Views": 1.5}, wantPath: "item.Views"},
		{name: "overflow", item: map[string]any{"Count": 70_000}, wantPath: "item.Count"},
		{name: "negative unsigned", item: map[string]any{"Count": -1}, wantPath: "item.Count"},
		{name: "large unsigned into int", item: map[string]any{"Views": uint64(1 << 63)}, wantPath: "item.Views"},
		{name: "number into string", item: map[string]any{"Title": 3}, wantPath: "item.Title"},
		{name: "number into bool", item: map[string]any{"is_draft": 1}, wantPath: "item.is_draft"},
		{name: "string into float", item: map[string]any{"Ratio": "x"}, wantPath: "item.Ratio"},
		{name: "scalar into slice", item: map[string]any{"Tags": "a"}, wantPath: "item.Tags"},
		{name: "bad slice element", item: map[string]any{"Tags": []any{"a", 1}}, wantPath: "item.Tags[1]"},
		{name: "scalar into map", item: map[string]any{"Scores": 1}, wantPath: "item.Scores"},
		{name: "bad map value", item: map[string]any{"Scores": map[string]any{"x": "y"}}, wantPath: "item.Scores.x"},
		{name: "scalar into struct", item: map[string]any{"Author": "Ada"}, wantPath: "item.Author"},
		{name: "bad time", item: map[string]any{"Published": "soon"}, wantPath: "item.Published"},
		{name: "number into time", item: map[string]any{"Published": 1}, wantPath: "item.Published"},
		{name: "bad pointer target", item: map[string]any{"Author": []any{}}, wantPath: "item.Author"},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			_, err := viewInto[convertedPost](t, testCase.item)
			require.ErrorIs(t, err, errItemTypeMismatch)
			assert.Contains(t, err.Error(), testCase.wantPath+" holds")
		})
	}
}

func TestIntoValueFromView_RejectsUnsupportedTargets(t *testing.T) {
	t.Parallel()

	type withChannel struct {
		Updates chan int
	}
	type withStringer struct {
		Value fmt.Stringer
	}
	type withIntKeys struct {
		Lookup map[int]string
	}

	_, err := viewInto[withChannel](t, map[string]any{"Updates": 1})
	require.ErrorIs(t, err, errItemTypeMismatch)
	_, err = viewInto[withStringer](t, map[string]any{"Value": 1})
	require.ErrorIs(t, err, errItemTypeMismatch)
	_, err = viewInto[withIntKeys](t, map[string]any{"Lookup": map[string]any{"1": "a"}})
	require.ErrorIs(t, err, errItemTypeMismatch)
}

func TestIntoValueFromView_FillsInterfacesAndBytes(t *testing.T) {
	t.Parallel()

	type mixed struct {
		Any    any
		Nested any
		Raw    []byte
		Named  []textByte
	}
	got, err := viewInto[mixed](t, map[string]any{
		"Any": int64(3), "Nested": map[string]any{"k": []any{"v"}}, "Raw": []byte{1, 2}, "Named": []byte{3},
	})
	require.NoError(t, err)
	assert.Equal(t, mixed{
		Any: int64(3), Nested: map[string]any{"k": []any{"v"}}, Raw: []byte{1, 2}, Named: []textByte{3},
	}, got)
}

func TestIntoValueFromView_UsesTextUnmarshaler(t *testing.T) {
	t.Parallel()

	got, err := viewInto[textPost](t, map[string]any{
		"address": "192.0.2.1", "level": "high", "pointer": "low", "levels": []any{"low", "high"},
	})
	require.NoError(t, err)
	assert.Equal(t, netip.MustParseAddr("192.0.2.1"), got.Address)
	assert.Equal(t, textLevel(2), got.Level)
	require.NotNil(t, got.Pointer)
	assert.Equal(t, textLevel(1), *got.Pointer)

	_, err = viewInto[textPost](t, map[string]any{"level": "medium"})
	require.ErrorIs(t, err, errItemText)
}

func TestIntoValueFromView_MatchesKeysIgnoringCase(t *testing.T) {
	t.Parallel()

	type titled struct {
		Title string `json:"title"`
		Other string `json:"other"`
	}
	got, err := viewInto[titled](t, map[string]any{"TITLE": "upper", "Title": "mixed"})
	require.NoError(t, err)
	assert.Equal(t, "upper", got.Title)

	got, err = viewInto[titled](t, map[string]any{"title": "exact", "TITLE": "upper"})
	require.NoError(t, err)
	assert.Equal(t, "exact", got.Title)
}

func TestIntoValueFromView_BoundsNesting(t *testing.T) {
	t.Parallel()

	type node struct {
		Next *node
	}
	type anyNode struct {
		Next any
	}

	_, err := viewInto[node](t, nestedMaps(maxItemConversionDepth-1))
	require.NoError(t, err)

	tooDeep := nestedMaps(maxItemConversionDepth + 1)
	var deepNode node
	err = IntoValueFromView(rawView(t, tooDeep), reflect.ValueOf(&deepNode).Elem())
	require.ErrorIs(t, err, errItemTooDeep)

	var deepAny anyNode
	err = IntoValueFromView(rawView(t, tooDeep), reflect.ValueOf(&deepAny).Elem())
	require.ErrorIs(t, err, errItemTooDeep)
}

func BenchmarkHydrateFromMap(b *testing.B) {
	metadata := benchMetadata()
	b.ReportAllocs()
	for b.Loop() {
		var post benchPost
		if err := IntoValue(metadata, reflect.ValueOf(&post).Elem()); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkHydrateViewThroughMap(b *testing.B) {
	view := metadataView(b, benchMetadata())
	b.ReportAllocs()
	for b.Loop() {
		decoded, err := view.ToAny()
		if err != nil {
			b.Fatal(err)
		}
		metadata, ok := decoded.(map[string]any)
		if !ok {
			b.Fatalf("decoded %T", decoded)
		}
		var post benchPost
		if err := IntoValue(metadata, reflect.ValueOf(&post).Elem()); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkHydrateFromView(b *testing.B) {
	view := metadataView(b, benchMetadata())
	b.ReportAllocs()
	for b.Loop() {
		var post benchPost
		if err := IntoValueFromView(view, reflect.ValueOf(&post).Elem()); err != nil {
			b.Fatal(err)
		}
	}
}

type textByte byte

func benchMetadata() map[string]any {
	return map[string]any{
		"title": "Hello world", "summary": "A short summary of the post", "URL": "/blog/hello",
		"Slug": "hello", "published": time.Date(2026, 5, 1, 9, 30, 0, 0, time.UTC),
		"tags": []any{"go", "piko", "web"}, "order": int64(3), "score": 4.5, "draft": false,
		"weight": int64(11), "author": map[string]any{"name": "Ada", "email": "ada@example.com"},
		"labels": map[string]any{"kind": "guide", "level": "beginner"},
		"extra1": "x", "extra2": "y", "extra3": int64(1), "extra4": true,
	}
}

func frontmatterMetadata(published time.Time) map[string]any {
	return map[string]any{
		"title":     "Hello",
		"Published": published,
		"tags":      []string{"go", "piko"},
		"order":     3,
		"score":     4,
		"count":     uint64(7),
		"draft":     true,
		"weight":    11,
		"author":    map[string]any{"name": "Ada", "EMAIL": "ada@example.com"},
		"labels":    map[string]any{"kind": "guide"},
	}
}

func assertFrontmatter(t *testing.T, published time.Time, post *frontmatterPost) {
	t.Helper()

	assert.Equal(t, "Hello", post.Title)
	assert.True(t, published.Equal(post.Published))
	assert.Equal(t, []string{"go", "piko"}, post.Tags)
	assert.Equal(t, 3, post.Order)
	assert.InDelta(t, 4.0, post.Score, 1e-12)
	assert.Equal(t, uint16(7), post.Count)
	assert.True(t, post.Draft)
	require.NotNil(t, post.Weight)
	assert.Equal(t, 11, *post.Weight)
	assert.Equal(t, frontmatterAuthor{Name: "Ada", Email: "ada@example.com"}, post.Author)
	assert.Equal(t, map[string]string{"kind": "guide"}, post.Labels)
}

func nestedMaps(levels int) map[string]any {
	root := map[string]any{}
	current := root
	for range levels {
		next := map[string]any{}
		current["Next"] = next
		current = next
	}
	return root
}

func metadataView(tb testing.TB, metadata map[string]any) wire.ValueView {
	tb.Helper()

	value, err := wire.ValueFromAny(metadata)
	require.NoError(tb, err)
	return encodeView(tb, &value)
}

func rawView(tb testing.TB, metadata map[string]any) wire.ValueView {
	tb.Helper()

	value, err := wire.ValueFromAny(metadata, wire.WithValueMaxDepth(wire.MaxValueMaxDepth))
	require.NoError(tb, err)
	return encodeView(tb, &value)
}

func encodeView(tb testing.TB, value *wire.Value) wire.ValueView {
	tb.Helper()

	frame, err := collection_pwk.EncodeStaticCollection(nil, &collection_pwk.StaticCollection{
		Items: []collection_pwk.ContentItem{{Slug: "item", Metadata: value}},
	})
	require.NoError(tb, err)
	view, err := collection_pwk.OpenStaticCollection(frame, nil)
	require.NoError(tb, err)
	metadata, found := view.ItemsAt(0).Metadata()
	require.True(tb, found)
	return metadata
}

func TestIntoValueFromView_MatchesKeysThroughTheIndex(t *testing.T) {
	t.Parallel()

	got, err := viewInto[benchPost](t, manyKeys())
	require.NoError(t, err)
	assert.Equal(t, "upper", got.Title)
	assert.Equal(t, "/u", got.URL)
}

func manyKeys() map[string]any {
	item := map[string]any{"TITLE": "upper", "Title": "mixed", "Url": "/u"}
	for index := range foldScanLimit {
		item[fmt.Sprintf("extra%03d", index)] = index
	}
	return item
}
