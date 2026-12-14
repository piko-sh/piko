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
	"encoding"
	"errors"
	"fmt"
	"math"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"time"

	"piko.sh/periwinkle/wire"
)

// numberKind says which field of a number holds its value.
type numberKind uint8

const (
	// numberSigned marks a number held in signed.
	numberSigned numberKind = iota

	// numberUnsigned marks a number held in unsigned.
	numberUnsigned

	// numberFloat marks a number held in float.
	numberFloat
)

const (
	// maxItemConversionDepth bounds how deeply nested lists, maps and structs are followed,
	// so a hostile value cannot exhaust the stack. It matches the depth at which dynamic
	// values are stored, so every stored value can be converted.
	maxItemConversionDepth = wire.DefaultValueMaxDepth

	// fieldTagName is the struct tag whose name and omitempty option shape how a field is
	// stored.
	fieldTagName = "json"

	// tagOptionOmitEmpty leaves a zero-valued field out of the stored map.
	tagOptionOmitEmpty = "omitempty"

	// tagSkip leaves a field out of the stored map.
	tagSkip = "-"

	// rootPathName names the whole item in error paths.
	rootPathName = "item"

	// float64IntLimit is 2^63, the first float64 that does not fit in an int64.
	float64IntLimit = float64(1 << 63)

	// float64UintLimit is 2^64, the first float64 that does not fit in a uint64.
	float64UintLimit = float64IntLimit * 2

	// missingFieldBuffer is the number of unmatched struct fields tracked without
	// allocating.
	missingFieldBuffer = 16

	// foldScanLimit bounds the key comparisons spent matching fields ignoring case by
	// comparing every key with every field. Above it a lower-case index of the keys is built
	// once instead.
	foldScanLimit = 256
)

var (
	// errItemTypeMismatch marks a metadata value that cannot be stored in the target field.
	errItemTypeMismatch = errors.New("metadata value does not match the target type")

	// errItemTooDeep marks a metadata value nested more deeply than maxItemConversionDepth.
	errItemTooDeep = errors.New("metadata value is nested too deeply")

	// errItemText marks text that a target's UnmarshalText method rejected.
	errItemText = errors.New("metadata text could not be stored in the target type")

	// timeType is the reflect type of time.Time.
	timeType = reflect.TypeFor[time.Time]()

	// textUnmarshalerType is the reflect type of encoding.TextUnmarshaler.
	textUnmarshalerType = reflect.TypeFor[encoding.TextUnmarshaler]()

	// byteSliceType is the reflect type of []byte.
	byteSliceType = reflect.TypeFor[[]byte]()

	// structFieldCache maps each struct type to its stored fields, so the json tags of a
	// type are read once.
	structFieldCache sync.Map
)

// number is a numeric source value of any kind.
type number struct {
	// signed holds a signed integer.
	signed int64

	// unsigned holds an unsigned integer.
	unsigned uint64

	// float holds a floating-point number.
	float float64

	// kind says which field holds the value.
	kind numberKind
}

// structField is one stored field of a struct type.
type structField struct {
	// name is the key the field is stored under: its json tag name or field name.
	name string

	// lowered is name in lower case, for matching keys that differ only in case.
	lowered string

	// index is the field's position in the struct.
	index int
}

// pathSegment is one step of the path to the value being converted.
type pathSegment struct {
	// name is the map key or field name, or empty for a list index.
	name string

	// index is the list index when name is empty.
	index int
}

// walker converts one value and tracks the path to the value it is working on, so an
// error can name it without building a path for every value.
type walker struct {
	// segments holds the path below the item.
	segments []pathSegment
}

// IntoValue stores a decoded metadata map in target, matching keys to field names or
// their json tag names, exactly first and then ignoring case.
//
// A string fills a field whose type implements encoding.TextUnmarshaler, and an RFC 3339
// or date-only string fills a time.Time field.
//
// Takes item (map[string]any) which is the metadata.
// Takes target (reflect.Value) which is the settable value to fill.
//
// Returns error which wraps errItemTypeMismatch, errItemText or errItemTooDeep and names
// the path of the value that could not be stored.
func IntoValue(item map[string]any, target reflect.Value) error {
	var conversion walker
	return conversion.assign(target, item, 0)
}

// assign stores source in target, converting between compatible types.
//
// Takes target (reflect.Value) which is the settable value to fill.
// Takes source (any) which is the value to store; nil leaves target unchanged.
// Takes depth (int) which counts the lists, maps and structs already entered.
//
// Returns error when source cannot be stored in target.
func (w *walker) assign(target reflect.Value, source any, depth int) error {
	if source == nil {
		return nil
	}
	if depth > maxItemConversionDepth {
		return w.tooDeep()
	}
	sourceValue := reflect.ValueOf(source)
	if sourceValue.Type().AssignableTo(target.Type()) {
		target.Set(sourceValue)
		return nil
	}
	if target.Type() == timeType {
		parsed, ok := parseTime(source)
		if !ok {
			return w.mismatch(target, fmt.Sprintf("%T", source))
		}
		setTime(target, parsed)
		return nil
	}
	if text, ok := source.(string); ok {
		if handled, err := w.unmarshalText(target, []byte(text)); handled {
			return err
		}
	}
	return w.assignByKind(target, sourceValue, depth)
}

// assignByKind stores a value using the conversion for the target's kind.
//
// Takes target (reflect.Value) which is the settable value to fill.
// Takes source (reflect.Value) which is the value to store.
// Takes depth (int) which counts the lists, maps and structs already entered.
//
// Returns error when the target kind is not supported or the conversion fails.
func (w *walker) assignByKind(target, source reflect.Value, depth int) error {
	switch target.Kind() {
	case reflect.Bool, reflect.String:
		if source.Kind() != target.Kind() {
			return w.mismatchValue(target, source)
		}
		target.Set(source.Convert(target.Type()))
		return nil
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64,
		reflect.Float32, reflect.Float64:
		value, ok := numberOf(source)
		if !ok || !setNumber(target, value) {
			return w.mismatchValue(target, source)
		}
		return nil
	case reflect.Pointer:
		element := reflect.New(target.Type().Elem())
		if err := w.assign(element.Elem(), source.Interface(), depth); err != nil {
			return err
		}
		target.Set(element)
		return nil
	case reflect.Slice:
		return w.assignSlice(target, source, depth)
	case reflect.Map:
		return w.assignMap(target, source, depth)
	case reflect.Struct:
		return w.assignStruct(target, source, depth)
	case reflect.Interface:
		if !source.Type().Implements(target.Type()) {
			return w.mismatchValue(target, source)
		}
		target.Set(source)
		return nil
	default:
		return w.mismatchValue(target, source)
	}
}

// assignSlice fills a slice element by element from any slice or array.
//
// Takes target (reflect.Value) which is the settable slice to fill.
// Takes source (reflect.Value) which is the slice or array to copy.
// Takes depth (int) which counts the lists, maps and structs already entered.
//
// Returns error when source is not a list or an element cannot be stored.
func (w *walker) assignSlice(target, source reflect.Value, depth int) error {
	if source.Kind() != reflect.Slice && source.Kind() != reflect.Array {
		return w.mismatchValue(target, source)
	}
	result := reflect.MakeSlice(target.Type(), source.Len(), source.Len())
	for index := range source.Len() {
		w.pushIndex(index)
		if err := w.assign(result.Index(index), source.Index(index).Interface(), depth+1); err != nil {
			return err
		}
		w.pop()
	}
	target.Set(result)
	return nil
}

// assignMap fills a map with string keys from any map with string keys.
//
// Takes target (reflect.Value) which is the settable map to fill.
// Takes source (reflect.Value) which is the map to copy.
// Takes depth (int) which counts the lists, maps and structs already entered.
//
// Returns error when either map has non-string keys or a value cannot be stored.
func (w *walker) assignMap(target, source reflect.Value, depth int) error {
	if source.Kind() != reflect.Map || source.Type().Key().Kind() != reflect.String ||
		target.Type().Key().Kind() != reflect.String {
		return w.mismatchValue(target, source)
	}
	targetType := target.Type()
	result := reflect.MakeMapWithSize(targetType, source.Len())
	iterator := source.MapRange()
	for iterator.Next() {
		key := iterator.Key().String()
		element := reflect.New(targetType.Elem()).Elem()
		w.pushName(key)
		if err := w.assign(element, iterator.Value().Interface(), depth+1); err != nil {
			return err
		}
		w.pop()
		result.SetMapIndex(reflect.ValueOf(key).Convert(targetType.Key()), element)
	}
	target.Set(result)
	return nil
}

// assignStruct fills the stored fields of a struct from a map with string keys.
//
// Each field is looked up by its key first. The fields that are not found are then
// matched ignoring case, all in one pass over the keys.
//
// Takes target (reflect.Value) which is the settable struct to fill.
// Takes source (reflect.Value) which is the map to read.
// Takes depth (int) which counts the lists, maps and structs already entered.
//
// Returns error when source is not a map with string keys or a field cannot be stored.
func (w *walker) assignStruct(target, source reflect.Value, depth int) error {
	entries, ok := reflect.TypeAssert[map[string]any](source)
	if !ok {
		return w.mismatchValue(target, source)
	}
	var missingBuffer [missingFieldBuffer]structField
	missing := missingBuffer[:0]
	for _, field := range fieldsOf(target.Type()) {
		value, found := entries[field.name]
		if !found {
			missing = append(missing, field)
			continue
		}
		if err := w.assignField(target, field, value, depth); err != nil {
			return err
		}
	}
	if len(missing) == 0 {
		return nil
	}
	for position, key := range foldedKeys(entries, missing) {
		if key == "" {
			continue
		}
		if err := w.assignField(target, missing[position], entries[key], depth); err != nil {
			return err
		}
	}
	return nil
}

// assignField stores a map value in one struct field.
//
// Takes target (reflect.Value) which is the struct.
// Takes field (structField) which is the field to fill.
// Takes value (any) which is the value to store.
// Takes depth (int) which is the depth of the struct.
//
// Returns error when the value cannot be stored in the field.
func (w *walker) assignField(target reflect.Value, field structField, value any, depth int) error {
	w.pushName(field.name)
	if err := w.assign(target.Field(field.index), value, depth+1); err != nil {
		return err
	}
	w.pop()
	return nil
}

// unmarshalText stores text in a target whose pointer implements
// encoding.TextUnmarshaler.
//
// Takes target (reflect.Value) which is the value to fill.
// Takes text ([]byte) which is the text; UnmarshalText copies what it keeps.
//
// Returns bool which is false when the target does not take text.
// Returns error which wraps errItemText when UnmarshalText fails.
func (w *walker) unmarshalText(target reflect.Value, text []byte) (bool, error) {
	if target.Kind() == reflect.Pointer || !target.CanAddr() || !reflect.PointerTo(target.Type()).Implements(textUnmarshalerType) {
		return false, nil
	}
	unmarshaler, ok := reflect.TypeAssert[encoding.TextUnmarshaler](target.Addr())
	if !ok {
		return false, nil
	}
	if err := unmarshaler.UnmarshalText(text); err != nil {
		return true, fmt.Errorf("%w: %s as %s: %w", errItemText, w.path(), target.Type(), err)
	}
	return true, nil
}

// pushName adds a map key or field name to the path.
//
// Takes name (string) which is the key or field name.
func (w *walker) pushName(name string) {
	w.segments = append(w.segments, pathSegment{name: name, index: 0})
}

// pushIndex adds a list index to the path.
//
// Takes index (int) which is the index.
func (w *walker) pushIndex(index int) {
	w.segments = append(w.segments, pathSegment{name: "", index: index})
}

// pop removes the last step of the path.
func (w *walker) pop() {
	w.segments = w.segments[:len(w.segments)-1]
}

// path renders the current path, such as item.authors[2].name.
//
// Returns string which is the path.
func (w *walker) path() string {
	var builder strings.Builder
	builder.WriteString(rootPathName)
	for _, segment := range w.segments {
		if segment.name == "" {
			builder.WriteByte('[')
			builder.WriteString(strconv.Itoa(segment.index))
			builder.WriteByte(']')
			continue
		}
		builder.WriteByte('.')
		builder.WriteString(segment.name)
	}
	return builder.String()
}

// mismatch reports a value that cannot be stored in its target.
//
// Takes target (reflect.Value) which is the value that could not be filled.
// Takes holds (string) which describes the value that did not fit.
//
// Returns error which wraps errItemTypeMismatch.
func (w *walker) mismatch(target reflect.Value, holds string) error {
	return fmt.Errorf("%w: %s holds %s, which cannot be stored in %s", errItemTypeMismatch, w.path(), holds, target.Type())
}

// mismatchValue reports a Go value that cannot be stored in its target.
//
// Takes target (reflect.Value) which is the value that could not be filled.
// Takes source (reflect.Value) which is the value that did not fit.
//
// Returns error which wraps errItemTypeMismatch.
func (w *walker) mismatchValue(target, source reflect.Value) error {
	return w.mismatch(target, source.Type().String())
}

// tooDeep reports a value nested more deeply than maxItemConversionDepth.
//
// Returns error which wraps errItemTooDeep.
func (w *walker) tooDeep() error {
	return fmt.Errorf("%w at %s: limit %d", errItemTooDeep, w.path(), maxItemConversionDepth)
}

// setTime stores a time in a time.Time target, without boxing it when the target is
// addressable.
//
// Takes target (reflect.Value) which is the settable time.
// Takes value (time.Time) which is the time to store.
func setTime(target reflect.Value, value time.Time) {
	if target.CanAddr() {
		if pointer, ok := reflect.TypeAssert[*time.Time](target.Addr()); ok {
			*pointer = value
			return
		}
	}
	target.Set(reflect.ValueOf(value))
}

// numberOf reads a number from an integer or floating-point value.
//
// Takes source (reflect.Value) which is the value to read.
//
// Returns number which holds the value.
// Returns bool which is false when source is not a number.
func numberOf(source reflect.Value) (number, bool) {
	switch {
	case source.CanInt():
		return number{signed: source.Int(), unsigned: 0, float: 0, kind: numberSigned}, true
	case source.CanUint():
		return number{signed: 0, unsigned: source.Uint(), float: 0, kind: numberUnsigned}, true
	case source.CanFloat():
		return number{signed: 0, unsigned: 0, float: source.Float(), kind: numberFloat}, true
	default:
		return number{}, false
	}
}

// setNumber stores a number in an integer or floating-point target.
//
// Integers take only whole numbers that fit, and unsigned integers take no negative
// numbers.
//
// Takes target (reflect.Value) which is the settable number to fill.
// Takes value (number) which is the number.
//
// Returns bool which is false when the number does not fit the target.
func setNumber(target reflect.Value, value number) bool {
	switch {
	case target.CanInt():
		whole, ok := value.int64()
		if !ok || target.OverflowInt(whole) {
			return false
		}
		target.SetInt(whole)
	case target.CanUint():
		whole, ok := value.uint64()
		if !ok || target.OverflowUint(whole) {
			return false
		}
		target.SetUint(whole)
	case target.CanFloat():
		target.SetFloat(value.float64())
	default:
		return false
	}
	return true
}

// int64 returns the number as a signed whole number.
//
// Returns int64 which is the number.
// Returns bool which is false when the number is not whole or does not fit.
func (n number) int64() (int64, bool) {
	switch n.kind {
	case numberSigned:
		return n.signed, true
	case numberUnsigned:
		if n.unsigned > math.MaxInt64 {
			return 0, false
		}
		return int64(n.unsigned), true
	default:
		if n.float != math.Trunc(n.float) || n.float < -float64IntLimit || n.float >= float64IntLimit {
			return 0, false
		}
		return int64(n.float), true
	}
}

// uint64 returns the number as an unsigned whole number.
//
// Returns uint64 which is the number.
// Returns bool which is false when the number is negative, not whole or does not fit.
func (n number) uint64() (uint64, bool) {
	switch n.kind {
	case numberSigned:
		if n.signed < 0 {
			return 0, false
		}
		return uint64(n.signed), true
	case numberUnsigned:
		return n.unsigned, true
	default:
		if n.float != math.Trunc(n.float) || n.float < 0 || n.float >= float64UintLimit {
			return 0, false
		}
		return uint64(n.float), true
	}
}

// float64 returns the number as a floating-point number.
//
// Returns float64 which is the number, rounded when an integer has no exact form.
func (n number) float64() float64 {
	switch n.kind {
	case numberSigned:
		return float64(n.signed)
	case numberUnsigned:
		return float64(n.unsigned)
	default:
		return n.float
	}
}

// fieldsOf returns the stored fields of a struct type, reading its tags once.
//
// Takes structType (reflect.Type) which is the struct type.
//
// Returns []structField which lists the exported fields not tagged "-".
func fieldsOf(structType reflect.Type) []structField {
	if cached, ok := structFieldCache.Load(structType); ok {
		if fields, valid := cached.([]structField); valid {
			return fields
		}
	}
	fields := make([]structField, 0, structType.NumField())
	for index := range structType.NumField() {
		field := structType.Field(index)
		name, _, stored := StoredField(&field)
		if !stored {
			continue
		}
		fields = append(fields, structField{name: name, lowered: strings.ToLower(name), index: index})
	}
	actual, _ := structFieldCache.LoadOrStore(structType, fields)
	if stored, valid := actual.([]structField); valid {
		return stored
	}
	return fields
}

// StoredField reads how a struct field is stored in metadata from its json tag.
//
// Takes field (*reflect.StructField) which is the field to read.
//
// Returns name (string) which is the json tag name, or the field name when the tag has
// none.
// Returns omitEmpty (bool) which is true when the tag asks for zero values to be left
// out.
// Returns stored (bool) which is false for unexported fields and fields tagged "-".
func StoredField(field *reflect.StructField) (name string, omitEmpty bool, stored bool) {
	if !field.IsExported() {
		return "", false, false
	}
	tag := field.Tag.Get(fieldTagName)
	if tag == tagSkip {
		return "", false, false
	}
	name, options, _ := strings.Cut(tag, ",")
	if name == "" {
		name = field.Name
	}
	for option := range strings.SplitSeq(options, ",") {
		if option == tagOptionOmitEmpty {
			omitEmpty = true
		}
	}
	return name, omitEmpty, true
}

// loweredKeys indexes the keys of a map by their lower-case form. When several keys share
// a lower-case form, the smallest key wins, so the choice does not depend on map order.
//
// Takes entries (map[string]any) which is the map to index.
//
// Returns map[string]string which maps each lower-case key to a key of entries.
func loweredKeys(entries map[string]any) map[string]string {
	lowered := make(map[string]string, len(entries))
	for key := range entries {
		lower := strings.ToLower(key)
		if existing, found := lowered[lower]; !found || key < existing {
			lowered[lower] = key
		}
	}
	return lowered
}

// foldedKeys finds a case-insensitive key match for each field.
//
// When several keys match, the lexicographically smallest key wins regardless of
// map iteration order.
//
// Takes entries (map[string]any) which is the map to search.
// Takes fields ([]structField) which lists the fields to match.
//
// Returns []string which holds the matching keys in field order, with an empty
// string for each unmatched field.
func foldedKeys(entries map[string]any, fields []structField) []string {
	matches := make([]string, len(fields))
	if len(fields)*len(entries) > foldScanLimit {
		lowered := loweredKeys(entries)
		for position, field := range fields {
			matches[position] = lowered[field.lowered]
		}
		return matches
	}
	for key := range entries {
		for position, field := range fields {
			if strings.EqualFold(key, field.name) && (matches[position] == "" || key < matches[position]) {
				matches[position] = key
			}
		}
	}
	return matches
}

// parseTime reads a time.Time, or an RFC 3339 or date-only string.
//
// Takes source (any) which is the value to read.
//
// Returns time.Time which is the parsed time.
// Returns bool which is false when source is neither a time nor a parsable string.
func parseTime(source any) (time.Time, bool) {
	switch value := source.(type) {
	case time.Time:
		return value, true
	case string:
		return parseTimeText(value)
	}
	return time.Time{}, false
}

// parseTimeText reads an RFC 3339 or date-only string.
//
// Takes text (string) which is the text to read.
//
// Returns time.Time which is the parsed time.
// Returns bool which is false when text is neither form.
func parseTimeText(text string) (time.Time, bool) {
	if parsed, err := time.Parse(time.RFC3339, text); err == nil {
		return parsed, true
	}
	if parsed, err := time.Parse(time.DateOnly, text); err == nil {
		return parsed, true
	}
	return time.Time{}, false
}
