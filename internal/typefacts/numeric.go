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

// NumericFamily groups numeric types that mix in arithmetic.
type NumericFamily uint8

const (
	// FamilyNone marks a type that is not numeric.
	FamilyNone NumericFamily = iota

	// FamilyStandard is Go's integer and floating-point types.
	FamilyStandard

	// FamilyBigInt is Piko's arbitrary-precision integer.
	FamilyBigInt

	// FamilyDecimal is Piko's arbitrary-precision decimal.
	FamilyDecimal
)

// IsNumeric reports whether a type is a Go integer or floating-point type, directly or
// through its underlying type.
//
// Complex types, interfaces (any, error, comparable), nil, bool, string, the maths types
// and composite types are not numeric.
//
// Takes ref (TypeRef) which describes the type.
//
// Returns bool which is true for numeric types.
func IsNumeric(ref TypeRef) bool {
	switch kindOf(ref) {
	case KindSignedInteger, KindUnsignedInteger, KindFloat:
		return true
	default:
		return false
	}
}

// IsInteger reports whether a type is a Go integer type, directly or through its
// underlying type.
//
// Takes ref (TypeRef) which describes the type.
//
// Returns bool which is true for signed and unsigned integer types.
func IsInteger(ref TypeRef) bool {
	switch kindOf(ref) {
	case KindSignedInteger, KindUnsignedInteger:
		return true
	default:
		return false
	}
}

// FamilyOf returns the numeric family of a type.
//
// Takes ref (TypeRef) which describes the type.
//
// Returns NumericFamily which is FamilyDecimal or FamilyBigInt for the maths types,
// FamilyStandard for Go numeric types, and FamilyNone otherwise.
func FamilyOf(ref TypeRef) NumericFamily {
	switch kindOf(ref) {
	case KindDecimal:
		return FamilyDecimal
	case KindBigInt:
		return FamilyBigInt
	case KindSignedInteger, KindUnsignedInteger, KindFloat:
		return FamilyStandard
	default:
		return FamilyNone
	}
}
