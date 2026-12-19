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
	"reflect"

	"piko.sh/piko/internal/mapconv"
)

// ItemMetadata reads an item's stored metadata without requiring a decoded map.
type ItemMetadata interface {
	// Into fills target from the item's metadata.
	//
	// Struct fields use JSON tag names or field names. Exact matches take precedence
	// over case-insensitive matches. Missing metadata leaves target unchanged.
	//
	// Takes target (reflect.Value) which must be settable.
	//
	// Returns error when the metadata does not fit target.
	Into(target reflect.Value) error

	// LookupString returns the text stored under a top-level key.
	//
	// Takes key (string) which is the exact key.
	//
	// Returns string which is the text.
	// Returns bool which is false when the key is missing or does not hold text.
	LookupString(key string) (string, bool)
}

// MetadataMap reads item metadata from a decoded map.
type MetadataMap map[string]any

var (
	_ ItemMetadata = MetadataMap(nil)
)

// Into fills target from the map unless the map is nil.
//
// Assignable maps and slices can share storage with the original metadata.
//
// Takes target (reflect.Value) which is the settable value to fill.
//
// Returns error when a value does not fit target.
func (m MetadataMap) Into(target reflect.Value) error {
	if m == nil {
		return nil
	}
	return mapconv.IntoValue(m, target)
}

// LookupString returns the text stored under a top-level key.
//
// Takes key (string) which is the exact key.
//
// Returns string which is the text.
// Returns bool which is false when the key is missing or does not hold a string.
func (m MetadataMap) LookupString(key string) (string, bool) {
	text, ok := m[key].(string)
	return text, ok
}
