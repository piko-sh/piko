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
	"encoding/binary"
	"fmt"
	"math"
	"reflect"
	"sync"

	"piko.sh/piko/internal/mem"
	"piko.sh/safeconv"
)

const (
	// fnvOffsetBasis32 is the FNV-1a 32-bit offset basis (matches hash/fnv.New32a).
	fnvOffsetBasis32 uint32 = 2166136261

	// fnvPrime32 is the FNV-1a 32-bit prime (matches hash/fnv.New32a).
	fnvPrime32 uint32 = 16777619

	// fnvHexBufSize is the size of the hex output buffer (8 chars for 32-bit hash).
	fnvHexBufSize = 8

	// nibbleShift0 is the bit shift for the most significant nibble.
	nibbleShift0 = 28

	// nibbleShift1 is the bit shift for the second nibble of a 32-bit hash.
	nibbleShift1 = 24

	// nibbleShift2 is the bit shift for the third nibble in a 32-bit value.
	nibbleShift2 = 20

	// nibbleShift3 is the bit shift for the fourth nibble (bits 16-19).
	nibbleShift3 = 16

	// nibbleShift4 is the bit shift for the fifth nibble (bits 12-15).
	nibbleShift4 = 12

	// nibbleShift5 is the bit shift for the sixth nibble in a 32-bit value.
	nibbleShift5 = 8

	// nibbleShift6 is the bit shift for extracting the seventh nibble.
	nibbleShift6 = 4

	// nibbleMask is the bitmask to extract a single nibble (4 bits) from a value.
	nibbleMask = 0xf
)

var (
	// fnvHexBufPool reuses fixed-size byte buffers to reduce allocation pressure during FNV
	// hex encoding.
	fnvHexBufPool = sync.Pool{
		New: func() any {
			return new(make([]byte, fnvHexBufSize))
		},
	}

	// hexTable is a lookup table for fast hex encoding.
	hexTable = [16]byte{'0', '1', '2', '3', '4', '5', '6', '7', '8', '9', 'a', 'b', 'c', 'd', 'e', 'f'}
)

// FNVHexBuf wraps a pooled buffer for FNV hex output. Use Bytes to get the buffer
// contents, then call Release when done.
type FNVHexBuf struct {
	// ptr holds the pooled byte slice; nil when released.
	ptr *[]byte
}

// Bytes returns the underlying byte slice containing the hex-encoded hash.
//
// Returns []byte which is the hex-encoded hash data, or nil if uninitialised.
func (b *FNVHexBuf) Bytes() []byte {
	if b.ptr == nil {
		return nil
	}
	return *b.ptr
}

// Release returns the buffer to the pool. Safe to call more than once.
func (b *FNVHexBuf) Release() {
	if b.ptr != nil {
		fnvHexBufPool.Put(b.ptr)
		b.ptr = nil
	}
}

// fnv1a32Bytes computes the FNV-1a 32-bit hash of data.
//
// The result is the same as hash/fnv.New32a. FNV-32 produces 8 hex characters, a good
// balance between key length and collision resistance for p-key values. FNV-1a needs no
// state beyond the running value, so a plain loop is used rather than a pooled
// hash.Hash32: on pages with many keys the pool round trip and interface call cost more
// than the hash itself.
//
// Takes data ([]byte) which is the input to hash.
//
// Returns uint32 which is the FNV-1a hash of the input.
func fnv1a32Bytes(data []byte) uint32 {
	hash := fnvOffsetBasis32
	for _, octet := range data {
		hash ^= uint32(octet)
		hash *= fnvPrime32
	}
	return hash
}

// fnv1a32String computes the FNV-1a 32-bit hash of text without copying the string.
//
// Takes text (string) which is the input to hash.
//
// Returns uint32 which is the FNV-1a hash of the input.
func fnv1a32String(text string) uint32 {
	return fnv1a32Bytes(mem.Bytes(text))
}

// AppendFNVString hashes a string using FNV-1a 32-bit and appends the 8-character
// hex-encoded result to the buffer.
//
// This is used for p-key values where the string content is untrusted or could contain
// problematic characters (HTML special chars, very long strings, etc.).
//
// The FNV hash provides:
//   - Consistent 8-character output regardless of input length
//   - No HTML escaping needed (output is always hex: 0-9, a-f)
//   - Deterministic hashing for stable key identity
//
// Takes buffer ([]byte) which is the buffer to append the hex result to.
// Takes s (string) which is the string to hash.
//
// Returns []byte which is the buffer with the 8-character hex hash appended.
func AppendFNVString(buffer []byte, s string) []byte {
	return appendHex32(buffer, fnv1a32String(s))
}

// AppendFNVFloat64 hashes a float64 using its binary representation via FNV-1a 32-bit and
// appends the 8-character hex result to the buffer.
//
// Takes buffer ([]byte) which is the buffer to append the hash to.
// Takes f (float64) which is the value to hash.
//
// Returns []byte which is the buffer with the appended hex-encoded hash.
func AppendFNVFloat64(buffer []byte, f float64) []byte {
	return AppendFNVFloat(buffer, f)
}

// AppendFNVInt64 hashes a signed 64-bit integer via FNV-1a 32-bit and appends the
// 8-character hex result to the buffer.
//
// Takes buffer ([]byte) which is the buffer to append the hash to.
// Takes value (int64) which is the signed integer to hash.
//
// Returns []byte which is the buffer with the appended hex-encoded hash.
func AppendFNVInt64(buffer []byte, value int64) []byte {
	var scratch [8]byte
	binary.LittleEndian.PutUint64(scratch[:], safeconv.Int64ToUint64Reinterpret(value))
	return appendHex32(buffer, fnv1a32Bytes(scratch[:]))
}

// AppendFNVUint64 hashes an unsigned 64-bit integer via FNV-1a 32-bit and appends the
// 8-character hex result to the buffer.
//
// Takes buffer ([]byte) which is the buffer to append the hash to.
// Takes value (uint64) which is the unsigned integer to hash.
//
// Returns []byte which is the buffer with the appended hex-encoded hash.
func AppendFNVUint64(buffer []byte, value uint64) []byte {
	var scratch [8]byte
	binary.LittleEndian.PutUint64(scratch[:], value)
	return appendHex32(buffer, fnv1a32Bytes(scratch[:]))
}

// AppendFNVFloat hashes a float64 using its binary representation via FNV-1a 32-bit and
// appends the result to the buffer.
//
// This avoids confusion with key path delimiters (floats contain '.') and precision
// issues like 0.1 + 0.2 = 0.30000000000000004. The binary representation provides
// consistent hashing regardless of decimal representation, correct handling of NaN and
// Infinity, and no floating-point precision surprises in keys.
//
// Takes buffer ([]byte) which is the buffer to append the hash to.
// Takes f (float64) which is the value to hash.
//
// Returns []byte which is the buffer with the appended hex-encoded hash.
func AppendFNVFloat(buffer []byte, f float64) []byte {
	var scratch [8]byte
	binary.LittleEndian.PutUint64(scratch[:], math.Float64bits(f))
	return appendHex32(buffer, fnv1a32Bytes(scratch[:]))
}

// AppendFNVAny hashes an arbitrary value using its fmt.Stringer representation (or
// fmt.Sprint fallback) via FNV-1a 32-bit.
//
// This is the fallback for unknown types that cannot be optimised at generation time. The
// hash provides:
//   - Bounded output length (8 chars) for any input
//   - Safe for HTML attributes (hex-only output)
//
// When v is nil, returns buffer unchanged.
//
// Takes buffer ([]byte) which is the buffer to append the hash to.
// Takes v (any) which is the value to hash.
//
// Returns []byte which is the buffer with the 8-character hex hash appended.
func AppendFNVAny(buffer []byte, v any) []byte {
	if v == nil {
		return buffer
	}
	return appendHex32(buffer, fnv1a32Any(v))
}

// fnv1a32Any hashes the text of a non-nil value.
//
// MustString takes precedence over String. A nil pointer implementing either method
// hashes as <nil>.
//
// Takes value (any) which is the value to hash.
//
// Returns uint32 which is the FNV-1a hash of the value's string form.
func fnv1a32Any(value any) uint32 {
	switch typed := value.(type) {
	case mustStringer:
		if IsNilPointer(value) {
			return fnv1a32String(formatNil)
		}
		return fnv1a32String(typed.MustString())
	case fmt.Stringer:
		if IsNilPointer(value) {
			return fnv1a32String(formatNil)
		}
		return fnv1a32String(typed.String())
	case string:
		return fnv1a32String(typed)
	default:
		if TypeHasPointer(reflect.TypeOf(value)) {
			return fnv1a32String(FormatDereferenced(value))
		}
		return fnv1a32String(fmt.Sprint(value))
	}
}

// GetFNVStringBuf computes the FNV-1a hash of a string and returns a pooled buffer with
// the 8-character hex result.
//
// The caller MUST call Release() on the returned buffer when done.
//
// Takes s (string) which is the input to hash.
//
// Returns FNVHexBuf which holds a pooled buffer with the hex-encoded hash.
func GetFNVStringBuf(s string) FNVHexBuf {
	return newFNVHexBuf(fnv1a32String(s))
}

// newFNVHexBuf wraps a pooled 8-byte buffer around the hex encoding of sum.
//
// Takes sum (uint32) which is the hash value to encode.
//
// Returns FNVHexBuf which holds a pooled buffer with the hex-encoded hash.
func newFNVHexBuf(sum uint32) FNVHexBuf {
	bufferPointer, ok := fnvHexBufPool.Get().(*[]byte)
	if !ok || bufferPointer == nil || len(*bufferPointer) < fnvHexBufSize {
		bufferPointer = new(make([]byte, fnvHexBufSize))
	}
	writeHex32ToBuf(*bufferPointer, sum)
	return FNVHexBuf{ptr: bufferPointer}
}

// GetFNVFloatBuf computes the FNV-1a hash of a float64 and returns a pooled buffer
// containing the 8-character hex result.
//
// The caller MUST call Release() on the returned buffer when done.
//
// Takes f (float64) which is the value to hash.
//
// Returns FNVHexBuf which wraps a pooled buffer containing the hex-encoded hash.
func GetFNVFloatBuf(f float64) FNVHexBuf {
	var scratch [8]byte
	binary.LittleEndian.PutUint64(scratch[:], math.Float64bits(f))
	return newFNVHexBuf(fnv1a32Bytes(scratch[:]))
}

// GetFNVAnyBuf computes the FNV-1a hash of any value and returns a pooled buffer
// containing the 8-character hex result.
//
// The caller MUST call Release() on the returned buffer when done. When v is nil, returns
// an empty FNVHexBuf (Bytes() returns nil, Release() is a no-op).
//
// Takes v (any) which is the value to hash.
//
// Returns FNVHexBuf which wraps a pooled buffer containing the hex-encoded hash.
func GetFNVAnyBuf(v any) FNVHexBuf {
	if v == nil {
		return FNVHexBuf{}
	}
	return newFNVHexBuf(fnv1a32Any(v))
}

// appendHex32 appends an 8-character hex string of a uint32 to a buffer. Uses a lookup
// table for fast encoding without memory allocation.
//
// Takes buffer ([]byte) which is the buffer to append to.
// Takes sum (uint32) which is the value to encode as hex.
//
// Returns []byte which is the buffer with the hex characters added.
func appendHex32(buffer []byte, sum uint32) []byte {
	return append(buffer,
		hexTable[(sum>>nibbleShift0)&nibbleMask],
		hexTable[(sum>>nibbleShift1)&nibbleMask],
		hexTable[(sum>>nibbleShift2)&nibbleMask],
		hexTable[(sum>>nibbleShift3)&nibbleMask],
		hexTable[(sum>>nibbleShift4)&nibbleMask],
		hexTable[(sum>>nibbleShift5)&nibbleMask],
		hexTable[(sum>>nibbleShift6)&nibbleMask],
		hexTable[sum&nibbleMask],
	)
}

// writeHex32ToBuf writes a uint32 value as an 8-character hex string into a buffer.
//
// The buffer must be at least 8 bytes long; a shorter buffer is left unchanged. The
// append reuses the buffer's own storage, so nothing is allocated.
//
// Takes buffer ([]byte) which is the target buffer to write into.
// Takes sum (uint32) which is the value to convert to hex.
func writeHex32ToBuf(buffer []byte, sum uint32) {
	if len(buffer) < fnvHexBufSize {
		return
	}
	_ = appendHex32(buffer[:0], sum)
}
