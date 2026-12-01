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
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestPromote(t *testing.T) {
	t.Parallel()

	assert.Equal(t, SideRight, Promote(ref(t, "int"), ref(t, "float64")))
	assert.Equal(t, SideLeft, Promote(ref(t, "int64"), ref(t, "int32")))
	assert.Equal(t, SideLeft, Promote(ref(t, "int"), ref(t, "uint")))
	assert.Equal(t, SideRight, Promote(ref(t, "bool"), ref(t, "int8")))
	assert.Equal(t, SideRight, Promote(ref(t, "float64"), ref(t, "maths.Decimal")))
	assert.Equal(t, SideLeft, Promote(named(t, "Cents", "example.com/shop", "int64"), ref(t, "int")))
}
