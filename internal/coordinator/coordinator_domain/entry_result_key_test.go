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

package coordinator_domain

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/annotator/annotator_dto"
)

func entryKeyTestModule() *annotator_dto.VirtualModule {
	component := func(hashedName, path string, imports map[string]string) *annotator_dto.VirtualComponent {
		return &annotator_dto.VirtualComponent{
			HashedName:      hashedName,
			Source:          &annotator_dto.ParsedComponent{SourcePath: path},
			PikoAliasToHash: imports,
		}
	}
	return &annotator_dto.VirtualModule{ComponentsByHash: map[string]*annotator_dto.VirtualComponent{
		"page_a":    component("page_a", "/project/pages/a.pk", map[string]string{"card": "partial_c"}),
		"page_b":    component("page_b", "/project/pages/b.pk", nil),
		"partial_c": component("partial_c", "/project/partials/c.pk", map[string]string{"icon": "partial_i"}),
		"partial_i": component("partial_i", "/project/partials/i.pk", nil),
	}}
}

func entryKeyTestContents() map[string][]byte {
	return map[string][]byte{
		"/project/pages/a.pk":    []byte("a"),
		"/project/pages/b.pk":    []byte("b"),
		"/project/partials/c.pk": []byte("c"),
		"/project/partials/i.pk": []byte("i"),
	}
}

func TestEntryClosure_FollowsImportsTransitively(t *testing.T) {
	t.Parallel()

	module := entryKeyTestModule()

	assert.Equal(t, []string{"page_a", "partial_c", "partial_i"}, entryClosure(module, "page_a"))
	assert.Equal(t, []string{"page_b"}, entryClosure(module, "page_b"))
}

func TestEntryClosure_ToleratesImportCycles(t *testing.T) {
	t.Parallel()

	module := entryKeyTestModule()
	module.ComponentsByHash["partial_i"].PikoAliasToHash = map[string]string{"back": "partial_c"}

	assert.Equal(t, []string{"partial_c", "partial_i"}, entryClosure(module, "partial_i"))
}

func TestEntryResultKeys_ChangeOnlyForComponentsWhoseClosureChanged(t *testing.T) {
	t.Parallel()

	module := entryKeyTestModule()
	contents := entryKeyTestContents()
	before := entryResultKeys(module, "tier1", "request", contents)
	require.Len(t, before, 4)

	contents["/project/partials/i.pk"] = []byte("edited")
	after := entryResultKeys(module, "tier1", "request", contents)

	assert.NotEqual(t, before["page_a"], after["page_a"])
	assert.NotEqual(t, before["partial_c"], after["partial_c"])
	assert.NotEqual(t, before["partial_i"], after["partial_i"])
	assert.Equal(t, before["page_b"], after["page_b"])
}

func TestEntryResultKeys_DependOnTheTierOneKeyAndRequest(t *testing.T) {
	t.Parallel()

	module := entryKeyTestModule()
	contents := entryKeyTestContents()
	base := entryResultKeys(module, "tier1", "request", contents)

	assert.NotEqual(t, base["page_b"], entryResultKeys(module, "tier1-other", "request", contents)["page_b"])
	assert.NotEqual(t, base["page_b"], entryResultKeys(module, "tier1", "request-other", contents)["page_b"])
	assert.Nil(t, entryResultKeys(module, "", "request", contents))
	assert.Nil(t, entryResultKeys(nil, "tier1", "request", contents))
}

func TestEntryResultKeys_OmitComponentsWithUnknownClosureSources(t *testing.T) {
	t.Parallel()

	contents := entryKeyTestContents()
	delete(contents, "/project/partials/i.pk")

	keys := entryResultKeys(entryKeyTestModule(), "tier1", "request", contents)

	assert.NotContains(t, keys, "page_a")
	assert.NotContains(t, keys, "partial_c")
	assert.NotContains(t, keys, "partial_i")
	assert.Contains(t, keys, "page_b")
}
