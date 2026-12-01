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

package annotator_domain

import (
	"context"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/boundedmemo"
	"piko.sh/piko/internal/collection/collection_dto"
)

type versionedCollectionService struct {
	*MockCollectionService
	version    atomic.Value
	expansions atomic.Int64
}

func (v *versionedCollectionService) ContentVersion(context.Context, *collection_dto.CollectionDirectiveInfo) (string, bool, error) {
	version, ok := v.version.Load().(string)
	if !ok {
		return "", false, nil
	}
	return version, version != "", nil
}

func newVersionedCollectionService() *versionedCollectionService {
	service := &versionedCollectionService{}
	inner := jitteredCollectionService()
	expand := inner.ProcessCollectionDirectiveFunc
	inner.ProcessCollectionDirectiveFunc = func(ctx context.Context, directive *collection_dto.CollectionDirectiveInfo) ([]*collection_dto.CollectionEntryPoint, error) {
		service.expansions.Add(1)
		return expand(ctx, directive)
	}
	service.MockCollectionService = inner
	service.version.Store("v1")
	return service
}

func TestCollectionMemo_ReusesAnExpansionWhileContentIsUnchanged(t *testing.T) {
	t.Parallel()

	collections := newVersionedCollectionService()
	service := newBudgetedTestAnnotatorService(t, collections, nil)
	graph, _ := collectionTestGraph(1)
	options := &annotationOptions{}

	first, err := service.expandCollectionComponents(t.Context(), graph, options)
	require.NoError(t, err)
	second, err := service.expandCollectionComponents(t.Context(), graph, options)
	require.NoError(t, err)

	assert.Equal(t, first, second)
	assert.Equal(t, int64(1), collections.expansions.Load(), "an unchanged collection is expanded once")

	collections.version.Store("v2")
	third, err := service.expandCollectionComponents(t.Context(), graph, options)
	require.NoError(t, err)

	assert.Equal(t, first, third)
	assert.Equal(t, int64(2), collections.expansions.Load(), "a content change expands again")
}

func TestCollectionMemo_AChangedContentModulePathExpandsAgain(t *testing.T) {
	t.Parallel()

	collections := newVersionedCollectionService()
	service := newBudgetedTestAnnotatorService(t, collections, nil)
	graph, _ := collectionTestGraph(1)
	options := &annotationOptions{}

	_, err := service.expandCollectionComponents(t.Context(), graph, options)
	require.NoError(t, err)
	for _, component := range graph.Components {
		component.ContentModulePath = "example.com/other-content"
	}
	_, err = service.expandCollectionComponents(t.Context(), graph, options)
	require.NoError(t, err)

	assert.Equal(t, int64(2), collections.expansions.Load(), "every directive field is part of the memo key")
}

func TestCollectionMemo_UnversionedCollectionsExpandEveryTime(t *testing.T) {
	t.Parallel()

	collections := newVersionedCollectionService()
	collections.version.Store("")
	service := newBudgetedTestAnnotatorService(t, collections, nil)
	graph, _ := collectionTestGraph(1)

	for range 3 {
		_, err := service.expandCollectionComponents(t.Context(), graph, &annotationOptions{})
		require.NoError(t, err)
	}

	assert.Equal(t, int64(3), collections.expansions.Load())
}

func TestCollectionMemo_DropsTheOldestBeyondItsLimit(t *testing.T) {
	t.Parallel()

	memo := boundedmemo.New(boundedmemo.WithMaxEntries[string, []annotator_dto.EntryPoint](defaultCollectionExpansionMemoLimit))
	for index := range defaultCollectionExpansionMemoLimit + 1 {
		require.NoError(t, memo.Put(string(rune('a'+index%26))+string(rune('0'+index/26)), nil))
	}

	_, oldest := memo.Get("a0")
	assert.False(t, oldest)
	assert.Equal(t, defaultCollectionExpansionMemoLimit, memo.Stats().Entries)
}
