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
	"context"
	"sync/atomic"

	"piko.sh/piko/internal/collection/collection_dto"
)

// MockCollectionItemsLoader is a test double for CollectionItemsLoaderPort that returns
// zero values from nil function fields and tracks call counts atomically.
type MockCollectionItemsLoader struct {
	// GetItemMetadataFunc supplies the result for a metadata lookup.
	//
	// Takes collectionName (string) which identifies the collection.
	// Takes slug (string) which identifies the item.
	//
	// Returns collection_dto.ItemMetadata which reads the item's metadata.
	// Returns error when the lookup fails.
	GetItemMetadataFunc func(ctx context.Context, collectionName, slug string) (collection_dto.ItemMetadata, error)

	// GetItemMetadataCallCount tracks how many times GetItemMetadata was called.
	GetItemMetadataCallCount atomic.Int64
}

var (
	_ CollectionItemsLoaderPort = (*MockCollectionItemsLoader)(nil)
)

// GetItemMetadata delegates to GetItemMetadataFunc if set.
//
// Takes collectionName (string) which identifies the collection by name.
// Takes slug (string) which identifies the item.
//
// Returns collection_dto.ItemMetadata which is the callback result, or nil by default.
// Returns error which is the callback error, or nil by default.
func (m *MockCollectionItemsLoader) GetItemMetadata(ctx context.Context, collectionName, slug string) (collection_dto.ItemMetadata, error) {
	m.GetItemMetadataCallCount.Add(1)
	if m.GetItemMetadataFunc != nil {
		return m.GetItemMetadataFunc(ctx, collectionName, slug)
	}
	return nil, nil
}
