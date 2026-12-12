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

package midend_dto

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDisabledPasses_CanonicalOrderingAndLookup(t *testing.T) {
	t.Parallel()

	assert.Nil(t, NewDisabledPasses())
	assert.Nil(t, NewDisabledPasses("", ""))
	assert.True(t, DisabledPasses(nil).IsEmpty())
	assert.True(t, DisabledPasses{"", ""}.IsEmpty())
	assert.Nil(t, DisabledPasses(nil).Strings())
	assert.Nil(t, DisabledPasses{""}.Strings())

	disabled := NewDisabledPasses(
		PassHoistStaticSubtrees,
		PassElideHydrationKeys,
		PassHoistStaticSubtrees,
		"",
		PassFoldClassObjects,
	)

	require.Len(t, disabled, 3)
	assert.False(t, disabled.IsEmpty())
	assert.True(t, disabled.Has(PassElideHydrationKeys))
	assert.True(t, disabled.Has(PassFoldClassObjects))
	assert.True(t, disabled.Has(PassHoistStaticSubtrees))
	assert.False(t, disabled.Has(PassFoldStyleObjects))
	assert.False(t, disabled.Has(""))

	assert.Equal(t, []string{
		"elide-hydration-keys",
		"fold-class-objects",
		"hoist-static-subtrees",
	}, disabled.Strings())

	raw := DisabledPasses{PassShortenScopes, "", PassFoldStyleObjects, PassShortenScopes}
	assert.Equal(t, []string{"fold-style-objects", "shorten-scopes"}, raw.Strings())
}

func TestPolicy_DefaultsAndHelpers(t *testing.T) {
	t.Parallel()

	policy := DefaultPolicy()
	assert.Equal(t, AllKinds, policy.StaticHoisting)
	assert.Equal(t, NoKinds, policy.Prerendering)
	assert.Equal(t, AllKinds, policy.FoldClassObjects)
	assert.Equal(t, AllKinds, policy.FoldStyleObjects)
	assert.Equal(t, KindsOf(ComponentEmail, ComponentPDF), policy.ElideHydrationKeys)
	assert.Equal(t, TargetTree, policy.TargetFor(ComponentPage))
	assert.False(t, policy.IsPassDisabled(PassHoistStaticSubtrees))

	policy.Targets = policy.Targets.With(TargetHTML, KindsOf(ComponentPage, ComponentPartial))
	policy.DisabledPasses = NewDisabledPasses(PassHoistStaticSubtrees)

	assert.Equal(t, TargetHTML, policy.TargetFor(ComponentPage))
	assert.Equal(t, TargetHTML, policy.TargetFor(ComponentPartial))
	assert.Equal(t, TargetTree, policy.TargetFor(ComponentEmail))
	assert.True(t, policy.IsPassDisabled(PassHoistStaticSubtrees))
	assert.False(t, policy.IsPassDisabled(PassLowerStreamIR))
}

func TestAllPassIDs_UniqueAndNonEmpty(t *testing.T) {
	t.Parallel()

	passIDs := AllPassIDs()
	require.Len(t, passIDs, 18)

	seen := make(map[PassID]bool, len(passIDs))
	for _, id := range passIDs {
		assert.NotEmpty(t, id.String())
		assert.False(t, seen[id], "duplicate pass ID %s", id)
		seen[id] = true
	}

	passIDs[0] = "mutated"
	assert.Equal(t, PassNormalisePartialMetadata, AllPassIDs()[0], "AllPassIDs must return a fresh slice")
}

func TestSchemaVersion_IsSet(t *testing.T) {
	t.Parallel()

	assert.Equal(t, "midend-ir/1", SchemaVersion)
}
