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
	"bytes"
	"errors"
	"fmt"
	"reflect"
	"strings"

	"piko.sh/periwinkle/wire"
)

// IntoValueFromView stores a verified dynamic value in target without building a map
// first. It follows the same rules as IntoValue: each struct field is found with
// FindMapKey, exactly first and then ignoring case.
//
// Takes view (wire.ValueView) which is the verified value; a null value leaves target
// unchanged.
// Takes target (reflect.Value) which is the settable value to fill.
//
// Returns error which wraps errItemTypeMismatch, errItemText or errItemTooDeep and names
// the path of the value that could not be stored.
func IntoValueFromView(view wire.ValueView, target reflect.Value) error {
	var conversion walker
	return conversion.assignView(target, view, 0)
}

// assignView stores a dynamic value in target, converting between compatible types.
//
// Takes target (reflect.Value) which is the settable value to fill.
// Takes view (wire.ValueView) which is the value to store; null leaves target unchanged.
// Takes depth (int) which counts the lists, maps and structs already entered.
//
// Returns error when the value cannot be stored in target.
func (w *walker) assignView(target reflect.Value, view wire.ValueView, depth int) error {
	kind := view.Kind()
	if kind == wire.ValueNull {
		return nil
	}
	if depth > maxItemConversionDepth {
		return w.tooDeep()
	}
	if target.Type() == timeType {
		return w.assignViewTime(target, view, kind)
	}
	if kind == wire.ValueString {
		text, _ := view.AsStringBytes()
		if handled, err := w.unmarshalText(target, text); handled {
			return err
		}
	}
	if assignViewScalar(target, view) {
		return nil
	}
	switch target.Kind() {
	case reflect.Pointer:
		element := reflect.New(target.Type().Elem())
		if err := w.assignView(element.Elem(), view, depth); err != nil {
			return err
		}
		target.Set(element)
		return nil
	case reflect.Slice:
		return w.assignViewSlice(target, view, kind, depth)
	case reflect.Map:
		return w.assignViewMap(target, view, kind, depth)
	case reflect.Struct:
		return w.assignViewStruct(target, view, kind, depth)
	case reflect.Interface:
		return w.assignViewInterface(target, view, kind, depth)
	default:
	}
	return w.mismatch(target, kind.String())
}

// assignViewScalar stores a bool, string or number in a target of a matching kind.
//
// Takes target (reflect.Value) which is the settable value to fill.
// Takes view (wire.ValueView) which is the value to store.
//
// Returns bool which is true when the value was stored.
func assignViewScalar(target reflect.Value, view wire.ValueView) bool {
	switch target.Kind() {
	case reflect.Bool:
		if value, ok := view.AsBool(); ok {
			target.SetBool(value)
			return true
		}
	case reflect.String:
		if value, ok := view.AsString(); ok {
			target.SetString(value)
			return true
		}
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64,
		reflect.Float32, reflect.Float64:
		if value, ok := viewNumber(view); ok && setNumber(target, value) {
			return true
		}
	default:
	}
	return false
}

// assignViewTime stores a time, or an RFC 3339 or date-only string, in a time.Time.
//
// Takes target (reflect.Value) which is the settable time to fill.
// Takes view (wire.ValueView) which is the value to store.
// Takes kind (wire.ValueKind) which is the kind of the value.
//
// Returns error when the value is neither a time nor a parsable string.
func (w *walker) assignViewTime(target reflect.Value, view wire.ValueView, kind wire.ValueKind) error {
	switch kind {
	case wire.ValueTime:
		if value, ok := view.AsTime(); ok {
			setTime(target, value)
			return nil
		}
	case wire.ValueString:
		text, _ := view.AsString()
		if parsed, ok := parseTimeText(text); ok {
			setTime(target, parsed)
			return nil
		}
	default:
	}
	return w.mismatch(target, kind.String())
}

// assignViewSlice fills a slice from a list, or a byte slice from bytes.
//
// Takes target (reflect.Value) which is the settable slice to fill.
// Takes view (wire.ValueView) which is the list or bytes.
// Takes kind (wire.ValueKind) which is the kind of the value.
// Takes depth (int) which counts the lists, maps and structs already entered.
//
// Returns error when the value is not a list or an element cannot be stored.
func (w *walker) assignViewSlice(target reflect.Value, view wire.ValueView, kind wire.ValueKind, depth int) error {
	targetType := target.Type()
	if kind == wire.ValueBytes && targetType.Elem().Kind() == reflect.Uint8 {
		raw, _ := view.AsBytes()
		if targetType == byteSliceType {
			target.SetBytes(bytes.Clone(raw))
			return nil
		}
		result := reflect.MakeSlice(targetType, len(raw), len(raw))
		for index, value := range raw {
			result.Index(index).SetUint(uint64(value))
		}
		target.Set(result)
		return nil
	}
	if kind != wire.ValueList {
		return w.mismatch(target, kind.String())
	}
	count := view.ListLen()
	result := reflect.MakeSlice(targetType, count, count)
	for index := range count {
		w.pushIndex(index)
		if err := w.assignView(result.Index(index), view.ListAt(index), depth+1); err != nil {
			return err
		}
		w.pop()
	}
	target.Set(result)
	return nil
}

// assignViewMap fills a map with string keys from a map value.
//
// Takes target (reflect.Value) which is the settable map to fill.
// Takes view (wire.ValueView) which is the map value.
// Takes kind (wire.ValueKind) which is the kind of the value.
// Takes depth (int) which counts the lists, maps and structs already entered.
//
// Returns error when the value is not a map, the target has non-string keys or a value
// cannot be stored.
func (w *walker) assignViewMap(target reflect.Value, view wire.ValueView, kind wire.ValueKind, depth int) error {
	targetType := target.Type()
	if kind != wire.ValueMap || targetType.Key().Kind() != reflect.String {
		return w.mismatch(target, kind.String())
	}
	count := view.MapLen()
	result := reflect.MakeMapWithSize(targetType, count)
	for index := range count {
		rawKey, value := view.MapEntryBytesAt(index)
		key := string(rawKey)
		element := reflect.New(targetType.Elem()).Elem()
		w.pushName(key)
		if err := w.assignView(element, value, depth+1); err != nil {
			return err
		}
		w.pop()
		result.SetMapIndex(reflect.ValueOf(key).Convert(targetType.Key()), element)
	}
	target.Set(result)
	return nil
}

// assignViewStruct fills the stored fields of a struct from a map value.
//
// Each field is found with FindMapKey. The fields that are not found are then matched
// ignoring case, in one pass over the keys or, for many keys and fields, through an index
// of the lower-case keys built once for the map.
//
// Takes target (reflect.Value) which is the settable struct to fill.
// Takes view (wire.ValueView) which is the map value.
// Takes kind (wire.ValueKind) which is the kind of the value.
// Takes depth (int) which counts the lists, maps and structs already entered.
//
// Returns error when the value is not a map or a field cannot be stored.
func (w *walker) assignViewStruct(target reflect.Value, view wire.ValueView, kind wire.ValueKind, depth int) error {
	if kind != wire.ValueMap {
		return w.mismatch(target, kind.String())
	}
	var missingBuffer [missingFieldBuffer]structField
	missing := missingBuffer[:0]
	for _, field := range fieldsOf(target.Type()) {
		value, found := view.FindMapKey(field.name)
		if !found {
			missing = append(missing, field)
			continue
		}
		if err := w.assignViewField(target, field, value, depth); err != nil {
			return err
		}
	}
	if len(missing) == 0 {
		return nil
	}
	var lowered map[string]int
	if len(missing)*view.MapLen() > foldScanLimit {
		lowered = loweredViewKeys(view)
	}
	for _, field := range missing {
		index, found := foldedViewKey(view, lowered, field)
		if !found {
			continue
		}
		if err := w.assignViewField(target, field, view.MapValueAt(index), depth); err != nil {
			return err
		}
	}
	return nil
}

// assignViewField stores a map value in one struct field.
//
// Takes target (reflect.Value) which is the struct.
// Takes field (structField) which is the field to fill.
// Takes value (wire.ValueView) which is the value to store.
// Takes depth (int) which is the depth of the struct.
//
// Returns error when the value cannot be stored in the field.
func (w *walker) assignViewField(target reflect.Value, field structField, value wire.ValueView, depth int) error {
	w.pushName(field.name)
	if err := w.assignView(target.Field(field.index), value, depth+1); err != nil {
		return err
	}
	w.pop()
	return nil
}

// assignViewInterface stores the Go form of a value in an interface it implements.
//
// Takes target (reflect.Value) which is the settable interface to fill.
// Takes view (wire.ValueView) which is the value to store.
// Takes kind (wire.ValueKind) which is the kind of the value.
// Takes depth (int) which counts the lists, maps and structs already entered.
//
// Returns error when the value nests too deeply or its Go form does not implement the
// interface.
func (w *walker) assignViewInterface(target reflect.Value, view wire.ValueView, kind wire.ValueKind, depth int) error {
	remaining := maxItemConversionDepth - depth
	if remaining <= 0 && (kind == wire.ValueList || kind == wire.ValueMap) {
		return w.tooDeep()
	}
	decoded, err := view.ToAny(wire.WithValueMaxDepth(remaining))
	if errors.Is(err, wire.ErrValueTooDeep) {
		return fmt.Errorf("%w at %s: %w", errItemTooDeep, w.path(), err)
	}
	if err != nil {
		return fmt.Errorf("%w: %s: %w", errItemTypeMismatch, w.path(), err)
	}
	source := reflect.ValueOf(decoded)
	if !source.Type().Implements(target.Type()) {
		return w.mismatch(target, kind.String())
	}
	target.Set(source)
	return nil
}

// viewNumber reads a number from an integer or floating-point value.
//
// Takes view (wire.ValueView) which is the value to read.
//
// Returns number which holds the value.
// Returns bool which is false when the value is not a number.
func viewNumber(view wire.ValueView) (number, bool) {
	if value, ok := view.AsInt(); ok {
		return number{signed: value, unsigned: 0, float: 0, kind: numberSigned}, true
	}
	if value, ok := view.AsFloat(); ok {
		return number{signed: 0, unsigned: 0, float: value, kind: numberFloat}, true
	}
	if value, ok := view.AsUint(); ok {
		return number{signed: 0, unsigned: value, float: 0, kind: numberUnsigned}, true
	}
	return number{}, false
}

// foldedViewKey finds the entry whose key matches a field ignoring case. Keys come in
// sorted order, so the first match is the smallest key, as it is for foldedKey.
//
// Takes view (wire.ValueView) which is the map value to search.
// Takes lowered (map[string]int) which is the lower-case key index, or nil to scan the
// keys.
// Takes field (structField) which is the field to match.
//
// Returns int which is the entry index of the matching key.
// Returns bool which is false when no key matches.
func foldedViewKey(view wire.ValueView, lowered map[string]int, field structField) (int, bool) {
	if lowered != nil {
		index, found := lowered[field.lowered]
		return index, found
	}
	for index := range view.MapLen() {
		if strings.EqualFold(wire.BytesToStringPinned(view.MapKeyBytesAt(index)), field.name) {
			return index, true
		}
	}
	return 0, false
}

// loweredViewKeys indexes the keys of a map value by their lower-case form. Keys come in
// sorted order, so when several keys share a lower-case form the smallest wins, as it
// does for loweredKeys.
//
// Takes view (wire.ValueView) which is the map value to index.
//
// Returns map[string]int which maps each lower-case key to its entry index. Its keys may
// borrow the frame's bytes, so drop it before the frame is released.
func loweredViewKeys(view wire.ValueView) map[string]int {
	count := view.MapLen()
	lowered := make(map[string]int, count)
	for index := range count {
		lower := strings.ToLower(wire.BytesToStringPinned(view.MapKeyBytesAt(index)))
		if _, found := lowered[lower]; !found {
			lowered[lower] = index
		}
	}
	return lowered
}
