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
	"maps"
	"strings"

	"piko.sh/goastutil"
	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/logger/logger_domain"
)

const (
	// initialPartialInvocationMapCapacity is the initial capacity for partial invocation
	// maps.
	initialPartialInvocationMapCapacity = 4

	// initialSemanticDiagnosticsCapacity is the starting size for the diagnostics slice used
	// during semantic analysis.
	initialSemanticDiagnosticsCapacity = 8
)

// SemanticAnalyserConfig holds settings for the SemanticAnalyser.
type SemanticAnalyserConfig struct {
	// PKValidator checks client-side event handlers.
	PKValidator *PKValidator

	// MainComponentHash identifies the main component for primary key validator lookup.
	MainComponentHash string
}

// SemanticAnalyser resolves template expressions, scopes and directives.
type SemanticAnalyser struct {
	// parentEffectiveKey holds the effective key expression from the parent node.
	parentEffectiveKey ast_domain.Expression

	// typeResolver checks and resolves types, shared across the full tree walk.
	typeResolver *TypeResolver

	// contextManager handles scope and context during template analysis.
	contextManager *ContextManager

	// attributeManager checks node attributes during semantic analysis.
	attributeManager *AttributeAnalyser

	// keyAnalyser assigns effective keys to loop items.
	keyAnalyser *KeyAnalyser

	// internalsManager handles the analysis of internal expressions within template nodes.
	internalsManager *InternalsAnalyser

	// ctx holds the current analysis context used when resolving nodes.
	ctx *AnalysisContext

	// currentPartialInfo holds details about the partial being called during analysis.
	currentPartialInfo *ast_domain.PartialInvocationInfo

	// partialInvocationMap indexes ancestor invocations by partial hash.
	partialInvocationMap map[string]*ast_domain.PartialInvocationInfo

	// depth tracks how deep the current node is in the template tree.
	depth int
}

// NewSemanticAnalyser creates a new semantic analyser for template annotation.
//
// Takes resolver (*TypeResolver) which provides type lookup services.
// Takes initialCtx (*AnalysisContext) which sets the starting analysis state.
// Takes pInfo (*ast_domain.PartialInvocationInfo) which holds partial call details.
// Takes actions (map[string]ActionInfoProvider) which maps action names to their
// providers.
// Takes virtualModule (*annotator_dto.VirtualModule) which allows context switching.
// Takes scopes (*scopeRecorder) which records the editor scope frames, or is nil when
// none are wanted.
// Takes config (SemanticAnalyserConfig) which holds PK settings.
//
// Returns *SemanticAnalyser which is set up and ready to use.
func NewSemanticAnalyser(
	resolver *TypeResolver,
	initialCtx *AnalysisContext,
	pInfo *ast_domain.PartialInvocationInfo,
	actions map[string]ActionInfoProvider,
	virtualModule *annotator_dto.VirtualModule,
	scopes *scopeRecorder,
	config SemanticAnalyserConfig,
) *SemanticAnalyser {
	contextManager := newContextManager(resolver, virtualModule)
	contextManager.scopes = scopes
	keyAnalyser := newKeyAnalyser(resolver)
	attributeManager := newAttributeAnalyser(resolver, actions, contextManager, config.MainComponentHash, config.PKValidator)
	internalsManager := newInternalsAnalyser(resolver)

	return &SemanticAnalyser{
		parentEffectiveKey:   nil,
		typeResolver:         resolver,
		contextManager:       contextManager,
		attributeManager:     attributeManager,
		keyAnalyser:          keyAnalyser,
		internalsManager:     internalsManager,
		ctx:                  initialCtx,
		currentPartialInfo:   pInfo,
		partialInvocationMap: make(map[string]*ast_domain.PartialInvocationInfo, initialPartialInvocationMapCapacity),
		depth:                0,
	}
}

// Enter checks a template node and selects the scope for its children.
//
// A projected slot fill uses the props and state of the invocation that authored it.
//
// Takes node (*ast_domain.TemplateNode) which is the template node to analyse.
//
// Returns ast_domain.Visitor which is the visitor for processing child nodes.
// Returns error when the for directive cannot be handled.
func (sa *SemanticAnalyser) Enter(ctx context.Context, node *ast_domain.TemplateNode) (ast_domain.Visitor, error) {
	if node == nil {
		return nil, nil
	}

	if isPartialInvocationNode(node) && node.GetDirective(ast_domain.DirectiveFor) != nil {
		sa.resolveForDirectiveInContext(ctx, node, sa.ctx)
	}

	ctxForThisNode, activePInfo := sa.contextManager.DetermineNodeContext(
		ctx, node, sa.ctx, authoringInvocation(node, sa.currentPartialInfo, sa.partialInvocationMap), sa.depth)

	if node.GoAnnotations != nil && node.GoAnnotations.PartialInfo != nil {
		sa.attributeManager.MarkPartialRendered(node.GoAnnotations.PartialInfo.PartialAlias)
	}

	ctxForAttributes, err := sa.handleForDirective(ctx, node, ctxForThisNode)
	if err != nil {
		return nil, fmt.Errorf("handling for-directive on tag %q: %w", node.TagName, err)
	}

	sa.attributeManager.AnalyseNodeAttributes(ctx, node, ctxForAttributes, activePInfo, withPartialInvocation(sa.partialInvocationMap, activePInfo))

	ctxForInternalsAndChildren := ctxForAttributes

	if node.GetDirective(ast_domain.DirectiveIf) != nil && node.GetDirective(ast_domain.DirectiveIf).Expression != nil {
		guards := ExtractNilGuardsFromCondition(node.GetDirective(ast_domain.DirectiveIf).Expression)
		if len(guards) > 0 {
			ctxForInternalsAndChildren = ctxForAttributes.ForChildScopeWithNilGuards(guards)
		}
	}

	sa.internalsManager.AnalyseInternalExpressions(ctx, node, ctxForInternalsAndChildren, activePInfo)

	effectiveKeyForChildren := determineEffectiveKeyForChildren(node)
	return sa.newVisitorForChild(ctxForInternalsAndChildren, activePInfo, effectiveKeyForChildren), nil
}

// Exit runs after a node and all its children have been visited.
//
// Returns error which is nil.
func (*SemanticAnalyser) Exit(_ context.Context, _ *ast_domain.TemplateNode) error {
	return nil
}

// newVisitorForChild creates a new visitor for a child scope.
//
// Takes newCtx (*AnalysisContext) which provides the context for the child.
// Takes pInfo (*ast_domain.PartialInvocationInfo) which holds partial info, or nil if not
// entering a partial.
// Takes parentKey (ast_domain.Expression) which identifies the parent node.
//
// Returns *SemanticAnalyser which is the new visitor for the child scope.
func (sa *SemanticAnalyser) newVisitorForChild(newCtx *AnalysisContext, pInfo *ast_domain.PartialInvocationInfo, parentKey ast_domain.Expression) *SemanticAnalyser {
	return &SemanticAnalyser{
		parentEffectiveKey:   parentKey,
		typeResolver:         sa.typeResolver,
		contextManager:       sa.contextManager,
		attributeManager:     sa.attributeManager,
		keyAnalyser:          sa.keyAnalyser,
		internalsManager:     sa.internalsManager,
		ctx:                  newCtx,
		currentPartialInfo:   pInfo,
		partialInvocationMap: withPartialInvocation(sa.partialInvocationMap, pInfo),
		depth:                sa.depth + 1,
	}
}

// resolveForDirectiveInContext resolves and checks the p-for directive expression using
// the given context.
//
// Takes node (*ast_domain.TemplateNode) which contains the directive to resolve.
// Takes analysisContext (*AnalysisContext) which provides the context for resolution.
func (sa *SemanticAnalyser) resolveForDirectiveInContext(ctx context.Context, node *ast_domain.TemplateNode, analysisContext *AnalysisContext) {
	if node.GetDirective(ast_domain.DirectiveFor) == nil {
		return
	}

	resolveAndValidate(ctx, node.GetDirective(ast_domain.DirectiveFor), analysisContext, sa.typeResolver, sa.forDirectiveValidator(ctx))

	if forExpr, ok := node.GetDirective(ast_domain.DirectiveFor).Expression.(*ast_domain.ForInExpression); ok {
		loopVarManager := getLoopVariableManager(analysisContext)
		if forExpr.ItemVariable != nil {
			loopVarManager.ValidateLoopVariable(forExpr.ItemVariable, node.GetDirective(ast_domain.DirectiveFor))
		}
		if forExpr.IndexVariable != nil {
			loopVarManager.ValidateLoopVariable(forExpr.IndexVariable, node.GetDirective(ast_domain.DirectiveFor))
		}
		putLoopVariableManager(loopVarManager)

		sa.keyAnalyser.AnalyseAndSetEffectiveKey(ctx, node, sa.parentEffectiveKey, analysisContext, sa.depth)
	}
}

// handleForDirective processes the p-for directive, validating loop variables and
// creating loop context.
//
// Takes node (*ast_domain.TemplateNode) which contains the directive to process.
// Takes ctxForThisNode (*AnalysisContext) which provides the current analysis context.
//
// Returns *AnalysisContext which is the loop scope context for analysing attributes.
// Returns error when the loop context cannot be created.
func (sa *SemanticAnalyser) handleForDirective(ctx context.Context, node *ast_domain.TemplateNode, ctxForThisNode *AnalysisContext) (*AnalysisContext, error) {
	if node.GetDirective(ast_domain.DirectiveFor) == nil {
		return ctxForThisNode, nil
	}

	if !isPartialInvocationNode(node) {
		resolveAndValidate(ctx, node.GetDirective(ast_domain.DirectiveFor), ctxForThisNode, sa.typeResolver, sa.forDirectiveValidator(ctx))

		if forExpr, ok := node.GetDirective(ast_domain.DirectiveFor).Expression.(*ast_domain.ForInExpression); ok {
			loopVarManager := getLoopVariableManager(ctxForThisNode)
			if forExpr.ItemVariable != nil {
				loopVarManager.ValidateLoopVariable(forExpr.ItemVariable, node.GetDirective(ast_domain.DirectiveFor))
			}
			if forExpr.IndexVariable != nil {
				loopVarManager.ValidateLoopVariable(forExpr.IndexVariable, node.GetDirective(ast_domain.DirectiveFor))
			}
			putLoopVariableManager(loopVarManager)

			sa.keyAnalyser.AnalyseAndSetEffectiveKey(ctx, node, sa.parentEffectiveKey, ctxForThisNode, sa.depth)
		}
	}

	return sa.contextManager.CreateForLoopContext(ctx, node, ctxForThisNode)
}

// forDirectiveValidator returns the p-for validation step, bound to the analyser's type
// resolver so named collection types are checked through their underlying types.
//
// Returns func(*ast_domain.Directive, *AnalysisContext) which validates a p-for
// directive.
func (sa *SemanticAnalyser) forDirectiveValidator(ctx context.Context) func(*ast_domain.Directive, *AnalysisContext) {
	return func(d *ast_domain.Directive, analysisContext *AnalysisContext) {
		validateForDirective(ctx, d, analysisContext, sa.typeResolver)
	}
}

// Annotate performs semantic analysis on a linked AST, resolving types, validating
// expressions, and enriching nodes with annotations.
//
// Takes linkingResult (*annotator_dto.LinkingResult) which contains the linked AST and
// virtual module to analyse.
// Takes resolver (*TypeResolver) which resolves type information during analysis.
// Takes entryPointPath (string) which identifies the main component file.
// Takes actions (map[string]ActionInfoProvider) which provides action metadata for
// validation.
// Takes globalTranslationKeys (map[string]struct{}) which holds the project-level
// translation keys available to T(). Pass nil when no project translations are loaded.
// Takes recordScopes (bool) which is true when the editor needs the nodes' scopes.
//
// Returns *annotator_dto.AnnotationResult which contains the annotated AST and, for
// editor requests, the frames the nodes' scopes are computed from.
// Returns []*ast_domain.Diagnostic which contains any semantic warnings or errors found.
// Returns error when the AST traversal fails or the main component cannot be found.
func Annotate(
	ctx context.Context,
	linkingResult *annotator_dto.LinkingResult,
	resolver *TypeResolver,
	entryPointPath string,
	actions map[string]ActionInfoProvider,
	globalTranslationKeys map[string]struct{},
	recordScopes bool,
) (*annotator_dto.AnnotationResult, []*ast_domain.Diagnostic, error) {
	ctx, l := logger_domain.From(ctx, log)
	ctx, span, l := l.Span(ctx, "Annotate")
	defer span.End()

	l.Internal(ctx, "--- [ANNOTATOR START] --- Starting Semantic Analysis Stage ---")
	diagnostics := make([]*ast_domain.Diagnostic, 0, initialSemanticDiagnosticsCapacity)
	flattenedAST := linkingResult.LinkedAST
	virtualModule := linkingResult.VirtualModule

	mainVirtualComponent, err := findMainComponent(ctx, virtualModule, entryPointPath)
	if err != nil {
		return nil, nil, fmt.Errorf("finding main component for %q: %w", entryPointPath, err)
	}

	if flattenedAST == nil || len(flattenedAST.RootNodes) == 0 {
		l.Internal(ctx, "[ANNOTATOR] AST is empty, skipping analysis.")
		return createEmptyAnnotationResult(flattenedAST, linkingResult, mainVirtualComponent, entryPointPath), diagnostics, nil
	}

	rootCtx := setupAndPopulateRootContext(ctx, mainVirtualComponent, resolver, &diagnostics, globalTranslationKeys)
	scopes := newScopeRecorder(recordScopes)
	scopes.recordRoot(mainVirtualComponent.HashedName, rootCtx)
	pkValidator := createPKValidator(ctx, mainVirtualComponent)

	initialVisitor := NewSemanticAnalyser(resolver, rootCtx, nil, actions, virtualModule, scopes, SemanticAnalyserConfig{
		MainComponentHash: mainVirtualComponent.HashedName,
		PKValidator:       pkValidator,
	})

	if err := runASTTraversal(ctx, flattenedAST, initialVisitor); err != nil {
		l.Error(ctx, "AST traversal failed with an error.", logger_domain.Error(err))
		return nil, diagnostics, fmt.Errorf("semantic analysis walk failed: %w", err)
	}

	runPostTraversalValidation(pkValidator, rootCtx, mainVirtualComponent, virtualModule, &diagnostics)

	result := buildAnnotationResult(flattenedAST, virtualModule, linkingResult, scopes.finish(), mainVirtualComponent)
	l.Internal(ctx, "--- [ANNOTATOR END] --- Semantic Analysis Stage Completed ---", logger_domain.Int("diagnostics_found", len(diagnostics)))
	return result, diagnostics, nil
}

// createEmptyAnnotationResult creates the AnnotationResult for a component whose template
// is empty, such as a script-only or comment-only component. It carries the virtual
// module and main component data like a full result, so later stages can find the
// component, and gives a missing AST the entry point's source path.
//
// Takes flattenedAST (*ast_domain.TemplateAST) which is the empty AST, or nil.
// Takes linkingResult (*annotator_dto.LinkingResult) which holds the virtual module and
// combined CSS.
// Takes mainComponent (*annotator_dto.VirtualComponent) which is the entry point
// component.
// Takes entryPointPath (string) which is the entry point's source path.
//
// Returns *annotator_dto.AnnotationResult which wraps the empty AST.
func createEmptyAnnotationResult(
	flattenedAST *ast_domain.TemplateAST,
	linkingResult *annotator_dto.LinkingResult,
	mainComponent *annotator_dto.VirtualComponent,
	entryPointPath string,
) *annotator_dto.AnnotationResult {
	if flattenedAST == nil {
		flattenedAST = &ast_domain.TemplateAST{}
	}
	if flattenedAST.SourcePath == nil {
		flattenedAST.SourcePath = &entryPointPath
	}
	return buildAnnotationResult(flattenedAST, linkingResult.VirtualModule, linkingResult, nil, mainComponent)
}

// setupAndPopulateRootContext creates and fills the root analysis context with debug
// logging.
//
// Takes mainVirtualComponent (*annotator_dto.VirtualComponent) which provides the main
// component to analyse.
// Takes resolver (*TypeResolver) which resolves types during analysis.
// Takes diagnostics (*[]*ast_domain.Diagnostic) which collects any diagnostic messages.
// Takes globalTranslationKeys (map[string]struct{}) which holds project-level T() keys.
//
// Returns *AnalysisContext which is the filled root context ready for use.
func setupAndPopulateRootContext(
	ctx context.Context,
	mainVirtualComponent *annotator_dto.VirtualComponent,
	resolver *TypeResolver,
	diagnostics *[]*ast_domain.Diagnostic,
	globalTranslationKeys map[string]struct{},
) *AnalysisContext {
	ctx, l := logger_domain.From(ctx, log)
	if l.Enabled(ctx, logger_domain.LevelTrace) {
		l.Trace(ctx, "--- [TYPE INSPECTOR STATE SNAPSHOT] ---")
		for _, line := range resolver.inspector.Debug(ctx, mainVirtualComponent.CanonicalGoPackagePath, mainVirtualComponent.VirtualGoFilePath) {
			l.Trace(ctx, line)
		}
		l.Trace(ctx, "--- [END SNAPSHOT] ---")
	}

	l.Trace(ctx, "[ANNOTATOR] Creating root analysis context.",
		logger_domain.String("packagePath", mainVirtualComponent.CanonicalGoPackagePath),
		logger_domain.String("packageName", mainVirtualComponent.RewrittenScriptAST.Name.Name),
		logger_domain.String("sourcePath", mainVirtualComponent.Source.SourcePath),
	)

	rootCtx := NewRootAnalysisContext(
		diagnostics,
		mainVirtualComponent.CanonicalGoPackagePath,
		mainVirtualComponent.RewrittenScriptAST.Name.Name,
		mainVirtualComponent.VirtualGoFilePath,
		mainVirtualComponent.Source.SourcePath,
	)

	rootCtx.TranslationKeys = buildTranslationKeySet(mainVirtualComponent, globalTranslationKeys)

	PopulateRootContext(ctx, rootCtx, resolver, mainVirtualComponent)
	l.Trace(ctx, "[SA-DEBUG] TOP-LEVEL: Populated Root Context")
	logAnalysisContext(ctx, rootCtx, "Initial Root Context")

	return rootCtx
}

// buildTranslationKeySet collects local and global translation keys available to a
// component.
//
// Takes vc (*annotator_dto.VirtualComponent) which provides the component that holds
// local translation data.
// Takes globalTranslationKeys (map[string]struct{}) which holds the project-level keys.
//
// Returns *TranslationKeySet which holds the local and global keys, or nil only when
// there are no keys of either kind to validate against (so T() and LT() are not checked).
func buildTranslationKeySet(vc *annotator_dto.VirtualComponent, globalTranslationKeys map[string]struct{}) *TranslationKeySet {
	localKeys := collectLocalTranslationKeys(vc)

	if len(localKeys) == 0 && len(globalTranslationKeys) == 0 {
		return nil
	}

	return &TranslationKeySet{
		LocalKeys:  localKeys,
		GlobalKeys: globalTranslationKeys,
	}
}

// collectLocalTranslationKeys gathers the union of translation keys defined in a
// component's own <i18n> block across every locale.
//
// Takes vc (*annotator_dto.VirtualComponent) which is the component whose keys are read.
//
// Returns map[string]struct{} which holds the local keys, or nil when there are none.
func collectLocalTranslationKeys(vc *annotator_dto.VirtualComponent) map[string]struct{} {
	if vc == nil || vc.Source == nil {
		return nil
	}

	localTrans := vc.Source.LocalTranslations
	if len(localTrans) == 0 {
		return nil
	}

	var estimatedSize int
	for _, localeKeys := range localTrans {
		estimatedSize = len(localeKeys)
		break
	}
	localKeys := make(map[string]struct{}, estimatedSize)
	for _, localeKeys := range localTrans {
		for key := range localeKeys {
			localKeys[key] = struct{}{}
		}
	}

	if len(localKeys) == 0 {
		return nil
	}

	return localKeys
}

// findMainComponent finds and checks the main component in the virtual module.
//
// Takes virtualModule (*annotator_dto.VirtualModule) which contains the component graph
// and hash mappings.
// Takes entryPointPath (string) which specifies the path to look up in the component
// graph.
//
// Returns *annotator_dto.VirtualComponent which is the main component for the given entry
// point.
// Returns error when the entry point path is not found in the graph or the component hash
// cannot be resolved.
func findMainComponent(ctx context.Context, virtualModule *annotator_dto.VirtualModule, entryPointPath string) (*annotator_dto.VirtualComponent, error) {
	ctx, l := logger_domain.From(ctx, log)
	mainComponentHashedName, ok := virtualModule.Graph.PathToHashedName[entryPointPath]
	if !ok {
		return nil, fmt.Errorf("internal consistency error: entry point path '%s' not found in component graph", entryPointPath)
	}
	l.Trace(ctx, "[ANNOTATOR] Entry point component identified.", logger_domain.String("HashedName", mainComponentHashedName))

	mainVirtualComponent, ok := virtualModule.ComponentsByHash[mainComponentHashedName]
	if !ok {
		l.Error(ctx, "FATAL: Inconsistency detected. Cannot find main component in VirtualModule.ComponentsByHash.",
			logger_domain.String("lookupKey", mainComponentHashedName),
		)
		return nil, fmt.Errorf("internal consistency error: could not find main virtual component for hash '%s'", mainComponentHashedName)
	}

	return mainVirtualComponent, nil
}

// createPKValidator creates a PK validator for client-side event handlers.
//
// Takes comp (*annotator_dto.VirtualComponent) which provides the component source
// containing the client script and imports.
//
// Returns *PKValidator which checks client-side event handler functions, or nil if no
// client script exists.
func createPKValidator(ctx context.Context, comp *annotator_dto.VirtualComponent) *PKValidator {
	ctx, l := logger_domain.From(ctx, log)
	if comp.Source.ClientScript == "" {
		return nil
	}

	validator := NewPKValidator(comp.Source.ClientScript, comp.Source.SourcePath)

	partialAliases := make([]string, 0, len(comp.Source.PikoImports))
	for _, imp := range comp.Source.PikoImports {
		partialAliases = append(partialAliases, imp.Alias)
	}
	validator.RegisterImportedPartials(partialAliases)

	l.Internal(ctx, "[ANNOTATOR] Created PK validator for client script exports.")
	return validator
}

// runASTTraversal walks through the AST using the given visitor.
//
// Takes ast (*ast_domain.TemplateAST) which is the tree to traverse.
// Takes visitor (*SemanticAnalyser) which processes each node.
//
// Returns error when the traversal fails.
func runASTTraversal(ctx context.Context, ast *ast_domain.TemplateAST, visitor *SemanticAnalyser) error {
	ctx, l := logger_domain.From(ctx, log)
	l.Internal(ctx, "[ANNOTATOR] Starting AST traversal with visitor...")
	err := ast.Accept(ctx, visitor)
	l.Internal(ctx, "[ANNOTATOR] AST traversal complete.")
	if err != nil {
		return fmt.Errorf("traversing AST: %w", err)
	}
	return nil
}

// runPostTraversalValidation runs checks after the full AST walk is complete.
//
// Takes pkValidator (*PKValidator) which checks partial file templates.
// Takes rootCtx (*AnalysisContext) which provides the analysis context.
// Takes mainComp (*annotator_dto.VirtualComponent) which is the main component.
// Takes virtualModule (*annotator_dto.VirtualModule) which is the module to check.
// Takes diagnostics (*[]*ast_domain.Diagnostic) which collects any problems found.
func runPostTraversalValidation(
	pkValidator *PKValidator,
	rootCtx *AnalysisContext,
	mainComp *annotator_dto.VirtualComponent,
	virtualModule *annotator_dto.VirtualModule,
	diagnostics *[]*ast_domain.Diagnostic,
) {
	if pkValidator != nil && pkValidator.HasClientScript() {
		scriptLocation := getClientScriptLocation(mainComp)
		pkValidator.ReportUnusedExports(rootCtx, scriptLocation)
		pkValidator.ReportOrphanedPartials(rootCtx, scriptLocation)
	}

	partialAnalyser := NewPartialDependencyAnalyser()
	cycleDiagnostics := partialAnalyser.AnalyseVirtualModule(virtualModule, mainComp)
	*diagnostics = append(*diagnostics, cycleDiagnostics...)
}

// buildAnnotationResult builds the final annotation result by combining all processed
// data into a single structure.
//
// Takes flattenedAST (*ast_domain.TemplateAST) which is the processed template tree.
// Takes virtualModule (*annotator_dto.VirtualModule) which holds the module data.
// Takes linkingResult (*annotator_dto.LinkingResult) which contains the CSS and
// invocation data.
// Takes scopes (*annotator_dto.EditorScopeFrames) which holds the recorded editor scope
// frames, nil outside editor requests.
// Takes mainComp (*annotator_dto.VirtualComponent) which provides the entry point style
// blocks and client script.
//
// Returns *annotator_dto.AnnotationResult which holds all annotation data in one
// structure.
func buildAnnotationResult(
	flattenedAST *ast_domain.TemplateAST,
	virtualModule *annotator_dto.VirtualModule,
	linkingResult *annotator_dto.LinkingResult,
	scopes *annotator_dto.EditorScopeFrames,
	mainComp *annotator_dto.VirtualComponent,
) *annotator_dto.AnnotationResult {
	return &annotator_dto.AnnotationResult{
		AnnotatedAST:          flattenedAST,
		ModalFacts:            nil,
		SrcsetVariants:        nil,
		Identity:              nextAnnotationIdentity(),
		VirtualModule:         virtualModule,
		StyleBlock:            linkingResult.CombinedCSS,
		AssetRefs:             nil,
		CustomTags:            nil,
		UniqueInvocations:     linkingResult.UniqueInvocations,
		AssetDependencies:     nil,
		EditorScopes:          scopes,
		EntryPointStyleBlocks: mainComp.Source.StyleBlocks,
		ClientScript:          mainComp.Source.ClientScript,
		ClientScriptFacts:     buildClientScriptFacts(flattenedAST, virtualModule, mainComp),
		SitemapImageURLs:      nil,
		ImportedStylePaths:    nil,
		CheckedAssets:         nil,
		ScopedCSSSummary:      linkingResult.ScopedCSSSummary,
		UsesCaptcha:           false,
		SitemapNoindex:        false,
		TreeReleased:          false,
	}
}

// determineEffectiveKeyForChildren finds the key expression to pass to child nodes.
//
// Takes node (*ast_domain.TemplateNode) which is the template node to check.
//
// Returns ast_domain.Expression which is the key expression, or nil if none is found.
func determineEffectiveKeyForChildren(node *ast_domain.TemplateNode) ast_domain.Expression {
	if node.GoAnnotations != nil && node.GoAnnotations.EffectiveKeyExpression != nil {
		return node.GoAnnotations.EffectiveKeyExpression
	}
	if node.Key != nil {
		return node.Key
	}
	return nil
}

// resolveAndValidate resolves type annotations for a directive and runs validation.
//
// Takes d (*ast_domain.Directive) which is the directive to process.
// Takes analysisContext (*AnalysisContext) which provides the analysis context.
// Takes resolver (*TypeResolver) which resolves type annotations.
// Takes validateFunction (func(*ast_domain.Directive, *AnalysisContext)) which validates
// the directive after resolution.
func resolveAndValidate(ctx context.Context, d *ast_domain.Directive, analysisContext *AnalysisContext, resolver *TypeResolver, validateFunction func(*ast_domain.Directive, *AnalysisContext)) {
	if d == nil || d.Expression == nil {
		return
	}
	d.GoAnnotations = resolver.Resolve(ctx, analysisContext, d.Expression, d.Location)
	if validateFunction != nil {
		validateFunction(d, analysisContext)
	}
}

// validateForDirective checks that a p-for directive has valid loop syntax.
//
// A named collection type, such as `type Tags map[string]int`, is checked through its
// underlying type, as Go's range statement does.
//
// Takes d (*ast_domain.Directive) which is the directive to validate.
// Takes analysisContext (*AnalysisContext) which holds the analysis state for reporting
// errors.
// Takes resolver (*TypeResolver) which looks named types up, or nil to check the type as
// written.
func validateForDirective(ctx context.Context, d *ast_domain.Directive, analysisContext *AnalysisContext, resolver *TypeResolver) {
	if rejectEventPlaceholderInDirective(d, analysisContext) || rejectFormPlaceholderInDirective(d, analysisContext) {
		return
	}
	forExpr, ok := d.Expression.(*ast_domain.ForInExpression)
	if !ok {
		analysisContext.addDiagnostic(ast_domain.Error, "p-for expression is not a valid 'in' loop (e.g., 'item in items')",
			d.RawExpression, d.Location, d.GoAnnotations, annotator_dto.CodeInvalidLoopExpression)
		return
	}
	ann := getAnnotationFromExpression(forExpr.Collection)
	if ann == nil || ann.ResolvedType == nil || isIterable(resolver.rangeTypeInfo(ctx, analysisContext, ann.ResolvedType)) {
		return
	}
	typeName := goastutil.ASTToTypeString(ann.ResolvedType.TypeExpression, ann.ResolvedType.PackageAlias)
	analysisContext.addDiagnosticForExpression(ast_domain.Error, fmt.Sprintf("Cannot loop over type '%s'", typeName),
		d.Expression, d.Location, d.GoAnnotations, annotator_dto.CodeInvalidLoopExpression)
}

// isIterable reports whether the given type can be iterated over.
//
// Named types must be looked through with rangeTypeInfo first.
//
// Takes typeInfo (*ast_domain.ResolvedTypeInfo) which describes the type to check.
//
// Returns bool which is true for arrays, slices, maps, and strings.
func isIterable(typeInfo *ast_domain.ResolvedTypeInfo) bool {
	if typeInfo == nil || typeInfo.TypeExpression == nil {
		return false
	}
	switch typeInfo.TypeExpression.(type) {
	case *goast.ArrayType, *goast.MapType:
		return true
	case *goast.Ident:
		return typeInfo.TypeExpression.(*goast.Ident).Name == "string"
	}
	return false
}

// logAnalysisContext writes the current analysis context state to the log.
//
// Takes analysisContext (*AnalysisContext) which provides the context to log.
// Takes title (string) which labels the log entry.
func logAnalysisContext(ctx context.Context, analysisContext *AnalysisContext, title string) {
	ctx, l := logger_domain.From(ctx, log)
	if analysisContext == nil || !l.Enabled(ctx, logger_domain.LevelTrace) {
		return
	}
	l.Trace(ctx, title,
		logger_domain.String("CurrentGoFullPackagePath", analysisContext.CurrentGoFullPackagePath),
		logger_domain.String("CurrentGoPackageName", analysisContext.CurrentGoPackageName),
		logger_domain.String("SFCSourcePath", analysisContext.SFCSourcePath),
		logger_domain.String("SymbolsInScope", strings.Join(analysisContext.Symbols.AllSymbolNames(), ", ")),
	)
}

// getClientScriptLocation returns the source location of the client script block in a
// virtual component.
//
// Takes vc (*annotator_dto.VirtualComponent) which provides the component containing the
// client script.
//
// Returns ast_domain.Location which gives the position of the script block, or line 1 if
// no location is found.
func getClientScriptLocation(vc *annotator_dto.VirtualComponent) ast_domain.Location {
	if vc == nil || vc.Source == nil {
		return ast_domain.Location{Line: 1, Column: 1}
	}
	return ast_domain.Location{Line: 1, Column: 1}
}

// authoringInvocation identifies the invocation that supplies a node's props and state.
//
// A projected slot uses its author's invocation. Other nodes use their enclosing
// invocation.
//
// Takes node (*ast_domain.TemplateNode) which is the node.
// Takes current (*ast_domain.PartialInvocationInfo) which is the enclosing invocation, or
// nil.
// Takes partialMap (map[string]*ast_domain.PartialInvocationInfo) which indexes the
// ancestor invocations by partial hash.
//
// Returns *ast_domain.PartialInvocationInfo which is the invocation, or nil.
func authoringInvocation(
	node *ast_domain.TemplateNode,
	current *ast_domain.PartialInvocationInfo,
	partialMap map[string]*ast_domain.PartialInvocationInfo,
) *ast_domain.PartialInvocationInfo {
	if ann := node.GoAnnotations; ann != nil && ann.PartialInfo == nil && ann.OriginalPackageAlias != nil {
		if owner := partialMap[*ann.OriginalPackageAlias]; owner != nil {
			return owner
		}
	}
	return current
}

// withPartialInvocation returns the ancestor invocation index seen below a node whose
// active invocation is pInfo. The index given is never written.
//
// Takes partialMap (map[string]*ast_domain.PartialInvocationInfo) which indexes the
// ancestor invocations by partial hash.
// Takes pInfo (*ast_domain.PartialInvocationInfo) which is the active invocation, or nil.
//
// Returns map[string]*ast_domain.PartialInvocationInfo which is partialMap itself when
// pInfo adds nothing new, otherwise a copy holding pInfo.
func withPartialInvocation(
	partialMap map[string]*ast_domain.PartialInvocationInfo,
	pInfo *ast_domain.PartialInvocationInfo,
) map[string]*ast_domain.PartialInvocationInfo {
	if pInfo == nil || pInfo.PartialPackageName == "" || partialMap[pInfo.PartialPackageName] == pInfo {
		return partialMap
	}
	extended := make(map[string]*ast_domain.PartialInvocationInfo, len(partialMap)+1)
	maps.Copy(extended, partialMap)
	extended[pInfo.PartialPackageName] = pInfo
	return extended
}
