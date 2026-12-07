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
	"maps"
	"math"
	"reflect"
	"slices"
	"strconv"
	"unicode/utf16"
	"unicode/utf8"

	"piko.sh/piko/internal/pagecontract/pagecontract_dto"
)

const (
	// actionJSONPayloadPrefix is the JSON object opener with the function field.
	actionJSONPayloadPrefix = `{"f":"`

	// actionJSONArgsPrefix is the JSON separator before the arguments array with its opening
	// bracket.
	actionJSONArgsPrefix = `","a":[`

	// actionJSONArgsPrefixNoOpen is the JSON separator before the arguments value.
	actionJSONArgsPrefixNoOpen = `","a":`

	// actionJSONPayloadSuffix closes the arguments array and the payload object.
	actionJSONPayloadSuffix = `]}`

	// actionJSONControlCharMax is the upper bound for JSON control characters that need
	// \uXXXX escaping (bytes 0x00 to 0x1F).
	actionJSONControlCharMax = 0x20

	// actionJSONNull is the JSON null literal.
	actionJSONNull = "null"

	// actionJSONEmptyArray is the JSON empty array literal.
	actionJSONEmptyArray = "[]"

	// actionJSONHexDigits is a lookup table for hex encoding.
	actionJSONHexDigits = "0123456789abcdef"

	// actionJSONNibbleBits is the number of bits in one hex digit.
	actionJSONNibbleBits = 4

	// actionJSONLowNibbleMask keeps the low four bits of a byte.
	actionJSONLowNibbleMask = 0x0f

	// actionJSONSecondNibbleShift brings the second hex digit of a UTF-16 code unit into the
	// low nibble.
	actionJSONSecondNibbleShift = 8

	// actionJSONHighNibbleShift brings the first hex digit of a UTF-16 code unit into the
	// low nibble.
	actionJSONHighNibbleShift = 12

	// MaxActionPayloadDepth is the deepest an object or array may sit in an action payload
	// value, counting the outermost one as 1.
	//
	// The encoder writes null in place of a deeper object or array, which also stops a value
	// that contains itself, and the build-time static event analysis treats a deeper literal
	// as not static.
	MaxActionPayloadDepth = 64
)

// EncodeActionPayloadJSON appends the ASCII-only JSON form of an action payload, as the
// client decodes it with atob, to the buffer.
//
// This is the single action payload encoder: the runtime encoders in generator_helpers
// and the midend's build-time static event encoder both call it, so static and runtime
// payloads are byte-identical. Nil arguments encode as null and empty arguments as [].
//
// Takes bufferPointer (*[]byte) which points to the buffer to append to.
// Takes payload (*pagecontract_dto.ActionPayload) which is the payload to encode.
func EncodeActionPayloadJSON(bufferPointer *[]byte, payload *pagecontract_dto.ActionPayload) {
	*bufferPointer = append(*bufferPointer, actionJSONPayloadPrefix...)
	EscapeActionJSONString(bufferPointer, payload.Function)
	*bufferPointer = append(*bufferPointer, actionJSONArgsPrefixNoOpen...)
	encodeActionArgsJSON(bufferPointer, payload.Args)
	*bufferPointer = append(*bufferPointer, '}')
}

// EncodeActionPayloadOpenJSON appends the start of an action payload, up to and including
// the opening bracket of its arguments array, for fixed-arity encoders that write each
// argument with EncodeActionArgumentJSON.
//
// Takes bufferPointer (*[]byte) which points to the buffer to append to.
// Takes function (string) which is the action function name.
func EncodeActionPayloadOpenJSON(bufferPointer *[]byte, function string) {
	*bufferPointer = append(*bufferPointer, actionJSONPayloadPrefix...)
	EscapeActionJSONString(bufferPointer, function)
	*bufferPointer = append(*bufferPointer, actionJSONArgsPrefix...)
}

// EncodeActionArgumentJSON appends one action argument, preceded by a comma unless it is
// the first in the array.
//
// Takes bufferPointer (*[]byte) which points to the buffer to append to.
// Takes argument (*pagecontract_dto.ActionArgument) which is the argument to encode.
// Takes first (bool) which is true for the first argument in the array.
func EncodeActionArgumentJSON(bufferPointer *[]byte, argument *pagecontract_dto.ActionArgument, first bool) {
	if !first {
		*bufferPointer = append(*bufferPointer, ',')
	}
	encodeActionArgumentJSON(bufferPointer, argument)
}

// EncodeActionPayloadCloseJSON appends the end of an action payload opened with
// EncodeActionPayloadOpenJSON.
//
// Takes bufferPointer (*[]byte) which points to the buffer to append to.
func EncodeActionPayloadCloseJSON(bufferPointer *[]byte) {
	*bufferPointer = append(*bufferPointer, actionJSONPayloadSuffix...)
}

// encodeActionArgsJSON encodes the Args slice as JSON.
//
// Takes bufferPointer (*[]byte) which points to the buffer to append the encoded output
// to.
// Takes arguments ([]pagecontract_dto.ActionArgument) which contains the arguments to
// encode.
func encodeActionArgsJSON(bufferPointer *[]byte, arguments []pagecontract_dto.ActionArgument) {
	if arguments == nil {
		*bufferPointer = append(*bufferPointer, actionJSONNull...)
		return
	}

	if len(arguments) == 0 {
		*bufferPointer = append(*bufferPointer, actionJSONEmptyArray...)
		return
	}

	*bufferPointer = append(*bufferPointer, '[')
	for i := range arguments {
		if i > 0 {
			*bufferPointer = append(*bufferPointer, ',')
		}
		encodeActionArgumentJSON(bufferPointer, &arguments[i])
	}
	*bufferPointer = append(*bufferPointer, ']')
}

// encodeActionArgumentJSON encodes a single ActionArgument as JSON.
//
// Takes bufferPointer (*[]byte) which points to the buffer to append to.
// Takes argument (*pagecontract_dto.ActionArgument) which is the argument to encode.
func encodeActionArgumentJSON(bufferPointer *[]byte, argument *pagecontract_dto.ActionArgument) {
	*bufferPointer = append(*bufferPointer, `{"t":"`...)
	EscapeActionJSONString(bufferPointer, argument.Type)
	*bufferPointer = append(*bufferPointer, '"')

	if argument.Value != nil {
		*bufferPointer = append(*bufferPointer, `,"v":`...)
		encodeActionValueJSON(bufferPointer, argument.Value, 0)
	}

	*bufferPointer = append(*bufferPointer, '}')
}

// encodeActionValueJSON encodes a value as JSON using type-specific fast paths.
//
// Takes bufferPointer (*[]byte) which points to the buffer to append the encoded value
// to.
// Takes v (any) which is the value to encode.
// Takes depth (int) which is the number of objects and arrays around v.
func encodeActionValueJSON(bufferPointer *[]byte, v any, depth int) {
	switch value := v.(type) {
	case string:
		encodeActionStringJSON(bufferPointer, value)
	case int:
		*bufferPointer = strconv.AppendInt(*bufferPointer, int64(value), decimalBase)
	case int8, int16, int32, int64:
		encodeActionSignedIntJSON(bufferPointer, value)
	case uint:
		*bufferPointer = strconv.AppendUint(*bufferPointer, uint64(value), decimalBase)
	case uint8, uint16, uint32, uint64:
		encodeActionUnsignedIntJSON(bufferPointer, value)
	case float32:
		appendActionFloatJSON(bufferPointer, float64(value), float32BitSize)
	case float64:
		appendActionFloatJSON(bufferPointer, value, float64BitSize)
	case bool:
		*bufferPointer = strconv.AppendBool(*bufferPointer, value)
	case nil:
		*bufferPointer = append(*bufferPointer, actionJSONNull...)
	case map[string]any:
		encodeActionMapJSON(bufferPointer, value, depth+1)
	case []byte:
		encodeActionStringJSON(bufferPointer, string(value))
	case []any:
		encodeActionSliceJSON(bufferPointer, value, depth+1)
	default:
		encodeActionReflectValueJSON(bufferPointer, value, depth)
	}
}

// encodeActionSignedIntJSON appends a signed integer value to the buffer.
//
// Takes bufferPointer (*[]byte) which points to the buffer to append to.
// Takes v (any) which is an int8, int16, int32, or int64 value.
func encodeActionSignedIntJSON(bufferPointer *[]byte, v any) {
	switch value := v.(type) {
	case int8:
		*bufferPointer = strconv.AppendInt(*bufferPointer, int64(value), decimalBase)
	case int16:
		*bufferPointer = strconv.AppendInt(*bufferPointer, int64(value), decimalBase)
	case int32:
		*bufferPointer = strconv.AppendInt(*bufferPointer, int64(value), decimalBase)
	case int64:
		*bufferPointer = strconv.AppendInt(*bufferPointer, value, decimalBase)
	}
}

// encodeActionUnsignedIntJSON appends an unsigned integer value to the buffer.
//
// Takes bufferPointer (*[]byte) which points to the buffer to append to.
// Takes v (any) which is a uint8, uint16, uint32, or uint64 value.
func encodeActionUnsignedIntJSON(bufferPointer *[]byte, v any) {
	switch value := v.(type) {
	case uint8:
		*bufferPointer = strconv.AppendUint(*bufferPointer, uint64(value), decimalBase)
	case uint16:
		*bufferPointer = strconv.AppendUint(*bufferPointer, uint64(value), decimalBase)
	case uint32:
		*bufferPointer = strconv.AppendUint(*bufferPointer, uint64(value), decimalBase)
	case uint64:
		*bufferPointer = strconv.AppendUint(*bufferPointer, value, decimalBase)
	}
}

// encodeActionReflectValueJSON handles encoding of non-primitive types using reflection
// for maps, slices, and arrays, falling back to string conversion for other types.
//
// Takes bufferPointer (*[]byte) which points to the buffer to append to.
// Takes value (any) which is the value to encode.
// Takes depth (int) which is the number of objects and arrays around value.
func encodeActionReflectValueJSON(bufferPointer *[]byte, value any, depth int) {
	rv := reflect.ValueOf(value)
	switch rv.Kind() {
	case reflect.Map:
		encodeActionReflectMapJSON(bufferPointer, rv, depth+1)
	case reflect.Slice, reflect.Array:
		encodeActionReflectSliceJSON(bufferPointer, rv, depth+1)
	default:
		encodeActionStringJSON(bufferPointer, actionValueText(value))
	}
}

// encodeActionStringJSON encodes a string value with quotes.
//
// Takes bufferPointer (*[]byte) which is the buffer to append the encoded string to.
// Takes s (string) which is the value to encode.
func encodeActionStringJSON(bufferPointer *[]byte, s string) {
	*bufferPointer = append(*bufferPointer, '"')
	EscapeActionJSONString(bufferPointer, s)
	*bufferPointer = append(*bufferPointer, '"')
}

// encodeActionMapJSON encodes map entries in sorted-key order.
//
// Takes bufferPointer (*[]byte) which is the buffer to append to.
// Takes m (map[string]any) which is the map to encode.
// Takes depth (int) which is the map's own depth; past MaxActionPayloadDepth the map is
// written as null.
func encodeActionMapJSON(bufferPointer *[]byte, m map[string]any, depth int) {
	if depth > MaxActionPayloadDepth {
		*bufferPointer = append(*bufferPointer, actionJSONNull...)
		return
	}
	*bufferPointer = append(*bufferPointer, '{')
	for i, k := range slices.Sorted(maps.Keys(m)) {
		if i > 0 {
			*bufferPointer = append(*bufferPointer, ',')
		}
		encodeActionStringJSON(bufferPointer, k)
		*bufferPointer = append(*bufferPointer, ':')
		encodeActionValueJSON(bufferPointer, m[k], depth)
	}
	*bufferPointer = append(*bufferPointer, '}')
}

// encodeActionSliceJSON encodes a []any as a JSON array, recursively encoding each
// element.
//
// Takes bufferPointer (*[]byte) which is the buffer to append to.
// Takes s ([]any) which is the slice to encode.
// Takes depth (int) which is the slice's own depth; past MaxActionPayloadDepth the slice
// is written as null.
func encodeActionSliceJSON(bufferPointer *[]byte, s []any, depth int) {
	if depth > MaxActionPayloadDepth {
		*bufferPointer = append(*bufferPointer, actionJSONNull...)
		return
	}
	*bufferPointer = append(*bufferPointer, '[')
	for i, v := range s {
		if i > 0 {
			*bufferPointer = append(*bufferPointer, ',')
		}
		encodeActionValueJSON(bufferPointer, v, depth)
	}
	*bufferPointer = append(*bufferPointer, ']')
}

// encodeActionReflectMapJSON encodes reflected map entries in sorted-key order.
//
// Takes bufferPointer (*[]byte) which is the buffer to append to.
// Takes rv (reflect.Value) which is the map value to encode.
// Takes depth (int) which is the map's own depth; past MaxActionPayloadDepth the map is
// written as null.
func encodeActionReflectMapJSON(bufferPointer *[]byte, rv reflect.Value, depth int) {
	if depth > MaxActionPayloadDepth {
		*bufferPointer = append(*bufferPointer, actionJSONNull...)
		return
	}
	*bufferPointer = append(*bufferPointer, '{')
	keys := rv.MapKeys()
	slices.SortFunc(keys, func(a, b reflect.Value) int {
		return cmp.Compare(a.String(), b.String())
	})
	for i, key := range keys {
		if i > 0 {
			*bufferPointer = append(*bufferPointer, ',')
		}
		encodeActionStringJSON(bufferPointer, key.String())
		*bufferPointer = append(*bufferPointer, ':')
		encodeActionValueJSON(bufferPointer, rv.MapIndex(key).Interface(), depth)
	}
	*bufferPointer = append(*bufferPointer, '}')
}

// encodeActionReflectSliceJSON encodes any slice or array as a JSON array using
// reflection. This is the slow path for slice types other than []any.
//
// Takes bufferPointer (*[]byte) which is the buffer to append to.
// Takes rv (reflect.Value) which is the slice/array value to encode.
// Takes depth (int) which is the slice's own depth; past MaxActionPayloadDepth the slice
// is written as null.
func encodeActionReflectSliceJSON(bufferPointer *[]byte, rv reflect.Value, depth int) {
	if depth > MaxActionPayloadDepth {
		*bufferPointer = append(*bufferPointer, actionJSONNull...)
		return
	}
	*bufferPointer = append(*bufferPointer, '[')
	for i := range rv.Len() {
		if i > 0 {
			*bufferPointer = append(*bufferPointer, ',')
		}
		encodeActionValueJSON(bufferPointer, rv.Index(i).Interface(), depth)
	}
	*bufferPointer = append(*bufferPointer, ']')
}

// actionValueText converts an unknown value to string.
//
// Takes v (any) which is the value to convert.
//
// Returns string which is the string representation of the value.
func actionValueText(v any) string {
	switch value := v.(type) {
	case string:
		return value
	case []byte:
		return string(value)
	default:
		return FormatValueText(v)
	}
}

// EscapeActionJSONString appends an ASCII-only JSON string for clients that decode
// payloads with atob.
//
// Non-ASCII runes use Unicode escapes, including UTF-16 surrogate pairs when needed. Each
// invalid UTF-8 byte becomes a replacement character.
//
// Takes bufferPointer (*[]byte) which points to the buffer to append escaped bytes to.
// Takes s (string) which is the string to escape.
func EscapeActionJSONString(bufferPointer *[]byte, s string) {
	for i := 0; i < len(s); {
		c := s[i]
		if c >= utf8.RuneSelf {
			r, size := utf8.DecodeRuneInString(s[i:])
			appendActionRuneEscape(bufferPointer, r)
			i += size
			continue
		}
		appendActionASCIIEscaped(bufferPointer, c)
		i++
	}
}

// appendActionASCIIEscaped appends one ASCII byte to the buffer, escaping it when JSON
// requires.
//
// Takes bufferPointer (*[]byte) which points to the buffer to append to.
// Takes c (byte) which is the ASCII byte to append.
func appendActionASCIIEscaped(bufferPointer *[]byte, c byte) {
	switch c {
	case '"':
		*bufferPointer = append(*bufferPointer, '\\', '"')
	case '\\':
		*bufferPointer = append(*bufferPointer, '\\', '\\')
	case '\n':
		*bufferPointer = append(*bufferPointer, '\\', 'n')
	case '\r':
		*bufferPointer = append(*bufferPointer, '\\', 'r')
	case '\t':
		*bufferPointer = append(*bufferPointer, '\\', 't')
	case '\b':
		*bufferPointer = append(*bufferPointer, '\\', 'b')
	case '\f':
		*bufferPointer = append(*bufferPointer, '\\', 'f')
	default:
		if c < actionJSONControlCharMax {
			appendActionUnicodeEscape(bufferPointer, rune(c))
		} else {
			*bufferPointer = append(*bufferPointer, c)
		}
	}
}

// appendActionRuneEscape appends a non-ASCII rune as one \uXXXX escape, or as a UTF-16
// surrogate pair of escapes when the rune lies outside the Basic Multilingual Plane.
// utf8.RuneError, which also stands for an invalid byte, is written as \ufffd.
//
// Takes bufferPointer (*[]byte) which points to the buffer to append to.
// Takes r (rune) which is the decoded rune to escape.
func appendActionRuneEscape(bufferPointer *[]byte, r rune) {
	if high, low := utf16.EncodeRune(r); high != utf8.RuneError {
		appendActionUnicodeEscape(bufferPointer, high)
		appendActionUnicodeEscape(bufferPointer, low)
		return
	}
	appendActionUnicodeEscape(bufferPointer, r)
}

// appendActionUnicodeEscape appends one UTF-16 code unit as a lower-case \uXXXX escape
// sequence.
//
// Takes bufferPointer (*[]byte) which points to the buffer to append to.
// Takes codeUnit (rune) which is the UTF-16 code unit to escape, at most 0xFFFF.
func appendActionUnicodeEscape(bufferPointer *[]byte, codeUnit rune) {
	*bufferPointer = append(*bufferPointer, '\\', 'u',
		actionJSONHexDigits[(codeUnit>>actionJSONHighNibbleShift)&actionJSONLowNibbleMask],
		actionJSONHexDigits[(codeUnit>>actionJSONSecondNibbleShift)&actionJSONLowNibbleMask],
		actionJSONHexDigits[(codeUnit>>actionJSONNibbleBits)&actionJSONLowNibbleMask],
		actionJSONHexDigits[codeUnit&actionJSONLowNibbleMask])
}

// appendActionFloatJSON appends a float as a JSON number, or null when it is NaN or
// infinite, since JSON has no literal for either and the client's decoder would reject
// the payload.
//
// Takes bufferPointer (*[]byte) which points to the buffer to append to.
// Takes value (float64) which is the number to encode.
// Takes bitSize (int) which is the precision the value was stored with.
func appendActionFloatJSON(bufferPointer *[]byte, value float64, bitSize int) {
	if math.IsNaN(value) || math.IsInf(value, 0) {
		*bufferPointer = append(*bufferPointer, actionJSONNull...)
		return
	}
	*bufferPointer = strconv.AppendFloat(*bufferPointer, value, 'g', -1, bitSize)
}
