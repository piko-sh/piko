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

package typefacts

// StringerKind classifies how a value of a predeclared type is formatted as text.
type StringerKind uint8

const (
	// StringerNone marks a type with no direct text conversion, such as a struct or a
	// complex number.
	StringerNone StringerKind = iota

	// StringerIdentity marks string, which is already text.
	StringerIdentity

	// StringerSignedInteger marks a signed integer formatted in base 10, rune excluded.
	StringerSignedInteger

	// StringerUnsignedInteger marks an unsigned integer formatted in base 10, including byte
	// and uintptr.
	StringerUnsignedInteger

	// StringerFloat32 marks float32, formatted with 32-bit precision.
	StringerFloat32

	// StringerFloat64 marks float64, formatted with 64-bit precision.
	StringerFloat64

	// StringerBool marks bool, formatted as true or false.
	StringerBool

	// StringerRune marks rune, formatted as the character it encodes.
	StringerRune
)

// IsPredeclared reports whether a name is a predeclared type, which never needs an
// import.
//
// Takes name (string) which is a type name such as int or error.
//
// Returns bool which is true for every name in the kind table, including any, error,
// comparable and nil.
func IsPredeclared(name string) bool {
	_, ok := basicKinds[name]
	return ok
}

// IsTypeExpressionKeyword reports whether a name is a pseudo type name, not a type.
//
// The annotator and the inspector write such names in place of a type, such as function
// for the type of a function value, and the untyped boolean constants appear among them.
// None of them is a predeclared type, and none needs an import or a package qualifier.
//
// Takes name (string) which is a name read from a type expression.
//
// Returns bool which is true for function, builtin_function, struct, map, slice, chan,
// func, true and false.
func IsTypeExpressionKeyword(name string) bool {
	switch name {
	case "function", "builtin_function", "struct", "map", "slice", "chan", "func", "true", "false":
		return true
	default:
		return false
	}
}

// IsComparablePrimitive reports whether a predeclared type compares with Go's native ==
// and !=.
//
// Go compares complex numbers directly.
//
// Takes name (string) which is a type name, typically the underlying type of a named
// type.
//
// Returns bool which is true for bool, string and every integer, floating-point and
// complex type.
func IsComparablePrimitive(name string) bool {
	switch BasicKind(name) {
	case KindBool, KindString, KindSignedInteger, KindUnsignedInteger, KindFloat, KindComplex:
		return true
	default:
		return false
	}
}

// IsCoerciblePrimitive reports whether a predeclared type converts to and from the other
// primitives with a direct native cast.
//
// Go does not convert between complex and real numbers.
//
// Takes name (string) which is a type name, typically the underlying type of a named
// type.
//
// Returns bool which is true for bool, string and every integer and floating-point type.
func IsCoerciblePrimitive(name string) bool {
	switch BasicKind(name) {
	case KindBool, KindString, KindSignedInteger, KindUnsignedInteger, KindFloat:
		return true
	default:
		return false
	}
}

// IsParsablePrimitive reports whether a predeclared type is one Piko parses from text,
// such as a query parameter or collection metadata, by its own name.
//
// The aliases byte and rune, uintptr and complex numbers are excluded.
//
// Takes name (string) which is a type name.
//
// Returns bool which is true for bool, string, int, int8 to int64, uint, uint8 to uint64,
// float32 and float64.
func IsParsablePrimitive(name string) bool {
	switch name {
	case NameByte, NameRune, nameUintptr:
		return false
	}
	return IsCoerciblePrimitive(name)
}

// IsMarkupFreePrimitive reports whether the text form of every value of a predeclared
// type is free of HTML-special characters, so it needs no escaping.
//
// Takes name (string) which is a type name.
//
// Returns bool which is true for bool and every integer, floating-point and complex type
// except rune, which formats as an arbitrary character.
func IsMarkupFreePrimitive(name string) bool {
	if name == NameRune {
		return false
	}
	switch BasicKind(name) {
	case KindBool, KindSignedInteger, KindUnsignedInteger, KindFloat, KindComplex:
		return true
	default:
		return false
	}
}

// StringerKindOf classifies how a value of a predeclared type is formatted as text.
//
// Takes name (string) which is a type name.
//
// Returns StringerKind which is the formatting class, or StringerNone when the name is
// not a predeclared type with a direct text conversion.
func StringerKindOf(name string) StringerKind {
	switch name {
	case NameRune:
		return StringerRune
	case NameFloat32:
		return StringerFloat32
	case NameFloat64:
		return StringerFloat64
	}
	switch BasicKind(name) {
	case KindString:
		return StringerIdentity
	case KindBool:
		return StringerBool
	case KindSignedInteger:
		return StringerSignedInteger
	case KindUnsignedInteger:
		return StringerUnsignedInteger
	default:
		return StringerNone
	}
}
