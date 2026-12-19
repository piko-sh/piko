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

package collection_domain

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/piko/internal/collection/collection_dto"
)

func TestApplyQueryOptions(t *testing.T) {
	service := newTestCollectionService(t)

	items := []collection_dto.ContentItem{
		{ID: "1", Locale: "en", Metadata: map[string]any{"title": "Alpha", "order": 2}},
		{ID: "2", Locale: "fr", Metadata: map[string]any{"title": "Beta", "order": 1}},
		{ID: "3", Locale: "en", Metadata: map[string]any{"title": "Gamma", "order": 3}},
	}

	t.Run("NoFiltersNoLocale", func(t *testing.T) {
		options := &collection_dto.FetchOptions{Filters: map[string]any{}}
		result := service.applyQueryOptions(items, options)
		assert.Len(t, result, 3)
	})

	t.Run("WithLocaleFilter", func(t *testing.T) {
		options := &collection_dto.FetchOptions{
			Locale:  "en",
			Filters: map[string]any{},
		}
		result := service.applyQueryOptions(items, options)
		assert.Len(t, result, 2, "expected 2 en items")
	})

	t.Run("WithSorting", func(t *testing.T) {
		options := &collection_dto.FetchOptions{
			Filters: map[string]any{
				"_sort": []collection_dto.SortOption{
					{Field: "title", Order: collection_dto.SortDesc},
				},
			},
		}
		result := service.applyQueryOptions(items, options)
		require.Len(t, result, 3)
		assert.Equal(t, "Gamma", result[0].Metadata["title"], "expected first item 'Gamma' (desc sort)")
	})

	t.Run("WithPagination", func(t *testing.T) {
		options := &collection_dto.FetchOptions{
			Filters: map[string]any{
				"_pagination": &collection_dto.PaginationOptions{
					Page:     1,
					PageSize: 2,
				},
			},
		}
		result := service.applyQueryOptions(items, options)
		assert.Len(t, result, 2, "expected 2 items (page 1, size 2)")
	})
}

func TestConvertToPointerSlice(t *testing.T) {
	t.Run("Empty", func(t *testing.T) {
		result := convertToPointerSlice(nil)
		assert.Empty(t, result)
	})

	t.Run("Multiple", func(t *testing.T) {
		items := []collection_dto.ContentItem{
			{ID: "1"},
			{ID: "2"},
		}
		result := convertToPointerSlice(items)
		require.Len(t, result, 2)
		assert.Equal(t, "1", result[0].ID, "pointer values do not match originals")
		assert.Equal(t, "2", result[1].ID, "pointer values do not match originals")
	})
}

func TestConvertToValueSlice(t *testing.T) {
	t.Run("Empty", func(t *testing.T) {
		result := convertToValueSlice(nil)
		assert.Empty(t, result)
	})

	t.Run("Multiple", func(t *testing.T) {
		a := collection_dto.ContentItem{ID: "a"}
		b := collection_dto.ContentItem{ID: "b"}
		result := convertToValueSlice([]*collection_dto.ContentItem{&a, &b})
		require.Len(t, result, 2)
		assert.Equal(t, "a", result[0].ID, "value copies do not match originals")
		assert.Equal(t, "b", result[1].ID, "value copies do not match originals")
	})
}

func TestApplyLocaleFilter(t *testing.T) {
	items := []*collection_dto.ContentItem{
		{Locale: "en"},
		{Locale: "fr"},
		{Locale: "en"},
	}

	t.Run("EmptyLocale", func(t *testing.T) {
		result := applyLocaleFilter(items, "")
		assert.Len(t, result, 3, "expected all 3 items")
	})

	t.Run("Matching", func(t *testing.T) {
		result := applyLocaleFilter(items, "en")
		assert.Len(t, result, 2, "expected 2 en items")
	})

	t.Run("NoMatch", func(t *testing.T) {
		result := applyLocaleFilter(items, "de")
		assert.Empty(t, result)
	})
}

func TestApplyCustomFilters(t *testing.T) {
	items := []*collection_dto.ContentItem{
		{Metadata: map[string]any{"status": "published"}},
		{Metadata: map[string]any{"status": "draft"}},
	}

	t.Run("NoKey", func(t *testing.T) {
		result := applyCustomFilters(items, map[string]any{})
		assert.Len(t, result, 2, "expected 2 items unchanged")
	})

	t.Run("WrongType", func(t *testing.T) {
		result := applyCustomFilters(items, map[string]any{"_filterGroup": "not-a-filter"})
		assert.Len(t, result, 2, "expected 2 items unchanged")
	})

	t.Run("Valid", func(t *testing.T) {
		fg := &collection_dto.FilterGroup{
			Logic: "AND",
			Filters: []collection_dto.Filter{
				{Field: "status", Operator: "eq", Value: "published"},
			},
		}
		result := applyCustomFilters(items, map[string]any{"_filterGroup": fg})
		assert.Len(t, result, 1, "expected 1 published item")
	})
}

func TestApplySorting(t *testing.T) {
	makeItems := func() []*collection_dto.ContentItem {
		return []*collection_dto.ContentItem{
			{Metadata: map[string]any{"title": "Banana"}},
			{Metadata: map[string]any{"title": "Apple"}},
			{Metadata: map[string]any{"title": "Cherry"}},
		}
	}

	t.Run("NoKey", func(t *testing.T) {
		items := makeItems()
		applySorting(items, map[string]any{})
		assert.Equal(t, "Banana", items[0].Metadata["title"], "expected items unchanged when no _sort key")
	})

	t.Run("WrongType", func(t *testing.T) {
		items := makeItems()
		applySorting(items, map[string]any{"_sort": "not-a-slice"})
		assert.Equal(t, "Banana", items[0].Metadata["title"], "expected items unchanged for wrong _sort type")
	})

	t.Run("EmptyOptions", func(t *testing.T) {
		items := makeItems()
		applySorting(items, map[string]any{"_sort": []collection_dto.SortOption{}})
		assert.Equal(t, "Banana", items[0].Metadata["title"], "expected items unchanged for empty sort options")
	})

	t.Run("Valid", func(t *testing.T) {
		items := makeItems()
		applySorting(items, map[string]any{
			"_sort": []collection_dto.SortOption{
				{Field: "title", Order: collection_dto.SortAsc},
			},
		})
		assert.Equal(t, "Apple", items[0].Metadata["title"], "expected first item 'Apple' after asc sort")
	})
}

func TestApplyPagination(t *testing.T) {
	items := []*collection_dto.ContentItem{
		{ID: "1"},
		{ID: "2"},
		{ID: "3"},
		{ID: "4"},
	}

	t.Run("NoKey", func(t *testing.T) {
		result := applyPagination(items, map[string]any{})
		assert.Len(t, result, 4)
	})

	t.Run("WrongType", func(t *testing.T) {
		result := applyPagination(items, map[string]any{"_pagination": 42})
		assert.Len(t, result, 4, "expected 4 items unchanged")
	})

	t.Run("Valid", func(t *testing.T) {
		result := applyPagination(items, map[string]any{
			"_pagination": &collection_dto.PaginationOptions{
				Page:     2,
				PageSize: 2,
			},
		})
		assert.Len(t, result, 2, "expected 2 items (page 2 of 4)")
	})
}
