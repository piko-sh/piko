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

package driven_code_emitter_go_stream

import (
	"context"
	"fmt"
	goast "go/ast"
	"go/token"
	"maps"
	"slices"
	"strings"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/midend/midend_dto"
)

func (emitter *StreamEmitter) EmitStreamFile(
	ctx context.Context,
	program *midend_dto.StreamProgram,
	options *StreamEmitOptions,
) ([]byte, *StreamEmitOutput, error) {
	if options == nil {
		options = withTestEmitters(&StreamEmitOptions{})
	}
	packageName := options.Request.PackageName
	if !isValidGoIdentifier(packageName) {
		return nil, nil, fmt.Errorf("stream file package %q: %w", packageName, ErrInvalidPackageName)
	}

	output, err := emitter.EmitStreamBody(ctx, program, options)
	if err != nil {
		return nil, nil, err
	}

	importSpecs := buildStreamFileImports(output.RequiredImports)
	buildASTDecl := buildStandaloneBuildASTDecl(options, output)

	decls := make([]goast.Decl, 0, len(output.Decls)+2)
	if len(importSpecs) > 0 {
		decls = append(decls, &goast.GenDecl{Tok: token.IMPORT, Specs: importSpecs})
	}
	decls = append(decls, buildASTDecl)
	decls = append(decls, output.Decls...)

	fileAST := &goast.File{
		Name:  ident(packageName),
		Decls: decls,
	}

	filename := options.Request.SourcePath
	if filename == "" {
		filename = packageName + "_stream_gen.go"
	}
	formatted, err := formatAndParseGeneratedFile(filename, fileAST)
	if err != nil {
		return nil, output, err
	}
	return formatted, output, nil
}

func buildStreamFileImports(required map[string]string) []goast.Spec {
	merged := make(map[string]string, len(required)+1)
	maps.Copy(merged, required)
	merged[annotator_dto.CodegenFacadePackagePath] = facadePackageQualifier

	paths := slices.Sorted(maps.Keys(merged))
	specs := make([]goast.Spec, 0, len(paths))
	for _, path := range paths {
		qualifier := merged[path]
		var nameIdent *goast.Ident
		if qualifier != "" && qualifier != assumedImportName(path) {
			nameIdent = ident(qualifier)
		}
		specs = append(specs, &goast.ImportSpec{
			Name: nameIdent,
			Path: strLit(path),
		})
	}
	return specs
}

func assumedImportName(importPath string) string {
	_, after, found := strings.CutLast(importPath, "/")
	if !found {
		return importPath
	}
	return after
}

func buildStandaloneBuildASTDecl(
	options *StreamEmitOptions,
	output *StreamEmitOutput,
) *goast.FuncDecl {
	rootVarName := options.RootASTVarName
	if rootVarName == "" {
		rootVarName = defaultRootASTVarName
	}

	body := make([]goast.Stmt, 0, len(options.Prelude)+len(output.BuildASTStmts)+2)
	body = append(body, options.Prelude...)
	body = append(body, output.BuildASTStmts...)
	body = append(body,
		assignBlank(ident(requestVarName)),
		&goast.ReturnStmt{
			Results: []goast.Expr{
				ident(rootVarName),
				&goast.CompositeLit{Type: runtimeSelector("InternalMetadata")},
			},
		},
	)

	return &goast.FuncDecl{
		Name: ident(annotator_dto.CodegenBuildASTDeclName),
		Type: &goast.FuncType{
			Params: &goast.FieldList{
				List: []*goast.Field{
					{
						Names: []*goast.Ident{ident(requestVarName)},
						Type:  &goast.StarExpr{X: facadeSelector("RequestData")},
					},
				},
			},
			Results: &goast.FieldList{
				List: []*goast.Field{
					{Type: &goast.StarExpr{X: runtimeSelector("TemplateAST")}},
					{Type: runtimeSelector("InternalMetadata")},
				},
			},
		},
		Body: &goast.BlockStmt{List: body},
	}
}
