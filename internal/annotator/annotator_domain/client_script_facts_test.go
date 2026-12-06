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

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
)

func clientScriptComponent(path, script string) *annotator_dto.VirtualComponent {
	return &annotator_dto.VirtualComponent{Source: &annotator_dto.ParsedComponent{SourcePath: path, ClientScript: script}}
}

func clientScriptModule(components map[string]*annotator_dto.VirtualComponent) *annotator_dto.VirtualModule {
	pathToHash := make(map[string]string, len(components))
	for hash, component := range components {
		pathToHash[component.Source.SourcePath] = hash
	}
	return &annotator_dto.VirtualModule{
		ComponentsByHash: components,
		Graph:            &annotator_dto.ComponentGraph{PathToHashedName: pathToHash},
	}
}

func annotatedAt(path string) *ast_domain.GoGeneratorAnnotation {
	return &ast_domain.GoGeneratorAnnotation{OriginalSourcePath: new(path)}
}

func TestBuildClientScriptFacts(t *testing.T) {
	t.Parallel()

	page := clientScriptComponent("/site/pages/index.pk", "")
	card := clientScriptComponent("/site/partials/card.pk", "export function go() {}")
	unused := clientScriptComponent("/site/partials/unused.pk", "export function x() {}")
	module := clientScriptModule(map[string]*annotator_dto.VirtualComponent{
		"pages_index":     page,
		"partials_card":   card,
		"partials_unused": unused,
	})
	button := (&ast_domain.TemplateNode{
		NodeType:      ast_domain.NodeElement,
		TagName:       "button",
		GoAnnotations: annotatedAt("/site/pages/index.pk"),
	}).SetOnEvents(map[string][]ast_domain.Directive{
		"click": {{GoAnnotations: annotatedAt("/site/partials/card.pk")}},
	}).SetCustomEvents(map[string][]ast_domain.Directive{
		"saved": {{GoAnnotations: annotatedAt("/elsewhere/outside.pk")}},
	})
	tree := &ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{{
		NodeType: ast_domain.NodeElement,
		TagName:  "div",
		Children: []*ast_domain.TemplateNode{button},
	}}}

	facts := buildClientScriptFacts(tree, module, page)

	assert.False(t, facts.HasClientScript)
	assert.Equal(t, map[string]bool{
		"/site/pages/index.pk":   false,
		"/site/partials/card.pk": true,
	}, facts.SourcePathHasClientScript)
}

func TestBuildClientScriptFacts_EntryPointOnly(t *testing.T) {
	t.Parallel()

	page := clientScriptComponent("/site/pages/index.pk", "export function go() {}")

	assert.Equal(t, annotator_dto.ClientScriptFacts{HasClientScript: true}, buildClientScriptFacts(nil, nil, page))
	assert.Equal(t, annotator_dto.ClientScriptFacts{}, buildClientScriptFacts(nil, nil, nil))
}
