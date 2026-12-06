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

package annotatortest

import (
	"context"
	"fmt"

	"piko.sh/piko/internal/annotator/annotator_domain"
	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/resolver/resolver_domain"
)

// AnnotateEntry annotates a project with one page entry point through AnnotateProject and
// returns that page's result, as a single-file harness needs it.
//
// The result is returned as the service froze it. The project's diagnostics are returned
// beside it rather than written into it.
//
// Takes service (*annotator_domain.AnnotatorService) which annotates.
// Takes resolver (resolver_domain.ResolverPort) which resolves the entry point.
// Takes entryPointPath (string) which is the page's module path, such as
// "example.com/site/main.pk".
//
// Returns *annotator_dto.AnnotationResult which is the page's result.
// Returns []*ast_domain.Diagnostic which holds every diagnostic of the project.
// Returns *annotator_domain.CompilationLogStore which holds the compilation logs.
// Returns error when annotation fails or the page has no result.
func AnnotateEntry(
	ctx context.Context,
	service *annotator_domain.AnnotatorService,
	resolver resolver_domain.ResolverPort,
	entryPointPath string,
) (*annotator_dto.AnnotationResult, []*ast_domain.Diagnostic, *annotator_domain.CompilationLogStore, error) {
	entryPoint := annotator_dto.EntryPoint{}
	entryPoint.Path = entryPointPath
	entryPoint.IsPage = true
	projectResult, compilationLogs, err := service.AnnotateProject(ctx, []annotator_dto.EntryPoint{entryPoint})
	if err != nil {
		return nil, nil, compilationLogs, err
	}
	resolvedPath, err := resolver.ResolvePKPath(ctx, entryPointPath, "")
	if err != nil {
		return nil, nil, compilationLogs, fmt.Errorf("resolving %q: %w", entryPointPath, err)
	}
	hashedName, ok := projectResult.VirtualModule.Graph.PathToHashedName[resolvedPath]
	if !ok {
		return nil, nil, compilationLogs, fmt.Errorf("the project result has no component for %q", resolvedPath)
	}
	result, ok := projectResult.ComponentResults[hashedName]
	if !ok {
		return nil, nil, compilationLogs, fmt.Errorf("the project result has no annotation for %q", entryPointPath)
	}
	return result, projectResult.AllDiagnostics, compilationLogs, nil
}
