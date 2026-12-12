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

package annotator_domain

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
)

func virtualModuleWithTemplate(t *testing.T, template string, clientScript string) *annotator_dto.VirtualModule {
	t.Helper()
	tree, err := ast_domain.Parse(t.Context(), template, "pages/index.pk", nil)
	require.NoError(t, err)
	return &annotator_dto.VirtualModule{
		ComponentsByHash: map[string]*annotator_dto.VirtualComponent{
			"pages_index_1234": {
				HashedName: "pages_index_1234",
				Source: &annotator_dto.ParsedComponent{
					Template:     tree,
					ClientScript: clientScript,
				},
			},
		},
	}
}

func TestComputeProjectClientRuntimeActive_StaticPageWithPlainLinkIsFalse(t *testing.T) {
	t.Parallel()

	vm := virtualModuleWithTemplate(t, `<main><h1>Hello</h1><a href="/about">About</a><pml-section></pml-section></main>`, "")
	assert.False(t, computeProjectClientRuntimeActive(vm, nil))
}

func TestComputeProjectClientRuntimeActive_AllTriggers(t *testing.T) {
	t.Parallel()

	templateCases := []struct {
		name         string
		template     string
		clientScript string
	}{
		{name: "piko:a element", template: `<piko:a href="/about">About</piko:a>`},
		{name: "a with piko:a attribute", template: `<a piko:a href="/about">About</a>`},
		{name: "piko:content element", template: `<piko:content :ast="state.Body"></piko:content>`},
		{name: "client script block", template: `<div>Static</div>`, clientScript: `export function onClick() {}`},
		{name: "custom hyphenated web component tag", template: `<my-widget></my-widget>`},
		{name: "p-on directive", template: `<button p-on:click="handleClick()">Click</button>`},
		{name: "p-event directive", template: `<div p-event:saved="onSaved()"></div>`},
		{name: "p-model directive", template: `<input p-model="state.Name" />`},
		{name: "p-ref directive", template: `<div p-ref="panel"></div>`},
		{name: "p-modal attribute", template: `<button p-modal:selector="[modal=confirm]">Open</button>`},
		{name: "partial_mode sync attribute", template: `<div partial_mode="sync"></div>`},
		{name: "partial_src attribute", template: `<div partial_src="/_piko/partial/card"></div>`},
		{name: "p-html directive", template: `<div p-html="state.Markup"></div>`},
		{name: "p-bind partial_src directive", template: `<div p-bind:partial_src="state.URL"></div>`},
		{name: "p-bind partial_mode directive", template: `<div p-bind:partial_mode="state.Mode"></div>`},
		{name: "p-bind p-modal directive", template: `<button p-bind:p-modal:selector="state.Modal">Open</button>`},
		{name: "p-bind spread directive fails closed", template: `<div p-bind="state.Attrs"></div>`},
		{name: "p-scaffold directive", template: `<div p-scaffold="card"></div>`},
		{name: "p-timeline directive", template: `<div p-timeline:enter="fade"></div>`},
		{name: "p-bind p-scaffold directive", template: `<div p-bind:p-scaffold="state.Name"></div>`},
		{name: "p-bind p-timeline directive", template: `<div p-bind:p-timeline:enter="state.Anim"></div>`},
		{name: "piko:element with dynamic :is", template: `<piko:element :is="state.Tag"></piko:element>`},
		{name: "piko:element with dynamic p-bind:is", template: `<piko:element p-bind:is="state.Tag"></piko:element>`},
		{name: "piko:element with static custom element is", template: `<piko:element is="my-widget"></piko:element>`},
		{name: "piko:element with static piko:a is", template: `<piko:element is="piko:a"></piko:element>`},
	}

	for _, testCase := range templateCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			vm := virtualModuleWithTemplate(t, testCase.template, testCase.clientScript)
			assert.True(t, computeProjectClientRuntimeActive(vm, nil))
		})
	}

	t.Run("benign p-bind attribute stays inactive", func(t *testing.T) {
		t.Parallel()
		vm := virtualModuleWithTemplate(t, `<a p-bind:href="state.URL">Link</a>`, "")
		assert.False(t, computeProjectClientRuntimeActive(vm, nil))
	})

	t.Run("piko:element with static plain HTML tag stays inactive", func(t *testing.T) {
		t.Parallel()
		vm := virtualModuleWithTemplate(t, `<piko:element is="section">Hello</piko:element>`, "")
		assert.False(t, computeProjectClientRuntimeActive(vm, nil))
	})

	t.Run("exceeding MaxCloneDepth fails closed", func(t *testing.T) {
		t.Parallel()
		root := &ast_domain.TemplateNode{NodeType: ast_domain.NodeElement, TagName: "div"}
		current := root
		for range ast_domain.MaxCloneDepth + 1 {
			child := &ast_domain.TemplateNode{NodeType: ast_domain.NodeElement, TagName: "div"}
			current.Children = []*ast_domain.TemplateNode{child}
			current = child
		}
		assert.True(t, nodeTreeHasClientRuntimeTriggers(root, 0))
	})

	t.Run("project actions in ActionManifest", func(t *testing.T) {
		t.Parallel()
		vm := virtualModuleWithTemplate(t, `<a href="/about">About</a>`, "")
		vm.ActionManifest = &annotator_dto.ActionManifest{
			Actions: []annotator_dto.ActionDefinition{
				{Name: "CreatePost"},
			},
		}
		assert.True(t, computeProjectClientRuntimeActive(vm, nil))
	})

	t.Run("registered .pkc web components in registry", func(t *testing.T) {
		t.Parallel()
		vm := virtualModuleWithTemplate(t, `<a href="/about">About</a>`, "")
		registry := &listingComponentRegistry{tags: []string{"my-card"}}
		assert.True(t, computeProjectClientRuntimeActive(vm, registry))
	})

	t.Run("released template preserves client runtime trigger", func(t *testing.T) {
		t.Parallel()
		tree, err := ast_domain.Parse(t.Context(), `<piko:a href="/about">About</piko:a>`, "pages/index.pk", nil)
		require.NoError(t, err)
		vm := &annotator_dto.VirtualModule{
			ComponentsByHash: map[string]*annotator_dto.VirtualComponent{
				"pages_index_1234": {
					HashedName: "pages_index_1234",
					Source: &annotator_dto.ParsedComponent{
						Template:         nil,
						ReleasedTemplate: releasedTemplateOf(tree),
					},
				},
			},
		}
		assert.True(t, computeProjectClientRuntimeActive(vm, nil))
	})
}
