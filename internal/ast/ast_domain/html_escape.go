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
	"fmt"
	"reflect"
	"slices"
	"strconv"
)

const (
	// float32BitSize is the bit size for float32 values passed to strconv.AppendFloat.
	float32BitSize = 32

	// htmlEscapeMask64 sets one bit for each ASCII byte that requires HTML escaping: the
	// double quote, ampersand, single quote, less-than and greater-than signs. All five
	// bytes are below 64, so one shift and mask tests a byte without a lookup table.
	htmlEscapeMask64 uint64 = (1 << '"') | (1 << '&') | (1 << '\'') | (1 << '<') | (1 << '>')

	// htmlEscapeASCIIBound is the upper bound for bitmask checks against htmlEscapeMask64.
	htmlEscapeASCIIBound = 64

	// htmlEscapeExtraGrowth reserves room for escaped entities when the first special byte
	// is seen, avoiding repeated slice reallocations.
	htmlEscapeExtraGrowth = 16
)

// mustStringer supplies text for rendering and hashing.
type mustStringer interface {
	// MustString formats the receiver as text.
	//
	// Returns string which holds the formatted text.
	MustString() string
}

// AppendHTMLEscaped appends HTML-escaped text to destination in a single pass.
//
// The escaped output matches quicktemplate's HTML escaper byte-for-byte, encoding '"',
// '&', "'", '<', and '>' as "&quot;", "&amp;", "&#39;", "&lt;", and "&gt;". It uses a
// 64-bit register bitmask with no lookup tables and no pointer data.
//
// Takes destination ([]byte) which receives the escaped bytes.
// Takes text (string) which is the raw text to escape.
//
// Returns []byte which is destination with the escaped bytes appended.
func AppendHTMLEscaped(destination []byte, text string) []byte {
	last := 0
	for index := range len(text) {
		char := text[index]
		if char >= htmlEscapeASCIIBound || (htmlEscapeMask64&(1<<char)) == 0 {
			continue
		}
		if last == 0 {
			destination = slices.Grow(destination, len(text)+htmlEscapeExtraGrowth)
		}
		destination = append(destination, text[last:index]...)
		destination = appendHTMLEntity(destination, char)
		last = index + 1
	}
	if last == 0 {
		return append(destination, text...)
	}
	return append(destination, text[last:]...)
}

// AppendHTMLEscapedBytes appends HTML-escaped data to destination in a single pass.
//
// Takes destination ([]byte) which receives the escaped bytes.
// Takes data ([]byte) which is the raw byte slice to escape.
//
// Returns []byte which is destination with the escaped bytes appended.
func AppendHTMLEscapedBytes(destination, data []byte) []byte {
	last := 0
	for index := range len(data) {
		char := data[index]
		if char >= htmlEscapeASCIIBound || (htmlEscapeMask64&(1<<char)) == 0 {
			continue
		}
		if last == 0 {
			destination = slices.Grow(destination, len(data)+htmlEscapeExtraGrowth)
		}
		destination = append(destination, data[last:index]...)
		destination = appendHTMLEntity(destination, char)
		last = index + 1
	}
	if last == 0 {
		return append(destination, data...)
	}
	return append(destination, data[last:]...)
}

// AppendValueEscaped appends the HTML-escaped representation of a Go value.
//
// The text is the one AppendValueText produces, so every render path that formats an
// arbitrary value shares one value-to-text owner. Strings and byte slices are escaped
// directly, primitives and pointers to them need no escaping, and every other value is
// formatted by FormatValueText and then escaped.
//
// Takes destination ([]byte) which receives the escaped bytes.
// Takes value (any) which supplies the value to format and escape.
//
// Returns []byte which contains the result, or destination when value is nil.
func AppendValueEscaped(destination []byte, value any) []byte {
	switch typed := value.(type) {
	case string:
		return AppendHTMLEscaped(destination, typed)
	case []byte:
		return AppendHTMLEscapedBytes(destination, typed)
	case *string:
		if typed == nil {
			return destination
		}
		return AppendHTMLEscaped(destination, *typed)
	}
	if result, handled := appendPrimitiveValueText(destination, value); handled {
		return result
	}
	return AppendHTMLEscaped(destination, FormatValueText(value))
}

// AppendValueText appends the unescaped text of a Go value.
//
// Nil values and nil pointers append nothing. Primitives use strconv, pointers to
// primitives are dereferenced, Piko maths types use MustString, fmt.Stringer values use
// String, values that hold pointers are formatted with their pointers dereferenced, and
// anything else uses fmt.Sprint.
//
// Takes destination ([]byte) which receives the text.
// Takes value (any) which supplies the value to format.
//
// Returns []byte which contains the result, or destination when value is nil.
func AppendValueText(destination []byte, value any) []byte {
	if result, handled := appendPrimitiveValueText(destination, value); handled {
		return result
	}
	return append(destination, FormatValueText(value)...)
}

// FormatValueText returns the unescaped text of a Go value, matching AppendValueText.
//
// Takes value (any) which supplies the value to format.
//
// Returns string which is the text, or empty for nil values and nil pointers.
func FormatValueText(value any) string {
	if value == nil {
		return ""
	}
	switch typed := value.(type) {
	case string:
		return typed
	case []byte:
		return string(typed)
	}
	if result, handled := appendPrimitiveValueText(nil, value); handled {
		return string(result)
	}
	if formatter, ok := value.(mustStringer); ok {
		if IsNilPointer(value) {
			return ""
		}
		return formatter.MustString()
	}
	if stringer, ok := value.(fmt.Stringer); ok {
		if IsNilPointer(value) {
			return ""
		}
		return stringer.String()
	}
	if IsNilPointer(value) {
		return ""
	}
	if TypeHasPointer(reflect.TypeOf(value)) {
		return FormatDereferenced(value)
	}
	return fmt.Sprint(value)
}

// appendPrimitiveValueText appends the unescaped text of nil, a string, a byte slice, a
// primitive or a pointer to one of these.
//
// Strings, byte slices and string pointers are appended as they are and may hold
// characters HTML treats as special, so a caller that escapes, such as
// AppendValueEscaped, handles them before calling this. The text of numbers and booleans
// never needs escaping.
//
// Takes destination ([]byte) which receives the text.
// Takes value (any) which is the value to inspect.
//
// Returns []byte which is destination with any formatted value appended.
// Returns bool which is true when value was nil, a string, a byte slice, a primitive or a
// pointer to a primitive.
func appendPrimitiveValueText(destination []byte, value any) ([]byte, bool) {
	switch typed := value.(type) {
	case nil:
		return destination, true
	case string:
		return append(destination, typed...), true
	case []byte:
		return append(destination, typed...), true
	case int:
		return AppendIntFast(destination, int64(typed)), true
	case int64:
		return AppendIntFast(destination, typed), true
	case int32:
		return AppendIntFast(destination, int64(typed)), true
	case int16:
		return AppendIntFast(destination, int64(typed)), true
	case int8:
		return AppendIntFast(destination, int64(typed)), true
	case uint:
		return AppendUintFast(destination, uint64(typed)), true
	case uint64:
		return AppendUintFast(destination, typed), true
	case uint32:
		return AppendUintFast(destination, uint64(typed)), true
	case uint16:
		return AppendUintFast(destination, uint64(typed)), true
	case uint8:
		return AppendUintFast(destination, uint64(typed)), true
	case bool:
		return strconv.AppendBool(destination, typed), true
	case float64:
		return strconv.AppendFloat(destination, typed, 'f', -1, float64BitSize), true
	case float32:
		return strconv.AppendFloat(destination, float64(typed), 'f', -1, float32BitSize), true
	default:
		return appendPrimitivePointerText(destination, value)
	}
}

// appendPrimitivePointerText handles pointers to Go primitive types. Nil pointers leave
// destination unchanged; non-nil pointers format their dereferenced value without leaking
// heap addresses.
//
// Takes destination ([]byte) which receives the text.
// Takes value (any) which is the value to inspect.
//
// Returns []byte which is destination with any formatted value appended.
// Returns bool which is true when value matched a primitive pointer type.
func appendPrimitivePointerText(destination []byte, value any) ([]byte, bool) {
	switch typed := value.(type) {
	case *string:
		if typed == nil {
			return destination, true
		}
		return append(destination, *typed...), true
	case *bool:
		if typed == nil {
			return destination, true
		}
		return strconv.AppendBool(destination, *typed), true
	case *float64:
		if typed == nil {
			return destination, true
		}
		return strconv.AppendFloat(destination, *typed, 'f', -1, float64BitSize), true
	case *float32:
		if typed == nil {
			return destination, true
		}
		return strconv.AppendFloat(destination, float64(*typed), 'f', -1, float32BitSize), true
	case *int:
		return appendSignedPtr(destination, typed), true
	case *int64:
		return appendSignedPtr(destination, typed), true
	case *int32:
		return appendSignedPtr(destination, typed), true
	case *int16:
		return appendSignedPtr(destination, typed), true
	case *int8:
		return appendSignedPtr(destination, typed), true
	case *uint:
		return appendUnsignedPtr(destination, typed), true
	case *uint64:
		return appendUnsignedPtr(destination, typed), true
	case *uint32:
		return appendUnsignedPtr(destination, typed), true
	case *uint16:
		return appendUnsignedPtr(destination, typed), true
	case *uint8:
		return appendUnsignedPtr(destination, typed), true
	default:
		return destination, false
	}
}

// appendSignedPtr appends the decimal representation of a pointed-to integer.
//
// Takes destination ([]byte) which holds the output prefix.
// Takes pointer (*T) which points to the integer to format.
//
// Returns []byte which contains the result, or destination when pointer is nil.
func appendSignedPtr[T int | int8 | int16 | int32 | int64](destination []byte, pointer *T) []byte {
	if pointer == nil {
		return destination
	}
	return AppendIntFast(destination, int64(*pointer))
}

// appendUnsignedPtr appends the decimal representation of a pointed-to integer.
//
// Takes destination ([]byte) which holds the output prefix.
// Takes pointer (*T) which points to the integer to format.
//
// Returns []byte which contains the result, or destination when pointer is nil.
func appendUnsignedPtr[T uint | uint8 | uint16 | uint32 | uint64](destination []byte, pointer *T) []byte {
	if pointer == nil {
		return destination
	}
	return AppendUintFast(destination, uint64(*pointer))
}

// appendHTMLEntity appends a byte, escaping HTML special characters.
//
// Takes destination ([]byte) which holds the output prefix.
// Takes char (byte) which supplies the character to append.
//
// Returns []byte which contains the prefix followed by the entity or literal byte.
func appendHTMLEntity(destination []byte, char byte) []byte {
	switch char {
	case '"':
		return append(destination, "&quot;"...)
	case '&':
		return append(destination, "&amp;"...)
	case '\'':
		return append(destination, "&#39;"...)
	case '<':
		return append(destination, "&lt;"...)
	case '>':
		return append(destination, "&gt;"...)
	default:
		return append(destination, char)
	}
}
