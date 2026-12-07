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
	"strings"
	"sync"

	"piko.sh/goastutil"
	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/collection/collection_dto"
	"piko.sh/piko/internal/inspector/inspector_domain"
	"piko.sh/piko/internal/inspector/inspector_dto"
	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/piko/internal/typefacts"
	"piko.sh/safeconv"
)

// CollectionServicePort is the interface for collection integration.
type CollectionServicePort interface {
	// ProcessGetCollectionCall annotates r.GetCollection() calls in user code.
	//
	// Takes collectionName (string) which is the name of the collection, such as "blog".
	// Takes targetTypeName (string) which is the name of the target struct type, such as
	// "Post".
	// Takes targetTypeExpr (goast.Expr) which describes the Go target type.
	// Takes options (any) which holds the fetch options, such as the provider, the locale
	// and any filters.
	//
	// Returns *ast_domain.GoGeneratorAnnotation which holds the instructions for code
	// generation.
	// Returns error when processing fails.
	ProcessGetCollectionCall(
		ctx context.Context,
		collectionName string,
		targetTypeName string,
		targetTypeExpr goast.Expr,
		options any,
	) (*ast_domain.GoGeneratorAnnotation, error)

	// ProcessCollectionDirective expands a p-collection directive into entry points.
	//
	// Takes directive (*collection_dto.CollectionDirectiveInfo) which is the parsed
	// information from the p-collection directive.
	//
	// Returns []*collection_dto.CollectionEntryPoint which holds one entry point per content
	// item for static providers.
	// Returns error when expansion fails.
	ProcessCollectionDirective(
		ctx context.Context,
		directive *collection_dto.CollectionDirectiveInfo,
	) ([]*collection_dto.CollectionEntryPoint, error)

	// ContentVersion returns the content digest of a directive's collection, which keys
	// memoised expansions.
	//
	// Takes directive (*collection_dto.CollectionDirectiveInfo) which names the collection.
	//
	// Returns string which is the digest.
	// Returns bool which is false when the collection cannot be versioned. It is then
	// expanded afresh every time.
	// Returns error when versioning fails.
	ContentVersion(ctx context.Context, directive *collection_dto.CollectionDirectiveInfo) (string, bool, error)
}

// TypeResolver looks up and resolves types within a given scope.
type TypeResolver struct {
	// inspector provides access to type data for working out field types.
	inspector TypeInspectorPort

	// virtualModule holds the parsed module data used for type resolution.
	virtualModule *annotator_dto.VirtualModule

	// collectionService resolves collection calls and is nil when disabled.
	collectionService CollectionServicePort

	// typeFacts is the handle on the type facts inspector queries. Results carry it.
	typeFacts annotator_dto.TypeFacts

	// componentsByVirtualFile indexes components by their virtual Go file path, so a
	// declaration can be traced back to the component whose script block produced it.
	componentsByVirtualFile map[string]*annotator_dto.VirtualComponent

	// virtualFileIndexOnce guards building componentsByVirtualFile on first use.
	virtualFileIndexOnce sync.Once
}

// packageMemberAnnotationParams holds parameters for creating package member annotations.
type packageMemberAnnotationParams struct {
	// typeExpr is the AST expression for the package member's type.
	typeExpr goast.Expr

	// packageAlias is the import alias used to refer to the package member.
	packageAlias string

	// canonicalPath is the full import path of the package.
	canonicalPath string

	// canonicalType is the member's type with every package qualified by its full import
	// path, or empty when unknown.
	canonicalType string

	// memberName is the name of the package member being annotated.
	memberName string

	// loc is the source position where the package member is referenced.
	loc ast_domain.Location

	// defLine is the line number where the symbol is defined.
	defLine int

	// defColumn is the column number where the symbol is defined.
	defColumn int

	// isConst indicates whether the package member is a constant.
	isConst bool
}

// NewTypeResolver creates a new, configured TypeResolver.
//
// Takes inspector (TypeInspectorPort) which provides type query capabilities.
// Takes virtualModule (*annotator_dto.VirtualModule) which contains the virtual module
// data.
// Takes collectionService (CollectionServicePort) which handles collection operations.
//
// Returns *TypeResolver which is the configured resolver ready for use.
func NewTypeResolver(
	inspector TypeInspectorPort,
	virtualModule *annotator_dto.VirtualModule,
	collectionService CollectionServicePort,
) *TypeResolver {
	return &TypeResolver{
		inspector:               inspector,
		virtualModule:           virtualModule,
		collectionService:       collectionService,
		typeFacts:               nil,
		componentsByVirtualFile: nil,
		virtualFileIndexOnce:    sync.Once{},
	}
}

// WithVirtualModule creates a resolver for virtualModule that shares the receiver's type
// inspector and collection service.
//
// Takes virtualModule (*annotator_dto.VirtualModule) which is the module the new view
// resolves against.
//
// Returns *TypeResolver which is the new view, leaving the receiver unchanged.
func (tr *TypeResolver) WithVirtualModule(virtualModule *annotator_dto.VirtualModule) *TypeResolver {
	view := NewTypeResolver(tr.inspector, virtualModule, tr.collectionService)
	view.typeFacts = tr.typeFacts
	return view
}

// TypeFacts returns the handle on the type facts the resolver queries.
//
// Returns annotator_dto.TypeFacts which is nil when the type inspector has no handle.
func (tr *TypeResolver) TypeFacts() annotator_dto.TypeFacts {
	return tr.typeFacts
}

// Resolve annotates a template expression with its Go type.
//
// Takes analysisContext (*AnalysisContext) which provides the analysis state and scope.
// Takes expression (ast_domain.Expression) which is the expression to analyse.
// Takes location (ast_domain.Location) which specifies the source location.
//
// Returns *ast_domain.GoGeneratorAnnotation which contains the resolved type information
// for the expression.
func (tr *TypeResolver) Resolve(
	ctx context.Context,
	analysisContext *AnalysisContext,
	expression ast_domain.Expression,
	location ast_domain.Location,
) *ast_domain.GoGeneratorAnnotation {
	return tr.resolveRecursive(ctx, analysisContext, expression, location, 0)
}

// DetermineIterationItemType determines the type of elements when iterating over a
// collection.
//
// Takes analysisContext (*AnalysisContext) which provides the analysis context.
// Takes collectionExpr (ast_domain.Expression) which is the collection being iterated.
// Takes collectionTypeInfo (*ast_domain.ResolvedTypeInfo) which provides type information
// for the collection.
//
// Returns *ast_domain.ResolvedTypeInfo which is the resolved element type, or "any" if
// the collection type cannot be determined.
func (tr *TypeResolver) DetermineIterationItemType(
	ctx context.Context,
	analysisContext *AnalysisContext,
	collectionExpr ast_domain.Expression,
	collectionTypeInfo *ast_domain.ResolvedTypeInfo,
) *ast_domain.ResolvedTypeInfo {
	if item := tr.indexedElementType(ctx, analysisContext, collectionExpr, collectionTypeInfo); item != nil {
		return item
	}
	return tr.newResolvedTypeInfo(analysisContext, goast.NewIdent(typeAny))
}

// DetermineIterationIndexType determines the type of the index when iterating over a
// collection.
//
// Takes analysisContext (*AnalysisContext) which provides the analysis context.
// Takes collectionTypeInfo (*ast_domain.ResolvedTypeInfo) which describes the collection
// being iterated.
//
// Returns *ast_domain.ResolvedTypeInfo which is the resolved type of the iteration index,
// defaulting to int for non-map types.
func (tr *TypeResolver) DetermineIterationIndexType(ctx context.Context, analysisContext *AnalysisContext, collectionTypeInfo *ast_domain.ResolvedTypeInfo) *ast_domain.ResolvedTypeInfo {
	collectionTypeInfo = tr.rangeTypeInfo(ctx, analysisContext, collectionTypeInfo)
	if collectionTypeInfo != nil && collectionTypeInfo.TypeExpression != nil {
		underlyingType := tr.collectionUnderlyingTypeAST(ctx, analysisContext, collectionTypeInfo)
		if star, ok := underlyingType.(*goast.StarExpr); ok {
			underlyingType = star.X
		}
		if mapType, isMap := underlyingType.(*goast.MapType); isMap {
			keyInfo := tr.newResolvedTypeInfo(tr.collectionPartContext(analysisContext, collectionTypeInfo), mapType.Key)
			keyInfo.CanonicalTypeString, _ = tr.collectionPartCanonicals(collectionTypeInfo)
			return keyInfo
		}
	}
	return tr.newResolvedTypeInfo(analysisContext, goast.NewIdent(typeInt))
}

// indexedElementType resolves the item type of an indexed collection.
//
// Takes analysisContext (*AnalysisContext) which provides the symbols and types in scope.
// Takes collectionExpr (ast_domain.Expression) which is the collection being indexed.
// Takes collectionTypeInfo (*ast_domain.ResolvedTypeInfo) which is the resolved container
// type.
//
// Returns *ast_domain.ResolvedTypeInfo which is the item type, or nil for a
// non-collection.
func (tr *TypeResolver) indexedElementType(
	ctx context.Context,
	analysisContext *AnalysisContext,
	collectionExpr ast_domain.Expression,
	collectionTypeInfo *ast_domain.ResolvedTypeInfo,
) *ast_domain.ResolvedTypeInfo {
	if result := tr.tryInferFromArrayLiteral(ctx, analysisContext, collectionExpr); result != nil {
		return result
	}

	if collectionTypeInfo == nil || collectionTypeInfo.TypeExpression == nil {
		return nil
	}

	return tr.determineItemTypeFromCollectionType(ctx, analysisContext, collectionTypeInfo)
}

// lookupPikoImportAlias checks if the given alias is a user-defined Piko import alias and
// returns the corresponding hashed package name.
//
// Takes goPackagePath (string) which is the full Go package path of the component.
// Takes alias (string) which is the potential Piko import alias to look up.
//
// Returns string which is the hashed package name, or empty string if not found.
func (tr *TypeResolver) lookupPikoImportAlias(goPackagePath, alias string) string {
	if tr.virtualModule == nil {
		return ""
	}
	vc, ok := tr.virtualModule.ComponentsByGoPath[goPackagePath]
	if !ok || vc.PikoAliasToHash == nil {
		return ""
	}
	return vc.PikoAliasToHash[alias]
}

// resolveRecursive resolves and annotates an expression in its current scope.
//
// Takes analysisContext (*AnalysisContext) which provides the analysis state.
// Takes expression (ast_domain.Expression) which is the expression to resolve.
// Takes location (ast_domain.Location) which specifies the source location.
// Takes depth (int) which tracks recursion depth for logging.
//
// Returns *ast_domain.GoGeneratorAnnotation which is the resolved type annotation, or nil
// if expression is nil.
func (tr *TypeResolver) resolveRecursive(
	ctx context.Context,
	analysisContext *AnalysisContext,
	expression ast_domain.Expression,
	location ast_domain.Location,
	depth int,
) *ast_domain.GoGeneratorAnnotation {
	ctx, l := logger_domain.From(ctx, log)
	if expression == nil {
		l.Trace(ctx, "resolveRecursive: nil expression", logger_domain.Int(logKeyDepth, depth))
		return nil
	}

	if l.Enabled(ctx, logger_domain.LevelTrace) {
		l.Trace(ctx, "Enter resolveRecursive", logger_domain.Int(logKeyDepth, depth), logger_domain.String("expr", expression.String()))
	}

	ann := tr.dispatchExpressionType(ctx, analysisContext, expression, location, depth)
	tr.stampUnderlyingType(ann)
	tr.propagateAnnotation(expression, ann)

	if l.Enabled(ctx, logger_domain.LevelTrace) {
		l.Trace(ctx, "Exit resolveRecursive", logger_domain.Int(logKeyDepth, depth), logger_domain.String("resolvedType", tr.logAnn(ann)))
	}
	return ann
}

// stampUnderlyingType stamps the go annotation with information about any underlying
// type.
//
// Takes ann (*ast_domain.GoGeneratorAnnotation) which contains the underlying type to be
// stamped.
func (tr *TypeResolver) stampUnderlyingType(ann *ast_domain.GoGeneratorAnnotation) {
	if tr.inspector == nil || ann == nil || ann.ResolvedType == nil {
		return
	}
	typeInfo := ann.ResolvedType
	if typeInfo.TypeExpression == nil || typeInfo.CanonicalPackagePath == "" {
		return
	}
	typeName, _, ok := inspector_domain.DeconstructTypeExpr(typeInfo.TypeExpression)
	if !ok || typeName == "" {
		return
	}
	pkg, ok := tr.inspector.GetAllPackages()[typeInfo.CanonicalPackagePath]
	if !ok || pkg == nil {
		return
	}
	namedType, ok := pkg.NamedTypes[typeName]
	if !ok || namedType == nil || namedType.IsAlias {
		return
	}
	typeInfo.UnderlyingTypeString = namedType.UnderlyingTypeString
}

// stampCollectionKind classifies a p-for collection expression's resolved type as
// positional (slice, array, array literal, or integer range), map, or unknown.
//
// Takes analysisContext (*AnalysisContext) which supplies the current package context.
// Takes collectionExpr (ast_domain.Expression) which is the expression being iterated.
// Takes ann (*ast_domain.GoGeneratorAnnotation) which receives CollectionKind.
func (tr *TypeResolver) stampCollectionKind(
	ctx context.Context,
	analysisContext *AnalysisContext,
	collectionExpr ast_domain.Expression,
	ann *ast_domain.GoGeneratorAnnotation,
) {
	if ann == nil {
		return
	}
	if _, isArrayLit := collectionExpr.(*ast_domain.ArrayLiteral); isArrayLit {
		ann.CollectionKind = ast_domain.CollectionPositional
		return
	}
	ann.CollectionKind = tr.classifyCollectionKind(ctx, analysisContext, ann.ResolvedType)
}

// classifyCollectionKind maps a resolved collection type to its CollectionKind enum.
//
// Takes analysisContext (*AnalysisContext) which supplies the current file context.
// Takes typeInfo (*ast_domain.ResolvedTypeInfo) which describes the collection type.
//
// Returns ast_domain.CollectionKind which is CollectionPositional for slices, arrays, and
// integer ranges, CollectionMap for maps, and CollectionUnknown otherwise.
func (tr *TypeResolver) classifyCollectionKind(
	ctx context.Context,
	analysisContext *AnalysisContext,
	typeInfo *ast_domain.ResolvedTypeInfo,
) ast_domain.CollectionKind {
	if typeInfo == nil || typeInfo.TypeExpression == nil {
		return ast_domain.CollectionUnknown
	}
	if typefacts.IsInteger(typeInfo.TypeRef()) {
		return ast_domain.CollectionPositional
	}

	typeInfo = tr.rangeTypeInfo(ctx, analysisContext, typeInfo)
	underlyingType := tr.collectionUnderlyingTypeAST(ctx, analysisContext, typeInfo)
	if star, ok := underlyingType.(*goast.StarExpr); ok {
		underlyingType = star.X
	}

	switch underlyingType.(type) {
	case *goast.ArrayType:
		return ast_domain.CollectionPositional
	case *goast.MapType:
		return ast_domain.CollectionMap
	default:
		if typefacts.IsInteger(typefacts.TypeRef{
			Expression:           underlyingType,
			PackageAlias:         "",
			CanonicalPackagePath: "",
			Underlying:           typeInfo.UnderlyingTypeString,
		}) {
			return ast_domain.CollectionPositional
		}
		return ast_domain.CollectionUnknown
	}
}

// collectionUnderlyingTypeAST resolves typeInfo to its underlying Go AST type expression.
//
// Takes analysisContext (*AnalysisContext) which supplies the current file context.
// Takes typeInfo (*ast_domain.ResolvedTypeInfo) which describes the collection type.
//
// Returns goast.Expr which is the underlying type expression.
func (tr *TypeResolver) collectionUnderlyingTypeAST(
	ctx context.Context,
	analysisContext *AnalysisContext,
	typeInfo *ast_domain.ResolvedTypeInfo,
) goast.Expr {
	if tr.inspector == nil {
		return typeInfo.TypeExpression
	}
	effectiveFilePath := ""
	if analysisContext != nil {
		effectiveFilePath = analysisContext.CurrentGoSourcePath
	}
	if typeInfo.CanonicalPackagePath != "" && (analysisContext == nil || typeInfo.CanonicalPackagePath != analysisContext.CurrentGoFullPackagePath) {
		if pkgFiles := tr.inspector.GetFilesForPackage(typeInfo.CanonicalPackagePath); len(pkgFiles) > 0 {
			effectiveFilePath = pkgFiles[0]
		}
	}
	return tr.resolveUnderlyingTypeAST(ctx, typeInfo.TypeExpression, typeInfo.CanonicalTypeString, effectiveFilePath)
}

// dispatchExpressionType routes an expression to its type-specific resolver.
//
// Takes analysisContext (*AnalysisContext) which provides the analysis state.
// Takes expression (ast_domain.Expression) which is the expression to resolve.
// Takes location (ast_domain.Location) which specifies the source location.
// Takes depth (int) which tracks recursion depth.
//
// Returns *ast_domain.GoGeneratorAnnotation which describes the resolved type.
func (tr *TypeResolver) dispatchExpressionType(
	ctx context.Context,
	analysisContext *AnalysisContext,
	expression ast_domain.Expression,
	location ast_domain.Location,
	depth int,
) *ast_domain.GoGeneratorAnnotation {
	analyser := getAnalyser(tr, analysisContext, location, depth)
	defer putAnalyser(analyser)

	switch n := expression.(type) {
	case *ast_domain.ForInExpression:
		ann := tr.resolveRecursive(ctx, analysisContext, n.Collection, location, depth+1)
		tr.stampCollectionKind(ctx, analysisContext, n.Collection, ann)
		return ann
	case *ast_domain.MemberExpression:
		return analyser.resolveMemberExpression(ctx, n)
	case *ast_domain.IndexExpression:
		return analyser.resolveIndexExpression(ctx, n)
	case *ast_domain.CallExpression:
		return analyser.resolveCallExpression(ctx, n)
	case *ast_domain.BinaryExpression:
		return analyser.resolveBinaryExpression(ctx, n)
	case *ast_domain.UnaryExpression:
		return analyser.resolveUnaryExpression(ctx, n)
	case *ast_domain.TernaryExpression:
		return analyser.resolveTernaryExpression(ctx, n)
	case *ast_domain.TemplateLiteral:
		return analyser.resolveTemplateLiteral(ctx, n)
	case *ast_domain.ArrayLiteral:
		return analyser.resolveArrayLiteral(ctx, n)
	case *ast_domain.ObjectLiteral:
		return analyser.resolveObjectLiteral(ctx, n)
	case *ast_domain.Identifier:
		return tr.resolveIdentifierExpression(ctx, analysisContext, analyser, n, location, depth)
	default:
		return analyser.resolveLiteral(n)
	}
}

// resolveIdentifierExpression finds the type for an identifier expression.
//
// Takes analysisContext (*AnalysisContext) which provides the analysis state.
// Takes analyser (*typeExpressionAnalyser) which finds types for expressions.
// Takes n (*ast_domain.Identifier) which is the identifier to look up.
// Takes location (ast_domain.Location) which gives the source location.
// Takes depth (int) which tracks how deep the lookup has gone.
//
// Returns *ast_domain.GoGeneratorAnnotation which holds the type information, or a blank
// identifier annotation when the name is "_".
func (*TypeResolver) resolveIdentifierExpression(
	ctx context.Context,
	analysisContext *AnalysisContext, analyser *typeExpressionAnalyser, n *ast_domain.Identifier,
	location ast_domain.Location, depth int,
) *ast_domain.GoGeneratorAnnotation {
	if n.Name == "_" {
		return createBlankIdentifierAnnotation()
	}

	if resolvedAnn, found := analyser.resolveIdentifier(ctx, n); found {
		return resolvedAnn
	}

	if unexportedFunction := analyser.typeResolver.findUnexportedFuncDeclInCurrentContext(analysisContext, n.Name); unexportedFunction != nil {
		return handleUnexportedFunctionAccess(ctx, analysisContext, n, location, depth+1)
	}

	return handleUndefinedIdentifier(ctx, analysisContext, n, location, depth+1)
}

// propagateAnnotation sets the given annotation on an expression and all its child
// expressions that do not already have an annotation.
//
// Takes expr (ast_domain.Expression) which is the root expression to annotate.
// Takes ann (*ast_domain.GoGeneratorAnnotation) which is the annotation to set.
func (*TypeResolver) propagateAnnotation(expr ast_domain.Expression, ann *ast_domain.GoGeneratorAnnotation) {
	setAnnotationOnExpression(expr, ann)
	ast_domain.VisitExpression(expr, func(subExpr ast_domain.Expression) bool {
		if getAnnotationFromExpression(subExpr) == nil {
			setAnnotationOnExpression(subExpr, ann)
		}
		return true
	})
}

// tryResolveSymbol looks up an identifier in the symbol table and builds an annotation
// from its properties.
//
// Takes analysisContext (*AnalysisContext) which provides the symbol table and source
// path.
// Takes n (*ast_domain.Identifier) which is the identifier to look up.
// Takes location (ast_domain.Location) which is where the identifier appears.
//
// Returns *ast_domain.GoGeneratorAnnotation which holds the resolved symbol data for code
// generation.
// Returns bool which is true if the symbol was found, false otherwise.
func (tr *TypeResolver) tryResolveSymbol(ctx context.Context, analysisContext *AnalysisContext, n *ast_domain.Identifier, location ast_domain.Location) (*ast_domain.GoGeneratorAnnotation, bool) {
	if symbol, found := analysisContext.Symbols.Find(n.Name); found {
		stringability, isPointer := tr.determineStringability(ctx, analysisContext, symbol.TypeInfo)

		var sourceInvocationKey *string
		if symbol.SourceInvocationKey != "" {
			sourceInvocationKey = &symbol.SourceInvocationKey
		}

		annotation := &ast_domain.GoGeneratorAnnotation{}
		annotation.BaseCodeGenVarName = &symbol.CodeGenVarName
		annotation.ResolvedType = symbol.TypeInfo
		annotation.Symbol = &ast_domain.ResolvedSymbol{
			Name:                symbol.Name,
			ReferenceLocation:   location,
			DeclarationLocation: ast_domain.Location{},
		}
		annotation.OriginalSourcePath = &analysisContext.SFCSourcePath
		annotation.SourceInvocationKey = sourceInvocationKey
		annotation.Stringability = stringability
		annotation.IsPointerToStringable = isPointer
		return annotation, true
	}

	return nil, false
}

// resolvePackageMember resolves a member access on an imported package.
//
// Takes analysisContext (*AnalysisContext) which provides the analysis state.
// Takes packageAlias (string) which is the package alias used in the source.
// Takes prop (*ast_domain.Identifier) which is the member being accessed.
// Takes n (*ast_domain.MemberExpression) which is the full member expression node.
// Takes location (ast_domain.Location) which is the source location for errors.
// Takes depth (int) which tracks how deep the call stack is for tracing.
//
// Returns *ast_domain.GoGeneratorAnnotation which contains the resolved type information,
// or a fallback annotation if resolution fails.
func (tr *TypeResolver) resolvePackageMember(
	ctx context.Context,
	analysisContext *AnalysisContext,
	packageAlias string,
	prop *ast_domain.Identifier,
	n *ast_domain.MemberExpression,
	location ast_domain.Location,
	depth int,
) *ast_domain.GoGeneratorAnnotation {
	ctx, l := logger_domain.From(ctx, log)
	l.Trace(ctx, "Enter resolvePackageMember",
		logger_domain.String("pkg", packageAlias),
		logger_domain.String("member", prop.Name),
		logger_domain.Int(logKeyDepth, depth))

	if packageAlias == "" {
		return newFallbackAnnotation()
	}

	canonicalPath := tr.inspector.GetImportsForFile(analysisContext.CurrentGoFullPackagePath, analysisContext.CurrentGoSourcePath)[packageAlias]

	if tr.inspector.FindFuncSignature(packageAlias, prop.Name, analysisContext.CurrentGoFullPackagePath, analysisContext.CurrentGoSourcePath) != nil {
		l.Trace(ctx, "Found function in package",
			logger_domain.String("func", prop.Name),
			logger_domain.String("pkg", packageAlias))
		return newPackageFunctionAnnotation(packageMemberAnnotationParams{
			typeExpr:      nil,
			packageAlias:  packageAlias,
			canonicalPath: canonicalPath,
			canonicalType: "",
			memberName:    prop.Name,
			loc:           location,
			defLine:       0,
			defColumn:     0,
			isConst:       false,
		})
	}

	if variable := tr.inspector.FindPackageVariable(packageAlias, prop.Name, analysisContext.CurrentGoFullPackagePath, analysisContext.CurrentGoSourcePath); variable != nil {
		return tr.packageVariableAnnotation(ctx, analysisContext, variable, packageAlias, canonicalPath, prop.Name, location)
	}

	message := fmt.Sprintf("Undefined symbol '%s' in package '%s'", prop.Name, packageAlias)
	l.Trace(ctx, logKeyDiagnostic, logger_domain.String(logKeyMessage, message))
	analysisContext.addDiagnosticForExpression(ast_domain.Error, message, n, location.Add(n.RelativeLocation), n.GoAnnotations, annotator_dto.CodeUndefinedMember)
	return newFallbackAnnotation()
}

// tryInferFromArrayLiteral gets the item type from the first element of an array literal.
//
// Takes analysisContext (*AnalysisContext) which provides the context for analysis.
// Takes collectionExpr (ast_domain.Expression) which is the expression to check for an
// array literal type.
//
// Returns *ast_domain.ResolvedTypeInfo which contains the type of the first element, or
// nil if the expression is not an array literal.
func (tr *TypeResolver) tryInferFromArrayLiteral(ctx context.Context, analysisContext *AnalysisContext, collectionExpr ast_domain.Expression) *ast_domain.ResolvedTypeInfo {
	arrayLit, isArrayLit := collectionExpr.(*ast_domain.ArrayLiteral)
	if !isArrayLit {
		return nil
	}

	if len(arrayLit.Elements) > 0 {
		firstElementAnn := tr.Resolve(ctx, analysisContext, arrayLit.Elements[0], ast_domain.Location{})
		if firstElementAnn != nil && firstElementAnn.ResolvedType != nil {
			return firstElementAnn.ResolvedType
		}
	}

	return tr.newResolvedTypeInfo(analysisContext, goast.NewIdent(typeAny))
}

// determineItemTypeFromCollectionType finds the item type of a collection.
//
// Takes analysisContext (*AnalysisContext) which provides the current analysis context.
// Takes collectionTypeInfo (*ast_domain.ResolvedTypeInfo) which describes the collection
// type to get the item type from.
//
// Returns *ast_domain.ResolvedTypeInfo which describes the item type of the collection,
// or nil if the type cannot be indexed.
func (tr *TypeResolver) determineItemTypeFromCollectionType(ctx context.Context, analysisContext *AnalysisContext, collectionTypeInfo *ast_domain.ResolvedTypeInfo) *ast_domain.ResolvedTypeInfo {
	collectionTypeInfo = tr.rangeTypeInfo(ctx, analysisContext, collectionTypeInfo)
	effectiveCtx := tr.collectionPartContext(analysisContext, collectionTypeInfo)

	underlyingType := tr.resolveUnderlyingTypeAST(ctx, collectionTypeInfo.TypeExpression, collectionTypeInfo.CanonicalTypeString, effectiveCtx.CurrentGoSourcePath)

	if star, ok := underlyingType.(*goast.StarExpr); ok {
		underlyingType = star.X
	}

	switch t := underlyingType.(type) {
	case *goast.ArrayType:
		return tr.resolveCollectionElementType(effectiveCtx, t.Elt, collectionTypeInfo)
	case *goast.MapType:
		return tr.resolveCollectionElementType(effectiveCtx, t.Value, collectionTypeInfo)
	case *goast.Ident:
		if t.Name == typeString {
			return newSimpleTypeInfo(goast.NewIdent(typeRune))
		}
	}

	return nil
}

// resolveCollectionElementType resolves the element type and copies the package path from
// the collection if needed.
//
// Takes ctx (*AnalysisContext) which provides the current analysis state.
// Takes elementType (goast.Expr) which is the element type to resolve.
// Takes collectionTypeInfo (*ast_domain.ResolvedTypeInfo) which is the resolved type info
// for the parent collection.
//
// Returns *ast_domain.ResolvedTypeInfo which is the resolved element type.
func (tr *TypeResolver) resolveCollectionElementType(ctx *AnalysisContext, elementType goast.Expr, collectionTypeInfo *ast_domain.ResolvedTypeInfo) *ast_domain.ResolvedTypeInfo {
	result := tr.newResolvedTypeInfo(ctx, elementType)
	tr.inheritPackagePathFromCollection(result, elementType, collectionTypeInfo)
	if result != nil {
		_, result.CanonicalTypeString = tr.collectionPartCanonicals(collectionTypeInfo)
	}
	return result
}

// inheritPackagePathFromCollection copies the package path from a collection type to the
// result when the result does not have its own package path.
//
// Takes result (*ast_domain.ResolvedTypeInfo) which receives the package path.
// Takes elementType (goast.Expr) which is the type expression of the element.
// Takes collectionTypeInfo (*ast_domain.ResolvedTypeInfo) which provides the package path
// to copy.
func (*TypeResolver) inheritPackagePathFromCollection(result *ast_domain.ResolvedTypeInfo, elementType goast.Expr, collectionTypeInfo *ast_domain.ResolvedTypeInfo) {
	if result.CanonicalPackagePath != "" || result.PackageAlias == "" || collectionTypeInfo.CanonicalPackagePath == "" {
		return
	}

	_, elementPackageAlias, _ := inspector_domain.DeconstructTypeExpr(elementType)

	if elementPackageAlias == result.PackageAlias {
		result.CanonicalPackagePath = collectionTypeInfo.CanonicalPackagePath
	}
}

// newResolvedTypeInfo is the single, authoritative function for creating a
// fully-populated ResolvedTypeInfo.
//
// Takes ctx (*AnalysisContext) which provides the current file and package context for
// resolving imports.
// Takes typeExpr (goast.Expr) which is the type expression to resolve.
//
// Returns *ast_domain.ResolvedTypeInfo which contains the resolved type with its
// canonical package path, or nil if typeExpr is nil.
func (tr *TypeResolver) newResolvedTypeInfo(ctx *AnalysisContext, typeExpr goast.Expr) *ast_domain.ResolvedTypeInfo {
	if typeExpr == nil {
		return nil
	}

	if identifier, ok := typeExpr.(*goast.Ident); ok && (typefacts.IsPredeclared(identifier.Name) || typefacts.IsTypeExpressionKeyword(identifier.Name)) {
		info := ast_domain.ResolvedTypeInfo{}
		info.TypeExpression = typeExpr
		return &info
	}

	_, localAlias, _ := inspector_domain.DeconstructTypeExpr(typeExpr)

	finalAlias := localAlias
	if finalAlias == "" {
		finalAlias = ctx.CurrentGoPackageName
	}

	imports := tr.inspector.GetImportsForFile(ctx.CurrentGoFullPackagePath, ctx.CurrentGoSourcePath)
	canonicalPath := imports[finalAlias]

	if canonicalPath == "" && localAlias != "" {
		typeName, _, _ := inspector_domain.DeconstructTypeExpr(typeExpr)
		canonicalPath = findPackagePathDefiningType(tr.inspector.GetAllPackages(), localAlias, typeName)
	}

	return &ast_domain.ResolvedTypeInfo{
		TypeExpression:          typeExpr,
		PackageAlias:            finalAlias,
		CanonicalPackagePath:    canonicalPath,
		CanonicalTypeString:     "",
		IsSynthetic:             false,
		IsExportedPackageSymbol: false,
		InitialPackagePath:      "",
		InitialFilePath:         "",
		UnderlyingTypeString:    "",
	}
}

// findPackagePathDefiningType returns the smallest import path whose package name and
// declared type match.
//
// Takes packages (map[string]*inspector_dto.Package) which maps import paths to the
// loaded packages.
// Takes packageName (string) which is the package name to match.
// Takes typeName (string) which is the type the package must declare.
//
// Returns string which is the matching import path, or empty when none matches.
func findPackagePathDefiningType(packages map[string]*inspector_dto.Package, packageName, typeName string) string {
	var found string
	for packagePath, pkg := range packages {
		if pkg.Name != packageName || (found != "" && packagePath >= found) {
			continue
		}
		if _, hasType := pkg.NamedTypes[typeName]; hasType {
			found = packagePath
		}
	}
	return found
}

// validateCallArguments validates function call arguments against a function signature by
// checking argument count and each argument's type compatibility.
//
// Takes analysisContext (*AnalysisContext) which collects diagnostics.
// Takes n (*ast_domain.CallExpression) which is the call expression to validate.
// Takes sig (*inspector_dto.FunctionSignature) which describes the expected parameters. A
// nil signature skips validation.
// Takes argAnns ([]*ast_domain.GoGeneratorAnnotation) which provides resolved type
// information for each argument.
// Takes baseAnn (*ast_domain.GoGeneratorAnnotation) which is the annotation for the
// function being called.
// Takes location (ast_domain.Location) which is the source position for error reporting.
func (*TypeResolver) validateCallArguments(
	ctx context.Context,
	analysisContext *AnalysisContext,
	n *ast_domain.CallExpression,
	sig *inspector_dto.FunctionSignature,
	argAnns []*ast_domain.GoGeneratorAnnotation,
	baseAnn *ast_domain.GoGeneratorAnnotation,
	location ast_domain.Location,
) {
	if sig == nil {
		return
	}

	isVariadic := isSignatureVariadic(sig)

	if !validateArgumentCount(ctx, analysisContext, n, sig, isVariadic, location) {
		return
	}

	for i, sourceAnn := range argAnns[:min(len(argAnns), len(n.Args))] {
		argExpr := n.Args[i]
		if sourceAnn == nil || sourceAnn.ResolvedType == nil || sourceAnn.ResolvedType.TypeExpression == nil {
			continue
		}

		validateSingleArgument(ctx, &argumentValidationContext{
			ctx:        analysisContext,
			callExpr:   n,
			signature:  sig,
			argExpr:    argExpr,
			sourceAnn:  sourceAnn,
			baseAnn:    baseAnn,
			argIndex:   i,
			isVariadic: isVariadic,
			location:   location,
		})
	}
}

// argumentValidationContext holds the data needed to check argument types.
type argumentValidationContext struct {
	// ctx collects the diagnostics reported during validation.
	ctx *AnalysisContext

	// callExpr is the function call expression being validated.
	callExpr *ast_domain.CallExpression

	// signature holds the function signature being checked.
	signature *inspector_dto.FunctionSignature

	// argExpr is the AST expression node for the argument being checked.
	argExpr ast_domain.Expression

	// sourceAnn is the annotation for the source expression being checked.
	sourceAnn *ast_domain.GoGeneratorAnnotation

	// baseAnn is the generator annotation to validate, or nil if none exists.
	baseAnn *ast_domain.GoGeneratorAnnotation

	// argIndex is the zero-based position of the argument being checked.
	argIndex int

	// isVariadic indicates whether variadic arguments are accepted.
	isVariadic bool

	// location is the position of the argument in the source code.
	location ast_domain.Location
}

// buildAnnotationFromSignatureResult creates a type annotation from the return values of
// a function signature.
//
// Takes analysisContext (*AnalysisContext) which provides the analysis context.
// Takes sig (*inspector_dto.FunctionSignature) which contains the function signature to
// process.
// Takes baseAnn (*ast_domain.GoGeneratorAnnotation) which is the base annotation to build
// upon.
// Takes methodInfo (*inspector_dto.Method) which provides method details.
//
// Returns *ast_domain.GoGeneratorAnnotation which is a nil type annotation when the
// signature has no results, or a return type annotation when results are present.
func (tr *TypeResolver) buildAnnotationFromSignatureResult(
	ctx context.Context,
	analysisContext *AnalysisContext,
	sig *inspector_dto.FunctionSignature,
	baseAnn *ast_domain.GoGeneratorAnnotation,
	methodInfo *inspector_dto.Method,
) *ast_domain.GoGeneratorAnnotation {
	if len(sig.Results) == 0 {
		return newNilTypeAnnotation()
	}

	return tr.buildReturnTypeAnnotation(ctx, analysisContext, sig, baseAnn, methodInfo)
}

// buildReturnTypeAnnotation constructs an annotation from a function's return type.
//
// Takes analysisContext (*AnalysisContext) which provides the analysis context.
// Takes sig (*inspector_dto.FunctionSignature) which contains the function signature with
// return type information.
// Takes baseAnn (*ast_domain.GoGeneratorAnnotation) which provides the base annotation
// for package alias resolution.
// Takes methodInfo (*inspector_dto.Method) which supplies method metadata for path
// resolution.
//
// Returns *ast_domain.GoGeneratorAnnotation which contains the resolved type information
// and stringability details.
func (tr *TypeResolver) buildReturnTypeAnnotation(
	ctx context.Context,
	analysisContext *AnalysisContext,
	sig *inspector_dto.FunctionSignature,
	baseAnn *ast_domain.GoGeneratorAnnotation,
	methodInfo *inspector_dto.Method,
) *ast_domain.GoGeneratorAnnotation {
	returnType := inspector_domain.FirstResultExpression(sig)
	newPackageAlias := ""
	if baseAnn != nil && baseAnn.ResolvedType != nil {
		newPackageAlias = getPackageAliasFromType(returnType, baseAnn.ResolvedType.PackageAlias)
	}

	canonicalPackagePath, fromSignature := returnTypeCanonicalPath(sig, newPackageAlias)
	if !fromSignature {
		canonicalPackagePath = tr.resolveReturnTypeCanonicalPath(ctx, analysisContext, returnType, newPackageAlias, methodInfo)
	}
	resolvedTypeInfo := &ast_domain.ResolvedTypeInfo{
		TypeExpression:          returnType,
		PackageAlias:            newPackageAlias,
		CanonicalPackagePath:    canonicalPackagePath,
		CanonicalTypeString:     signatureResultCanonical(sig, 0),
		IsSynthetic:             false,
		IsExportedPackageSymbol: false,
		InitialPackagePath:      "",
		InitialFilePath:         "",
		UnderlyingTypeString:    "",
	}
	stringability, isPointer := tr.determineStringability(ctx, analysisContext, resolvedTypeInfo)

	annotation := newAnnotationWithTypeAndStringability(resolvedTypeInfo, stringability)
	annotation.IsPointerToStringable = isPointer
	return annotation
}

// resolveReturnTypeCanonicalPath resolves the canonical package path for a return type.
//
// Takes analysisContext (*AnalysisContext) which provides the current analysis state for
// fallback context.
// Takes packageAlias (string) which is the package alias extracted from the return type
// expression.
// Takes methodInfo (*inspector_dto.Method) which provides the method's defining context
// for alias resolution, or nil for caller context.
//
// Returns string which is the canonical package path for the return type, or empty if the
// alias cannot be resolved.
func (tr *TypeResolver) resolveReturnTypeCanonicalPath(
	ctx context.Context,
	analysisContext *AnalysisContext,
	_ goast.Expr,
	packageAlias string,
	methodInfo *inspector_dto.Method,
) string {
	ctx, l := logger_domain.From(ctx, log)
	if packageAlias == "" {
		return ""
	}

	var importerPackagePath, importerFilePath string
	if methodInfo != nil && methodInfo.DefinitionFilePath != "" {
		importerPackagePath = methodInfo.DeclaringPackagePath
		importerFilePath = methodInfo.DefinitionFilePath
		l.Trace(ctx, "[resolveReturnTypeCanonicalPath] Using method's defining context",
			logger_domain.String("packageAlias", packageAlias),
			logger_domain.String("methodPackage", importerPackagePath),
			logger_domain.String("methodFile", importerFilePath),
		)
	} else {
		importerPackagePath = analysisContext.CurrentGoFullPackagePath
		importerFilePath = analysisContext.CurrentGoSourcePath
		l.Trace(ctx, "[resolveReturnTypeCanonicalPath] Using caller's context (no method info)",
			logger_domain.String("packageAlias", packageAlias),
			logger_domain.String("callerPackage", importerPackagePath),
			logger_domain.String("callerFile", importerFilePath),
		)
	}

	canonicalPath := tr.inspector.ResolvePackageAlias(packageAlias, importerPackagePath, importerFilePath)
	l.Trace(ctx, "[resolveReturnTypeCanonicalPath] Resolved canonical path",
		logger_domain.String("packageAlias", packageAlias),
		logger_domain.String("canonicalPath", canonicalPath),
	)
	return canonicalPath
}

// diagnoseCallFailure logs details when a call cannot be resolved and returns a fallback
// annotation.
//
// Takes analysisContext (*AnalysisContext) which provides the analysis state.
// Takes n (*ast_domain.CallExpression) which is the call that could not be resolved.
// Takes calleeAnn (*ast_domain.GoGeneratorAnnotation) which is the callee annotation if
// known.
// Takes location (ast_domain.Location) which is the source location of the call.
// Takes depth (int) which tracks how deep the analysis has gone.
//
// Returns *ast_domain.GoGeneratorAnnotation which is a fallback annotation.
func (tr *TypeResolver) diagnoseCallFailure(
	ctx context.Context,
	analysisContext *AnalysisContext,
	n *ast_domain.CallExpression,
	calleeAnn *ast_domain.GoGeneratorAnnotation,
	location ast_domain.Location,
	depth int,
) *ast_domain.GoGeneratorAnnotation {
	ctx, l := logger_domain.From(ctx, log)
	if l.Enabled(ctx, logger_domain.LevelTrace) {
		l.Trace(ctx, "Enter diagnoseCallFailure", logger_domain.String("callee", n.Callee.String()), logger_domain.Int(logKeyDepth, depth))
	}

	fallback := newFallbackAnnotation()

	if diagnoseNonCallableExpression(ctx, analysisContext, n, calleeAnn, location) {
		return fallback
	}

	message := tr.buildUndefinedCalleeMessage(ctx, analysisContext, n)
	l.Trace(ctx, logKeyDiagnostic, logger_domain.String(logKeyMessage, message))
	analysisContext.addDiagnosticForExpression(ast_domain.Error, message, n.Callee, location.Add(n.Callee.GetRelativeLocation()), n.GoAnnotations, annotator_dto.CodeInvalidFunctionCall)
	return fallback
}

// buildUndefinedCalleeMessage builds an error message for a call to a function or method
// that cannot be found.
//
// Takes analysisContext (*AnalysisContext) which provides the analysis context.
// Takes n (*ast_domain.CallExpression) which is the call expression with the unknown
// callee.
//
// Returns string which is the error message, with a suggestion if one is found.
func (tr *TypeResolver) buildUndefinedCalleeMessage(ctx context.Context, analysisContext *AnalysisContext, n *ast_domain.CallExpression) string {
	message := fmt.Sprintf("Could not find definition for function/method '%s'", n.Callee.String())

	suggestion := tr.findCallSuggestion(ctx, analysisContext, n.Callee)
	if suggestion != "" {
		message += fmt.Sprintf(". Did you mean '%s'?", suggestion)
	}

	return message
}

// findCallSuggestion finds a suggestion for a mistyped function call.
//
// Takes analysisContext (*AnalysisContext) which holds the current analysis state.
// Takes callee (ast_domain.Expression) which is the mistyped callee.
//
// Returns string which is the suggested correction, or empty if none found.
func (tr *TypeResolver) findCallSuggestion(ctx context.Context, analysisContext *AnalysisContext, callee ast_domain.Expression) string {
	if baseIdent, isIdent := callee.(*ast_domain.Identifier); isIdent {
		return tr.findIdentifierCallSuggestion(analysisContext, baseIdent.Name)
	}

	if member, isMember := callee.(*ast_domain.MemberExpression); isMember {
		return tr.findMemberCallSuggestion(ctx, analysisContext, member)
	}

	return ""
}

// findIdentifierCallSuggestion finds a suggestion for a mistyped function name.
//
// Takes ctx (*AnalysisContext) which provides the symbols to search.
// Takes name (string) which is the mistyped function name to match.
//
// Returns string which is the closest matching function name, or empty if no match is
// found.
func (*TypeResolver) findIdentifierCallSuggestion(ctx *AnalysisContext, name string) string {
	var functionSymbols []string
	for symbol := range ctx.Symbols.CurrentScopeSymbols() {
		if typeIdent, isIdent := symbol.TypeInfo.TypeExpression.(*goast.Ident); isIdent && typeIdent.Name == typeFunction {
			functionSymbols = append(functionSymbols, symbol.Name)
		}
	}
	return findClosestMatch(name, functionSymbols)
}

// findMemberCallSuggestion finds a suggestion for a misspelt method name.
//
// Takes analysisContext (*AnalysisContext) which provides the current analysis state.
// Takes member (*ast_domain.MemberExpression) which is the member expression to find
// suggestions for.
//
// Returns string which is the closest matching method name, or empty if none is found.
func (tr *TypeResolver) findMemberCallSuggestion(ctx context.Context, analysisContext *AnalysisContext, member *ast_domain.MemberExpression) string {
	baseAnn := getAnnotationFromExpression(member.Base)
	if baseAnn == nil || baseAnn.ResolvedType == nil || baseAnn.ResolvedType.TypeExpression == nil {
		return ""
	}

	propName := getPropertyName(member)
	candidates := tr.inspector.GetAllFieldsAndMethods(
		ctx,
		baseAnn.ResolvedType.TypeExpression,
		analysisContext.CurrentGoFullPackagePath,
		analysisContext.CurrentGoSourcePath,
	)

	return findClosestMatch(propName, candidates)
}

// parseSignatureFromFuncType extracts parameter and result types from an AST function
// type node.
//
// Takes fnType (*goast.FuncType) which is the function type node to parse.
// Takes packageAlias (string) which is the package alias prefix for type names.
//
// Returns *inspector_dto.FunctionSignature which contains the parsed parameter and result
// type strings, or nil when fnType is nil.
func (*TypeResolver) parseSignatureFromFuncType(fnType *goast.FuncType, packageAlias string) *inspector_dto.FunctionSignature {
	if fnType == nil {
		return nil
	}
	return &inspector_dto.FunctionSignature{
		Params:               parseFieldListTypeStrings(fnType.Params, packageAlias),
		Results:              parseFieldListTypeStrings(fnType.Results, packageAlias),
		CanonicalParams:      nil,
		CanonicalResults:     nil,
		ParamNames:           nil,
		TypeParamNames:       nil,
		TypeParamConstraints: nil,
	}
}

// newFallbackAnnotation creates a default GoGeneratorAnnotation with 'any' type.
//
// Returns *ast_domain.GoGeneratorAnnotation which is a minimal valid annotation with only
// the ResolvedType field set.
func newFallbackAnnotation() *ast_domain.GoGeneratorAnnotation {
	return newAnnotationWithType(newSimpleTypeInfo(goast.NewIdent(typeAny)))
}

// newPackageFunctionAnnotation creates an annotation for a package-level function
// reference.
//
// Takes p (packageMemberAnnotationParams) which provides the package alias, canonical
// path, member name, and location for the annotation.
//
// Returns *ast_domain.GoGeneratorAnnotation which contains the function reference with
// its resolved type and symbol details.
func newPackageFunctionAnnotation(p packageMemberAnnotationParams) *ast_domain.GoGeneratorAnnotation {
	annotation := ast_domain.GoGeneratorAnnotation{}
	annotation.BaseCodeGenVarName = &p.packageAlias
	annotation.ResolvedType = &ast_domain.ResolvedTypeInfo{
		TypeExpression:          goast.NewIdent(typeFunction),
		PackageAlias:            p.packageAlias,
		CanonicalPackagePath:    p.canonicalPath,
		CanonicalTypeString:     "",
		IsSynthetic:             false,
		IsExportedPackageSymbol: false,
		InitialPackagePath:      "",
		InitialFilePath:         "",
		UnderlyingTypeString:    "",
	}
	annotation.Symbol = &ast_domain.ResolvedSymbol{
		Name:                p.memberName,
		ReferenceLocation:   p.loc,
		DeclarationLocation: ast_domain.Location{},
	}
	return &annotation
}

// packageVariableAnnotation records an imported variable or constant and maps its
// declaration in a virtual Go file back to the component source.
//
// Takes analysisContext (*AnalysisContext) which provides the logger.
// Takes variable (*inspector_dto.Variable) which is the package-level variable.
// Takes packageAlias (string) which is the alias the package is imported under.
// Takes canonicalPath (string) which is the package's import path.
// Takes memberName (string) which is the variable's name.
// Takes location (ast_domain.Location) which is where the variable is referenced.
//
// Returns *ast_domain.GoGeneratorAnnotation which holds the variable's type and symbol.
func (tr *TypeResolver) packageVariableAnnotation(
	ctx context.Context,
	analysisContext *AnalysisContext,
	variable *inspector_dto.Variable,
	packageAlias, canonicalPath, memberName string,
	location ast_domain.Location,
) *ast_domain.GoGeneratorAnnotation {
	ctx, l := logger_domain.From(ctx, log)
	l.Trace(ctx, "Found variable in package",
		logger_domain.String("var", memberName),
		logger_domain.String("pkg", packageAlias),
		logger_domain.String("type", variable.TypeString))
	declaration := ast_domain.Location{Line: safeconv.IntToInt32(variable.DefinitionLine), Column: safeconv.IntToInt32(variable.DefinitionColumn)}
	if variable.DefinedInFilePath != "" {
		declaration = tr.unmapVirtualLocationToOriginal(analysisContext, variable.DefinedInFilePath, declaration)
	}
	annotation := newPackageVariableAnnotation(packageMemberAnnotationParams{
		typeExpr:      inspector_domain.VariableTypeExpression(variable),
		packageAlias:  packageAlias,
		canonicalPath: canonicalPath,
		canonicalType: variable.CanonicalTypeString,
		memberName:    memberName,
		loc:           location,
		defLine:       int(declaration.Line),
		defColumn:     int(declaration.Column),
		isConst:       variable.IsConst,
	})
	if variable.DefinedInFilePath != "" {
		annotation.GeneratedSourcePath = new(variable.DefinedInFilePath)
	}
	return annotation
}

// newPackageVariableAnnotation creates an annotation for a package-level variable
// reference.
//
// Takes p (packageMemberAnnotationParams) which holds the package member details such as
// type, location, and whether it is a constant.
//
// Returns *ast_domain.GoGeneratorAnnotation which contains the resolved type and symbol
// data for the variable.
func newPackageVariableAnnotation(p packageMemberAnnotationParams) *ast_domain.GoGeneratorAnnotation {
	annotation := ast_domain.GoGeneratorAnnotation{}
	annotation.BaseCodeGenVarName = &p.packageAlias
	annotation.ResolvedType = &ast_domain.ResolvedTypeInfo{
		TypeExpression:          p.typeExpr,
		PackageAlias:            p.packageAlias,
		CanonicalPackagePath:    p.canonicalPath,
		CanonicalTypeString:     p.canonicalType,
		IsSynthetic:             false,
		IsExportedPackageSymbol: false,
		InitialPackagePath:      "",
		InitialFilePath:         "",
		UnderlyingTypeString:    "",
	}
	annotation.Symbol = &ast_domain.ResolvedSymbol{
		Name:              p.memberName,
		ReferenceLocation: p.loc,
		DeclarationLocation: ast_domain.Location{
			Line:   safeconv.IntToInt32(p.defLine),
			Column: safeconv.IntToInt32(p.defColumn),
		},
	}
	annotation.IsStatic = p.isConst
	annotation.IsStructurallyStatic = p.isConst
	return &annotation
}

// isSignatureVariadic checks whether a function signature has a variadic parameter.
//
// Takes sig (*inspector_dto.FunctionSignature) which provides the function signature to
// check.
//
// Returns bool which is true if the last parameter starts with "...".
func isSignatureVariadic(sig *inspector_dto.FunctionSignature) bool {
	if len(sig.Params) == 0 {
		return false
	}
	return strings.HasPrefix(sig.Params[len(sig.Params)-1], "...")
}

// validateArgumentCount checks that the number of arguments in a function call matches
// the expected count from the function signature.
//
// Takes analysisContext (*AnalysisContext) which provides the analysis state.
// Takes n (*ast_domain.CallExpression) which is the call expression to check.
// Takes sig (*inspector_dto.FunctionSignature) which defines the expected parameters.
// Takes isVariadic (bool) which shows whether a variable number of arguments is
// supported.
// Takes location (ast_domain.Location) which is the source location for errors.
//
// Returns bool which is true when the argument count is valid.
func validateArgumentCount(
	ctx context.Context,
	analysisContext *AnalysisContext,
	n *ast_domain.CallExpression,
	sig *inspector_dto.FunctionSignature,
	isVariadic bool,
	location ast_domain.Location,
) bool {
	ctx, l := logger_domain.From(ctx, log)
	if isVariadic {
		minArgs := len(sig.Params) - 1
		if len(n.Args) < minArgs {
			message := fmt.Sprintf("Incorrect number of arguments for call to '%s': expected at least %d, but got %d", n.Callee.String(), minArgs, len(n.Args))
			l.Trace(ctx, logKeyDiagnostic, logger_domain.String(logKeyMessage, message))
			analysisContext.addDiagnosticForExpression(ast_domain.Error, message, n, location.Add(n.RelativeLocation), n.GoAnnotations, annotator_dto.CodeInvalidFunctionCall)
			return false
		}
		return true
	}

	if len(n.Args) != len(sig.Params) {
		message := fmt.Sprintf("Incorrect number of arguments for call to '%s': expected %d, but got %d", n.Callee.String(), len(sig.Params), len(n.Args))
		l.Trace(ctx, logKeyDiagnostic, logger_domain.String(logKeyMessage, message))
		analysisContext.addDiagnosticForExpression(ast_domain.Error, message, n, location.Add(n.RelativeLocation), n.GoAnnotations, annotator_dto.CodeInvalidFunctionCall)
		return false
	}
	return true
}

// validateSingleArgument checks that a single argument can be assigned to its matching
// parameter type.
//
// Takes params (*argumentValidationContext) which holds the argument, its expected type
// from the function signature, and the context for reporting any type mismatch errors.
func validateSingleArgument(ctx context.Context, params *argumentValidationContext) {
	ctx, l := logger_domain.From(ctx, log)
	destParamType := getExpectedParamType(params.signature, params.argIndex, params.isVariadic)
	destTypeExpr := inspector_domain.ParseTypeExpression(destParamType)

	destPackageAlias := params.ctx.CurrentGoPackageName
	if params.baseAnn != nil && params.baseAnn.ResolvedType != nil {
		destPackageAlias = getPackageAliasFromType(destTypeExpr, params.baseAnn.ResolvedType.PackageAlias)
	}
	destInfo := newSimpleTypeInfoWithAlias(destTypeExpr, destPackageAlias)
	destInfo.CanonicalTypeString = expectedParamCanonical(params.signature, params.argIndex, params.isVariadic)

	sourceTypeString := goastutil.ASTToTypeString(params.sourceAnn.ResolvedType.TypeExpression, params.sourceAnn.ResolvedType.PackageAlias)
	l.Trace(ctx, "Validating call argument",
		logger_domain.Int("argIndex", params.argIndex+1),
		logger_domain.String("sourceType", sourceTypeString),
		logger_domain.String("destParamType", destParamType))

	if !isAssignable(params.sourceAnn.ResolvedType, destInfo) {
		expectedTypeForError := getExpectedTypeForError(params.signature, params.argIndex, params.isVariadic)
		message := fmt.Sprintf("Cannot use type '%s' as argument %d of type '%s' in call to '%s'", sourceTypeString, params.argIndex+1, expectedTypeForError, params.callExpr.Callee.String())
		l.Trace(ctx, logKeyDiagnostic, logger_domain.String(logKeyMessage, message))
		params.ctx.addDiagnosticForExpression(
			ast_domain.Error, message, params.argExpr,
			params.location.Add(params.argExpr.GetRelativeLocation()),
			params.callExpr.GoAnnotations, annotator_dto.CodeTypeMismatch,
		)
	}
}

// getExpectedParamType returns the expected parameter type for a given argument position.
//
// Takes sig (*inspector_dto.FunctionSignature) which holds the function signature with
// its parameter types.
// Takes argIndex (int) which is the zero-based position of the argument.
// Takes isVariadic (bool) which shows whether a variable number of arguments is
// supported.
//
// Returns string which is the parameter type. For variadic functions, the "..." prefix is
// removed when the argument is beyond the last fixed parameter.
func getExpectedParamType(sig *inspector_dto.FunctionSignature, argIndex int, isVariadic bool) string {
	if isVariadic && argIndex >= len(sig.Params)-1 {
		return strings.TrimPrefix(sig.Params[len(sig.Params)-1], "...")
	}
	return sig.Params[argIndex]
}

// getExpectedTypeForError returns the expected type for use in error messages.
//
// Takes sig (*inspector_dto.FunctionSignature) which holds the function signature with
// its parameter types.
// Takes argIndex (int) which is the position of the argument to look up.
// Takes isVariadic (bool) which shows whether a varying number of arguments is supported.
//
// Returns string which is the expected type, or empty if not found.
func getExpectedTypeForError(sig *inspector_dto.FunctionSignature, argIndex int, isVariadic bool) string {
	if argIndex < len(sig.Params) {
		return sig.Params[argIndex]
	}
	if isVariadic {
		return sig.Params[len(sig.Params)-1]
	}
	return ""
}

// newNilTypeAnnotation creates an annotation for a nil type.
//
// Returns *ast_domain.GoGeneratorAnnotation which has its ResolvedType set to the nil
// type identifier.
func newNilTypeAnnotation() *ast_domain.GoGeneratorAnnotation {
	return newAnnotationWithTypeAndStringability(
		&ast_domain.ResolvedTypeInfo{
			TypeExpression:          goast.NewIdent(typeNil),
			PackageAlias:            "",
			CanonicalPackagePath:    "",
			CanonicalTypeString:     "",
			IsSynthetic:             false,
			IsExportedPackageSymbol: false,
			InitialPackagePath:      "",
			InitialFilePath:         "",
			UnderlyingTypeString:    "",
		},
		int(inspector_dto.StringablePrimitive),
	)
}

// diagnoseNonCallableExpression reports an error when the callee exists but cannot be
// called.
//
// Takes analysisContext (*AnalysisContext) which provides the analysis state.
// Takes n (*ast_domain.CallExpression) which is the call expression being checked.
// Takes calleeAnn (*ast_domain.GoGeneratorAnnotation) which holds type details for the
// callee.
// Takes location (ast_domain.Location) which specifies where to report the error.
//
// Returns bool which is true if an error was reported, false otherwise.
func diagnoseNonCallableExpression(
	ctx context.Context,
	analysisContext *AnalysisContext,
	n *ast_domain.CallExpression,
	calleeAnn *ast_domain.GoGeneratorAnnotation,
	location ast_domain.Location,
) bool {
	ctx, l := logger_domain.From(ctx, log)
	if calleeAnn == nil || calleeAnn.ResolvedType == nil || calleeAnn.ResolvedType.TypeExpression == nil {
		return false
	}

	identifier, ok := calleeAnn.ResolvedType.TypeExpression.(*goast.Ident)
	if ok && identifier.Name == typeFunction {
		return false
	}

	typeName := goastutil.ASTToTypeString(calleeAnn.ResolvedType.TypeExpression, calleeAnn.ResolvedType.PackageAlias)
	message := fmt.Sprintf("Expression is not callable. '%s' is a value of type '%s', not a function or method", n.Callee.String(), typeName)
	l.Trace(ctx, logKeyDiagnostic, logger_domain.String(logKeyMessage, message))
	analysisContext.addDiagnosticForExpression(ast_domain.Error, message, n.Callee, location.Add(n.Callee.GetRelativeLocation()), n.GoAnnotations, annotator_dto.CodeInvalidFunctionCall)
	return true
}

// parseFieldListTypeStrings extracts type strings from an AST field list.
//
// Takes fieldList (*goast.FieldList) which contains the fields to parse.
// Takes packageAlias (string) which sets the package alias for type names.
//
// Returns []string which holds the type string for each field. When a field has more than
// one name, a separate entry is made for each name.
func parseFieldListTypeStrings(fieldList *goast.FieldList, packageAlias string) []string {
	if fieldList == nil {
		return nil
	}
	result := make([]string, 0, fieldList.NumFields())
	for _, field := range fieldList.List {
		typeString := goastutil.ASTToTypeString(field.Type, packageAlias)
		count := len(field.Names)
		if count == 0 {
			count = 1
		}
		for range count {
			result = append(result, typeString)
		}
	}
	return result
}
