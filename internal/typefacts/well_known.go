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

const (
	// MathsPackagePath is the import path of Piko's maths package.
	MathsPackagePath = "piko.sh/piko/wdk/maths"

	// mathsAlias is the alias the maths package is matched by when a resolved type carries
	// no canonical package path.
	mathsAlias = "maths"
)

// WellKnown names a type Piko gives dedicated treatment.
type WellKnown uint8

const (
	// WellKnownNone is any other type.
	WellKnownNone WellKnown = iota

	// WellKnownDecimal is maths.Decimal.
	WellKnownDecimal

	// WellKnownBigInt is maths.BigInt.
	WellKnownBigInt

	// WellKnownMoney is maths.Money.
	WellKnownMoney
)

var (
	// wellKnownByKey maps the identity key of each well-known type to its name.
	wellKnownByKey = map[TypeKey]WellKnown{
		{PackagePath: MathsPackagePath, Name: "Decimal"}: WellKnownDecimal,
		{PackagePath: MathsPackagePath, Name: "BigInt"}:  WellKnownBigInt,
		{PackagePath: MathsPackagePath, Name: "Money"}:   WellKnownMoney,
	}
)

// WellKnownOf recognises Piko's well-known maths types.
//
// A type with a canonical package path is matched by its identity key, so the maths
// package is recognised under any import alias. A type without one is matched by the
// maths alias, which is how synthetic annotations name it.
//
// Takes ref (TypeRef) which describes the type.
//
// Returns WellKnown which names the type, or WellKnownNone.
func WellKnownOf(ref TypeRef) WellKnown {
	name, alias, ok := namedTypeParts(ref.Expression)
	if !ok {
		return WellKnownNone
	}
	packagePath := ref.CanonicalPackagePath
	if packagePath == "" {
		if alias == "" {
			alias = ref.PackageAlias
		}
		if alias != mathsAlias {
			return WellKnownNone
		}
		packagePath = MathsPackagePath
	}
	return wellKnownByKey[TypeKey{PackagePath: packagePath, Name: name}]
}

// namedTypeParts splits a non-generic named type expression into its name and the alias
// that qualifies it.
//
// Takes expression (goast.Expr) which is the type expression.
//
// Returns name (string) which is the type name.
// Returns alias (string) which is the qualifying alias, empty for an unqualified name.
// Returns ok (bool) which is false for any other expression shape.
func namedTypeParts(expression goast.Expr) (name string, alias string, ok bool) {
	switch typed := expression.(type) {
	case *goast.Ident:
		return typed.Name, "", true
	case *goast.SelectorExpr:
		qualifier, isIdent := typed.X.(*goast.Ident)
		if !isIdent {
			return "", "", false
		}
		return typed.Sel.Name, qualifier.Name, true
	default:
		return "", "", false
	}
}
