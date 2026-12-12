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
	"errors"
	"fmt"
	goast "go/ast"
	"go/token"
	"slices"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/generator/generator_dto"
	"piko.sh/piko/internal/midend/midend_dto"
)

const (
	// runtimePackageQualifier is the Go import qualifier for wdk/runtime.
	runtimePackageQualifier = annotator_dto.CodegenRuntimeQualifier

	// facadePackageQualifier is the Go import qualifier for piko.sh/piko.
	facadePackageQualifier = annotator_dto.CodegenFacadeQualifier

	// localBufVarName is the register-cached byte slice local inside pikoDirectBody.
	localBufVarName = annotator_dto.CodegenBufLocalVarName

	// defaultEmitContextVarName is the DirectEmitContext parameter name.
	defaultEmitContextVarName = annotator_dto.CodegenEmitCtxVarName

	// defaultRootASTVarName is the BuildAST TemplateAST variable name.
	defaultRootASTVarName = "rootAST"

	// arenaVarName is the RenderArena variable name when CapNeedsArena is set.
	arenaVarName = "arena"

	// svgSymbolsVarName is the package-level read-only SVG symbol table name.
	svgSymbolsVarName = annotator_dto.CodegenSVGSymbolsDeclName

	// defaultPrinterTabwidth is the initial tab width passed to go/printer.
	defaultPrinterTabwidth = 4

	// maxRootPreGrowBytes caps the initial root slices.Grow hint.
	maxRootPreGrowBytes = 1 << 20

	// maxLoopPreGrowBytes caps per-loop slices.Grow reservations.
	maxLoopPreGrowBytes = 4 << 20

	// slicesImportPath is the Go standard library slices package path.
	slicesImportPath = "slices"

	// strconvImportPath is the Go standard library strconv package path.
	strconvImportPath = "strconv"

	// stringsImportPath is the Go standard library strings package path.
	stringsImportPath = "strings"

	// syncImportPath is the Go standard library sync package path.
	syncImportPath = "sync"

	// baseTopLevelDeclCap is the initial extra declaration slot count for the SVG table,
	// body state struct, pool, release func and direct body func.
	baseTopLevelDeclCap = 4
)

var (
	// ErrUnknownStreamOpKind reports an unrecognised StreamOpKind value.
	ErrUnknownStreamOpKind = errors.New("unknown stream op kind")

	// ErrUnknownExprFormat reports an unrecognised StreamExprFormat value.
	ErrUnknownExprFormat = errors.New("unknown stream expression format")

	// ErrOutOfBoundsMetaIndex reports a StreamOp MetaIndex outside its table.
	ErrOutOfBoundsMetaIndex = errors.New("stream op metadata index out of bounds")

	// ErrInvalidLetBinding reports an OpLet instruction with an invalid name.
	ErrInvalidLetBinding = errors.New("invalid stream let binding name")

	// ErrUnnameableBodyCapture reports a BuildAST variable read by the stream body whose
	// type cannot be placed in pooled pikoBodyState.
	ErrUnnameableBodyCapture = errors.New("stream body capture requires unnameable type")

	// ErrInvalidSVGHelperName reports an invalid generated SVG helper name.
	ErrInvalidSVGHelperName = errors.New("invalid svg lookup helper name")

	// ErrInvalidPackageName reports an invalid Go package name.
	ErrInvalidPackageName = errors.New("invalid go package name")

	// ErrInvalidPartialIdentifier reports an invalid partial package or invocation key.
	ErrInvalidPartialIdentifier = errors.New("invalid partial identifier")

	// ErrMissingExprEmitter is returned when stream emission is asked for without an
	// expression emitter.
	ErrMissingExprEmitter = errors.New("stream emit options have no expression emitter")

	// ErrMissingIslandEmitter is returned when stream emission is asked for without an
	// island emitter for tree holes.
	ErrMissingIslandEmitter = errors.New("stream emit options have no island emitter")
)

// ExprEmitFunc translates a Piko template expression into Go AST.
//
// Takes expr (ast_domain.Expression) which is the expression to translate.
//
// Returns goast.Expr which evaluates the translated expression.
// Returns []goast.Stmt which must run before the expression.
// Returns []*ast_domain.Diagnostic which reports problems found during translation.
type ExprEmitFunc func(expr ast_domain.Expression) (goast.Expr, []goast.Stmt, []*ast_domain.Diagnostic)

// ValueTextFunc builds a Go string expression using statically resolved formatting.
//
// Takes expr (goast.Expr) which evaluates to the value to format.
// Takes annotation (*ast_domain.GoGeneratorAnnotation) which supplies the formatting
// rules.
//
// Returns goast.Expr which formats the value when formatting was resolved.
// Returns bool which is false when the caller must use the runtime formatter.
type ValueTextFunc func(expr goast.Expr, annotation *ast_domain.GoGeneratorAnnotation) (goast.Expr, bool)

// IslandEmitFunc emits Go AST for a template node that must render through the tree path.
//
// Takes node (*ast_domain.TemplateNode) which is the tree hole's source node.
// Takes arenaVar (*goast.Ident) which names the render arena.
//
// Returns goast.Expr which evaluates to the runtime template nodes.
// Returns []goast.Stmt which must run before the expression.
// Returns []*ast_domain.Diagnostic which reports problems found during emission.
type IslandEmitFunc func(
	ctx context.Context,
	node *ast_domain.TemplateNode,
	arenaVar *goast.Ident,
) (goast.Expr, []goast.Stmt, []*ast_domain.Diagnostic)

// StreamEmitOptions configures one StreamEmitter emission pass.
type StreamEmitOptions struct {
	// AnnotationResult holds component script metadata for capture types.
	AnnotationResult *annotator_dto.AnnotationResult

	// Remarks collects opt-in compiler remarks when enabled, or nil.
	Remarks *midend_dto.RemarkSink

	// ExprEmitter translates template expressions to Go AST. It is required.
	ExprEmitter ExprEmitFunc

	// IslandEmitter translates OpTreeHole nodes to Go AST. It is required.
	IslandEmitter IslandEmitFunc

	// ValueTextEmitter formats values with annotator-resolved stringability exactly as the
	// tree target does. When nil, every non-basic value uses the runtime value formatter.
	ValueTextEmitter ValueTextFunc

	// CaptureTypes supplies extra or override Go types for BuildAST prelude variables
	// captured into pooled pikoBodyState.
	CaptureTypes map[string]goast.Expr

	// Prelude holds BuildAST statements preceding root setup so capture analysis can
	// populate pikoBodyState accurately.
	Prelude []goast.Stmt

	// RootASTVarName overrides the root TemplateAST variable name in BuildAST. Empty
	// defaults to "rootAST".
	RootASTVarName string

	// EmitContextVarName overrides the DirectEmitContext parameter name. Empty defaults to
	// "_pikoEC".
	EmitContextVarName string

	// SVGHelperPackage optionally qualifies LookupSVG_* calls when helpers live in another
	// package.
	SVGHelperPackage string

	// Request carries package and source path metadata.
	Request generator_dto.GenerateRequest
}

// StreamEmitOutput holds the Go AST statements, top-level declarations and required
// imports produced from one StreamProgram.
type StreamEmitOutput struct {
	// RequiredImports maps Go import paths to their qualifiers for symbols referenced by the
	// emitted stream code.
	RequiredImports map[string]string

	// BuildASTStmts holds BuildAST root initialisation (eliding GetArena when CapNeedsArena
	// is unset) and pooled body state handoff statements.
	BuildASTStmts []goast.Stmt

	// DirectBodyStmts holds the emitted body statements of pikoDirectBody.
	DirectBodyStmts []goast.Stmt

	// Decls holds the direct render function and any symbol tables or helpers it uses.
	Decls []goast.Decl

	// Diagnostics collects any diagnostics emitted during expression or island translation.
	Diagnostics []*ast_domain.Diagnostic

	// CapturedVarCount records how many prelude variables were packed into pooled
	// pikoBodyState.
	CapturedVarCount int

	// UsesArena reports whether BuildASTStmts allocates a RenderArena.
	UsesArena bool

	// EmitDirectEntry reports whether the component is island-free (!CapNeedsArena) and
	// eligible for a single-pass RenderDirect entry point.
	EmitDirectEntry bool
}

// StreamEmitter translates stream operations into Go render code.
type StreamEmitter struct{}

// NewStreamEmitter creates a stateless stream emitter.
//
// Returns *StreamEmitter ready to emit StreamProgram instances.
func NewStreamEmitter() *StreamEmitter {
	return &StreamEmitter{}
}

// EmitStreamBody builds the root setup, captured state and direct render function.
//
// Takes program (*midend_dto.StreamProgram) which is the flat stream IR.
// Takes options (*StreamEmitOptions) which supplies prelude, callbacks and metadata. It
// must be non-nil with ExprEmitter and IslandEmitter set.
//
// Returns *StreamEmitOutput which contains generated statements and declarations.
// Returns error when program is nil, malformed or contains an unnameable capture, or when
// options lacks a required emitter.
func (*StreamEmitter) EmitStreamBody(
	ctx context.Context,
	program *midend_dto.StreamProgram,
	options *StreamEmitOptions,
) (*StreamEmitOutput, error) {
	if program == nil {
		return nil, midend_dto.ErrNilStreamProgram
	}
	if err := context.Cause(ctx); err != nil {
		return nil, fmt.Errorf("emitting stream body: %w", err)
	}
	if err := validateStreamEmitOptions(options); err != nil {
		return nil, err
	}

	rootVarName := options.RootASTVarName
	if rootVarName == "" {
		rootVarName = defaultRootASTVarName
	}
	emitCtxName := options.EmitContextVarName
	if emitCtxName == "" {
		emitCtxName = defaultEmitContextVarName
	}

	state := newStreamEmitState(program, options, emitCtxName)
	bodyStmts, err := state.emitProgramBody(ctx)
	if err != nil {
		return nil, err
	}

	needsArena := program.HasCapability(midend_dto.CapNeedsArena)
	rootASTVar := ident(rootVarName)
	rootInitStmts := buildRootASTInitStmts(rootASTVar, needsArena)
	fullPrelude := slices.Concat(options.Prelude, rootInitStmts)

	captureTypes := collectCaptureTypesWithImports(options.AnnotationResult, options.CaptureTypes, state.requiredImports)
	plan, err := planStreamBodyState(bodyStmts, fullPrelude, captureTypes, options.Remarks, options.Request.SourcePath)
	if err != nil {
		return nil, err
	}

	if len(plan.captures) > 0 {
		state.requireImport(syncImportPath, syncPackageName)
	}
	state.requireImport(annotator_dto.CodegenRuntimePackagePath, runtimePackageQualifier)

	setBodyStmts := plan.setDirectBodyStmts(rootASTVar, state.nextTempName)
	buildASTStmts := slices.Concat(rootInitStmts, setBodyStmts)
	decls := assembleStreamTopLevelDecls(program, plan, state, state.coldCollector)

	return &StreamEmitOutput{
		RequiredImports:  state.requiredImports,
		BuildASTStmts:    buildASTStmts,
		DirectBodyStmts:  bodyStmts,
		Decls:            decls,
		Diagnostics:      state.diagnostics,
		CapturedVarCount: len(plan.captures),
		UsesArena:        needsArena,
		EmitDirectEntry:  !needsArena,
	}, nil
}

// EmitStreamBody builds the root setup and render body for a stream program.
//
// Takes program (*midend_dto.StreamProgram) which is the flat stream IR.
// Takes options (*StreamEmitOptions) which supplies prelude, callbacks and metadata. It
// must be non-nil with ExprEmitter and IslandEmitter set.
//
// Returns *StreamEmitOutput which contains generated statements and declarations.
// Returns error when program is nil, malformed or contains an unnameable capture, or when
// options lacks a required emitter.
func EmitStreamBody(
	ctx context.Context,
	program *midend_dto.StreamProgram,
	options *StreamEmitOptions,
) (*StreamEmitOutput, error) {
	return NewStreamEmitter().EmitStreamBody(ctx, program, options)
}

// assembleStreamTopLevelDecls combines optional static SVG symbols, pooled body-state
// helpers, pikoDirectBody and outlined //go:noinline cold helpers.
//
// Takes program (*midend_dto.StreamProgram) which contains the stream operations.
// Takes plan (*bodyStatePlan) which describes captures needed by the render body.
// Takes state (*streamEmitState) which supplies the captured state.
// Takes coldCollector (*coldOutlineCollector) which holds outlined helper declarations.
//
// Returns []goast.Decl which contains the render and helper declarations.
func assembleStreamTopLevelDecls(
	program *midend_dto.StreamProgram,
	plan *bodyStatePlan,
	state *streamEmitState,
	coldCollector *coldOutlineCollector,
) []goast.Decl {
	coldDecls := coldCollector.asDecls()
	decls := make([]goast.Decl, 0, len(plan.captures)+baseTopLevelDeclCap+len(coldDecls))
	if len(program.StaticSVGSymbols) > 0 {
		decls = append(decls, buildSVGSymbolsDecl(program.StaticSVGSymbols))
	}
	decls = append(decls, plan.declarations(state.emitCtxIdent)...)
	return append(decls, coldDecls...)
}

// buildRootASTInitStmts emits BuildAST root initialisation statements. When needsArena is
// false (CapNeedsArena == 0), GetArena and SetArena are skipped and a lightweight pooled
// TemplateAST is obtained directly.
//
// Takes rootASTVar (*goast.Ident) which names the root template AST.
// Takes needsArena (bool) which reports whether the body requires an arena.
//
// Returns []goast.Stmt which initialises the root AST and any required arena.
func buildRootASTInitStmts(rootASTVar *goast.Ident, needsArena bool) []goast.Stmt {
	if !needsArena {
		return []goast.Stmt{
			defineVar(rootASTVar.Name, &goast.CallExpr{
				Fun: runtimeSelector("GetTemplateAST"),
			}),
		}
	}

	arenaVar := ident(arenaVarName)
	return []goast.Stmt{
		defineVar(arenaVarName, &goast.CallExpr{
			Fun: runtimeSelector("GetArena"),
		}),
		defineVar(rootASTVar.Name, &goast.CallExpr{
			Fun: &goast.SelectorExpr{X: arenaVar, Sel: ident("GetTemplateAST")},
		}),
		&goast.ExprStmt{
			X: &goast.CallExpr{
				Fun:  &goast.SelectorExpr{X: rootASTVar, Sel: ident("SetArena")},
				Args: []goast.Expr{arenaVar},
			},
		},
	}
}

// buildSVGSymbolsDecl declares the package-level read-only SVG sprite table var
// _pikoSvgSymbols = [...]pikoruntime.SVGSymbolRef{...}.
//
// Takes symbols ([]midend_dto.StreamStaticSVGSymbol) which contains SVG symbols to
// declare.
//
// Returns goast.Decl which declares the symbol table.
func buildSVGSymbolsDecl(symbols []midend_dto.StreamStaticSVGSymbol) goast.Decl {
	elements := make([]goast.Expr, 0, len(symbols))
	for _, symbol := range symbols {
		fields := []goast.Expr{
			&goast.KeyValueExpr{Key: ident("AssetID"), Value: strLit(symbol.AssetID)},
			&goast.KeyValueExpr{Key: ident("EscapedID"), Value: strLit(symbol.EscapedID)},
			&goast.KeyValueExpr{Key: ident("SymbolMarkup"), Value: strLit(symbol.SymbolMarkup)},
		}
		if symbol.DefsMarkup != "" {
			fields = append(fields, &goast.KeyValueExpr{Key: ident("DefsMarkup"), Value: strLit(symbol.DefsMarkup)})
		}
		elements = append(elements, &goast.CompositeLit{Elts: fields})
	}
	return &goast.GenDecl{
		Tok: token.VAR,
		Specs: []goast.Spec{
			&goast.ValueSpec{
				Names: []*goast.Ident{ident(svgSymbolsVarName)},
				Values: []goast.Expr{
					&goast.CompositeLit{
						Type: &goast.ArrayType{
							Len: &goast.Ellipsis{},
							Elt: runtimeSelector("SVGSymbolRef"),
						},
						Elts: elements,
					},
				},
			},
		},
	}
}

// validateStreamEmitOptions checks that options carries the emitters stream emission
// cannot do without.
//
// Takes options (*StreamEmitOptions) which is the caller's configuration.
//
// Returns error which wraps ErrMissingExprEmitter or ErrMissingIslandEmitter when an
// emitter is missing, and is nil otherwise.
func validateStreamEmitOptions(options *StreamEmitOptions) error {
	if options == nil || options.ExprEmitter == nil {
		return fmt.Errorf("emitting stream body: %w", ErrMissingExprEmitter)
	}
	if options.IslandEmitter == nil {
		return fmt.Errorf("emitting stream body: %w", ErrMissingIslandEmitter)
	}
	return nil
}
