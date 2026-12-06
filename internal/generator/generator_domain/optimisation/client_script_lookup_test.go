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

package optimisation

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
)

func sourcePathAnnotation(path string) *ast_domain.GoGeneratorAnnotation {
	return &ast_domain.GoGeneratorAnnotation{OriginalSourcePath: new(path)}
}

func TestDirectiveHasClientScript(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		directive *ast_domain.Directive
		node      *ast_domain.TemplateNode
		facts     annotator_dto.ClientScriptFacts
		name      string
		want      bool
	}{
		{
			name:      "directive path recorded with a script",
			directive: &ast_domain.Directive{GoAnnotations: sourcePathAnnotation("comp.pk")},
			node:      &ast_domain.TemplateNode{},
			facts:     annotator_dto.ClientScriptFacts{SourcePathHasClientScript: map[string]bool{"comp.pk": true}},
			want:      true,
		},
		{
			name:      "directive path recorded without a script wins over the entry point",
			directive: &ast_domain.Directive{GoAnnotations: sourcePathAnnotation("comp.pk")},
			node:      &ast_domain.TemplateNode{GoAnnotations: sourcePathAnnotation("page.pk")},
			facts:     annotator_dto.ClientScriptFacts{SourcePathHasClientScript: map[string]bool{"comp.pk": false, "page.pk": true}, HasClientScript: true},
			want:      false,
		},
		{
			name:      "node path used when the directive has none",
			directive: &ast_domain.Directive{},
			node:      &ast_domain.TemplateNode{GoAnnotations: sourcePathAnnotation("node.pk")},
			facts:     annotator_dto.ClientScriptFacts{SourcePathHasClientScript: map[string]bool{"node.pk": true}},
			want:      true,
		},
		{
			name:      "node path used when the directive path is not recorded",
			directive: &ast_domain.Directive{GoAnnotations: sourcePathAnnotation("unknown.pk")},
			node:      &ast_domain.TemplateNode{GoAnnotations: sourcePathAnnotation("node.pk")},
			facts:     annotator_dto.ClientScriptFacts{SourcePathHasClientScript: map[string]bool{"node.pk": true}},
			want:      true,
		},
		{
			name:      "no recorded path falls back to the entry point with a script",
			directive: &ast_domain.Directive{},
			node:      &ast_domain.TemplateNode{},
			facts:     annotator_dto.ClientScriptFacts{SourcePathHasClientScript: map[string]bool{}, HasClientScript: true},
			want:      true,
		},
		{
			name:      "no recorded path falls back to the entry point without a script",
			directive: &ast_domain.Directive{},
			node:      &ast_domain.TemplateNode{},
			facts:     annotator_dto.ClientScriptFacts{},
			want:      false,
		},
		{
			name:      "nil facts map falls back to the entry point",
			directive: &ast_domain.Directive{GoAnnotations: sourcePathAnnotation("comp.pk")},
			node:      nil,
			facts:     annotator_dto.ClientScriptFacts{HasClientScript: true},
			want:      true,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, tc.want, directiveHasClientScript(tc.facts, tc.directive, tc.node))
		})
	}
}
