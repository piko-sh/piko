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
	"context"
	"fmt"
	goast "go/ast"
	goparser "go/parser"
	"go/token"
	"maps"
	"strings"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/resolver/resolver_domain"
	"piko.sh/piko/internal/sfcparser"
)

// goScriptContent returns the Go script block of a component file, or empty without one.
//
// Takes content ([]byte) which is the component file.
//
// Returns string which is the script source.
func goScriptContent(content []byte) string {
	parsed, err := sfcparser.Parse(content)
	if err != nil {
		return ""
	}
	if script, ok := parsed.GoScript(); ok {
		return script.Content
	}
	return ""
}

// admitBodyRefresh accepts a script edit that changed only function bodies.
//
// The memoised interface digests of the previous and the edited content are compared.
// Both are taken on the scripts as parsed, which the component cache keeps unchanged. The
// snapshot's own component carries injected default functions and is not compared.
//
// Takes source (componentSource) which serves components and facts.
// Takes previous ([]byte) which is the component file the snapshot was built from.
// Takes fileData ([]byte) which is the edited file.
// Takes sourcePath (string) which identifies the component.
//
// Returns *annotator_dto.ParsedComponent which is the shared, read-only component of the
// edited file. Callers copy it before changing it.
// Returns error when the interface changed or either version does not parse. It wraps
// ErrIntrospectionStale.
func admitBodyRefresh(
	ctx context.Context,
	source componentSource,
	previous, fileData []byte,
	sourcePath string,
) (*annotator_dto.ParsedComponent, error) {
	before, beforeErr := source.factsOf(ctx, sourcePath, previous)
	after, afterErr := source.factsOf(ctx, sourcePath, fileData)
	if beforeErr != nil || afterErr != nil || unparsable(before) || unparsable(after) {
		return nil, fmt.Errorf("%w: %s does not parse cleanly", ErrIntrospectionStale, sourcePath)
	}
	if before.InterfaceDigest == "" || before.InterfaceDigest != after.InterfaceDigest {
		return nil, fmt.Errorf("%w: %s changed its script interface", ErrIntrospectionStale, sourcePath)
	}
	component, err := source.component(ctx, sourcePath, fileData)
	if err != nil || component == nil {
		return nil, fmt.Errorf("%w: %s does not parse cleanly", ErrIntrospectionStale, sourcePath)
	}
	return component, nil
}

// unparsable reports whether facts belong to a content that does not parse.
//
// Takes facts (annotator_dto.ComponentFacts) which are the content's facts.
//
// Returns bool which is true when the content does not parse.
func unparsable(facts annotator_dto.ComponentFacts) bool {
	return strings.HasPrefix(facts.Phase1Digest, unparsablePhase1Prefix)
}

// refreshVirtualBodies updates virtual Go files after edits confined to function bodies.
//
// The fork retains the type facts and records the new positions of declarations in the
// printed files, where introspection originally located them.
//
// Takes fork (*IntrospectionSnapshot) which is the fork, whose virtual module is updated.
// Takes resolver (resolver_domain.ResolverPort) which resolves the components' imports.
// Takes memo (*virtualisationMemo) which shares rewrites, or is nil.
// Takes bodyRefreshed (map[string]bool) which lists the hashed names to re-virtualise.
//
// Returns error when a rewrite fails.
func refreshVirtualBodies(
	ctx context.Context,
	fork *IntrospectionSnapshot,
	resolver resolver_domain.ResolverPort,
	memo *virtualisationMemo,
	bodyRefreshed map[string]bool,
) error {
	if len(bodyRefreshed) == 0 || fork.VirtualModule == nil {
		return nil
	}
	virtualModule := fork.VirtualModule
	virtualModule.SourceOverlay = maps.Clone(virtualModule.SourceOverlay)
	virtualModule.DeclarationMoves = maps.Clone(virtualModule.DeclarationMoves)
	vc := &virtualisationContext{
		graph:                   fork.ComponentGraph,
		originalGoFiles:         nil,
		virtualModule:           virtualModule,
		resolver:                resolver,
		pathsConfig:             AnnotatorPathsConfig{},
		entryPoints:             nil,
		memo:                    memo,
		printed:                 make(map[string][]byte, len(bodyRefreshed)),
		defaultRenderComponents: make(map[string]bool, len(bodyRefreshed)),
	}
	for hashedName := range bodyRefreshed {
		virtualComp, ok := virtualModule.ComponentsByHash[hashedName]
		if !ok || virtualComp.Source.Script == nil {
			continue
		}
		vc.defaultRenderComponents[hashedName] = virtualComp.Source.Script.AST == nil ||
			!hasFuncDecl(virtualComp.Source.Script.AST, renderFuncName)
		virtualComp.Source = withDefaultBoilerplate(virtualComp.Source)
		fork.ComponentGraph.Components[hashedName] = virtualComp.Source
		rewrite, err := vc.rewriteComponent(ctx, virtualComp)
		if err != nil {
			return fmt.Errorf("re-virtualising '%s': %w", virtualComp.Source.SourcePath, err)
		}
		virtualComp.RewrittenScriptAST = rewrite.rewritten
		virtualComp.PikoAliasToHash = rewrite.aliasMap()
		virtualComp.DeclarationSourceMap = rewrite.sourceMap
		virtualComp.RenderPurity = rewrite.renderPurity
		virtualComp.PureRenderSummary = rewrite.pureRenderSummary
		virtualComp.HasPrimitiveQueryProps = rewrite.hasPrimitiveQueryProps
		if err := recordDeclarationMoves(virtualModule, virtualComp.VirtualGoFilePath, rewrite.printed); err != nil {
			return fmt.Errorf("re-virtualising '%s': %w", virtualComp.Source.SourcePath, err)
		}
		virtualModule.SourceOverlay[virtualComp.VirtualGoFilePath] = rewrite.printed
	}
	return nil
}

// recordDeclarationMoves records in a fork's virtual module where the declarations of a
// re-printed virtual file are now, relative to the positions type introspection recorded.
//
// Takes virtualModule (*annotator_dto.VirtualModule) which is the fork's module, whose
// overlay still holds the file as printed before the edit and whose moves map the fork
// owns.
// Takes virtualPath (string) which is the virtual Go file.
// Takes printed ([]byte) which is the file as printed after the edit.
//
// Returns error when the declarations of the two printed files do not pair. It wraps
// ErrIntrospectionStale.
func recordDeclarationMoves(virtualModule *annotator_dto.VirtualModule, virtualPath string, printed []byte) error {
	moves, err := declarationMovesOf(virtualModule.SourceOverlay[virtualPath], printed, virtualModule.DeclarationMoves[virtualPath])
	if err != nil {
		return err
	}
	if len(moves) == 0 {
		delete(virtualModule.DeclarationMoves, virtualPath)
		return nil
	}
	if virtualModule.DeclarationMoves == nil {
		virtualModule.DeclarationMoves = make(map[string]annotator_dto.DeclarationMoves, 1)
	}
	virtualModule.DeclarationMoves[virtualPath] = moves
	return nil
}

// declarationMovesOf maps original declaration positions to their positions after a
// body-only edit.
//
// Matching interface digests guarantee the same declaration order. A later edit still
// uses the original position as its key.
//
// Takes previous ([]byte) which is the file as printed before the edit.
// Takes current ([]byte) which is the file as printed after the edit.
// Takes earlier (annotator_dto.DeclarationMoves) which are the moves recorded before the
// edit, or nil.
//
// Returns annotator_dto.DeclarationMoves which holds the names whose position differs
// from the introspected one.
// Returns error when either file does not parse or the declared names do not pair. It
// wraps ErrIntrospectionStale.
func declarationMovesOf(previous, current []byte, earlier annotator_dto.DeclarationMoves) (annotator_dto.DeclarationMoves, error) {
	before, err := declaredNamePositions(previous)
	if err != nil {
		return nil, err
	}
	after, err := declaredNamePositions(current)
	if err != nil {
		return nil, err
	}
	if len(before) != len(after) {
		return nil, fmt.Errorf("%w: a body-only edit declared %d names where there were %d",
			ErrIntrospectionStale, len(after), len(before))
	}
	introspectedAt := make(map[annotator_dto.DeclarationPosition]annotator_dto.DeclarationPosition, len(earlier))
	for introspected, now := range earlier {
		introspectedAt[now] = introspected
	}
	moves := make(annotator_dto.DeclarationMoves)
	for index, now := range after {
		introspected, relocated := introspectedAt[before[index]]
		if !relocated {
			introspected = before[index]
		}
		if introspected != now {
			moves[introspected] = now
		}
	}
	return moves, nil
}

// declaredNamePositions lists declaration names outside function bodies in source order.
//
// Embedded fields use the position of the embedded type name.
//
// Takes printed ([]byte) which is the printed virtual file.
//
// Returns []annotator_dto.DeclarationPosition which holds the positions.
// Returns error when the file does not parse. It wraps ErrIntrospectionStale.
func declaredNamePositions(printed []byte) ([]annotator_dto.DeclarationPosition, error) {
	fileSet := token.NewFileSet()
	file, err := goparser.ParseFile(fileSet, "", printed, goparser.SkipObjectResolution)
	if err != nil {
		return nil, fmt.Errorf("%w: a re-printed virtual file does not parse: %w", ErrIntrospectionStale, err)
	}
	var names []*goast.Ident
	for _, declaration := range file.Decls {
		names = appendDeclaredNames(names, declaration)
	}
	positions := make([]annotator_dto.DeclarationPosition, 0, len(names))
	for _, name := range names {
		position := fileSet.Position(name.Pos())
		positions = append(positions, annotator_dto.DeclarationPosition{Line: position.Line, Column: position.Column})
	}
	return positions, nil
}

// appendDeclaredNames appends the names a top-level declaration declares outside function
// bodies.
//
// Takes names ([]*goast.Ident) which is the list so far.
// Takes declaration (goast.Decl) which is the declaration.
//
// Returns []*goast.Ident which is the extended list.
func appendDeclaredNames(names []*goast.Ident, declaration goast.Decl) []*goast.Ident {
	switch typed := declaration.(type) {
	case *goast.FuncDecl:
		return append(names, typed.Name)
	case *goast.GenDecl:
		for _, spec := range typed.Specs {
			switch specification := spec.(type) {
			case *goast.TypeSpec:
				names = appendFieldNames(append(names, specification.Name), specification.Type)
			case *goast.ValueSpec:
				names = append(names, specification.Names...)
			}
		}
	}
	return names
}

// appendFieldNames appends the field and interface method names declared anywhere in a
// type expression.
//
// Takes names ([]*goast.Ident) which is the list so far.
// Takes typeExpression (goast.Expr) which is the type.
//
// Returns []*goast.Ident which is the extended list.
func appendFieldNames(names []*goast.Ident, typeExpression goast.Expr) []*goast.Ident {
	goast.Inspect(typeExpression, func(node goast.Node) bool {
		field, isField := node.(*goast.Field)
		if !isField {
			return true
		}
		if len(field.Names) > 0 {
			names = append(names, field.Names...)
		} else if embedded := embeddedFieldName(field.Type); embedded != nil {
			names = append(names, embedded)
		}
		return true
	})
	return names
}

// embeddedFieldName returns the name an embedded field's type expression embeds.
//
// Takes typeExpression (goast.Expr) which is the embedded field's type.
//
// Returns *goast.Ident which is the embedded name, or nil when the expression names none.
func embeddedFieldName(typeExpression goast.Expr) *goast.Ident {
	switch typed := typeExpression.(type) {
	case *goast.Ident:
		return typed
	case *goast.StarExpr:
		return embeddedFieldName(typed.X)
	case *goast.SelectorExpr:
		return typed.Sel
	case *goast.IndexExpr:
		return embeddedFieldName(typed.X)
	case *goast.IndexListExpr:
		return embeddedFieldName(typed.X)
	case *goast.ParenExpr:
		return embeddedFieldName(typed.X)
	default:
		return nil
	}
}
