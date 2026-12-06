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
	// rankNone is the rank of a type that takes no part in numeric promotion.
	rankNone = 0
)

var (
	// predeclaredRanks ranks bool below the supported integer and floating-point types for
	// numeric promotion.
	predeclaredRanks = map[string]int{
		NameBool:    1,
		NameInt8:    2,
		NameUint8:   2,
		NameByte:    2,
		NameInt16:   3,
		NameUint16:  3,
		NameInt32:   4,
		NameUint32:  4,
		NameRune:    4,
		NameInt:     5,
		NameUint:    5,
		nameUintptr: 5,
		NameInt64:   6,
		NameUint64:  6,
		NameFloat32: 9,
		NameFloat64: 10,
	}

	// wellKnownRanks ranks Decimal above BigInt and BigInt above the predeclared types.
	// Money takes no part in promotion.
	wellKnownRanks = map[WellKnown]int{
		WellKnownNone:    rankNone,
		WellKnownBigInt:  11,
		WellKnownDecimal: 12,
		WellKnownMoney:   rankNone,
	}
)

// rank returns the numeric promotion rank of a type.
//
// Well-known maths types have their own ranks. Other named types inherit the rank of
// their underlying predeclared type.
//
// Takes ref (TypeRef) which describes the type.
//
// Returns int which is the rank, or rankNone when promotion does not apply.
func rank(ref TypeRef) int {
	if wellKnown := WellKnownOf(ref); wellKnown != WellKnownNone {
		return wellKnownRanks[wellKnown]
	}
	if identifier, isIdent := ref.Expression.(*goast.Ident); isIdent {
		if _, predeclared := basicKinds[identifier.Name]; predeclared {
			return predeclaredRanks[identifier.Name]
		}
	}
	if _, predeclared := basicKinds[ref.Underlying]; predeclared {
		return predeclaredRanks[ref.Underlying]
	}
	return rankNone
}
