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
	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
)

// directiveHasClientScript looks up the component's client script using the directive's
// source path, then the node's. With neither source recorded, it uses the entry-point
// component.
//
// Takes facts (annotator_dto.ClientScriptFacts) which holds the recorded facts.
// Takes directive (*ast_domain.Directive) which is the event directive.
// Takes node (*ast_domain.TemplateNode) which is the node carrying the directive, or nil.
//
// Returns bool which is true when the directive's component has a client script.
func directiveHasClientScript(facts annotator_dto.ClientScriptFacts, directive *ast_domain.Directive, node *ast_domain.TemplateNode) bool {
	if hasScript, ok := recordedClientScript(facts, directive.GoAnnotations); ok {
		return hasScript
	}
	if node != nil {
		if hasScript, ok := recordedClientScript(facts, node.GoAnnotations); ok {
			return hasScript
		}
	}
	return facts.HasClientScript
}

// recordedClientScript looks up the client script fact for the source path an annotation
// carries.
//
// Takes facts (annotator_dto.ClientScriptFacts) which holds the recorded paths.
// Takes annotation (*ast_domain.GoGeneratorAnnotation) which may carry a source path.
//
// Returns hasScript (bool) which is the recorded fact.
// Returns ok (bool) which is false when the annotation carries no recorded path.
func recordedClientScript(facts annotator_dto.ClientScriptFacts, annotation *ast_domain.GoGeneratorAnnotation) (hasScript bool, ok bool) {
	if annotation == nil || annotation.OriginalSourcePath == nil {
		return false, false
	}
	hasScript, ok = facts.SourcePathHasClientScript[*annotation.OriginalSourcePath]
	return hasScript, ok
}
