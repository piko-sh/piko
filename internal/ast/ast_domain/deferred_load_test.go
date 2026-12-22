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

package ast_domain

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// loadNode returns a template element with the given tag and piko:load policy; an empty
// load leaves the attribute off.
func loadNode(tag, load string, children ...*TemplateNode) *TemplateNode {
	n := &TemplateNode{NodeType: NodeElement, TagName: tag, Children: children}
	if load != "" {
		n.Attributes = []HTMLAttribute{{Name: DeferredLoadAttribute, Value: load}}
	}
	return n
}

// loadTree returns a template rooted at nodes.
func loadTree(nodes ...*TemplateNode) *TemplateAST {
	return &TemplateAST{RootNodes: nodes}
}

func TestDeferredComponentPolicies(t *testing.T) {
	t.Parallel()

	require.Nil(t, DeferredComponentPolicies(nil), "a nil tree defers nothing")
	require.Nil(t, DeferredComponentPolicies(loadTree(loadNode("pk-settings", ""))), "no attribute defers nothing")

	require.Equal(t, map[string]string{"pk-settings": "manual", "pk-palette": "idle"},
		DeferredComponentPolicies(loadTree(loadNode("pk-settings", "manual"), loadNode("pk-palette", "idle"), loadNode("div", ""))))

	// Eager wins, whichever order the occurrences come in.
	require.Nil(t, DeferredComponentPolicies(loadTree(loadNode("pk-settings", "manual"), loadNode("pk-settings", "eager"))))
	require.Nil(t, DeferredComponentPolicies(loadTree(loadNode("pk-settings", "eager"), loadNode("pk-settings", "manual"))))
	require.Equal(t, map[string]string{"pk-settings": "manual"},
		DeferredComponentPolicies(loadTree(loadNode("pk-settings", "manual"), loadNode("pk-settings", "MANUAL"))))

	// Values are case- and space-insensitive, and an unknown value is eager.
	require.Equal(t, map[string]string{"pk-settings": "idle"},
		DeferredComponentPolicies(loadTree(loadNode("pk-settings", " idle "))))
	require.Nil(t, DeferredComponentPolicies(loadTree(loadNode("pk-settings", "later"))))

	// The policy applies to custom tags only; piko's own elements stay eager.
	require.Nil(t, DeferredComponentPolicies(loadTree(loadNode("piko:a", "manual"))))
}

func TestDeferredComponentPolicies_AnOccurrenceWithoutTheAttributeIsEager(t *testing.T) {
	t.Parallel()

	// A bare use is an eager use, before or after the deferred one and at any depth.
	require.Nil(t, DeferredComponentPolicies(loadTree(
		loadNode("pk-settings", "manual"),
		loadNode("main", "", loadNode("section", "", loadNode("pk-settings", ""))),
	)))
	require.Nil(t, DeferredComponentPolicies(loadTree(
		loadNode("pk-settings", ""),
		loadNode("pk-settings", "idle"),
	)))
	require.Equal(t, map[string]string{"pk-palette": "idle"}, DeferredComponentPolicies(loadTree(
		loadNode("pk-settings", ""),
		loadNode("main", "", loadNode("pk-palette", "idle"), loadNode("pk-settings", "manual")),
	)), "only the tag used eagerly stays eager")
}

func TestDeferredComponentPolicies_ReadsNestedElements(t *testing.T) {
	t.Parallel()

	require.Equal(t, map[string]string{"pk-editor": "manual"}, DeferredComponentPolicies(loadTree(
		loadNode("main", "", loadNode("div", "", loadNode("pk-editor", "manual"))),
	)))
}

func TestDeferredComponentPolicies_AllocatesNothingWithoutTheAttribute(t *testing.T) {
	tree := loadTree(loadNode("main", "", loadNode("pk-settings", ""), loadNode("div", "")))
	allocations := testing.AllocsPerRun(100, func() {
		_ = DeferredComponentPolicies(tree)
	})
	require.Zero(t, allocations)
}
