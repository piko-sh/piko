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

// This project stands against fascism, authoritarianism, and all
// forms of oppression. We built this to empower people, not to
// enable those who would strip others of their rights and dignity.

package collection_domain

import (
	"sync/atomic"

	"piko.sh/piko/internal/collection/collection_dto"
)

// MockEncoder counts encoding and opening calls atomically and runs optional callbacks.
type MockEncoder struct {
	// EncodeCollectionFunc is the function called by EncodeCollection.
	EncodeCollectionFunc func(items []collection_dto.ContentItem) ([]byte, error)

	// OpenCollectionFunc supplies the result of opening a blob.
	//
	// Takes blob ([]byte) which holds the encoded collection.
	//
	// Returns collection_dto.EncodedCollection which reads the items.
	// Returns error when opening the blob fails.
	OpenCollectionFunc func(blob []byte) (collection_dto.EncodedCollection, error)

	// EncodeCollectionCallCount tracks how many times EncodeCollection was called.
	EncodeCollectionCallCount atomic.Int64

	// OpenCollectionCallCount tracks how many times OpenCollection was called.
	OpenCollectionCallCount atomic.Int64
}

var (
	_ CollectionEncoderPort = (*MockEncoder)(nil)
)

// EncodeCollection delegates to EncodeCollectionFunc if set.
//
// Takes items ([]collection_dto.ContentItem) which holds the items to encode.
//
// Returns []byte which is the encoded blob, or nil when no function is set.
// Returns error which is the function's error, or nil when no function is set.
func (m *MockEncoder) EncodeCollection(items []collection_dto.ContentItem) ([]byte, error) {
	m.EncodeCollectionCallCount.Add(1)
	if m.EncodeCollectionFunc != nil {
		return m.EncodeCollectionFunc(items)
	}
	return nil, nil
}

// OpenCollection delegates to OpenCollectionFunc if set.
//
// Takes blob ([]byte) which is the encoded collection.
//
// Returns collection_dto.EncodedCollection which reads the items, or an empty collection
// when no function is set.
// Returns error which is the function's error, or nil when no function is set.
func (m *MockEncoder) OpenCollection(blob []byte) (collection_dto.EncodedCollection, error) {
	m.OpenCollectionCallCount.Add(1)
	if m.OpenCollectionFunc != nil {
		return m.OpenCollectionFunc(blob)
	}
	return collection_dto.EncodedItems(nil), nil
}
