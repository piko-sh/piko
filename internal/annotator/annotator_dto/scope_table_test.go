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

package annotator_dto

import (
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"regexp"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func testVirtualComponent(hashedName, importPath string) *VirtualComponent {
	return &VirtualComponent{
		HashedName: hashedName,
		Source: &ParsedComponent{
			ModuleImportPath: importPath,
		},
	}
}

func TestBuildScopeTable_DeterministicRegardlessOfInputOrder(t *testing.T) {
	t.Parallel()

	tokenPattern := regexp.MustCompile(`^s[0-9a-z]{4}$`)
	first := []*VirtualComponent{
		testVirtualComponent("pages_index_1111", "example.com/app/pages/index.pk"),
		testVirtualComponent("partials_card_2222", "example.com/app/partials/card.pk"),
		testVirtualComponent("partials_nav_3333", "example.com/app/partials/nav.pk"),
		nil,
		{HashedName: ""},
	}
	second := []*VirtualComponent{
		testVirtualComponent("partials_nav_3333", "example.com/app/partials/nav.pk"),
		testVirtualComponent("pages_index_1111", "example.com/app/pages/index.pk"),
		testVirtualComponent("partials_card_2222", "example.com/app/partials/card.pk"),
	}

	tableA := BuildScopeTable(first)
	tableB := BuildScopeTable(second)

	for _, hashedName := range []string{"pages_index_1111", "partials_card_2222", "partials_nav_3333"} {
		tokenA := tableA.TokenFor(hashedName)
		tokenB := tableB.TokenFor(hashedName)
		require.NotEmpty(t, tokenA)
		assert.Equal(t, tokenA, tokenB)
		assert.Regexp(t, tokenPattern, tokenA)

		resolved, ok := tableA.Resolve(tokenA)
		require.True(t, ok)
		assert.Equal(t, hashedName, resolved)
	}

	assert.Empty(t, tableA.TokenFor("unknown"))
	assert.Empty(t, (*ScopeTable)(nil).TokenFor("pages_index_1111"))
	_, found := tableA.Resolve("s0000_missing")
	assert.False(t, found)
	_, found = (*ScopeTable)(nil).Resolve("s0000")
	assert.False(t, found)
}

func TestBuildScopeTable_CollisionLinearProbeAnd6ByteWidening(t *testing.T) {
	t.Parallel()

	forcedHash := func(canonicalPath string) [sha256.Size]byte {
		var digest [sha256.Size]byte
		binary.BigEndian.PutUint64(digest[:8], 42)
		secondary := sha256.Sum256([]byte(canonicalPath))
		copy(digest[8:], secondary[:24])
		return digest
	}

	const totalComponents = 18
	components := make([]*VirtualComponent, 0, totalComponents)
	for index := range totalComponents {
		name := fmt.Sprintf("comp_%02d", index)
		path := fmt.Sprintf("example.com/app/partials/c%02d.pk", index)
		components = append(components, testVirtualComponent(name, path))
	}

	table := buildScopeTableWithHash(components, forcedHash)

	seenTokens := make(map[string]string, totalComponents)
	token5Pattern := regexp.MustCompile(`^s[0-9a-z]{4}$`)
	token6Pattern := regexp.MustCompile(`^s[0-9a-z]{5}$`)

	for index := range totalComponents {
		name := fmt.Sprintf("comp_%02d", index)
		token := table.TokenFor(name)
		require.NotEmpty(t, token)

		previousOwner, duplicate := seenTokens[token]
		require.False(t, duplicate, "token %s collided between %s and %s", token, previousOwner, name)
		seenTokens[token] = name

		resolved, ok := table.Resolve(token)
		require.True(t, ok)
		assert.Equal(t, name, resolved)

		if index < int(scopeTokenMaxLinearProbes) {
			assert.Regexp(t, token5Pattern, token)
			expected := formatScopeToken(42+uint64(index), scopeTokenWidth4)
			assert.Equal(t, expected, token, "component %d should linear probe slot %d", index, 42+index)
		} else {
			assert.Regexp(t, token6Pattern, token, "component %d should widen to a 6-byte token", index)
		}
	}
}

func TestScopeTable_ClosureFingerprint(t *testing.T) {
	t.Parallel()

	table := BuildScopeTable([]*VirtualComponent{
		testVirtualComponent("page_a", "example.com/app/pages/a.pk"),
		testVirtualComponent("partial_b", "example.com/app/partials/b.pk"),
		testVirtualComponent("partial_c", "example.com/app/partials/c.pk"),
	})

	fp1 := table.ClosureFingerprint([]string{"page_a", "partial_b"})
	fp2 := table.ClosureFingerprint([]string{"partial_b", "page_a", "page_a"})
	fp3 := table.ClosureFingerprint([]string{"page_a", "partial_c"})

	require.Len(t, fp1, 64)
	assert.Equal(t, fp1, fp2, "order and duplicates must not change the fingerprint")
	assert.NotEqual(t, fp1, fp3, "different closures must yield different fingerprints")

	shifted := &ScopeTable{
		hashedToToken: map[string]string{
			"page_a":    table.TokenFor("page_a"),
			"partial_b": "szzzz",
		},
		tokenToHashed: map[string]string{},
	}
	assert.NotEqual(t, fp1, shifted.ClosureFingerprint([]string{"page_a", "partial_b"}))
}

func TestVirtualComponent_EffectiveScopeID(t *testing.T) {
	t.Parallel()

	vc := &VirtualComponent{
		HashedName:   "partials_card_1234",
		ShortScopeID: "s4k9a",
	}

	assert.Equal(t, "s4k9a", vc.EffectiveScopeID(true))
	assert.Equal(t, "partials_card_1234", vc.EffectiveScopeID(false))

	withoutShort := &VirtualComponent{HashedName: "partials_card_1234"}
	assert.Equal(t, "partials_card_1234", withoutShort.EffectiveScopeID(true))

	var nilComponent *VirtualComponent
	assert.Empty(t, nilComponent.EffectiveScopeID(true))
	assert.Empty(t, nilComponent.EffectiveScopeID(false))
}
