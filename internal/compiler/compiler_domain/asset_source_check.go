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

package compiler_domain

import (
	"fmt"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/compiler/compiler_dto"
	"piko.sh/piko/internal/sfcparser"
)

// findNonPipelineImageSources warns about each responsive <piko:img> or <piko:picture> in
// a component template whose static src is not an asset path.
//
// Only a module path or the @/ alias reaches the asset pipeline, so the component renders
// such an image with its src as written and without srcset variants. The warning names
// the component file and the src, and is placed at the element in the source file.
//
// Takes tree (*ast_domain.TemplateAST) which is the component template.
// Takes templateStart (sfcparser.Location) which is where the template content begins.
// Takes sourceIdentifier (string) which identifies the component file.
// Takes servePath (string) which is the URL path prefix assets are served under.
//
// Returns []compiler_dto.CompilationDiagnostic which holds one warning per image.
func findNonPipelineImageSources(
	tree *ast_domain.TemplateAST,
	templateStart sfcparser.Location,
	sourceIdentifier string,
	servePath string,
) []compiler_dto.CompilationDiagnostic {
	var diagnostics []compiler_dto.CompilationDiagnostic
	tree.Walk(func(node *ast_domain.TemplateNode) bool {
		if !isPikoImg(node.TagName) && !isPikoPicture(node.TagName) {
			return true
		}
		imgAttrs := extractPikoImgAttrs(node)
		if imgAttrs.source == "" || !ast_domain.HasResponsiveImageAttribute(node) || imgAttrs.hasServableVariants(servePath) {
			return true
		}
		diagnostics = append(diagnostics, newNonPipelineImageDiagnostic(node, imgAttrs.source, templateStart, sourceIdentifier))
		return true
	})
	return diagnostics
}

// newNonPipelineImageDiagnostic builds the warning for one image whose src is not an
// asset path.
//
// Takes node (*ast_domain.TemplateNode) which is the image element.
// Takes src (string) which is the element's static src.
// Takes templateStart (sfcparser.Location) which places template positions in the file.
// Takes sourceIdentifier (string) which identifies the component file.
//
// Returns compiler_dto.CompilationDiagnostic which is the warning.
func newNonPipelineImageDiagnostic(
	node *ast_domain.TemplateNode,
	src string,
	templateStart sfcparser.Location,
	sourceIdentifier string,
) compiler_dto.CompilationDiagnostic {
	column := int(node.Location.Column)
	line := int(node.Location.Line)
	if line <= 1 {
		column += max(templateStart.Column, 1) - 1
	}
	return compiler_dto.CompilationDiagnostic{
		Severity: compiler_dto.DiagnosticSeverityWarning,
		Message: fmt.Sprintf(
			"<%s> src %q in %s is not an asset path, so it is rendered as written with no responsive variants. "+
				"Use the @/ alias, such as src=\"@/lib/images/hero.jpg\", to process the image through the asset pipeline.",
			node.TagName, src, sourceIdentifier,
		),
		SourceIdentifier: sourceIdentifier,
		Code:             annotator_dto.CodeAssetResolutionError,
		Line:             max(templateStart.Line, 1) + max(line, 1) - 1,
		Column:           column,
	}
}
