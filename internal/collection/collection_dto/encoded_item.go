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
	"cmp"
	"slices"
)

// EncodedCollectionItem holds a slug, decoded metadata and encoded template trees.
//
// Keep the source blob unchanged while using the borrowed byte slices.
type EncodedCollectionItem struct {
	// Slug is the lookup key of the item.
	Slug string

	// Metadata is the item front matter, or nil when the item has none.
	Metadata map[string]any

	// MetadataErr is why the item's metadata could not be read, or nil.
	MetadataErr error

	// ContentAST is the encoded template AST of the item body, or nil when absent.
	ContentAST []byte

	// ExcerptAST is the encoded template AST of the item excerpt, or nil when absent.
	ExcerptAST []byte
}

// EncodedCollection reads the items of a verified collection in ascending byte order by
// slug.
//
// Keep the collection blob unchanged while using borrowed item bytes or metadata views.
// Methods taking an index panic for positions outside [0, Len()).
type EncodedCollection interface {
	// Len returns the number of items.
	//
	// Returns int which is the item count.
	Len() int

	// Item reads a collection entry by position.
	//
	// Takes index (int) which is a position in [0, Len()).
	//
	// Returns EncodedCollectionItem which holds the slug, metadata or its decoding
	// error, and borrowed template bytes.
	Item(index int) EncodedCollectionItem

	// Metadata reads one item's metadata without copying its slug.
	//
	// Takes index (int) which is a position in [0, Len()).
	//
	// Returns map[string]any which is the metadata, or nil when absent.
	// Returns error when the metadata cannot be read.
	Metadata(index int) (map[string]any, error)

	// ItemMetadata opens one item's metadata for conversion to a typed value.
	//
	// Takes index (int) which is a position in [0, Len()).
	//
	// Returns ItemMetadata which reads the metadata.
	// Returns error when the metadata cannot be read.
	ItemMetadata(index int) (ItemMetadata, error)

	// Find looks up an item by slug.
	//
	// Takes slug (string) which is the item's lookup key.
	//
	// Returns int which is the item's position when found.
	// Returns bool which is true when an item has the slug.
	Find(slug string) (int, bool)
}

// EncodedItems stores a collection in memory in ascending slug order.
//
// Item and Metadata share the stored maps and slices with callers.
type EncodedItems []EncodedCollectionItem

var (
	_ EncodedCollection = EncodedItems(nil)
)

// Len returns the number of items.
//
// Returns int which is the item count.
func (items EncodedItems) Len() int {
	return len(items)
}

// Item reads a collection entry by position.
//
// An index outside [0, Len()) causes a panic.
//
// Takes index (int) which is a position in [0, Len()).
//
// Returns EncodedCollectionItem which shares its map and slices with the collection.
func (items EncodedItems) Item(index int) EncodedCollectionItem {
	return items[index]
}

// Metadata returns one item's metadata.
//
// Takes index (int) which is a position in [0, Len()).
//
// Returns map[string]any which is the item's metadata, or nil when absent.
// Returns error which is the item's MetadataErr.
func (items EncodedItems) Metadata(index int) (map[string]any, error) {
	return items[index].Metadata, items[index].MetadataErr
}

// ItemMetadata returns one item's metadata as a MetadataMap.
//
// Takes index (int) which is a position in [0, Len()).
//
// Returns ItemMetadata which reads the item's metadata.
// Returns error which is the item's MetadataErr.
func (items EncodedItems) ItemMetadata(index int) (ItemMetadata, error) {
	if err := items[index].MetadataErr; err != nil {
		return nil, err
	}
	return MetadataMap(items[index].Metadata), nil
}

// Find looks up an item by slug with a binary search.
//
// Takes slug (string) which is the item's lookup key.
//
// Returns int which is the first match or the insertion position if no item matches.
// Returns bool which reports whether an item has the slug.
func (items EncodedItems) Find(slug string) (int, bool) {
	return slices.BinarySearchFunc(items, slug, func(item EncodedCollectionItem, target string) int {
		return cmp.Compare(item.Slug, target)
	})
}
