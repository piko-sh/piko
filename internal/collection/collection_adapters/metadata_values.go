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
	"errors"
	"fmt"
	"reflect"

	"piko.sh/periwinkle/wire"
	"piko.sh/piko/internal/collection/collection_dto"
	"piko.sh/piko/internal/collection/collection_schema/collection_pwk"
	"piko.sh/piko/internal/mapconv"
	"piko.sh/piko/internal/pwkvalue"
)

// viewItemMetadata reads an item's metadata straight from a verified collection frame.
type viewItemMetadata struct {
	// item borrows its data from the verified collection blob.
	item collection_pwk.ContentItemView
}

var (
	_ collection_dto.ItemMetadata = viewItemMetadata{}

	// errMetadataUnsupported reports item metadata that cannot be stored.
	errMetadataUnsupported = errors.New("collection item metadata cannot be stored")

	// metadataValueOptions tells the encoder to store structs as maps of exported fields.
	metadataValueOptions = []wire.ValueOption{wire.WithValueStructHandler(structFields)}
)

// encodeItemMetadata converts an item's metadata to a dynamic value.
//
// Struct fields use their JSON tag names or their field names if untagged.
//
// Takes slug (string) which names the item in errors.
// Takes metadata (map[string]any) which is the item's metadata, or nil.
//
// Returns *wire.Value which holds the map, or nil for nil metadata.
// Returns error which wraps errMetadataUnsupported and names the item and key when a
// value cannot be stored.
func encodeItemMetadata(slug string, metadata map[string]any) (*wire.Value, error) {
	value, err := pwkvalue.FromMap(metadata, metadataValueOptions...)
	if err != nil {
		return nil, fmt.Errorf("%w: item %q: %w", errMetadataUnsupported, slug, err)
	}
	return value, nil
}

// DecodeItemMetadata reads an item's metadata.
//
// Takes item (collection_pwk.ContentItemView) which is the verified item.
//
// Returns map[string]any which is the metadata, or nil when the item has none.
// Returns error when the metadata is not a map or breaks a conversion limit.
func DecodeItemMetadata(item collection_pwk.ContentItemView) (map[string]any, error) {
	value, _ := item.Metadata()
	metadata, err := pwkvalue.ToMap(value)
	if err != nil {
		return nil, fmt.Errorf("decoding metadata of item %q: %w", item.Slug(), err)
	}
	return metadata, nil
}

// Into fills target directly from the stored metadata.
//
// Takes target (reflect.Value) which must be settable. Missing metadata leaves target
// unchanged.
//
// Returns error when the metadata does not fit target.
func (m viewItemMetadata) Into(target reflect.Value) error {
	value, found := m.item.Metadata()
	if !found {
		return nil
	}
	if err := mapconv.IntoValueFromView(value, target); err != nil {
		return fmt.Errorf("converting metadata of item %q: %w", m.item.Slug(), err)
	}
	return nil
}

// LookupString returns the text stored under a top-level metadata key.
//
// Takes key (string) which is the exact key.
//
// Returns string which is a copy of the text.
// Returns bool which is false when the key is missing or does not hold text.
func (m viewItemMetadata) LookupString(key string) (string, bool) {
	value, _ := m.item.Metadata()
	entry, found := value.FindMapKey(key)
	if !found {
		return "", false
	}
	return entry.AsString()
}

// structFields maps exported fields to their JSON names.
//
// Fields tagged "-" are omitted. For fields tagged "omitempty", the encoder omits
// only the Go zero value, so a non-nil empty slice is still stored.
//
// Takes value (reflect.Value) which holds the struct to encode.
//
// Returns any which is the map[string]any of the fields.
// Returns error which is always nil.
func structFields(value reflect.Value) (any, error) {
	structType := value.Type()
	fields := make(map[string]any, structType.NumField())
	for index := range structType.NumField() {
		field := structType.Field(index)
		name, omitEmpty, stored := mapconv.StoredField(&field)
		if !stored {
			continue
		}
		fieldValue := value.Field(index)
		if omitEmpty && fieldValue.IsZero() {
			continue
		}
		fields[name] = fieldValue.Interface()
	}
	return fields, nil
}
