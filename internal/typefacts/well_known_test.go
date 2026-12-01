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
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestWellKnownOf(t *testing.T) {
	t.Parallel()

	aliasedIdent := TypeRef{Expression: goast.NewIdent("Money"), PackageAlias: "maths", CanonicalPackagePath: "", Underlying: ""}

	assert.Equal(t, WellKnownDecimal, WellKnownOf(named(t, "pm.Decimal", MathsPackagePath, "")))
	assert.Equal(t, WellKnownBigInt, WellKnownOf(ref(t, "maths.BigInt")))
	assert.Equal(t, WellKnownMoney, WellKnownOf(aliasedIdent))
	assert.Equal(t, WellKnownNone, WellKnownOf(named(t, "maths.Money", "example.com/maths", "")))
	assert.Equal(t, WellKnownNone, WellKnownOf(ref(t, "other.Money")))
	assert.Equal(t, WellKnownNone, WellKnownOf(ref(t, "[]maths.Money")))
	assert.Equal(t, WellKnownNone, WellKnownOf(named(t, "maths.Ratio", MathsPackagePath, "")))
}
