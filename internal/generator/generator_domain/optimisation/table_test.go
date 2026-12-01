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

package optimisation

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPasses_TableIsWellFormed(t *testing.T) {
	t.Parallel()

	seen := map[string]PassName{}
	for name := range PassName(passCount) {
		row := passes[name]
		require.NotEmpty(t, row.name, "row %d has no name", name)
		require.NotNil(t, row.setting, "row %s has no setting", row.name)
		previous, duplicate := seen[row.name]
		assert.False(t, duplicate, "rows %d and %d share the name %s", previous, name, row.name)
		seen[row.name] = name
		for _, required := range row.requires {
			assert.Less(t, required, name, "%s requires %s, which is not an earlier row", row.name, passes[required].name)
		}
	}
}

var (
	emitterDecidedRows = map[PassName]bool{}
)

func TestPasses_EveryRowHasARewriteUnlessTheEmitterStillDecidesIt(t *testing.T) {
	t.Parallel()

	for name := range PassName(passCount) {
		assert.Equal(t, emitterDecidedRows[name], passes[name].rewrite == nil, "row %s", passes[name].name)
	}
}
