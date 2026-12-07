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

package ast_domain

import (
	"cmp"
	"fmt"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
)

const (
	// maxFormatDepth limits how deep FormatDereferenced follows nested values, so a pointer
	// cycle or a very deep value cannot recurse without end.
	maxFormatDepth = 32

	// formatDepthMarker is written in place of a value deeper than maxFormatDepth.
	formatDepthMarker = "..."

	// formatNil is how a nil pointer, map, slice or interface is written, as fmt does.
	formatNil = "<nil>"

	// formatScratchSize is the scratch buffer size for formatting primitive values.
	formatScratchSize = 32
)

var (
	// pointerFormatTypes caches, for each type, whether a pointer appears at or below its
	// top level, so the reflection walk runs once per type.
	pointerFormatTypes sync.Map
)

// IsNilPointer reports whether value holds a typed nil pointer.
//
// Takes value (any) which may be nil.
//
// Returns bool which is true when value's dynamic type is a pointer and its value is nil.
func IsNilPointer(value any) bool {
	reflected := reflect.ValueOf(value)
	return reflected.Kind() == reflect.Pointer && reflected.IsNil()
}

// TypeHasPointer checks for pointers and interfaces within the type traversal depth
// limit.
//
// An interface can hold a pointer even when its concrete type is unknown.
//
// Takes valueType (reflect.Type) which may be nil.
//
// Returns bool which reports whether the traversal found a pointer or interface.
func TypeHasPointer(valueType reflect.Type) bool {
	if valueType == nil {
		return false
	}
	if cached, found := pointerFormatTypes.Load(valueType); found {
		if hasPointer, isBool := cached.(bool); isBool {
			return hasPointer
		}
	}
	hasPointer := valueType.Kind() == reflect.Pointer || containsPointer(valueType, 0, map[reflect.Type]bool{})
	pointerFormatTypes.Store(valueType, hasPointer)
	return hasPointer
}

// FormatDereferenced formats pointers as & followed by the pointed-to value.
//
// Map entries are sorted by formatted key. Entries with identical formatted keys have no
// guaranteed order. Values beyond maxFormatDepth appear as three dots.
//
// Takes value (any) which is the value to format.
//
// Returns string which is the formatted value.
func FormatDereferenced(value any) string {
	var builder strings.Builder
	writeDereferenced(&builder, reflect.ValueOf(value), 0)
	return builder.String()
}

// containsPointer reports whether a pointer type is reachable from valueType or its
// elements and fields.
//
// Takes valueType (reflect.Type) which is the type to walk.
// Takes depth (int) which is the current nesting depth, capped at maxFormatDepth.
// Takes visiting (map[reflect.Type]bool) which holds the types on the current path, so a
// recursive type is walked once.
//
// Returns bool which is true when a pointer is reachable.
func containsPointer(valueType reflect.Type, depth int, visiting map[reflect.Type]bool) bool {
	if depth > maxFormatDepth || visiting[valueType] {
		return false
	}
	visiting[valueType] = true
	defer delete(visiting, valueType)
	switch valueType.Kind() {
	case reflect.Pointer, reflect.Interface:
		return true
	case reflect.Struct:
		for field := range valueType.Fields() {
			if field.Type.Kind() == reflect.Pointer || containsPointer(field.Type, depth+1, visiting) {
				return true
			}
		}
	case reflect.Slice, reflect.Array:
		elementType := valueType.Elem()
		return elementType.Kind() == reflect.Pointer || containsPointer(elementType, depth+1, visiting)
	case reflect.Map:
		keyType := valueType.Key()
		if keyType.Kind() == reflect.Pointer || containsPointer(keyType, depth+1, visiting) {
			return true
		}
		elementType := valueType.Elem()
		return elementType.Kind() == reflect.Pointer || containsPointer(elementType, depth+1, visiting)
	default:
	}
	return false
}

// writeDereferenced writes one value for FormatDereferenced.
//
// Takes builder (*strings.Builder) which receives the output.
// Takes value (reflect.Value) which is the value to write.
// Takes depth (int) which is the current nesting depth, capped at maxFormatDepth.
func writeDereferenced(builder *strings.Builder, value reflect.Value, depth int) {
	if depth > maxFormatDepth {
		builder.WriteString(formatDepthMarker)
		return
	}
	switch value.Kind() {
	case reflect.Invalid:
		builder.WriteString(formatNil)
	case reflect.String:
		builder.WriteString(value.String())
	case reflect.Bool:
		var scratch [formatScratchSize]byte
		_, _ = builder.Write(strconv.AppendBool(scratch[:0], value.Bool()))
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		var scratch [formatScratchSize]byte
		_, _ = builder.Write(strconv.AppendInt(scratch[:0], value.Int(), decimalBase))
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		var scratch [formatScratchSize]byte
		_, _ = builder.Write(strconv.AppendUint(scratch[:0], value.Uint(), decimalBase))
	case reflect.Float32:
		var scratch [formatScratchSize]byte
		_, _ = builder.Write(strconv.AppendFloat(scratch[:0], value.Float(), 'g', -1, float32BitSize))
	case reflect.Float64:
		var scratch [formatScratchSize]byte
		_, _ = builder.Write(strconv.AppendFloat(scratch[:0], value.Float(), 'g', -1, float64BitSize))
	case reflect.Pointer, reflect.Interface:
		writeIndirect(builder, value, depth)
	case reflect.Struct:
		writeStruct(builder, value, depth)
	case reflect.Slice, reflect.Array:
		writeList(builder, value, depth)
	case reflect.Map:
		writeMap(builder, value, depth)
	default:
		_, _ = fmt.Fprint(builder, value)
	}
}

// writeStruct writes a struct as {field field ...}, as fmt's %v does.
//
// Takes builder (*strings.Builder) which receives the output.
// Takes value (reflect.Value) which is the struct.
// Takes depth (int) which is the current nesting depth.
func writeStruct(builder *strings.Builder, value reflect.Value, depth int) {
	builder.WriteByte('{')
	for index := range value.NumField() {
		if index > 0 {
			builder.WriteByte(' ')
		}
		writeDereferenced(builder, value.Field(index), depth+1)
	}
	builder.WriteByte('}')
}

// writeList writes a slice or array as [element element ...], as fmt's %v does.
//
// Takes builder (*strings.Builder) which receives the output.
// Takes value (reflect.Value) which is the slice or array.
// Takes depth (int) which is the current nesting depth.
func writeList(builder *strings.Builder, value reflect.Value, depth int) {
	if value.Kind() == reflect.Slice && value.IsNil() {
		builder.WriteString("[]")
		return
	}
	builder.WriteByte('[')
	for index := range value.Len() {
		if index > 0 {
			builder.WriteByte(' ')
		}
		writeDereferenced(builder, value.Index(index), depth+1)
	}
	builder.WriteByte(']')
}

// writeIndirect writes a pointer or interface value: <nil> when it is nil, otherwise what
// it holds, with & before a pointed-to value.
//
// Takes builder (*strings.Builder) which receives the output.
// Takes value (reflect.Value) which is the pointer or interface.
// Takes depth (int) which is the current nesting depth.
func writeIndirect(builder *strings.Builder, value reflect.Value, depth int) {
	if value.IsNil() {
		builder.WriteString(formatNil)
		return
	}
	if value.Kind() == reflect.Pointer {
		builder.WriteByte('&')
	}
	writeDereferenced(builder, value.Elem(), depth+1)
}

// writeMap writes a map as map[key:value ...] with the entries sorted by their written
// key, so the order does not depend on Go's random map iteration.
//
// Takes builder (*strings.Builder) which receives the output.
// Takes value (reflect.Value) which is the map.
// Takes depth (int) which is the current nesting depth.
func writeMap(builder *strings.Builder, value reflect.Value, depth int) {
	if value.IsNil() {
		builder.WriteString("map[]")
		return
	}
	type entry struct {
		key   string
		value reflect.Value
	}
	entries := make([]entry, 0, value.Len())
	iterator := value.MapRange()
	for iterator.Next() {
		var keyBuilder strings.Builder
		writeDereferenced(&keyBuilder, iterator.Key(), depth+1)
		entries = append(entries, entry{key: keyBuilder.String(), value: iterator.Value()})
	}
	slices.SortFunc(entries, func(left, right entry) int { return cmp.Compare(left.key, right.key) })
	builder.WriteString("map[")
	for index, item := range entries {
		if index > 0 {
			builder.WriteByte(' ')
		}
		builder.WriteString(item.key)
		builder.WriteByte(':')
		writeDereferenced(builder, item.value, depth+1)
	}
	builder.WriteByte(']')
}
