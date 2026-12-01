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

package componentguard

import (
	"cmp"
	"encoding/binary"
	"go/token"
	"hash"
	"hash/fnv"
	"math"
	"reflect"
	"slices"
	"strconv"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/safeconv"
)

// visitKey identifies one pointer target by address and type, since a struct and its
// first field share an address.
type visitKey struct {
	// typ is the pointed-to type.
	typ reflect.Type

	// address is the pointer value.
	address uintptr
}

// fingerprinter accumulates a deterministic hash over a value graph.
type fingerprinter struct {
	// hasher receives every scalar and structural marker.
	hasher hash.Hash64

	// visited numbers each pointer target the first time it is reached, so shared and cyclic
	// references hash as back references.
	visited map[visitKey]int
}

// Fingerprint hashes the observable state reachable from a parsed component.
//
// It includes slice lengths and shared pointer targets. File sets contribute their base
// so position lookups do not change the hash. Synchronisation and atomic state are
// skipped.
//
// Takes component (*annotator_dto.ParsedComponent) which is the component to hash.
//
// Returns uint64 which is the fingerprint.
func Fingerprint(component *annotator_dto.ParsedComponent) uint64 {
	return fingerprintValue(reflect.ValueOf(component))
}

// FingerprintGraph returns a hash of every value reachable from any value, such as an
// annotated tree or a set of annotation results, with the same rules as Fingerprint.
//
// Takes root (any) which is the root of the graph.
//
// Returns uint64 which is the fingerprint.
func FingerprintGraph(root any) uint64 {
	return fingerprintValue(reflect.ValueOf(root))
}

// Parts fingerprints each top-level field of a component on its own, and each field of
// its script and template, so a change can be named.
//
// Takes component (*annotator_dto.ParsedComponent) which is the component to hash.
//
// Returns map[string]uint64 which maps a field path such as "Script.AST" to its
// fingerprint.
func Parts(component *annotator_dto.ParsedComponent) map[string]uint64 {
	parts := make(map[string]uint64)
	addFieldParts(parts, "", reflect.ValueOf(component).Elem())
	if component.Script != nil {
		addFieldParts(parts, "Script.", reflect.ValueOf(component.Script).Elem())
	}
	if component.Template != nil {
		addFieldParts(parts, "Template.", reflect.ValueOf(component.Template).Elem())
	}
	return parts
}

// addFieldParts fingerprints every field of a struct under a name prefix.
//
// Takes parts (map[string]uint64) which receives the fingerprints.
// Takes prefix (string) which prefixes each field name.
// Takes value (reflect.Value) which is the struct value.
func addFieldParts(parts map[string]uint64, prefix string, value reflect.Value) {
	structType := value.Type()
	for index := range structType.NumField() {
		parts[prefix+structType.Field(index).Name] = fingerprintValue(value.Field(index))
	}
}

// fingerprintValue hashes one value graph with a fresh visit table.
//
// Takes value (reflect.Value) which is the root of the graph.
//
// Returns uint64 which is the fingerprint.
func fingerprintValue(value reflect.Value) uint64 {
	walker := &fingerprinter{hasher: fnv.New64a(), visited: make(map[visitKey]int)}
	walker.walk(value)
	return walker.hasher.Sum64()
}

// writeString feeds a length-prefixed string to the hash.
//
// Takes text (string) which is the string to feed.
func (f *fingerprinter) writeString(text string) {
	f.writeUint(safeconv.IntToUint64(len(text)))
	_, _ = f.hasher.Write([]byte(text))
}

// writeUint feeds an unsigned integer to the hash.
//
// Takes number (uint64) which is the integer to feed.
func (f *fingerprinter) writeUint(number uint64) {
	var buffer [8]byte
	binary.LittleEndian.PutUint64(buffer[:], number)
	_, _ = f.hasher.Write(buffer[:])
}

// walk hashes a value and everything reachable from it.
//
// Takes value (reflect.Value) which is the value to hash.
func (f *fingerprinter) walk(value reflect.Value) {
	if !value.IsValid() {
		f.writeString("invalid")
		return
	}
	switch value.Kind() {
	case reflect.Pointer:
		f.walkPointer(value)
	case reflect.Interface:
		f.walkInterface(value)
	case reflect.Struct:
		f.walkStruct(value)
	case reflect.Slice, reflect.Array:
		f.walkSequence(value)
	case reflect.Map:
		f.walkMap(value)
	default:
		f.walkScalar(value)
	}
}

// walkPointer hashes a pointer target once and later visits as back references.
//
// Takes value (reflect.Value) which is a pointer value.
func (f *fingerprinter) walkPointer(value reflect.Value) {
	if value.IsNil() {
		f.writeString("nil")
		return
	}
	if fileSet, ok := fileSetOf(value); ok {
		f.writeString("fileset")
		f.writeUint(safeconv.IntToUint64(fileSet.Base()))
		return
	}
	key := visitKey{typ: value.Type().Elem(), address: value.Pointer()}
	if index, seen := f.visited[key]; seen {
		f.writeString("ref")
		f.writeUint(safeconv.IntToUint64(index))
		return
	}
	f.visited[key] = len(f.visited)
	f.writeString("ptr")
	f.walk(value.Elem())
}

// walkInterface hashes an interface's dynamic type and value.
//
// Takes value (reflect.Value) which is an interface value.
func (f *fingerprinter) walkInterface(value reflect.Value) {
	if value.IsNil() {
		f.writeString("nil")
		return
	}
	f.writeString(value.Elem().Type().String())
	f.walk(value.Elem())
}

// walkStruct hashes each field by name, skipping synchronisation values.
//
// Takes value (reflect.Value) which is a struct value.
func (f *fingerprinter) walkStruct(value reflect.Value) {
	structType := value.Type()
	if isSynchronisation(structType) {
		return
	}
	f.writeString(structType.String())
	for index := range structType.NumField() {
		f.writeString(structType.Field(index).Name)
		f.walk(value.Field(index))
	}
}

// walkSequence hashes a slice or array by length and elements.
//
// Takes value (reflect.Value) which is a slice or array value.
func (f *fingerprinter) walkSequence(value reflect.Value) {
	if value.Kind() == reflect.Slice && value.IsNil() {
		f.writeString("nil")
		return
	}
	f.writeUint(safeconv.IntToUint64(value.Len()))
	for index := range value.Len() {
		f.walk(value.Index(index))
	}
}

// walkMap hashes a map's entries in an order independent of iteration.
//
// Each entry is hashed on its own, and the sorted entry hashes are fed in turn, so the
// result depends only on the map's contents.
//
// Takes value (reflect.Value) which is a map value.
func (f *fingerprinter) walkMap(value reflect.Value) {
	if value.IsNil() {
		f.writeString("nil")
		return
	}
	entries := make([]uint64, 0, value.Len())
	iterator := value.MapRange()
	for iterator.Next() {
		entry := &fingerprinter{hasher: fnv.New64a(), visited: make(map[visitKey]int)}
		entry.walk(iterator.Key())
		entry.walk(iterator.Value())
		entries = append(entries, entry.hasher.Sum64())
	}
	slices.SortFunc(entries, cmp.Compare[uint64])
	f.writeUint(safeconv.IntToUint64(len(entries)))
	for _, entry := range entries {
		f.writeUint(entry)
	}
}

// walkScalar hashes a value without references.
//
// Takes value (reflect.Value) which is a scalar value.
func (f *fingerprinter) walkScalar(value reflect.Value) {
	switch value.Kind() {
	case reflect.Bool:
		f.writeString(strconv.FormatBool(value.Bool()))
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		f.writeUint(safeconv.Int64ToUint64Reinterpret(value.Int()))
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		f.writeUint(value.Uint())
	case reflect.Float32, reflect.Float64:
		f.writeUint(math.Float64bits(value.Float()))
	case reflect.Complex64, reflect.Complex128:
		f.writeUint(math.Float64bits(real(value.Complex())))
		f.writeUint(math.Float64bits(imag(value.Complex())))
	case reflect.String:
		f.writeString(value.String())
	case reflect.Func, reflect.Chan, reflect.UnsafePointer:
		f.writeString(strconv.FormatBool(value.IsNil()))
	default:
		f.writeString(value.Kind().String())
	}
}

// fileSetOf returns the file set a pointer refers to.
//
// Takes value (reflect.Value) which is a non-nil pointer value.
//
// Returns *token.FileSet which is the file set.
// Returns bool which is true when the pointer is a readable file set pointer.
func fileSetOf(value reflect.Value) (*token.FileSet, bool) {
	if value.Type() != reflect.TypeFor[*token.FileSet]() || !value.CanInterface() {
		return nil, false
	}
	return reflect.TypeAssert[*token.FileSet](value)
}

// isSynchronisation reports whether a struct type belongs to the sync packages.
//
// Takes structType (reflect.Type) which is the struct type.
//
// Returns bool which is true for sync and sync/atomic types.
func isSynchronisation(structType reflect.Type) bool {
	packagePath := structType.PkgPath()
	return packagePath == "sync" || packagePath == "sync/atomic"
}
