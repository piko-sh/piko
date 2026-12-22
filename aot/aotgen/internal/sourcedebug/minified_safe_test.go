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

//go:build safe || (js && wasm)

package sourcedebug

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMinifyWithMap_RecordsThatTheSafeBuildCannotMap(t *testing.T) {
	ctx, store, _ := newTestStore(t)

	result, err := MinifyWithMap(ctx, []byte("let a = 1;"), minifyForMap)

	require.NoError(t, err)
	assert.Equal(t, "let a=1", string(result.Output))
	assert.ErrorContains(t, result.MapError, "default build")
	_, reason, err := Read(store, digest(result.Output))
	require.NoError(t, err)
	assert.Contains(t, reason, "default build")
}

func TestInputOffset_IsUnavailableInTheSafeBuild(t *testing.T) {
	input := []byte("x")

	assert.Equal(t, noOrigin, inputOffset(input, input))
}
