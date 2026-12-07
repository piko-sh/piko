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

func TestDirectiveHasClientScript(t *testing.T) {
	t.Parallel()

	directivePath := "partials/a.pk"
	nodePath := "partials/b.pk"
	facts := annotator_dto.ClientScriptFacts{
		HasClientScript: false,
		SourcePathHasClientScript: map[string]bool{
			directivePath: true,
			nodePath:      false,
		},
	}
	directive := &ast_domain.Directive{GoAnnotations: &ast_domain.GoGeneratorAnnotation{OriginalSourcePath: &directivePath}}
	node := &ast_domain.TemplateNode{GoAnnotations: &ast_domain.GoGeneratorAnnotation{OriginalSourcePath: &nodePath}}
	assert.True(t, directiveHasClientScript(facts, directive, node))
	assert.False(t, directiveHasClientScript(facts, &ast_domain.Directive{}, node))
}
