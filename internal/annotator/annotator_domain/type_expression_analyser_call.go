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

	"piko.sh/goastutil"
	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/inspector/inspector_domain"
	"piko.sh/piko/internal/inspector/inspector_dto"
	"piko.sh/piko/internal/logger/logger_domain"
)

// resolveCallExpression converts a call expression to its generator annotation.
//
// Takes n (*ast_domain.CallExpression) which is the call expression to resolve.
//
// Returns *ast_domain.GoGeneratorAnnotation which describes the type that the call
// produces.
func (a *typeExpressionAnalyser) resolveCallExpression(ctx context.Context, n *ast_domain.CallExpression) *ast_domain.GoGeneratorAnnotation {
	ctx, l := logger_domain.From(ctx, log)
	l.Trace(ctx, "[TR-DEBUG] Enter resolveCallExpression", logger_domain.Int(logKeyDepth, a.depth), logger_domain.String(logKeyExpr, n.String()))

	if ann := a.tryResolveGetCollectionCall(ctx, n); ann != nil {
		return ann
	}

	argAnns := a.resolveCallArguments(ctx, n)

	resolution := a.resolveCallee(ctx, n, argAnns)

	if resolution.Found {
		return a.buildCallResult(ctx, n, resolution.Signature, argAnns, resolution.BaseAnn, resolution.MethodInfo)
	}

	return a.handleCallFailure(ctx, n, resolution.CalleeAnn)
}

// tryResolveGetCollectionCall checks if this is a GetCollection call and handles it.
//
// Takes n (*ast_domain.CallExpression) which is the call expression to check.
//
// Returns *ast_domain.GoGeneratorAnnotation which is the resolved annotation, nil if not
// a GetCollection call, or an empty annotation if resolution fails.
func (a *typeExpressionAnalyser) tryResolveGetCollectionCall(ctx context.Context, n *ast_domain.CallExpression) *ast_domain.GoGeneratorAnnotation {
	ctx, l := logger_domain.From(ctx, log)
	collectionAnn, isGetCollection := a.typeResolver.tryResolveGetCollectionCall(ctx, a.ctx, n, a.location)
	if !isGetCollection {
		return nil
	}

	if collectionAnn != nil {
		l.Trace(ctx, "[TR-DEBUG] Exit resolveCallExpression (GetCollection)",
			logger_domain.Int(logKeyDepth, a.depth),
			logger_domain.String(logKeyExpr, n.String()))
		return collectionAnn
	}

	l.Trace(ctx, "[TR-DEBUG] Exit resolveCallExpression (GetCollection failed)", logger_domain.Int(logKeyDepth, a.depth))
	return &ast_domain.GoGeneratorAnnotation{}
}

// resolveCallArguments resolves all arguments of a call expression.
//
// Takes n (*ast_domain.CallExpression) which is the call expression to analyse.
//
// Returns []*ast_domain.GoGeneratorAnnotation which contains the resolved annotations for
// each argument, in order.
func (a *typeExpressionAnalyser) resolveCallArguments(ctx context.Context, n *ast_domain.CallExpression) []*ast_domain.GoGeneratorAnnotation {
	ctx, l := logger_domain.From(ctx, log)
	argAnns := make([]*ast_domain.GoGeneratorAnnotation, len(n.Args))
	for i, argument := range n.Args {
		l.Trace(ctx, "Resolving argument", logger_domain.Int(logKeyDepth, a.depth), logger_domain.Int("argIndex", i+1), logger_domain.String("argument", argument.String()))
		argAnns[i] = a.typeResolver.resolveRecursive(ctx, a.ctx, argument, a.location, a.depth+1)
	}
	return argAnns
}

// calleeResolution holds the result of resolving a callee expression.
type calleeResolution struct {
	// Signature holds the function signature of the resolved callee.
	Signature *inspector_dto.FunctionSignature

	// BaseAnn is the annotation from the generator directive.
	BaseAnn *ast_domain.GoGeneratorAnnotation

	// CalleeAnn is the annotation for the function being called.
	CalleeAnn *ast_domain.GoGeneratorAnnotation

	// MethodInfo holds details about the resolved method.
	MethodInfo *inspector_dto.Method

	// Found indicates whether the callee was resolved.
	Found bool
}

// resolveCallee finds the function or method being called and returns its signature.
//
// Takes n (*ast_domain.CallExpression) which is the call expression to resolve.
// Takes argAnns ([]*ast_domain.GoGeneratorAnnotation) which provides the argument
// annotations for the call.
//
// Returns *calleeResolution which contains the resolved signature, annotations, and
// method info.
// Returns a not-found result when the callee cannot be resolved.
func (a *typeExpressionAnalyser) resolveCallee(ctx context.Context, n *ast_domain.CallExpression, argAnns []*ast_domain.GoGeneratorAnnotation) *calleeResolution {
	switch c := n.Callee.(type) {
	case *ast_domain.Identifier:
		idSig, idBaseAnn, idCalleeAnn, idFound := a.resolveIdentifierCallee(ctx, n, c, argAnns)
		return &calleeResolution{
			Signature:  idSig,
			BaseAnn:    idBaseAnn,
			CalleeAnn:  idCalleeAnn,
			MethodInfo: nil,
			Found:      idFound,
		}
	case *ast_domain.MemberExpression:
		return a.resolveMemberExprCallee(ctx, n, c)
	case *ast_domain.IndexExpression:
		return a.resolveGenericCallee(ctx, n, c, argAnns)
	}
	return &calleeResolution{}
}

// resolveGenericCallee handles a call whose callee carries explicit type arguments, such
// as store.Fetch[Post]("key").
//
// Takes n (*ast_domain.CallExpression) which is the call being resolved.
// Takes callee (*ast_domain.IndexExpression) which carries the type arguments.
// Takes argAnns ([]*ast_domain.GoGeneratorAnnotation) which provides the argument
// annotations for the call.
//
// Returns *calleeResolution holding the instantiated signature, or the uninstantiated
// resolution when the callee is not generic or the argument count does not match.
func (a *typeExpressionAnalyser) resolveGenericCallee(
	ctx context.Context,
	n *ast_domain.CallExpression,
	callee *ast_domain.IndexExpression,
	argAnns []*ast_domain.GoGeneratorAnnotation,
) *calleeResolution {
	ctx, l := logger_domain.From(ctx, log)
	baseCall := *n
	baseCall.Callee = callee.Base

	resolution := a.resolveCallee(ctx, &baseCall, argAnns)
	if !resolution.Found || resolution.Signature == nil {
		return resolution
	}

	typeArguments := typeArgumentExpressions(callee)
	instantiated := instantiateSignature(resolution.Signature, typeArguments)
	if instantiated == nil {
		return resolution
	}

	l.Trace(ctx, "[TR-DEBUG] Instantiated generic callee",
		logger_domain.String(logKeyExpr, n.String()))

	markTypeInstantiation(callee, typeArguments, &a.ctx.SFCSourcePath)

	result := *resolution
	result.Signature = instantiated

	return &result
}

// markTypeInstantiation records that an index expression carries type arguments rather
// than a runtime index, and annotates each type argument with the type it names.
//
// The generator emits the instantiation from these annotations, so the type arguments are
// parsed once, here.
//
// Takes callee (*ast_domain.IndexExpression) which is the instantiated generic callee.
// Takes typeArguments ([]goast.Expr) which are the parsed type arguments, in the order of
// the callee's indices.
// Takes sourcePath (*string) which is the component source the arguments are written in.
func markTypeInstantiation(callee *ast_domain.IndexExpression, typeArguments []goast.Expr, sourcePath *string) {
	annotation := callee.GetGoAnnotation()
	if annotation == nil {
		annotation = &ast_domain.GoGeneratorAnnotation{}
	}
	annotation.IsTypeInstantiation = true
	callee.SetGoAnnotation(annotation)

	for position, index := range typeArgumentIndices(callee) {
		index.SetGoAnnotation(newTypeArgumentAnnotation(typeArguments[position], sourcePath))
	}
}

// newTypeArgumentAnnotation builds the annotation of one explicit type argument.
//
// Takes typeArgument (goast.Expr) which is the parsed type argument.
// Takes sourcePath (*string) which is the component source the argument is written in.
//
// Returns *ast_domain.GoGeneratorAnnotation which records the named type.
func newTypeArgumentAnnotation(typeArgument goast.Expr, sourcePath *string) *ast_domain.GoGeneratorAnnotation {
	annotation := &ast_domain.GoGeneratorAnnotation{}
	annotation.OriginalSourcePath = sourcePath
	annotation.ResolvedType = newSimpleTypeInfo(typeArgument)
	return annotation
}

// typeArgumentIndices returns the index expressions that carry an instantiation's type
// arguments, in source order.
//
// Takes callee (*ast_domain.IndexExpression) which carries the type arguments.
//
// Returns []ast_domain.Expression which holds one expression per type argument.
func typeArgumentIndices(callee *ast_domain.IndexExpression) []ast_domain.Expression {
	if len(callee.Indices) > 0 {
		return callee.Indices
	}
	if callee.Index == nil {
		return nil
	}
	return []ast_domain.Expression{callee.Index}
}

// typeArgumentExpressions parses the type arguments of an index expression.
//
// Takes callee (*ast_domain.IndexExpression) which carries the type arguments.
//
// Returns []goast.Expr which holds one parsed type per argument, in source order, or nil
// when any argument is not a type.
func typeArgumentExpressions(callee *ast_domain.IndexExpression) []goast.Expr {
	indices := typeArgumentIndices(callee)
	arguments := make([]goast.Expr, 0, len(indices))
	for _, index := range indices {
		_, argument := templateTypeExpression(index)
		if argument == nil {
			return nil
		}
		arguments = append(arguments, argument)
	}
	return arguments
}

// instantiateSignature binds explicit type arguments to a generic signature's declared
// type parameters and rewrites its parameter and result type strings accordingly.
//
// Takes signature (*inspector_dto.FunctionSignature) which is the generic signature.
// Takes typeArguments ([]goast.Expr) which are the parsed explicit type arguments.
//
// Returns *inspector_dto.FunctionSignature which is the instantiated signature, or nil
// when the callee declares no type parameters or the argument count does not match.
func instantiateSignature(
	signature *inspector_dto.FunctionSignature,
	typeArguments []goast.Expr,
) *inspector_dto.FunctionSignature {
	if len(signature.TypeParamNames) == 0 || len(typeArguments) != len(signature.TypeParamNames) {
		return nil
	}

	substitutions := make(map[string]goast.Expr, len(typeArguments))
	for position, name := range signature.TypeParamNames {
		substitutions[name] = typeArguments[position]
	}

	return &inspector_dto.FunctionSignature{
		Params:               substituteTypeStrings(signature.Params, substitutions),
		ParamNames:           signature.ParamNames,
		Results:              substituteTypeStrings(signature.Results, substitutions),
		CanonicalParams:      nil,
		CanonicalResults:     nil,
		TypeParamNames:       nil,
		TypeParamConstraints: nil,
	}
}

// substituteTypeStrings rewrites each type string by replacing type parameter identifiers
// with their bound type arguments.
//
// Takes typeStrings ([]string) which are the type strings to rewrite.
// Takes substitutions (map[string]goast.Expr) which maps type parameter names to
// arguments.
//
// Returns []string which holds the rewritten type strings, or nil when there are none.
func substituteTypeStrings(typeStrings []string, substitutions map[string]goast.Expr) []string {
	if len(typeStrings) == 0 {
		return nil
	}
	return inspector_domain.SubstituteTypeStrings(typeStrings, substitutions)
}

// resolveIdentifierCallee handles calls where the callee is a simple identifier.
//
// Takes n (*ast_domain.CallExpression) which is the call expression to analyse.
// Takes c (*ast_domain.Identifier) which is the identifier being called.
// Takes argAnns ([]*ast_domain.GoGeneratorAnnotation) which contains the resolved
// argument annotations.
//
// Returns sig (*inspector_dto.FunctionSignature) which is the resolved function
// signature, or nil if not found.
// Returns baseAnn (*ast_domain.GoGeneratorAnnotation) which is the base annotation for
// the callee.
// Returns calleeAnn (*ast_domain.GoGeneratorAnnotation) which is the annotation resolved
// for the callee expression.
// Returns found (bool) which shows whether resolution succeeded.
func (a *typeExpressionAnalyser) resolveIdentifierCallee(ctx context.Context, n *ast_domain.CallExpression, c *ast_domain.Identifier, argAnns []*ast_domain.GoGeneratorAnnotation) (
	sig *inspector_dto.FunctionSignature, baseAnn, calleeAnn *ast_domain.GoGeneratorAnnotation, found bool,
) {
	calleeSymbol, isSymbol := a.ctx.Symbols.Find(c.Name)
	if !isSymbol {
		calleeAnn = a.typeResolver.resolveRecursive(ctx, a.ctx, n.Callee, a.location, a.depth+1)
		return nil, nil, calleeAnn, false
	}

	if identifier, ok := calleeSymbol.TypeInfo.TypeExpression.(*goast.Ident); ok && identifier.Name == typeBuiltInFunction {
		if ann := a.tryResolveBuiltInCall(ctx, n, c, &calleeSymbol, argAnns); ann != nil {
			return nil, ann, nil, true
		}
	}

	if identifier, ok := calleeSymbol.TypeInfo.TypeExpression.(*goast.Ident); ok && identifier.Name == typeNamedType {
		if ann := a.resolveTypeConversionCall(ctx, n, c, &calleeSymbol, argAnns); ann != nil {
			return nil, ann, nil, true
		}
	}

	calleeAnn = a.typeResolver.resolveRecursive(ctx, a.ctx, n.Callee, a.location, a.depth+1)
	baseAnn = calleeAnn

	if methodSig, methodBaseAnn, methodFound := a.tryResolveSymbolMethod(ctx, c); methodFound {
		return methodSig, methodBaseAnn, calleeAnn, true
	}

	if localSig := a.tryResolveLocalFunction(ctx, c.Name); localSig != nil {
		return localSig, baseAnn, calleeAnn, true
	}

	if inspectorSig := a.tryResolveInspectorFunction(ctx, c.Name); inspectorSig != nil {
		return inspectorSig, baseAnn, calleeAnn, true
	}

	return nil, baseAnn, calleeAnn, false
}

// tryResolveBuiltInCall handles built-in function calls like len(), T().
//
// Takes n (*ast_domain.CallExpression) which is the call expression to analyse.
// Takes c (*ast_domain.Identifier) which is the callee identifier.
// Takes calleeSymbol (*Symbol) which is the resolved symbol for the callee.
// Takes argAnns ([]*ast_domain.GoGeneratorAnnotation) which contains the argument
// annotations.
//
// Returns *ast_domain.GoGeneratorAnnotation which contains the resolved type information,
// or nil if the callee is not a built-in function.
func (a *typeExpressionAnalyser) tryResolveBuiltInCall(
	ctx context.Context,
	n *ast_domain.CallExpression,
	c *ast_domain.Identifier,
	calleeSymbol *Symbol,
	argAnns []*ast_domain.GoGeneratorAnnotation,
) *ast_domain.GoGeneratorAnnotation {
	ctx, l := logger_domain.From(ctx, log)
	handler, isBuiltIn := builtInFunctions[calleeSymbol.Name]
	if !isBuiltIn {
		return nil
	}

	l.Trace(ctx, "Callee is built-in function", logger_domain.Int(logKeyDepth, a.depth), logger_domain.String(logKeyName, c.Name))
	handler.ValidateArgs(ctx, a.typeResolver, a.ctx, n, argAnns, a.location)
	returnType := handler.GetReturnType(ctx, a.typeResolver, a.ctx, n, argAnns)
	stringability, isPointer := a.typeResolver.determineStringability(ctx, a.ctx, returnType)

	calleeAnnotation := a.createBuiltInCalleeAnnotation(calleeSymbol, n)
	setAnnotationOnExpression(c, calleeAnnotation)

	annotation := newAnnotationWithTypeAndStringability(returnType, stringability)
	annotation.IsPointerToStringable = isPointer
	return annotation
}

// resolveTypeConversionCall resolves a Go-style type conversion such as `MyType(value)`
// where the callee names a user-defined type from the script block. The result carries
// the named type so downstream method resolution and comparison treat it as that type.
//
// Takes n (*ast_domain.CallExpression) which is the conversion call.
// Takes c (*ast_domain.Identifier) which is the type-name identifier.
// Takes calleeSymbol (*Symbol) which is the registered named-type symbol.
// Takes argAnns ([]*ast_domain.GoGeneratorAnnotation) which contains the argument
// annotations.
//
// Returns *ast_domain.GoGeneratorAnnotation describing the conversion result, or nil when
// the call is not a valid single-argument conversion.
func (a *typeExpressionAnalyser) resolveTypeConversionCall(
	ctx context.Context,
	n *ast_domain.CallExpression,
	c *ast_domain.Identifier,
	calleeSymbol *Symbol,
	argAnns []*ast_domain.GoGeneratorAnnotation,
) *ast_domain.GoGeneratorAnnotation {
	if len(argAnns) != 1 {
		finalLocation := a.location.Add(n.GetRelativeLocation())
		message := fmt.Sprintf("Type conversion '%s' expects exactly one argument", calleeSymbol.Name)
		a.ctx.addDiagnosticForExpression(ast_domain.Error, message, n, finalLocation, n.GoAnnotations, annotator_dto.CodeCoercionError)
		return nil
	}

	resultType := &ast_domain.ResolvedTypeInfo{
		TypeExpression:          goast.NewIdent(calleeSymbol.Name),
		PackageAlias:            calleeSymbol.TypeInfo.PackageAlias,
		CanonicalPackagePath:    calleeSymbol.TypeInfo.CanonicalPackagePath,
		CanonicalTypeString:     "",
		IsSynthetic:             false,
		IsExportedPackageSymbol: true,
		InitialPackagePath:      "",
		InitialFilePath:         "",
		UnderlyingTypeString:    "",
	}
	stringability, isPointer := a.typeResolver.determineStringability(ctx, a.ctx, resultType)

	calleeAnnotation := a.createBuiltInCalleeAnnotation(calleeSymbol, n)
	setAnnotationOnExpression(c, calleeAnnotation)

	annotation := newAnnotationWithTypeAndStringability(resultType, stringability)
	annotation.IsPointerToStringable = isPointer
	return annotation
}

// createBuiltInCalleeAnnotation creates an annotation for a built-in function call.
//
// Takes calleeSymbol (*Symbol) which holds the symbol data for the built-in function.
// Takes n (*ast_domain.CallExpression) which is the call expression node.
//
// Returns *ast_domain.GoGeneratorAnnotation which contains the resolved type and symbol
// data for code generation.
func (a *typeExpressionAnalyser) createBuiltInCalleeAnnotation(calleeSymbol *Symbol, n *ast_domain.CallExpression) *ast_domain.GoGeneratorAnnotation {
	annotation := ast_domain.GoGeneratorAnnotation{}
	annotation.BaseCodeGenVarName = &calleeSymbol.CodeGenVarName
	annotation.ResolvedType = &ast_domain.ResolvedTypeInfo{
		TypeExpression:          calleeSymbol.TypeInfo.TypeExpression,
		PackageAlias:            calleeSymbol.TypeInfo.PackageAlias,
		CanonicalPackagePath:    calleeSymbol.TypeInfo.CanonicalPackagePath,
		CanonicalTypeString:     "",
		IsSynthetic:             false,
		IsExportedPackageSymbol: false,
		InitialPackagePath:      "",
		InitialFilePath:         "",
		UnderlyingTypeString:    "",
	}
	annotation.Symbol = &ast_domain.ResolvedSymbol{
		Name:                calleeSymbol.Name,
		ReferenceLocation:   n.Callee.GetRelativeLocation().Add(a.location),
		DeclarationLocation: ast_domain.Location{},
	}
	annotation.OriginalSourcePath = &a.ctx.SFCSourcePath
	return &annotation
}

// tryResolveSymbolMethod attempts to resolve a call as a method via symbol lookup.
//
// Takes c (*ast_domain.Identifier) which is the identifier to resolve.
//
// Returns *inspector_dto.FunctionSignature which is the method signature if found.
// Returns *ast_domain.GoGeneratorAnnotation which provides base type info.
// Returns bool which indicates whether the resolution was successful.
func (a *typeExpressionAnalyser) tryResolveSymbolMethod(ctx context.Context, c *ast_domain.Identifier) (*inspector_dto.FunctionSignature, *ast_domain.GoGeneratorAnnotation, bool) {
	ctx, l := logger_domain.From(ctx, log)
	symbol, isSymbol := a.ctx.Symbols.Find(c.Name)
	if !isSymbol || !strings.Contains(symbol.CodeGenVarName, ".") {
		return nil, nil, false
	}

	parts := strings.SplitN(symbol.CodeGenVarName, ".", 2)
	baseSymbolName, methodName := parts[0], parts[1]
	l.Trace(ctx, "Symbol resolves to method", logger_domain.Int(logKeyDepth, a.depth),
		logger_domain.String("symbol", c.Name),
		logger_domain.String("method", methodName),
		logger_domain.String("baseSymbol", baseSymbolName))

	baseSymbol, _ := a.ctx.Symbols.Find(baseSymbolName)
	baseAnn := &ast_domain.GoGeneratorAnnotation{}
	baseAnn.BaseCodeGenVarName = &baseSymbol.CodeGenVarName
	baseAnn.ResolvedType = baseSymbol.TypeInfo

	sig := a.typeResolver.inspector.FindMethodSignatureCanonical(
		ctx,
		baseSymbol.TypeInfo.TypeExpression,
		baseSymbol.TypeInfo.CanonicalTypeString,
		methodName,
		baseSymbol.TypeInfo.CanonicalPackagePath,
		a.ctx.CurrentGoSourcePath,
	)

	if sig != nil {
		l.Trace(ctx, "Found method signature in TypeInspector", logger_domain.Int(logKeyDepth, a.depth))
		return sig, baseAnn, true
	}

	l.Trace(ctx, "Method signature not found", logger_domain.Int(logKeyDepth, a.depth),
		logger_domain.String("method", methodName),
		logger_domain.String("type", goastutil.ASTToTypeString(baseSymbol.TypeInfo.TypeExpression)))
	return nil, nil, false
}

// tryResolveLocalFunction looks for a function declared in the current context.
//
// Takes name (string) which specifies the function name to search for.
//
// Returns *inspector_dto.FunctionSignature which contains the function signature if
// found, or nil if no matching function exists.
func (a *typeExpressionAnalyser) tryResolveLocalFunction(ctx context.Context, name string) *inspector_dto.FunctionSignature {
	ctx, l := logger_domain.From(ctx, log)
	l.Trace(ctx, "Checking for local function", logger_domain.Int(logKeyDepth, a.depth), logger_domain.String(logKeyName, name))

	localFuncDecl := a.typeResolver.findFuncDeclInCurrentContext(a.ctx, name)
	if localFuncDecl == nil {
		return nil
	}

	l.Trace(ctx, "Found local function declaration", logger_domain.Int(logKeyDepth, a.depth), logger_domain.String(logKeyName, name))
	return a.typeResolver.parseSignatureFromFuncDecl(ctx, localFuncDecl, a.ctx)
}

// tryResolveInspectorFunction attempts to find a function via the TypeInspector.
//
// Takes name (string) which is the function name to look up.
//
// Returns *inspector_dto.FunctionSignature which is the function signature if found, or
// nil if the function does not exist.
func (a *typeExpressionAnalyser) tryResolveInspectorFunction(ctx context.Context, name string) *inspector_dto.FunctionSignature {
	ctx, l := logger_domain.From(ctx, log)
	l.Trace(ctx, "Querying TypeInspector for function", logger_domain.Int(logKeyDepth, a.depth),
		logger_domain.String(logKeyName, name),
		logger_domain.String("pkg", a.ctx.CurrentGoPackageName))

	sig := a.typeResolver.inspector.FindFuncSignature(
		ctx,
		a.ctx.CurrentGoPackageName,
		name,
		a.ctx.CurrentGoFullPackagePath,
		a.ctx.CurrentGoSourcePath,
	)

	if sig != nil {
		l.Trace(ctx, "Found function in TypeInspector", logger_domain.Int(logKeyDepth, a.depth), logger_domain.String(logKeyName, name))
	}
	return sig
}

// resolveMemberExprCallee handles calls where the callee is a member expression.
//
// Takes n (*ast_domain.CallExpression) which is the call expression being analysed.
// Takes c (*ast_domain.MemberExpression) which is the member expression callee.
//
// Returns *calleeResolution which contains the resolved signature and metadata, or a
// resolution with Found set to false if no signature could be found.
func (a *typeExpressionAnalyser) resolveMemberExprCallee(ctx context.Context, n *ast_domain.CallExpression, c *ast_domain.MemberExpression) *calleeResolution {
	ctx, l := logger_domain.From(ctx, log)
	l.Trace(ctx, "Callee is a MemberExpr; finding method/package function signature", logger_domain.Int(logKeyDepth, a.depth))
	calleeAnn := a.typeResolver.resolveRecursive(ctx, a.ctx, n.Callee, a.location, a.depth+1)

	foundSig, baseAnnForCall, foundMethodInfo, wasFound := a.typeResolver.findCallSignature(ctx, a.ctx, c)

	if wasFound {
		return &calleeResolution{
			Signature:  foundSig,
			BaseAnn:    baseAnnForCall,
			CalleeAnn:  calleeAnn,
			MethodInfo: foundMethodInfo,
			Found:      true,
		}
	}

	if fieldSig, fieldBaseAnn := a.tryResolveFunctionField(ctx, c); fieldSig != nil {
		return &calleeResolution{
			Signature:  fieldSig,
			BaseAnn:    fieldBaseAnn,
			CalleeAnn:  calleeAnn,
			MethodInfo: nil,
			Found:      true,
		}
	}

	return &calleeResolution{
		Signature:  nil,
		BaseAnn:    baseAnnForCall,
		CalleeAnn:  calleeAnn,
		MethodInfo: nil,
		Found:      false,
	}
}

// tryResolveFunctionField tries to resolve a call to a function-typed field.
//
// Takes c (*ast_domain.MemberExpression) which is the member expression to resolve.
//
// Returns *inspector_dto.FunctionSignature which is the resolved function signature, or
// nil if resolution fails.
// Returns *ast_domain.GoGeneratorAnnotation which is the base annotation, or nil if
// resolution fails.
func (a *typeExpressionAnalyser) tryResolveFunctionField(ctx context.Context, c *ast_domain.MemberExpression) (*inspector_dto.FunctionSignature, *ast_domain.GoGeneratorAnnotation) {
	ctx, l := logger_domain.From(ctx, log)
	baseAnn := getAnnotationFromExpression(c.Base)
	propName := getPropertyName(c)

	if baseAnn == nil || baseAnn.ResolvedType == nil || propName == "" {
		return nil, nil
	}

	fieldInfo := a.typeResolver.inspector.FindFieldInfo(
		ctx,
		baseAnn.ResolvedType.TypeExpression,
		propName,
		a.ctx.CurrentGoFullPackagePath,
		a.ctx.CurrentGoSourcePath,
	)

	if fieldInfo == nil {
		return nil, nil
	}

	funcType, isFunc := fieldInfo.Type.(*goast.FuncType)
	if !isFunc {
		return nil, nil
	}

	l.Trace(ctx, "Found function-typed field", logger_domain.Int(logKeyDepth, a.depth), logger_domain.String(logKeyProp, propName))
	sig := a.typeResolver.parseSignatureFromFuncType(funcType, fieldInfo.PackageAlias)
	return sig, baseAnn
}

// buildCallResult validates arguments and builds the final annotation for a resolved
// call.
//
// Takes n (*ast_domain.CallExpression) which is the call expression to process.
// Takes sig (*inspector_dto.FunctionSignature) which provides the function signature for
// validation, or nil for built-in functions.
// Takes argAnns ([]*ast_domain.GoGeneratorAnnotation) which contains the annotations for
// each argument.
// Takes baseAnnForCall (*ast_domain.GoGeneratorAnnotation) which provides the
// pre-computed annotation for built-in functions.
// Takes methodInfo (*inspector_dto.Method) which provides method metadata when the call
// is a method invocation.
//
// Returns *ast_domain.GoGeneratorAnnotation which is the final annotation for the call
// result.
func (a *typeExpressionAnalyser) buildCallResult(
	ctx context.Context,
	n *ast_domain.CallExpression,
	sig *inspector_dto.FunctionSignature,
	argAnns []*ast_domain.GoGeneratorAnnotation,
	baseAnnForCall *ast_domain.GoGeneratorAnnotation,
	methodInfo *inspector_dto.Method,
) *ast_domain.GoGeneratorAnnotation {
	ctx, l := logger_domain.From(ctx, log)
	if sig == nil {
		if baseAnnForCall != nil {
			l.Trace(ctx, "Using pre-computed annotation (built-in function)", logger_domain.Int(logKeyDepth, a.depth))
			return baseAnnForCall
		}
		return newFallbackAnnotation()
	}

	l.Trace(ctx, "Found signature for call; validating arguments", logger_domain.Int(logKeyDepth, a.depth))
	a.typeResolver.validateCallArguments(ctx, a.ctx, n, sig, argAnns, baseAnnForCall, a.location)

	finalAnn := a.typeResolver.buildAnnotationFromSignatureResult(ctx, a.ctx, sig, baseAnnForCall, methodInfo)
	if baseAnnForCall != nil {
		finalAnn.BaseCodeGenVarName = baseAnnForCall.BaseCodeGenVarName
	}

	l.Trace(ctx, "[TR-DEBUG] Exit resolveCallExpression", logger_domain.Int(logKeyDepth, a.depth),
		logger_domain.String(logKeyExpr, n.String()),
		logger_domain.String(logKeyResolvedType, a.typeResolver.logAnn(finalAnn)))
	return finalAnn
}

// handleCallFailure handles a call expression that could not be resolved.
//
// Takes n (*ast_domain.CallExpression) which is the call expression that failed.
// Takes calleeAnn (*ast_domain.GoGeneratorAnnotation) which is the annotation for the
// callee.
//
// Returns *ast_domain.GoGeneratorAnnotation which is a fallback annotation if the callee
// was already reported as an error, or the result of reporting the failure.
func (a *typeExpressionAnalyser) handleCallFailure(ctx context.Context, n *ast_domain.CallExpression, calleeAnn *ast_domain.GoGeneratorAnnotation) *ast_domain.GoGeneratorAnnotation {
	ctx, l := logger_domain.From(ctx, log)
	for _, diagnostic := range *a.ctx.Diagnostics {
		if diagnostic.Location == a.location.Add(n.Callee.GetRelativeLocation()) && diagnostic.Expression == n.Callee.String() {
			l.Trace(ctx, "Callee previously diagnosed; suppressing further errors", logger_domain.Int(logKeyDepth, a.depth), logger_domain.String("callee", n.Callee.String()))
			fallback := newFallbackAnnotation()
			l.Trace(ctx, "[TR-DEBUG] Exit resolveCallExpression", logger_domain.Int(logKeyDepth, a.depth),
				logger_domain.String(logKeyExpr, n.String()),
				logger_domain.String(logKeyResolvedType, a.typeResolver.logAnn(fallback)))
			return fallback
		}
	}

	return a.typeResolver.diagnoseCallFailure(ctx, a.ctx, n, calleeAnn, a.location, a.depth+1)
}

// templateTypeExpression reads type text written in a template, such as a type argument
// or a GetCollection type parameter, as a Go type expression.
//
// Takes expression (ast_domain.Expression) which is the template expression.
//
// Returns string which is the type text.
// Returns goast.Expr which is the parsed type, or nil when the text is not a type.
func templateTypeExpression(expression ast_domain.Expression) (string, goast.Expr) {
	text := expression.String()
	return text, inspector_domain.ParseTypeExpression(text)
}
