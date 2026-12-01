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

import (
	goast "go/ast"
)

// Kind classifies a Go type for type and numeric promotion checks.
type Kind uint8

const (
	// KindOther is any type the predicates have no special rule for, such as a struct.
	KindOther Kind = iota

	// KindBool is the bool type.
	KindBool

	// KindString is the string type.
	KindString

	// KindSignedInteger is a signed integer type, including rune.
	KindSignedInteger

	// KindUnsignedInteger is an unsigned integer type, including byte and uintptr.
	KindUnsignedInteger

	// KindFloat is float32 or float64.
	KindFloat

	// KindComplex is complex64 or complex128, which Piko does not treat as numeric.
	KindComplex

	// KindInterface is an interface type such as any, error, comparable or interface{}.
	KindInterface

	// KindNil is the type of the untyped nil literal.
	KindNil

	// KindBigInt is Piko's maths.BigInt.
	KindBigInt

	// KindDecimal is Piko's maths.Decimal.
	KindDecimal

	// KindMoney is Piko's maths.Money.
	KindMoney
)

// TypeRef describes one resolved type in the form the predicates read.
//
// Callers build it from their own resolved type representation. Every field except
// Expression may be empty.
type TypeRef struct {
	// Expression is the type expression, for example int, *T, []T or pkg.Name.
	Expression goast.Expr

	// PackageAlias is the local alias that qualifies the type in its source file.
	PackageAlias string

	// CanonicalPackagePath is the full import path of the package declaring the type.
	CanonicalPackagePath string

	// Underlying is the underlying type string of a named type, such as int64 for `type
	// Cents int64`, and empty when unknown or when the type is not named.
	Underlying string
}

var (
	// basicKinds maps predeclared type names to their kinds.
	basicKinds = map[string]Kind{
		NameBool:           KindBool,
		NameString:         KindString,
		NameInt:            KindSignedInteger,
		NameInt8:           KindSignedInteger,
		NameInt16:          KindSignedInteger,
		NameInt32:          KindSignedInteger,
		NameInt64:          KindSignedInteger,
		NameRune:           KindSignedInteger,
		NameUint:           KindUnsignedInteger,
		NameUint8:          KindUnsignedInteger,
		NameUint16:         KindUnsignedInteger,
		NameUint32:         KindUnsignedInteger,
		NameUint64:         KindUnsignedInteger,
		nameUintptr:        KindUnsignedInteger,
		NameByte:           KindUnsignedInteger,
		NameFloat32:        KindFloat,
		NameFloat64:        KindFloat,
		NameComplex64:      KindComplex,
		NameComplex128:     KindComplex,
		nameAny:            KindInterface,
		NameError:          KindInterface,
		nameComparable:     KindInterface,
		NameEmptyInterface: KindInterface,
		nameNil:            KindNil,
	}
)

// BasicKind returns the kind of a predeclared type name.
//
// Takes name (string) which is a type name such as int or error.
//
// Returns Kind which is the kind, or KindOther when name is not a predeclared type.
func BasicKind(name string) Kind {
	return basicKinds[name]
}

// kindOf classifies a resolved type.
//
// Well-known maths types, predeclared names and interface literals take precedence over
// the underlying type.
//
// Takes ref (TypeRef) which describes the type.
//
// Returns Kind which is the kind, or KindOther when no rule applies.
func kindOf(ref TypeRef) Kind {
	if ref.Expression == nil {
		return KindOther
	}
	switch WellKnownOf(ref) {
	case WellKnownDecimal:
		return KindDecimal
	case WellKnownBigInt:
		return KindBigInt
	case WellKnownMoney:
		return KindMoney
	case WellKnownNone:
	}
	switch expression := ref.Expression.(type) {
	case *goast.Ident:
		if kind, ok := basicKinds[expression.Name]; ok {
			return kind
		}
	case *goast.InterfaceType:
		return KindInterface
	}
	return basicKinds[ref.Underlying]
}
