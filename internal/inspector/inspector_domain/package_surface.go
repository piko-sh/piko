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

package inspector_domain

import (
	"cmp"
	"reflect"
	"slices"
	"strconv"

	"github.com/cespare/xxhash/v2"

	"piko.sh/piko/internal/inspector/inspector_dto"
)

const (
	// surfaceFieldSeparator ends every value written to a surface digest, so adjacent values
	// cannot run together.
	surfaceFieldSeparator = "\x1f"
)

var (
	// positionFieldNames lists the encoded fields that record a declaration's source
	// position. They feed the layout digest and never the surface digest.
	positionFieldNames = map[string]bool{
		"DefinitionLine":   true,
		"DefinitionColumn": true,
	}
)

// PackageSurface records separate digests of exported declarations and their source
// positions. Function bodies are excluded.
type PackageSurface struct {
	// Surface hashes the encoded declarations, declaring files and imports, excluding source
	// positions.
	Surface string

	// Layout hashes source lines and columns in declaration order and identifies a layout
	// together with Surface.
	Layout string
}

// PackageSurfaceOf hashes the encoded package in stable key order and treats nil and
// empty collections alike.
//
// Takes pkg (*inspector_dto.Package) which is the encoded package. A nil package has the
// same digest as an empty one.
//
// Returns PackageSurface which holds the surface and layout digests.
func PackageSurfaceOf(pkg *inspector_dto.Package) PackageSurface {
	walker := &surfaceWalker{surface: xxhash.New(), layout: xxhash.New()}
	walker.value(reflect.ValueOf(pkg), false)
	return PackageSurface{
		Surface: strconv.FormatUint(walker.surface.Sum64(), 16),
		Layout:  strconv.FormatUint(walker.layout.Sum64(), 16),
	}
}

// surfaceWalker writes an encoded package's values to the surface and layout digests.
type surfaceWalker struct {
	// surface receives every value except source positions.
	surface *xxhash.Digest

	// layout receives source positions.
	layout *xxhash.Digest
}

// value writes one value and everything it reaches.
//
// Takes value (reflect.Value) which is the value to write.
// Takes positional (bool) which routes the value to the layout digest.
func (w *surfaceWalker) value(value reflect.Value, positional bool) {
	switch value.Kind() {
	case reflect.Pointer:
		w.pointer(value, positional)
	case reflect.Struct:
		w.structure(value)
	case reflect.Slice:
		w.sequence(value, positional)
	case reflect.Map:
		w.mapping(value, positional)
	case reflect.String:
		w.write(positional, strconv.Itoa(value.Len()), value.String())
	case reflect.Bool:
		w.write(positional, strconv.FormatBool(value.Bool()))
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		w.write(positional, strconv.FormatInt(value.Int(), 10))
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		w.write(positional, strconv.FormatUint(value.Uint(), 10))
	default:
		w.write(positional, "unsupported", value.Kind().String())
	}
}

// pointer writes a pointer's target, or a nil marker.
//
// Takes value (reflect.Value) which is the pointer.
// Takes positional (bool) which routes the value to the layout digest.
func (w *surfaceWalker) pointer(value reflect.Value, positional bool) {
	if value.IsNil() {
		w.write(positional, "nil")
		return
	}
	w.value(value.Elem(), positional)
}

// structure writes every field of a struct by name, routing position fields to the layout
// digest.
//
// Takes value (reflect.Value) which is the struct.
func (w *surfaceWalker) structure(value reflect.Value) {
	w.write(false, value.Type().Name())
	for field, fieldValue := range value.Fields() {
		positional := positionFieldNames[field.Name]
		w.write(positional, field.Name)
		w.value(fieldValue, positional)
	}
}

// sequence writes a slice's length and elements in order.
//
// Takes value (reflect.Value) which is the slice.
// Takes positional (bool) which routes the value to the layout digest.
func (w *surfaceWalker) sequence(value reflect.Value, positional bool) {
	w.write(positional, strconv.Itoa(value.Len()))
	for index := range value.Len() {
		w.value(value.Index(index), positional)
	}
}

// mapping writes a map's length and its entries in key order.
//
// Takes value (reflect.Value) which holds a map with string keys.
// Takes positional (bool) which routes the value to the layout digest.
func (w *surfaceWalker) mapping(value reflect.Value, positional bool) {
	keys := value.MapKeys()
	slices.SortFunc(keys, func(left, right reflect.Value) int {
		return cmp.Compare(left.String(), right.String())
	})
	w.write(positional, strconv.Itoa(len(keys)))
	for _, key := range keys {
		w.value(key, positional)
		w.value(value.MapIndex(key), positional)
	}
}

// write appends fields to the chosen digest, each followed by the separator.
//
// Takes positional (bool) which selects the layout digest instead of the surface one.
// Takes fields (...string) which are written in order.
func (w *surfaceWalker) write(positional bool, fields ...string) {
	target := w.surface
	if positional {
		target = w.layout
	}
	for _, field := range fields {
		_, _ = target.WriteString(field)
		_, _ = target.WriteString(surfaceFieldSeparator)
	}
}
