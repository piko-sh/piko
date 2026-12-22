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

package persistence

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"sync"
	"unicode/utf8"

	"piko.sh/json"
	"piko.sh/safeconv"
)

// The binary value encoding stores the maps a task carries (its payload, result and
// rerun payload) without JSON's text round trip. Every value decodes to what
// json.Unmarshal into an any would give for json.Marshal of the original: numbers become
// float64, objects map[string]any and arrays []any. Values the encoding has no tag for,
// or would decode differently from JSON, are stored as embedded JSON instead.
const (
	// valueTagNull encodes JSON null: a nil value, nil map or nil slice.
	valueTagNull byte = iota

	// valueTagFalse encodes the boolean false.
	valueTagFalse

	// valueTagTrue encodes the boolean true.
	valueTagTrue

	// valueTagNumber encodes a finite number as the eight little-endian bytes of its
	// float64 bits.
	valueTagNumber

	// valueTagString encodes a valid UTF-8 string as a length-prefixed byte run.
	valueTagString

	// valueTagArray encodes a []any as an element count followed by the elements.
	valueTagArray

	// valueTagObject encodes a map[string]any as an entry count followed by key and value
	// pairs.
	valueTagObject

	// valueTagJSON encodes any other value as its length-prefixed JSON encoding.
	valueTagJSON
)

const (
	// maxBinaryValueDepth is the deepest nesting of objects and arrays the binary encoding
	// holds; deeper values are embedded as JSON, which applies its own depth limit.
	maxBinaryValueDepth = 64

	// float64Size is the number of bytes in an encoded number.
	float64Size = 8

	// minObjectEntrySize is the fewest bytes an object entry takes: an empty key's length
	// and a value's tag.
	minObjectEntrySize = 2

	// maxInternedLength is the longest string the decoder shares between tasks.
	maxInternedLength = 64

	// maxInternedStrings caps the strings the decoder shares, so unusual keys cannot grow
	// the table without bound.
	maxInternedStrings = 4096

	// boxedIntegerCount is how many small whole numbers decoding shares as ready-boxed
	// interface values.
	boxedIntegerCount = 256

	// sortedMemberStorage is how many map entries encoding sorts without allocating;
	// larger maps sort their entries in an allocated slice.
	sortedMemberStorage = 16

	// maxPreallocatedMembers caps the room decoding sets aside for an object or array
	// before reading its members; larger containers grow as their members are read, so a
	// count that the data does not back cannot cause a large allocation.
	maxPreallocatedMembers = 1024
)

var (
	// interned holds the map keys and executor names decoding shares between tasks.
	interned = internTable{mu: sync.RWMutex{}, strings: make(map[string]string)}

	// boxedIntegersOnce guards building boxedIntegerTable.
	boxedIntegersOnce sync.Once

	// boxedIntegerTable holds the whole numbers 0 to 255 as float64 interface values;
	// read it through boxedIntegers.
	boxedIntegerTable [boxedIntegerCount]any

	// errValueTag is returned when a binary value starts with an unknown tag.
	errValueTag = errors.New("decoding task value: unknown tag")

	// errValueDepth is returned when a binary value nests deeper than the encoder writes.
	errValueDepth = errors.New("decoding task value: nested too deeply")

	// errValueCount is returned when a binary object or array claims more members than its
	// remaining bytes could hold, counting the members every enclosing and earlier
	// container has already claimed.
	errValueCount = errors.New("decoding task value: member count exceeds the encoding")
)

// internTable shares short strings that recur across many tasks, such as map keys and
// executor names, so a large store holds one copy of each.
//
// The table keeps the first maxInternedStrings strings it sees and never removes any, so
// its memory is bounded (about 256 KiB). When payloads carry many distinct keys, such as
// user-chosen field names, they can fill it early; later strings are then copied rather
// than shared, which costs memory but is still correct. The unique package would let the
// garbage collector reclaim unused strings, but it must turn the bytes into a string on
// every call, while a hit here takes only a read lock and does not allocate. Decoding the
// task store at start-up is a hot path with a small set of keys, so this table is used.
type internTable struct {
	// strings maps each shared string to itself.
	strings map[string]string

	// mu guards strings.
	mu sync.RWMutex
}

// objectMember is one entry of a map being encoded.
type objectMember struct {
	// value is the entry's value.
	value any

	// key is the entry's key.
	key string
}

// intern returns the shared copy of raw, adding it while the table has room.
//
// Takes raw ([]byte) which holds the string's bytes.
//
// Returns string which equals raw.
//
// Safe for concurrent use. A hit takes only the read lock; the write lock is taken only
// to add a missing string while the table has room.
func (t *internTable) intern(raw []byte) string {
	if len(raw) == 0 {
		return ""
	}
	if len(raw) > maxInternedLength {
		return string(raw)
	}
	t.mu.RLock()
	shared, found := t.strings[string(raw)]
	full := len(t.strings) >= maxInternedStrings
	t.mu.RUnlock()
	if found {
		return shared
	}
	value := string(raw)
	if full {
		return value
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if shared, found := t.strings[value]; found {
		return shared
	}
	if len(t.strings) < maxInternedStrings {
		t.strings[value] = value
	}
	return value
}

// object reads a task map written by appendObject into target.
//
// Takes target (*map[string]any) which receives the map.
func (r *taskReader) object(target *map[string]any) {
	tag := r.byte()
	if r.err != nil {
		return
	}
	switch tag {
	case valueTagObject:
		*target = r.objectMembers(0)
	case valueTagJSON:
		r.unmarshalJSON(target)
	default:
		r.err = fmt.Errorf("%w %d for a task map", errValueTag, tag)
	}
}

// value reads one value in the binary value encoding.
//
// Takes depth (int) which is how many objects and arrays enclose the value.
//
// Returns any which is the value, or nil after an error.
func (r *taskReader) value(depth int) any {
	tag := r.byte()
	if r.err != nil {
		return nil
	}
	switch tag {
	case valueTagNull:
		return nil
	case valueTagFalse:
		return false
	case valueTagTrue:
		return true
	case valueTagNumber:
		return boxNumber(r.number())
	case valueTagString:
		return r.string()
	case valueTagArray:
		return r.arrayMembers(depth)
	case valueTagObject:
		return r.objectMembers(depth)
	case valueTagJSON:
		var decoded any
		r.unmarshalJSON(&decoded)
		return decoded
	default:
		r.err = fmt.Errorf("%w %d", errValueTag, tag)
		return nil
	}
}

// objectMembers reads an object's entry count and entries.
//
// Takes depth (int) which is how many objects and arrays enclose the object.
//
// Returns map[string]any which is the object, or nil after an error.
func (r *taskReader) objectMembers(depth int) map[string]any {
	count := r.memberCount(depth, minObjectEntrySize)
	if r.err != nil {
		return nil
	}
	object := make(map[string]any, min(count, maxPreallocatedMembers))
	for range count {
		key := r.internedString()
		member := r.value(depth + 1)
		if r.err != nil {
			return nil
		}
		object[key] = member
	}
	return object
}

// arrayMembers reads an array's element count and elements.
//
// Takes depth (int) which is how many objects and arrays enclose the array.
//
// Returns []any which is the array, or nil after an error.
func (r *taskReader) arrayMembers(depth int) []any {
	count := r.memberCount(depth, 1)
	if r.err != nil {
		return nil
	}
	array := make([]any, 0, min(count, maxPreallocatedMembers))
	for range count {
		member := r.value(depth + 1)
		if r.err != nil {
			return nil
		}
		array = append(array, member)
	}
	return array
}

// memberCount reads an object or array's member count, refusing counts the remaining
// bytes could not hold and nesting the encoder never writes.
//
// Each count is also taken from a budget shared by every container in the record, so
// nested containers that each claim nearly all the remaining bytes are refused.
//
// Takes depth (int) which is how many objects and arrays enclose the container.
// Takes minMemberSize (int) which is the fewest bytes one member takes.
//
// Returns int which is the count, or zero after an error.
func (r *taskReader) memberCount(depth, minMemberSize int) int {
	if depth >= maxBinaryValueDepth {
		r.err = errValueDepth
		return 0
	}
	count := r.uvarint()
	if r.err != nil {
		return 0
	}
	if count > safeconv.IntToUint64(len(r.data)/minMemberSize) ||
		count > safeconv.IntToUint64(r.claimable/minMemberSize) {
		r.err = errValueCount
		return 0
	}
	members := safeconv.Uint64ToInt(count)
	r.claimable -= members * minMemberSize
	return members
}

// internedString reads a length-prefixed string, sharing short strings between tasks.
//
// Returns string which is the value, or empty after an error.
func (r *taskReader) internedString() string {
	return interned.intern(r.bytes())
}

// number reads an encoded float64.
//
// Returns float64 which is the value, or zero after an error.
func (r *taskReader) number() float64 {
	if r.err != nil {
		return 0
	}
	if len(r.data) < float64Size {
		r.err = errTaskTruncated
		return 0
	}
	bits := binary.LittleEndian.Uint64(r.data)
	r.data = r.data[float64Size:]
	return math.Float64frombits(bits)
}

// byte reads one byte.
//
// Returns byte which is the value, or zero after an error.
func (r *taskReader) byte() byte {
	if r.err != nil {
		return 0
	}
	if len(r.data) == 0 {
		r.err = errTaskTruncated
		return 0
	}
	value := r.data[0]
	r.data = r.data[1:]
	return value
}

// unmarshalJSON reads length-prefixed embedded JSON into target.
//
// Takes target (any) which is a pointer receiving the decoded value.
func (r *taskReader) unmarshalJSON(target any) {
	encoded := r.bytes()
	if r.err != nil {
		return
	}
	if err := json.Unmarshal(encoded, target); err != nil {
		r.err = err
	}
}

// appendObject appends a task map in the binary value encoding.
//
// Takes buffer ([]byte) which is the encoding so far.
// Takes value (map[string]any) which is the map; it must not be nil.
//
// Returns []byte which is the extended encoding.
// Returns error when part of the map cannot be marshalled as JSON.
func appendObject(buffer []byte, value map[string]any) ([]byte, error) {
	return appendValue(buffer, value, 0)
}

// appendValue appends one value in the binary value encoding.
//
// Takes buffer ([]byte) which is the encoding so far.
// Takes value (any) which is the value.
// Takes depth (int) which is how many objects and arrays enclose the value.
//
// Returns []byte which is the extended encoding.
// Returns error when the value, or part of it, cannot be marshalled as JSON.
func appendValue(buffer []byte, value any, depth int) ([]byte, error) {
	switch typed := value.(type) {
	case nil:
		return append(buffer, valueTagNull), nil
	case bool:
		if typed {
			return append(buffer, valueTagTrue), nil
		}
		return append(buffer, valueTagFalse), nil
	case string:
		if !utf8.ValidString(typed) {
			return appendJSONValue(buffer, value)
		}
		buffer = append(buffer, valueTagString)
		return appendString(buffer, typed), nil
	case float64:
		return appendNumber(buffer, typed, value)
	case int:
		return appendNumber(buffer, float64(typed), value)
	case int64:
		return appendNumber(buffer, float64(typed), value)
	case int32:
		return appendNumber(buffer, float64(typed), value)
	case uint64:
		return appendNumber(buffer, float64(typed), value)
	case uint32:
		return appendNumber(buffer, float64(typed), value)
	case uint:
		return appendNumber(buffer, float64(typed), value)
	case map[string]any:
		return appendMapValue(buffer, typed, depth)
	case []any:
		return appendSliceValue(buffer, typed, depth)
	default:
		return appendJSONValue(buffer, value)
	}
}

// appendNumber appends a number, or embeds JSON for values JSON cannot represent so that
// encoding fails exactly as marshalling the map as JSON would.
//
// Takes buffer ([]byte) which is the encoding so far.
// Takes number (float64) which is the value as JSON would decode it.
// Takes original (any) which is the value as the caller supplied it.
//
// Returns []byte which is the extended encoding.
// Returns error when the value is not a finite number.
func appendNumber(buffer []byte, number float64, original any) ([]byte, error) {
	if math.IsNaN(number) || math.IsInf(number, 0) {
		return appendJSONValue(buffer, original)
	}
	buffer = append(buffer, valueTagNumber)
	return binary.LittleEndian.AppendUint64(buffer, math.Float64bits(number)), nil
}

// appendMapValue appends a map[string]any as an object, with its keys in sorted order so
// that equal maps always encode to equal bytes, as JSON encodes them.
//
// Takes buffer ([]byte) which is the encoding so far.
// Takes value (map[string]any) which is the map.
// Takes depth (int) which is how many objects and arrays enclose the map.
//
// Returns []byte which is the extended encoding.
// Returns error when part of the map cannot be marshalled as JSON.
func appendMapValue(buffer []byte, value map[string]any, depth int) ([]byte, error) {
	if value == nil {
		return append(buffer, valueTagNull), nil
	}
	if depth >= maxBinaryValueDepth || !validKeys(value) {
		return appendJSONValue(buffer, value)
	}
	buffer = append(buffer, valueTagObject)
	buffer = binary.AppendUvarint(buffer, uint64(len(value)))
	var memberStorage [sortedMemberStorage]objectMember
	members := memberStorage[:0]
	for key, member := range value {
		members = append(members, objectMember{key: key, value: member})
	}
	sortMembers(members)
	var err error
	for _, member := range members {
		buffer = appendString(buffer, member.key)
		if buffer, err = appendValue(buffer, member.value, depth+1); err != nil {
			return buffer, err
		}
	}
	return buffer, nil
}

// appendSliceValue appends a []any as an array.
//
// Takes buffer ([]byte) which is the encoding so far.
// Takes value ([]any) which is the slice.
// Takes depth (int) which is how many objects and arrays enclose the slice.
//
// Returns []byte which is the extended encoding.
// Returns error when an element cannot be marshalled as JSON.
func appendSliceValue(buffer []byte, value []any, depth int) ([]byte, error) {
	if value == nil {
		return append(buffer, valueTagNull), nil
	}
	if depth >= maxBinaryValueDepth {
		return appendJSONValue(buffer, value)
	}
	buffer = append(buffer, valueTagArray)
	buffer = binary.AppendUvarint(buffer, uint64(len(value)))
	var err error
	for _, member := range value {
		if buffer, err = appendValue(buffer, member, depth+1); err != nil {
			return buffer, err
		}
	}
	return buffer, nil
}

// appendJSONValue appends a value as embedded JSON.
//
// Takes buffer ([]byte) which is the encoding so far.
// Takes value (any) which is the value.
//
// Returns []byte which is the extended encoding.
// Returns error when the value cannot be marshalled as JSON.
func appendJSONValue(buffer []byte, value any) ([]byte, error) {
	encoded, err := json.Marshal(value)
	if err != nil {
		return buffer, err
	}
	buffer = append(buffer, valueTagJSON)
	return appendBytes(buffer, encoded), nil
}

// validKeys reports whether every key of a map is valid UTF-8, which JSON would keep
// unchanged.
//
// Takes value (map[string]any) which is the map.
//
// Returns bool which is true when no key needs JSON's replacement of invalid bytes.
func validKeys(value map[string]any) bool {
	for key := range value {
		if !utf8.ValidString(key) {
			return false
		}
	}
	return true
}

// boxedIntegers returns the whole numbers 0 to 255 as float64 interface values, which
// decoding shares instead of boxing each number. The table is built on first decode
// rather than at package initialisation, so a binary that never decodes a task value
// does not pay its 256 allocations at start-up.
//
// Returns *[boxedIntegerCount]any which must not be modified.
func boxedIntegers() *[boxedIntegerCount]any {
	boxedIntegersOnce.Do(func() {
		for i := range boxedIntegerTable {
			boxedIntegerTable[i] = float64(i)
		}
	})
	return &boxedIntegerTable
}

// boxNumber returns number as an interface value, sharing the boxes of small whole
// numbers.
//
// Takes number (float64) which is the value.
//
// Returns any which holds the float64.
func boxNumber(number float64) any {
	if number >= 0 && number < boxedIntegerCount && number == math.Trunc(number) && !math.Signbit(number) {
		return boxedIntegers()[int(number)]
	}
	return number
}

// sortMembers sorts map entries by key. Insertion sort suits the small maps tasks carry;
// larger maps use slices.SortFunc.
//
// Takes members ([]objectMember) which is sorted in place.
func sortMembers(members []objectMember) {
	if len(members) > sortedMemberStorage {
		slices.SortFunc(members, func(a, b objectMember) int { return strings.Compare(a.key, b.key) })
		return
	}
	for i := 1; i < len(members); i++ {
		for j := i; j > 0 && members[j].key < members[j-1].key; j-- {
			members[j], members[j-1] = members[j-1], members[j]
		}
	}
}
