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

package clientscript

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/piko/internal/sfcparser"
)

func TestRegistry_PassesTypeScriptThroughAndReportsAMissingCompiler(t *testing.T) {
	registry := NewRegistry()
	result, err := registry.Compile(t.Context(), &Request{Attributes: map[string]string{"lang": "ts"}, Content: "const a = 1"})
	require.NoError(t, err)
	assert.Equal(t, "const a = 1", result.Script)

	result, err = registry.Compile(t.Context(), &Request{Attributes: map[string]string{"lang": "gs"}, ContentLocation: sfcparser.Location{Line: 4, Column: 19}})
	require.NoError(t, err)
	require.True(t, result.HasErrors())
	assert.Equal(t, 4, result.Diagnostics[0].Line)
	assert.Equal(t, "clientscript.unavailable", result.Diagnostics[0].Code)

	registry.Register("GS", CompilerFunc(func(context.Context, *Request) (*Result, error) { return &Result{Script: "lowered"}, nil }))
	result, err = registry.Compile(t.Context(), &Request{Attributes: map[string]string{"lang": "gs"}})
	require.NoError(t, err)
	assert.Equal(t, "lowered", result.Script)
	assert.Equal(t, []string{"gs", "js", "ts"}, registry.Langs())

	registry.Unregister("ts")
	registry.Unregister("gs")
	assert.Equal(t, []string{"js", "ts"}, registry.Langs())
}

func TestContentOffsetAndPosition(t *testing.T) {
	host := "<template></template>\n<script lang=\"gs\">\npackage x\n</script>\n"
	offset := ContentOffset(host, "\npackage x\n", sfcparser.Location{Line: 2, Column: 19})
	require.Equal(t, len("<template></template>\n<script lang=\"gs\">"), offset)
	line, column := Position(host, offset+1)
	assert.Equal(t, 3, line)
	assert.Equal(t, 1, column)
	assert.Equal(t, -1, ContentOffset(host, "absent", sfcparser.Location{}))
}
