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
	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
)

// buildClientScriptFacts records which components behind an annotated template have a
// client script.
//
// Only the source paths the annotated nodes and their event directives carry are looked
// up, through the component graph's path index, so the work is bounded by the template
// rather than the module.
//
// Takes flattenedAST (*ast_domain.TemplateAST) which is the annotated template.
// Takes virtualModule (*annotator_dto.VirtualModule) which resolves source paths to
// components.
// Takes mainComp (*annotator_dto.VirtualComponent) which is the entry-point component.
//
// Returns annotator_dto.ClientScriptFacts which holds the entry point's flag and the flag
// of every recorded source path.
func buildClientScriptFacts(
	flattenedAST *ast_domain.TemplateAST,
	virtualModule *annotator_dto.VirtualModule,
	mainComp *annotator_dto.VirtualComponent,
) annotator_dto.ClientScriptFacts {
	facts := annotator_dto.ClientScriptFacts{
		SourcePathHasClientScript: nil,
		HasClientScript:           mainComp != nil && mainComp.Source != nil && mainComp.Source.ClientScript != "",
	}
	if flattenedAST == nil || virtualModule == nil || virtualModule.Graph == nil {
		return facts
	}

	recorder := clientScriptRecorder{virtualModule: virtualModule, facts: &facts}
	for node := range flattenedAST.Nodes() {
		recorder.recordAnnotation(node.GoAnnotations)
		recorder.recordEvents(node.OnEvents())
		recorder.recordEvents(node.CustomEvents())
	}
	return facts
}

// clientScriptRecorder adds source paths to client script facts.
type clientScriptRecorder struct {
	// virtualModule resolves source paths to components.
	virtualModule *annotator_dto.VirtualModule

	// facts is the fact set being filled.
	facts *annotator_dto.ClientScriptFacts
}

// recordEvents records the source path of every event directive in a map of handlers.
//
// Takes events (map[string][]ast_domain.Directive) which groups handlers by event name.
func (r clientScriptRecorder) recordEvents(events map[string][]ast_domain.Directive) {
	for _, directives := range events {
		for i := range directives {
			r.recordAnnotation(directives[i].GoAnnotations)
		}
	}
}

// recordAnnotation records the source path an annotation carries.
//
// Takes annotation (*ast_domain.GoGeneratorAnnotation) which may carry a source path.
func (r clientScriptRecorder) recordAnnotation(annotation *ast_domain.GoGeneratorAnnotation) {
	if annotation == nil || annotation.OriginalSourcePath == nil {
		return
	}
	sourcePath := *annotation.OriginalSourcePath
	if _, seen := r.facts.SourcePathHasClientScript[sourcePath]; seen {
		return
	}
	component := r.componentAt(sourcePath)
	if component == nil {
		return
	}
	if r.facts.SourcePathHasClientScript == nil {
		r.facts.SourcePathHasClientScript = make(map[string]bool)
	}
	r.facts.SourcePathHasClientScript[sourcePath] = component.Source.ClientScript != ""
}

// componentAt finds the virtual component whose source file is at a path.
//
// Takes sourcePath (string) which is the absolute source path.
//
// Returns *annotator_dto.VirtualComponent which is the component, or nil when the path
// belongs to no component of the module.
func (r clientScriptRecorder) componentAt(sourcePath string) *annotator_dto.VirtualComponent {
	hashedName, ok := r.virtualModule.Graph.PathToHashedName[sourcePath]
	if !ok {
		return nil
	}
	component := r.virtualModule.ComponentsByHash[hashedName]
	if component == nil || component.Source == nil || component.Source.SourcePath != sourcePath {
		return nil
	}
	return component
}
