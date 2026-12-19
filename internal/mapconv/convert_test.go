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
	"errors"
	"fmt"
	"net/netip"
	"reflect"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type convertedLabel string

type convertedAuthor struct {
	Name string
}

type convertedPost struct {
	Published time.Time
	Extra     any
	Author    *convertedAuthor
	Scores    map[string]float64
	Title     string
	Label     convertedLabel
	Tags      []string
	Ignored   string `json:"-"`
	hidden    string
	Authors   []convertedAuthor
	Views     int
	Ratio     float32
	Count     uint16
	Draft     bool `json:"is_draft,omitempty"`
}

func convertInto[T any](t *testing.T, item map[string]any) (T, error) {
	t.Helper()
	var target T
	err := IntoValue(item, reflect.ValueOf(&target).Elem())
	return target, err
}

func TestConvertItemFillsMatchingFields(t *testing.T) {
	t.Parallel()

	published := time.Date(2026, 3, 15, 0, 0, 0, 0, time.UTC)
	got, err := convertInto[convertedPost](t, map[string]any{
		"Title":     "Hello",
		"label":     "news",
		"is_draft":  true,
		"views":     float64(42),
		"Ratio":     int64(3),
		"Count":     uint64(7),
		"Tags":      []any{"a", "b"},
		"Author":    map[string]any{"name": "Ada"},
		"Authors":   []any{map[string]any{"Name": "Bea"}},
		"Scores":    map[string]any{"title": 2},
		"Published": "2026-03-15",
		"Extra":     "anything",
		"Ignored":   "skipped",
		"hidden":    "skipped",
		"Unknown":   "skipped",
	})

	require.NoError(t, err)
	assert.Equal(t, convertedPost{
		Published: published,
		Extra:     "anything",
		Author:    &convertedAuthor{Name: "Ada"},
		Scores:    map[string]float64{"title": 2},
		Title:     "Hello",
		Label:     "news",
		Tags:      []string{"a", "b"},
		Authors:   []convertedAuthor{{Name: "Bea"}},
		Views:     42,
		Ratio:     3,
		Count:     7,
		Draft:     true,
	}, got)
}

func TestConvertItemLeavesNilValuesAsZero(t *testing.T) {
	t.Parallel()

	got, err := convertInto[convertedPost](t, map[string]any{"Title": nil, "Author": nil})
	require.NoError(t, err)
	assert.Equal(t, convertedPost{}, got)
}

func TestConvertItemReportsMismatches(t *testing.T) {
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
		{name: "string into float", item: map[string]any{"Ratio": "x"}, wantPath: "item.Ratio"},
		{name: "scalar into slice", item: map[string]any{"Tags": "a"}, wantPath: "item.Tags"},
		{name: "bad slice element", item: map[string]any{"Tags": []any{"a", 1}}, wantPath: "item.Tags[1]"},
		{name: "scalar into map", item: map[string]any{"Scores": 1}, wantPath: "item.Scores"},
		{name: "bad map value", item: map[string]any{"Scores": map[string]any{"x": "y"}}, wantPath: "item.Scores.x"},
		{name: "scalar into struct", item: map[string]any{"Author": "Ada"}, wantPath: "item.Author"},
		{name: "bad time", item: map[string]any{"Published": "soon"}, wantPath: "item.Published"},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			_, err := convertInto[convertedPost](t, testCase.item)
			require.ErrorIs(t, err, errItemTypeMismatch)
			assert.Contains(t, err.Error(), testCase.wantPath+" holds")
		})
	}
}

func TestConvertItemRejectsUnsupportedTargets(t *testing.T) {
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

	_, err := convertInto[withChannel](t, map[string]any{"Updates": 1})
	require.ErrorIs(t, err, errItemTypeMismatch)
	_, err = convertInto[withStringer](t, map[string]any{"Value": 1})
	require.ErrorIs(t, err, errItemTypeMismatch)
	_, err = convertInto[withIntKeys](t, map[string]any{"Lookup": map[string]any{"1": "a"}})
	require.ErrorIs(t, err, errItemTypeMismatch)
}

func TestConvertItemBoundsNesting(t *testing.T) {
	t.Parallel()

	type node struct {
		Next *node
	}
	deep := map[string]any{}
	current := deep
	for range maxItemConversionDepth + 2 {
		next := map[string]any{}
		current["Next"] = next
		current = next
	}

	_, err := convertInto[node](t, deep)
	require.ErrorIs(t, err, errItemTooDeep)
}

type frontmatterAuthor struct {
	Name  string `json:"name"`
	Email string
}

type frontmatterPost struct {
	Published time.Time         `json:"published"`
	Author    frontmatterAuthor `json:"author"`
	Labels    map[string]string `json:"labels"`
	Weight    *int              `json:"weight"`
	Title     string            `json:"title"`
	Tags      []string          `json:"tags"`
	Score     float64           `json:"score"`
	Order     int               `json:"order"`
	Count     uint16            `json:"count"`
	Draft     bool              `json:"draft"`
}

func TestIntoValue_DecodedFrontmatter(t *testing.T) {
	t.Parallel()

	published := time.Date(2026, 5, 1, 9, 30, 0, 0, time.FixedZone("BST", 3600))
	decoded, err := metadataView(t, frontmatterMetadata(published)).ToAny()
	require.NoError(t, err)
	metadata, ok := decoded.(map[string]any)
	require.True(t, ok)

	var post frontmatterPost
	require.NoError(t, IntoValue(metadata, reflect.ValueOf(&post).Elem()))
	assertFrontmatter(t, published, &post)
}

func TestIntoValue_ReportsOverflowWithPath(t *testing.T) {
	t.Parallel()

	var post frontmatterPost
	err := IntoValue(map[string]any{"count": int64(70_000)}, reflect.ValueOf(&post).Elem())
	require.ErrorIs(t, err, errItemTypeMismatch)
	assert.Contains(t, err.Error(), "count")
}

func TestStoredField(t *testing.T) {
	t.Parallel()

	type tagged struct {
		Plain    string
		Renamed  string `json:"renamed"`
		Optional string `json:"optional,omitempty"`
		Unnamed  string `json:",omitempty"`
		Skipped  string `json:"-"`
	}
	fields := reflect.TypeFor[tagged]()
	testCases := []struct {
		name          string
		wantName      string
		wantOmitEmpty bool
		wantStored    bool
	}{
		{name: "Plain", wantName: "Plain", wantStored: true},
		{name: "Renamed", wantName: "renamed", wantStored: true},
		{name: "Optional", wantName: "optional", wantOmitEmpty: true, wantStored: true},
		{name: "Unnamed", wantName: "Unnamed", wantOmitEmpty: true, wantStored: true},
		{name: "Skipped"},
	}
	for _, testCase := range testCases {
		field, found := fields.FieldByName(testCase.name)
		require.True(t, found)
		name, omitEmpty, stored := StoredField(&field)
		assert.Equal(t, testCase.wantName, name, testCase.name)
		assert.Equal(t, testCase.wantOmitEmpty, omitEmpty, testCase.name)
		assert.Equal(t, testCase.wantStored, stored, testCase.name)
	}

	unexported := reflect.StructField{Name: "hidden", PkgPath: "piko.sh/piko/internal/mapconv", Type: reflect.TypeFor[string]()}
	_, _, stored := StoredField(&unexported)
	assert.False(t, stored, "unexported fields are never stored")
}

func TestParseTime(t *testing.T) {
	t.Parallel()

	parsed, ok := parseTime("2026-01-02")
	require.True(t, ok)
	assert.Equal(t, 2026, parsed.Year())

	parsed, ok = parseTime("2026-01-02T03:04:05Z")
	require.True(t, ok)
	assert.Equal(t, 3, parsed.Hour())

	_, ok = parseTime("not a time")
	assert.False(t, ok)
	_, ok = parseTime(42)
	assert.False(t, ok)
}

type textLevel int

func (l *textLevel) UnmarshalText(text []byte) error {
	switch string(text) {
	case "low":
		*l = 1
	case "high":
		*l = 2
	default:
		return errUnknownLevel
	}
	return nil
}

var (
	errUnknownLevel = errors.New("unknown level")
)

type textPost struct {
	Address netip.Addr  `json:"address"`
	Pointer *textLevel  `json:"pointer"`
	Levels  []textLevel `json:"levels"`
	Level   textLevel   `json:"level"`
}

func TestConvertItemUsesTextUnmarshaler(t *testing.T) {
	t.Parallel()

	got, err := convertInto[textPost](t, map[string]any{
		"address": "192.0.2.1", "level": "high", "pointer": "low", "levels": []any{"low", "high"},
	})
	require.NoError(t, err)
	assert.Equal(t, netip.MustParseAddr("192.0.2.1"), got.Address)
	assert.Equal(t, textLevel(2), got.Level)
	require.NotNil(t, got.Pointer)
	assert.Equal(t, textLevel(1), *got.Pointer)
	assert.Equal(t, []textLevel{1, 2}, got.Levels)

	_, err = convertInto[textPost](t, map[string]any{"levels": []any{"low", "medium"}})
	require.ErrorIs(t, err, errItemText)
	require.ErrorIs(t, err, errUnknownLevel)
	assert.Contains(t, err.Error(), "item.levels[1]")
}

func TestConvertItemMatchesKeysIgnoringCaseDeterministically(t *testing.T) {
	t.Parallel()

	type titled struct {
		Title string `json:"title"`
	}
	for range 20 {
		got, err := convertInto[titled](t, map[string]any{"TITLE": "upper", "Title": "mixed"})
		require.NoError(t, err)
		assert.Equal(t, "upper", got.Title)
	}

	got, err := convertInto[titled](t, map[string]any{"title": "exact", "TITLE": "upper"})
	require.NoError(t, err)
	assert.Equal(t, "exact", got.Title)
}

func TestConvertItemNumberEdges(t *testing.T) {
	t.Parallel()

	type numbers struct {
		Signed   int64
		Unsigned uint64
		Float    float64
	}
	got, err := convertInto[numbers](t, map[string]any{"Signed": uint64(5), "Unsigned": 2.0, "Float": uint64(7)})
	require.NoError(t, err)
	assert.Equal(t, numbers{Signed: 5, Unsigned: 2, Float: 7}, got)

	for _, item := range []map[string]any{
		{"Signed": 1e19},
		{"Unsigned": -1.0},
		{"Unsigned": 2e19},
		{"Unsigned": 0.5},
	} {
		_, err := convertInto[numbers](t, item)
		require.ErrorIs(t, err, errItemTypeMismatch, "item %v", item)
	}
}

func TestConvertItemAcceptsDepthOfStoredValues(t *testing.T) {
	t.Parallel()

	type node struct {
		Next *node
	}
	deep := map[string]any{}
	current := deep
	for range maxItemConversionDepth - 1 {
		next := map[string]any{}
		current["Next"] = next
		current = next
	}

	_, err := convertInto[node](t, deep)
	require.NoError(t, err)
}

func TestFieldsOfCachesAndSkipsFields(t *testing.T) {
	t.Parallel()

	fields := fieldsOf(reflect.TypeFor[convertedPost]())
	again := fieldsOf(reflect.TypeFor[convertedPost]())
	require.NotEmpty(t, fields)
	assert.Equal(t, &fields[0], &again[0])
	for _, field := range fields {
		assert.NotEqual(t, "Ignored", field.name)
		assert.NotEqual(t, "hidden", field.name)
	}
}

func TestConvertItemMatchesKeysThroughTheIndex(t *testing.T) {
	t.Parallel()

	got, err := convertInto[benchPost](t, manyKeys())
	require.NoError(t, err)
	assert.Equal(t, "upper", got.Title)
	assert.Equal(t, "/u", got.URL)
}

func TestSetTimeStoresInUnaddressableTargets(t *testing.T) {
	t.Parallel()

	when := time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)
	holder := reflect.New(reflect.TypeFor[any]()).Elem()
	setTime(holder, when)
	assert.Equal(t, when, holder.Interface())
}
