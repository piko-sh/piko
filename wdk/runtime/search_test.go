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

//go:build !(js && wasm)

package runtime

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/bootstrap/runtimeservices"
	"piko.sh/piko/internal/collection/collection_domain"
	"piko.sh/piko/internal/collection/collection_dto"
	"piko.sh/piko/internal/templater/templater_dto"
)

type recordingSearchService struct {
	err             error
	results         []collection_domain.SearchResult
	collectionNames []string
	pageData        []map[string]any
	configs         []collection_domain.SearchConfig
	modes           []string
}

func (s *recordingSearchService) Search(
	_ context.Context,
	collectionName string,
	currentPageData map[string]any,
	config collection_domain.SearchConfig,
	searchMode string,
) ([]collection_domain.SearchResult, error) {
	s.collectionNames = append(s.collectionNames, collectionName)
	s.pageData = append(s.pageData, currentPageData)
	s.configs = append(s.configs, config)
	s.modes = append(s.modes, searchMode)
	return s.results, s.err
}

func publishSearchService(t *testing.T, service collection_domain.SearchServicePort) {
	t.Helper()

	runtimeservices.SetSearchServiceSource(func() (collection_domain.SearchServicePort, error) {
		return service, nil
	})
	t.Cleanup(func() { runtimeservices.SetSearchServiceSource(nil) })
}

func newSearchRequest(t *testing.T, collectionData any) *templater_dto.RequestData {
	t.Helper()

	return templater_dto.NewRequestDataBuilder().
		WithContext(t.Context()).
		WithCollectionData(collectionData).
		Build()
}

func sampleSearchResults() []collection_domain.SearchResult {
	return []collection_domain.SearchResult{
		{Item: collection_dto.MetadataMap{"Title": "first", "Score": 3}, Score: 0.9, FieldScores: map[string]float64{"Title": 0.9}},
		{Item: collection_dto.MetadataMap{"Title": "second", "Score": 1}, Score: 0.4, FieldScores: map[string]float64{"Title": 0.4}},
	}
}

func TestSearchCollection_ReturnsTypedResultsFromTheSearchService(t *testing.T) {
	service := &recordingSearchService{results: sampleSearchResults()}
	publishSearchService(t, service)

	results, err := SearchCollection[sampleDoc](newSearchRequest(t, nil), "docs", "first",
		WithSearchLimit(5), WithSearchMode("smart"), WithCaseSensitive(true))

	require.NoError(t, err)
	require.Len(t, results, 2)
	assert.Equal(t, sampleDoc{Title: "first", Score: 3}, results[0].Item)
	assert.InDelta(t, 0.9, results[0].Score, 1e-9)
	assert.Equal(t, map[string]float64{"Title": 0.9}, results[0].FieldScores)
	assert.Equal(t, []string{"docs"}, service.collectionNames)
	assert.Equal(t, []string{"smart"}, service.modes)
	require.Len(t, service.configs, 1)
	assert.Equal(t, "first", service.configs[0].Query)
	assert.Equal(t, 5, service.configs[0].Limit)
	assert.True(t, service.configs[0].CaseSensitive)
}

func TestSearchCollection_PassesCurrentPageDataToTheService(t *testing.T) {
	service := &recordingSearchService{}
	publishSearchService(t, service)

	page := map[string]any{"url": "/docs/intro"}
	_, err := SearchCollection[sampleDoc](newSearchRequest(t, map[string]any{"page": page}), "docs", "intro")

	require.NoError(t, err)
	require.Len(t, service.pageData, 1)
	assert.Equal(t, page, service.pageData[0])
}

func TestSearchCollection_ReportsProblems(t *testing.T) {
	testCases := []struct {
		collectionData any
		serviceErr     error
		wantErr        error
		name           string
		wantErrText    string
		publish        bool
	}{
		{name: "collection data that is not a map", collectionData: "text", publish: true, wantErr: ErrCollectionDataNotMap},
		{name: "collection data without a page", collectionData: map[string]any{}, publish: true, wantErr: ErrNoPageData},
		{name: "page data that is not a map", collectionData: map[string]any{"page": 3}, publish: true, wantErr: ErrPageDataNotMap},
		{name: "a failing search service", publish: true, serviceErr: errors.New("index offline"), wantErrText: "index offline"},
		{name: "no published search service", publish: false, wantErrText: "before framework initialisation"},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			if testCase.publish {
				publishSearchService(t, &recordingSearchService{err: testCase.serviceErr})
			}
			request := newSearchRequest(t, testCase.collectionData)

			results, err := SearchCollection[sampleDoc](request, "docs", "query")
			linked, linkErr := SearchCollectionLink(reflect.TypeFor[sampleDoc](), request, "docs", "query")

			require.Error(t, err)
			require.Error(t, linkErr)
			if testCase.wantErr != nil {
				assert.ErrorIs(t, err, testCase.wantErr)
				assert.ErrorIs(t, linkErr, testCase.wantErr)
			} else {
				assert.Contains(t, err.Error(), testCase.wantErrText)
				assert.Contains(t, linkErr.Error(), testCase.wantErrText)
			}
			assert.Nil(t, results)
			assert.Equal(t, 0, linked.Len())
		})
	}
}

func TestSearchCollection_ReturnsNothingForAnEmptyQuery(t *testing.T) {
	service := &recordingSearchService{results: sampleSearchResults()}
	publishSearchService(t, service)
	request := newSearchRequest(t, nil)

	results, err := SearchCollection[sampleDoc](request, "docs", "")
	require.NoError(t, err)
	assert.Nil(t, results)

	linked, err := SearchCollectionLink(reflect.TypeFor[sampleDoc](), request, "docs", "")
	require.NoError(t, err)
	assert.Equal(t, 0, linked.Len())

	assert.Empty(t, service.collectionNames)
}

func TestQuickSearch_ReturnsItemsWithTheDefaultLimit(t *testing.T) {
	service := &recordingSearchService{results: sampleSearchResults()}
	publishSearchService(t, service)

	items, err := QuickSearch[sampleDoc](newSearchRequest(t, nil), "docs", "first")

	require.NoError(t, err)
	assert.Equal(t, []sampleDoc{{Title: "first", Score: 3}, {Title: "second", Score: 1}}, items)
	require.Len(t, service.configs, 1)
	assert.Equal(t, defaultQuickSearchLimit, service.configs[0].Limit)
}

func TestQuickSearch_ReportsServiceErrors(t *testing.T) {
	publishSearchService(t, &recordingSearchService{err: errors.New("index offline")})
	request := newSearchRequest(t, nil)

	items, err := QuickSearch[sampleDoc](request, "docs", "first")
	require.Error(t, err)
	assert.Nil(t, items)

	linked, err := QuickSearchLink(reflect.TypeFor[sampleDoc](), request, "docs", "first")
	require.Error(t, err)
	assert.Equal(t, 0, linked.Len())
	assert.Equal(t, reflect.TypeFor[[]sampleDoc](), linked.Type())
}

func TestSearchCollectionLink_HydratesResultsForTheRequestedType(t *testing.T) {
	service := &recordingSearchService{results: sampleSearchResults()}
	publishSearchService(t, service)
	request := newSearchRequest(t, nil)

	linked, err := SearchCollectionLink(reflect.TypeFor[sampleDoc](), request, "docs", "first", WithSearchLimit(2))
	require.NoError(t, err)
	require.Equal(t, 2, linked.Len())
	assert.Equal(t, "second", linked.Index(1).FieldByName("Item").FieldByName("Title").String())

	items, err := QuickSearchLink(reflect.TypeFor[sampleDoc](), request, "docs", "first")
	require.NoError(t, err)
	assert.Equal(t, []sampleDoc{{Title: "first", Score: 3}, {Title: "second", Score: 1}}, items.Interface())
}
