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

package pwkframetest

import (
	"reflect"
	"testing"

	"github.com/stretchr/testify/require"
)

// AssertEquivalent stops the test at the first mismatch under reflect.DeepEqual.
//
// Nil maps and slices differ from empty ones.
//
// Takes t (testing.TB) which reports the failure.
// Takes name (string) which names the fixture or case being compared.
// Takes want (T) which is the reference decode.
// Takes got (T) which is the candidate decode, usually from Periwinkle.
func AssertEquivalent[T any](t testing.TB, name string, want, got T) {
	t.Helper()
	if reflect.DeepEqual(want, got) {
		return
	}
	require.Equal(t, want, got, "%s: decodes differ", name)
	t.Fatalf("%s: nil and empty byte slices differ\nwant: %#v\ngot:  %#v", name, want, got)
}
