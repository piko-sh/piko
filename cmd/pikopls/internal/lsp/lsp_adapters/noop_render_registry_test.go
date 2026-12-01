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

package lsp_adapters

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNoopRenderRegistry(t *testing.T) {
	registry := NewNoopRenderRegistry()
	ctx := t.Context()

	_, err := registry.GetComponentMetadata(ctx, "card")
	require.ErrorIs(t, err, ErrNoopRegistry, "the editor renders nothing, so no component has metadata")
	_, err = registry.GetAssetRawSVG(ctx, "icon.svg")
	require.ErrorIs(t, err, ErrNoopRegistry)
	_, err = registry.BulkGetAssetRawSVG(ctx, []string{"a.svg"})
	require.ErrorIs(t, err, ErrNoopRegistry)
	_, err = registry.BulkGetComponentMetadata(ctx, []string{"card"})
	require.ErrorIs(t, err, ErrNoopRegistry)

	assert.Zero(t, registry.GetStats())
	assert.Empty(t, registry.GetArtefactServePath(ctx, "artefact"))
	registry.ClearComponentCache(ctx, "card")
	registry.ClearSvgCache(ctx, "icon.svg")

	_, err = registry.UpsertArtefact(ctx, "artefact", "source", strings.NewReader("x"), "store", nil)
	require.ErrorIs(t, err, ErrNoopRegistry, "the editor stores no artefacts")
}
