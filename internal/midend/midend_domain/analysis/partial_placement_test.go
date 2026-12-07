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

package analysis

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
)

func TestAnalysePartialPlacement(t *testing.T) {
	t.Parallel()

	guardedPartial := ast_domain.NewElementNode("div", nil, nil)
	guardedPartial.GoAnnotations = &ast_domain.GoGeneratorAnnotation{
		PartialInfo: &ast_domain.PartialInvocationInfo{InvocationKey: "inv_guarded"},
	}
	conditionalWrapper := ast_domain.NewElementNode("section", nil, []*ast_domain.TemplateNode{guardedPartial})
	conditionalWrapper.SetDirective(ast_domain.DirectiveIf, &ast_domain.Directive{Type: ast_domain.DirectiveIf})

	unguardedPartial := ast_domain.NewElementNode("div", nil, nil)
	unguardedPartial.GoAnnotations = &ast_domain.GoGeneratorAnnotation{
		PartialInfo: &ast_domain.PartialInvocationInfo{InvocationKey: "inv_unguarded"},
	}

	invocations := []*annotator_dto.PartialInvocation{
		{
			InvocationKey: "inv_loop_parent",
			PassedProps:   map[string]ast_domain.PropValue{"item": {IsLoopDependent: true}},
		},
		{
			InvocationKey: "inv_loop_child",
			DependsOn:     []string{"inv_loop_parent"},
		},
	}

	summary := AnalysePartialPlacement(
		&ast_domain.TemplateAST{RootNodes: []*ast_domain.TemplateNode{conditionalWrapper, unguardedPartial}},
		invocations,
	)
	assert.True(t, summary.GuardedKeys["inv_guarded"])
	assert.False(t, summary.GuardedKeys["inv_unguarded"])
	assert.True(t, summary.LoopDependentKeys["inv_loop_parent"])
	assert.True(t, summary.LoopDependentKeys["inv_loop_child"])
}

func TestConditionalIsPartialOwnRoot(t *testing.T) {
	t.Parallel()

	sourcePath := "partials/a.pk"
	ownRoot := ast_domain.NewElementNode("div", nil, nil)
	ownRoot.GoAnnotations = &ast_domain.GoGeneratorAnnotation{
		OriginalSourcePath: &sourcePath,
		PartialInfo:        &ast_domain.PartialInvocationInfo{InvocationKey: "inv_own"},
	}
	ownRoot.SetDirective(ast_domain.DirectiveIf, &ast_domain.Directive{
		Type:          ast_domain.DirectiveIf,
		GoAnnotations: &ast_domain.GoGeneratorAnnotation{OriginalSourcePath: &sourcePath},
	})
	assert.True(t, ConditionalIsPartialOwnRoot(ownRoot))
}
