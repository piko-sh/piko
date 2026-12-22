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

package typescript

import (
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestTranspilePreservesNativeTypePositions(t *testing.T) {
	source, err := os.ReadFile("../testdata/point.ts")
	require.NoError(t, err)
	golden, err := os.ReadFile("../testdata/point.go.aot-types")
	require.NoError(t, err)
	for _, module := range []bool{false, true} {
		code, sidecar, err := Transpile("point.ts", string(source), module)
		require.NoError(t, err)
		require.True(t, strings.HasPrefix(code, "function scale("), code)
		require.Equal(t, string(golden), sidecar)
	}
}

func TestTranspileModuleRetainsImportsAndClassFieldSemantics(t *testing.T) {
	code, _, err := Transpile("example.module.ts", `import { unused } from "./dep.js"; export class Box { value: number = 1; }`, true)
	require.NoError(t, err)
	require.Contains(t, code, `from "./dep.js"`)
	require.Contains(t, code, "value = 1")
	require.NotContains(t, code, "this.value")
	_, _, err = Transpile("broken.ts", "function(", false)
	require.ErrorContains(t, err, "1:")
}
