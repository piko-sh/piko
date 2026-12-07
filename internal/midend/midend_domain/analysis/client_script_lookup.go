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
	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
)

// directiveHasClientScript reports whether the component owning directive has a client
// script. It checks the directive's source path, then the node's source path, and finally
// falls back to the entry-point component.
//
// Takes facts (annotator_dto.ClientScriptFacts) which holds recorded script facts.
// Takes directive (*ast_domain.Directive) which is the event directive.
// Takes node (*ast_domain.TemplateNode) which carries directive, or nil.
//
// Returns bool which is true when the owning component has a client script.
func directiveHasClientScript(
	facts annotator_dto.ClientScriptFacts,
	directive *ast_domain.Directive,
	node *ast_domain.TemplateNode,
) bool {
	if directive != nil {
		if hasScript, ok := recordedClientScript(facts, directive.GoAnnotations); ok {
			return hasScript
		}
	}
	if node != nil {
		if hasScript, ok := recordedClientScript(facts, node.GoAnnotations); ok {
			return hasScript
		}
	}
	return facts.HasClientScript
}

// recordedClientScript looks up the client script fact for an annotation's recorded
// source path.
//
// Takes facts (annotator_dto.ClientScriptFacts) which holds recorded paths.
// Takes annotation (*ast_domain.GoGeneratorAnnotation) which may hold a path.
//
// Returns bool which is the recorded client script flag.
// Returns bool which is false when no source path is recorded.
func recordedClientScript(facts annotator_dto.ClientScriptFacts, annotation *ast_domain.GoGeneratorAnnotation) (hasScript bool, ok bool) {
	if annotation == nil || annotation.OriginalSourcePath == nil {
		return false, false
	}
	hasScript, ok = facts.SourcePathHasClientScript[*annotation.OriginalSourcePath]
	return hasScript, ok
}
