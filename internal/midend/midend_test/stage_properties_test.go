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

package midend_test

import (
	"context"
	"errors"
	"fmt"
	goast "go/ast"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/midend/midend_domain"
	"piko.sh/piko/internal/midend/midend_domain/verify"
	"piko.sh/piko/internal/midend/midend_dto"
	"piko.sh/piko/internal/render/render_dto"
)

type normalisedStreamOp struct {
	Name       string
	ExprText   string
	NodeTag    string
	NodeType   ast_domain.NodeType
	TextOffset uint32
	TextLength uint32
	MetaIndex  uint32
	MatchIndex uint32
	Kind       midend_dto.StreamOpKind
	Format     midend_dto.StreamExprFormat
	Flags      uint8
	HasNode    bool
}

type normalisedIfChain struct {
	BranchTypes   []ast_domain.DirectiveType
	BranchConds   []string
	BranchTagName []string
	ChainID       uint32
	HasElse       bool
}

type normalisedAttrSlot struct {
	Name  string
	Value string
	Kind  midend_dto.AttributeSlotKind
}

type normalisedAttrPlan struct {
	NodePath     string
	Slots        []normalisedAttrSlot
	StaticCount  int
	RuntimeCount int
	WriterCount  int
}

type normalisedCompileOutput struct {
	TreeDump     string
	StaticText   string
	AttrPlans    []normalisedAttrPlan
	IfChains     []normalisedIfChain
	PassReports  []midend_dto.PassReport
	Ops          []normalisedStreamOp
	Stats        midend_dto.LoweringStats
	BufferHint   midend_dto.StreamBufferHint
	HoleCount    int
	Capabilities midend_dto.StreamCapabilities
	Verdict      midend_dto.ComponentVerdict
}

func TestStageProperties_InputImmutabilityAcrossPoliciesAndTargets(t *testing.T) {
	t.Parallel()

	renderer := newStaticRendererMock([]byte("<aside>prerendered</aside>"), nil)
	catalogue := sampleSVGCatalogue()

	testCases := []struct {
		deps      midend_domain.CompilerDependencies
		component *annotator_dto.VirtualComponent
		policy    func() midend_dto.Policy
		name      string
		kind      midend_dto.ComponentKind
	}{
		{
			name:      "page on TargetTree with default policy",
			kind:      midend_dto.ComponentPage,
			component: &annotator_dto.VirtualComponent{HashedName: "page_immut_tree", IsPage: true},
			policy: func() midend_dto.Policy {
				policy := midend_dto.DefaultPolicy()
				policy.VerifyAfterPasses = true
				policy.CollectRemarks = true
				return policy
			},
			deps: midend_domain.DefaultCompilerDependencies(nil),
		},
		{
			name:      "page on TargetTree with prerendering",
			kind:      midend_dto.ComponentPage,
			component: &annotator_dto.VirtualComponent{HashedName: "page_immut_prerender", IsPage: true},
			policy: func() midend_dto.Policy {
				policy := midend_dto.DefaultPolicy()
				policy.Prerendering = midend_dto.KindsOf(midend_dto.ComponentPage)
				policy.StripHTMLComments = true
				policy.VerifyAfterPasses = true
				policy.CollectRemarks = true
				return policy
			},
			deps: midend_domain.DefaultCompilerDependencies(renderer),
		},
		{
			name:      "page on TargetHTML with folding hoisting and SVG catalogue",
			kind:      midend_dto.ComponentPage,
			component: &annotator_dto.VirtualComponent{HashedName: "page_immut_html", IsPage: true},
			policy: func() midend_dto.Policy {
				policy := midend_dto.DefaultPolicy()
				policy.Targets = policy.Targets.With(midend_dto.TargetHTML, midend_dto.KindsOf(midend_dto.ComponentPage))
				policy.Prerendering = midend_dto.KindsOf(midend_dto.ComponentPage)
				policy.VerifyAfterPasses = true
				policy.CollectRemarks = true
				return policy
			},
			deps: midend_domain.CompilerDependencies{
				StaticRenderer: renderer,
				SVGCatalogue:   newSVGCatalogueMock(catalogue),
			},
		},
		{
			name: "partial on TargetHTML with strip comments",
			kind: midend_dto.ComponentPartial,
			component: &annotator_dto.VirtualComponent{
				HashedName:  "partial_immut_html",
				PartialName: "card",
				PartialSrc:  "/_piko/partial/card",
				IsPublic:    true,
			},
			policy: func() midend_dto.Policy {
				policy := midend_dto.DefaultPolicy()
				policy.Targets = policy.Targets.With(midend_dto.TargetHTML, midend_dto.KindsOf(midend_dto.ComponentPartial))
				policy.StripHTMLComments = true
				policy.VerifyAfterPasses = true
				return policy
			},
			deps: midend_domain.DefaultCompilerDependencies(nil),
		},
		{
			name:      "email on TargetTree with hydration key elision",
			kind:      midend_dto.ComponentEmail,
			component: &annotator_dto.VirtualComponent{HashedName: "email_immut", IsEmail: true},
			policy: func() midend_dto.Policy {
				policy := midend_dto.DefaultPolicy()
				policy.ElideHydrationKeys = midend_dto.KindsOf(midend_dto.ComponentEmail)
				policy.VerifyAfterPasses = true
				policy.CollectRemarks = true
				return policy
			},
			deps: midend_domain.DefaultCompilerDependencies(nil),
		},
		{
			name:      "pdf on TargetTree with hydration key elision and folding disabled",
			kind:      midend_dto.ComponentPDF,
			component: &annotator_dto.VirtualComponent{HashedName: "pdf_immut", IsPdf: true},
			policy: func() midend_dto.Policy {
				policy := midend_dto.DefaultPolicy()
				policy.DisabledPasses = midend_dto.NewDisabledPasses(
					midend_dto.PassFoldClassObjects,
					midend_dto.PassFoldStyleObjects,
				)
				policy.VerifyAfterPasses = true
				return policy
			},
			deps: midend_domain.DefaultCompilerDependencies(nil),
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			template := buildRichStageTemplate()
			snapshot, err := verify.CaptureTreeSnapshot(template)
			require.NoError(t, err)
			beforeDump := ast_domain.DumpAST(t.Context(), template)

			result, err := midend_domain.Compile(t.Context(), testCase.deps, midend_dto.CompileRequest{
				Template:            template,
				MainComponent:       testCase.component,
				SVGCatalogue:        catalogue,
				Policy:              testCase.policy(),
				Kind:                testCase.kind,
				ClientRuntimeActive: true,
				I18nEnabled:         true,
			})
			require.NoError(t, err)
			require.NotNil(t, result)
			require.NoError(t, snapshot.VerifyUnchanged(template))
			assert.Equal(t, beforeDump, ast_domain.DumpAST(t.Context(), template))
		})
	}

	t.Run("PreparePreview preserves frozen input template", func(t *testing.T) {
		t.Parallel()

		template := buildRichStageTemplate()
		snapshot, err := verify.CaptureTreeSnapshot(template)
		require.NoError(t, err)
		beforeDump := ast_domain.DumpAST(t.Context(), template)

		result, err := midend_domain.PreparePreview(t.Context(), midend_dto.PreviewRequest{
			Template:          template,
			MainComponent:     &annotator_dto.VirtualComponent{HashedName: "page_preview_immut", IsPage: true},
			Kind:              midend_dto.ComponentPage,
			StripHTMLComments: false,
			CollectRemarks:    true,
			VerifyAfterPasses: true,
		})
		require.NoError(t, err)
		require.NotNil(t, result)
		require.NoError(t, snapshot.VerifyUnchanged(template))
		assert.Equal(t, beforeDump, ast_domain.DumpAST(t.Context(), template))
	})
}

func TestStageProperties_DeterminismSequentialAndParallel(t *testing.T) {
	t.Parallel()

	template := buildRichStageTemplate()
	snapshot, err := verify.CaptureTreeSnapshot(template)
	require.NoError(t, err)
	catalogue := sampleSVGCatalogue()
	mainComponent := &annotator_dto.VirtualComponent{HashedName: "page_determinism", IsPage: true}

	policy := midend_dto.DefaultPolicy()
	policy.Targets = policy.Targets.With(midend_dto.TargetHTML, midend_dto.KindsOf(midend_dto.ComponentPage))
	policy.VerifyAfterPasses = true

	request := midend_dto.CompileRequest{
		Template:            template,
		MainComponent:       mainComponent,
		SVGCatalogue:        catalogue,
		Policy:              policy,
		Kind:                midend_dto.ComponentPage,
		ClientRuntimeActive: true,
		I18nEnabled:         true,
	}

	baselineResult, err := midend_domain.Compile(t.Context(), midend_domain.DefaultCompilerDependencies(nil), request)
	require.NoError(t, err)
	require.NotNil(t, baselineResult.Stream)
	baseline := captureNormalisedOutput(t, baselineResult)

	const sequentialRuns = 8
	for range sequentialRuns {
		current, compileErr := midend_domain.Compile(t.Context(), midend_domain.DefaultCompilerDependencies(nil), request)
		require.NoError(t, compileErr)
		assert.Equal(t, baseline, captureNormalisedOutput(t, current))
	}

	const parallelWorkers = 12
	results := make([]normalisedCompileOutput, parallelWorkers)
	errs := make([]error, parallelWorkers)

	var waitGroup sync.WaitGroup
	for worker := range parallelWorkers {
		waitGroup.Go(func() {
			current, compileErr := midend_domain.Compile(t.Context(), midend_domain.DefaultCompilerDependencies(nil), request)
			if compileErr != nil {
				errs[worker] = compileErr
				return
			}
			results[worker] = captureNormalisedOutput(t, current)
		})
	}
	waitGroup.Wait()

	for worker := range parallelWorkers {
		require.NoError(t, errs[worker])
		assert.Equal(t, baseline, results[worker], "parallel worker %d produced a different output", worker)
	}
	require.NoError(t, snapshot.VerifyUnchanged(template))
}

func TestStageProperties_PolicyValidationErrors(t *testing.T) {
	t.Parallel()

	validTree := &ast_domain.TemplateAST{
		RootNodes: []*ast_domain.TemplateNode{ast_domain.NewElementNode("div", nil, nil)},
	}
	pageComponent := &annotator_dto.VirtualComponent{HashedName: "page_policy", IsPage: true}

	t.Run("prerendering without hoisting via policy kinds", func(t *testing.T) {
		t.Parallel()
		policy := midend_dto.DefaultPolicy()
		policy.StaticHoisting = midend_dto.NoKinds
		policy.Prerendering = midend_dto.KindsOf(midend_dto.ComponentPage)
		require.ErrorIs(t, midend_domain.ValidatePolicy(policy), midend_domain.ErrPassRequirement)

		_, err := midend_domain.Compile(t.Context(), midend_domain.DefaultCompilerDependencies(newStaticRendererMock(nil, nil)), midend_dto.CompileRequest{
			Template:      validTree,
			MainComponent: pageComponent,
			Policy:        policy,
			Kind:          midend_dto.ComponentPage,
		})
		require.ErrorIs(t, err, midend_domain.ErrPassRequirement)
	})

	t.Run("prerendering without hoisting via DisabledPasses", func(t *testing.T) {
		t.Parallel()
		policy := midend_dto.DefaultPolicy()
		policy.Prerendering = midend_dto.KindsOf(midend_dto.ComponentPage)
		policy.DisabledPasses = midend_dto.NewDisabledPasses(midend_dto.PassHoistStaticSubtrees)
		require.ErrorIs(t, midend_domain.ValidatePolicy(policy), midend_domain.ErrPassRequirement)
	})

	t.Run("disabling every mandatory pass fails loudly", func(t *testing.T) {
		t.Parallel()
		for _, meta := range midend_domain.PassTable() {
			if !meta.Mandatory {
				continue
			}
			policy := midend_dto.DefaultPolicy()
			policy.DisabledPasses = midend_dto.NewDisabledPasses(meta.ID)
			require.ErrorIs(t, midend_domain.ValidatePolicy(policy), midend_domain.ErrMandatoryPassDisabled, "mandatory pass %s", meta.ID)
		}
	})

	t.Run("unknown pass ID in DisabledPasses fails loudly", func(t *testing.T) {
		t.Parallel()
		policy := midend_dto.DefaultPolicy()
		policy.DisabledPasses = midend_dto.NewDisabledPasses(midend_dto.PassID("not-a-real-pass"))
		require.ErrorIs(t, midend_domain.ValidatePolicy(policy), midend_domain.ErrUnknownPass)
	})

	t.Run("unsupported component kinds for TargetHTML fail loudly", func(t *testing.T) {
		t.Parallel()
		for _, unsupportedKind := range []midend_dto.ComponentKind{midend_dto.ComponentEmail, midend_dto.ComponentPDF} {
			policy := midend_dto.DefaultPolicy()
			policy.Targets = policy.Targets.With(midend_dto.TargetHTML, midend_dto.KindsOf(unsupportedKind))
			require.ErrorIs(t, midend_domain.ValidatePolicy(policy), midend_domain.ErrTargetUnsupported, "kind %s", unsupportedKind)
		}

		unknownTargetPolicy := midend_dto.DefaultPolicy()
		unknownTargetPolicy.Targets[midend_dto.ComponentPage] = midend_dto.Target(99)
		require.ErrorIs(t, midend_domain.ValidatePolicy(unknownTargetPolicy), midend_domain.ErrTargetUnsupported)
	})

	t.Run("unsupported component kinds for optional passes fail loudly", func(t *testing.T) {
		t.Parallel()
		prerenderEmail := midend_dto.DefaultPolicy()
		prerenderEmail.Prerendering = midend_dto.KindsOf(midend_dto.ComponentEmail)
		require.ErrorIs(t, midend_domain.ValidatePolicy(prerenderEmail), midend_domain.ErrPassUnsupported)

		prunePage := midend_dto.DefaultPolicy()
		prunePage.PruneTreeOffline = midend_dto.KindsOf(midend_dto.ComponentPage)
		require.ErrorIs(t, midend_domain.ValidatePolicy(prunePage), midend_domain.ErrPassUnsupported)
	})

	t.Run("missing or disabled static renderer when prerendering is active", func(t *testing.T) {
		t.Parallel()
		policy := midend_dto.DefaultPolicy()
		policy.Prerendering = midend_dto.KindsOf(midend_dto.ComponentPage)

		_, nilRendererErr := midend_domain.Compile(t.Context(), midend_domain.CompilerDependencies{}, midend_dto.CompileRequest{
			Template:      validTree,
			MainComponent: pageComponent,
			Policy:        policy,
			Kind:          midend_dto.ComponentPage,
		})
		require.ErrorIs(t, nilRendererErr, midend_domain.ErrMissingStaticRenderer)

		_, disabledRendererErr := midend_domain.Compile(t.Context(), midend_domain.DefaultCompilerDependencies(nil), midend_dto.CompileRequest{
			Template:      validTree,
			MainComponent: pageComponent,
			Policy:        policy,
			Kind:          midend_dto.ComponentPage,
		})
		require.ErrorIs(t, disabledRendererErr, midend_domain.ErrMissingStaticRenderer)
		require.ErrorIs(t, disabledRendererErr, midend_domain.ErrStaticRendererDisabled)
	})

	t.Run("nil MainComponent fails loudly in Compile and PreparePreview", func(t *testing.T) {
		t.Parallel()
		_, compileErr := midend_domain.Compile(t.Context(), midend_domain.DefaultCompilerDependencies(nil), midend_dto.CompileRequest{
			Template: validTree,
			Policy:   midend_dto.DefaultPolicy(),
			Kind:     midend_dto.ComponentPage,
		})
		require.ErrorIs(t, compileErr, midend_domain.ErrNoMainComponent)

		_, previewErr := midend_domain.PreparePreview(t.Context(), midend_dto.PreviewRequest{
			Template: validTree,
			Kind:     midend_dto.ComponentPage,
		})
		require.ErrorIs(t, previewErr, midend_domain.ErrNoMainComponent)
	})
}

func TestStageProperties_CancellationWithCause(t *testing.T) {
	t.Parallel()

	t.Run("pre-cancelled context stops Compile without mutating input", func(t *testing.T) {
		t.Parallel()
		template := buildRichStageTemplate()
		snapshot, err := verify.CaptureTreeSnapshot(template)
		require.NoError(t, err)

		cause := errors.New("compile superseded by newer edit")
		ctx, cancel := context.WithCancelCause(t.Context())
		cancel(cause)

		result, compileErr := midend_domain.Compile(ctx, midend_domain.DefaultCompilerDependencies(nil), midend_dto.CompileRequest{
			Template:      template,
			MainComponent: &annotator_dto.VirtualComponent{HashedName: "page_cancel", IsPage: true},
			Policy:        midend_dto.DefaultPolicy(),
			Kind:          midend_dto.ComponentPage,
		})
		require.ErrorIs(t, compileErr, cause)
		assert.Nil(t, result)
		require.NoError(t, snapshot.VerifyUnchanged(template))
	})

	t.Run("pre-cancelled context stops PreparePreview without mutating input", func(t *testing.T) {
		t.Parallel()
		template := buildRichStageTemplate()
		snapshot, err := verify.CaptureTreeSnapshot(template)
		require.NoError(t, err)

		cause := errors.New("preview superseded by newer keystroke")
		ctx, cancel := context.WithCancelCause(t.Context())
		cancel(cause)

		result, previewErr := midend_domain.PreparePreview(ctx, midend_dto.PreviewRequest{
			Template:      template,
			MainComponent: &annotator_dto.VirtualComponent{HashedName: "page_preview_cancel", IsPage: true},
			Kind:          midend_dto.ComponentPage,
		})
		require.ErrorIs(t, previewErr, cause)
		assert.Nil(t, result)
		require.NoError(t, snapshot.VerifyUnchanged(template))
	})

	t.Run("mid-pipeline cancellation stops Compile cleanly without mutating input", func(t *testing.T) {
		t.Parallel()
		template := buildRichStageTemplate()
		snapshot, err := verify.CaptureTreeSnapshot(template)
		require.NoError(t, err)

		cause := errors.New("cancelled during prerender pass")
		ctx, cancel := context.WithCancelCause(t.Context())
		renderer := newStaticRendererMock([]byte("<aside>prerendered</aside>"), func() {
			cancel(cause)
		})

		policy := midend_dto.DefaultPolicy()
		policy.Targets = policy.Targets.With(midend_dto.TargetHTML, midend_dto.KindsOf(midend_dto.ComponentPage))
		policy.Prerendering = midend_dto.KindsOf(midend_dto.ComponentPage)

		result, compileErr := midend_domain.Compile(ctx, midend_domain.DefaultCompilerDependencies(renderer), midend_dto.CompileRequest{
			Template:      template,
			MainComponent: &annotator_dto.VirtualComponent{HashedName: "page_mid_cancel", IsPage: true},
			Policy:        policy,
			Kind:          midend_dto.ComponentPage,
		})
		require.ErrorIs(t, compileErr, cause)
		assert.Nil(t, result)
		require.NoError(t, snapshot.VerifyUnchanged(template))
	})
}

func typedIdent(name, canonicalType string) *ast_domain.Identifier {
	return &ast_domain.Identifier{
		Name: name,
		GoAnnotations: &ast_domain.GoGeneratorAnnotation{
			ResolvedType: &ast_domain.ResolvedTypeInfo{
				CanonicalTypeString: canonicalType,
			},
		},
	}
}

func sampleSVGCatalogue() *midend_dto.SVGCatalogueSnapshot {
	return &midend_dto.SVGCatalogueSnapshot{
		Assets: map[string]midend_dto.SVGAssetEntry{
			"@/lib/icons/star.svg": {
				AssetID:      "example.com/app/lib/icons/star.svg",
				EscapedID:    "example.com/app/lib/icons/star.svg",
				Digest:       "sha256:star",
				OpenTagAttrs: `viewBox="0 0 24 24" fill="none"`,
				SymbolMarkup: `<symbol id="example.com/app/lib/icons/star.svg" viewBox="0 0 24 24"><path d="M1 1"/></symbol>`,
				ViewBox:      "0 0 24 24",
				Valid:        true,
			},
			"@/lib/icons/quote.svg": {
				AssetID:      "example.com/app/lib/icons/quote.svg",
				EscapedID:    "example.com/app/lib/icons/quote.svg",
				Digest:       "sha256:quote",
				OpenTagAttrs: `viewBox="0 0 24 24" aria-label="a&quot; onmouseover=&quot;alert(1)" class="icon x&amp;y"`,
				SymbolMarkup: `<symbol id="example.com/app/lib/icons/quote.svg" viewBox="0 0 24 24"><path d="M1 1"/></symbol>`,
				ViewBox:      "0 0 24 24",
				Valid:        true,
			},
			"@/lib/icons/a&b.svg": {
				AssetID:      "example.com/app/lib/icons/a&b.svg",
				EscapedID:    "example.com/app/lib/icons/a&amp;b.svg",
				Digest:       "sha256:ampersand",
				OpenTagAttrs: `viewBox="0 0 24 24"`,
				SymbolMarkup: `<symbol id="example.com/app/lib/icons/a&amp;b.svg" viewBox="0 0 24 24"><path d="M1 1"/></symbol>`,
				ViewBox:      "0 0 24 24",
				Valid:        true,
			},
			"@/lib/icons/broken.svg": {
				AssetID: "example.com/app/lib/icons/broken.svg",
				Valid:   false,
			},
		},
		DynamicDirectories: map[string]midend_dto.SVGDynamicDirectoryEntry{
			"@/lib/icons/": {
				DirectoryPrefix: "@/lib/icons/",
				HelperName:      "LookupSVG_lib_icons_deadbeef",
				Entries: []midend_dto.SVGAssetEntry{
					{AssetID: "example.com/app/lib/icons/star.svg", Valid: true},
				},
			},
		},
	}
}

func buildRichStageTemplate() *ast_domain.TemplateAST {
	boolMapAnn := &ast_domain.GoGeneratorAnnotation{
		ResolvedType: &ast_domain.ResolvedTypeInfo{
			TypeExpression: &goast.MapType{Key: goast.NewIdent("string"), Value: goast.NewIdent("bool")},
		},
	}
	stringMapAnn := &ast_domain.GoGeneratorAnnotation{
		ResolvedType: &ast_domain.ResolvedTypeInfo{
			TypeExpression: &goast.MapType{Key: goast.NewIdent("string"), Value: goast.NewIdent("string")},
		},
	}

	ifKey := &ast_domain.StringLiteral{Value: "branch-if"}
	ifBranch := ast_domain.NewElementNode("div", []ast_domain.HTMLAttribute{
		{Name: "class", Value: "card"},
		{Name: "style", Value: "margin: 0; color: red"},
	}, []*ast_domain.TemplateNode{
		ast_domain.NewTextNode("A & B < C"),
	})
	ifBranch.Key = ifKey
	ifBranch.SetDirective(ast_domain.DirectiveIf, &ast_domain.Directive{
		Type:       ast_domain.DirectiveIf,
		Expression: typedIdent("showPrimary", "bool"),
	})
	ifBranch.SetDirective(ast_domain.DirectiveClass, &ast_domain.Directive{
		Type: ast_domain.DirectiveClass,
		Expression: &ast_domain.ObjectLiteral{
			GoAnnotations: boolMapAnn,
			Pairs: map[string]ast_domain.Expression{
				"active": typedIdent("isActive", "bool"),
			},
		},
	})
	ifBranch.SetDirective(ast_domain.DirectiveStyle, &ast_domain.Directive{
		Type: ast_domain.DirectiveStyle,
		Expression: &ast_domain.ObjectLiteral{
			GoAnnotations: stringMapAnn,
			Pairs: map[string]ast_domain.Expression{
				"color": typedIdent("colour", "string"),
			},
		},
	})
	ifBranch.SetDirective(ast_domain.DirectiveShow, &ast_domain.Directive{
		Type:       ast_domain.DirectiveShow,
		Expression: typedIdent("isVisible", "bool"),
	})
	ifBranch.SetDirective(ast_domain.DirectiveRef, &ast_domain.Directive{
		Type:          ast_domain.DirectiveRef,
		RawExpression: "cardRef",
	})

	elseIfBranch := ast_domain.NewElementNode("div", nil, []*ast_domain.TemplateNode{
		ast_domain.NewTextNode("secondary"),
	})
	elseIfBranch.Key = &ast_domain.StringLiteral{Value: "branch-elseif"}
	elseIfBranch.SetDirective(ast_domain.DirectiveElseIf, &ast_domain.Directive{
		Type:       ast_domain.DirectiveElseIf,
		Expression: typedIdent("showSecondary", "bool"),
		ChainKey:   ifKey,
	})

	elseBranch := ast_domain.NewElementNode("div", nil, []*ast_domain.TemplateNode{
		ast_domain.NewTextNode("fallback"),
	})
	elseBranch.Key = &ast_domain.StringLiteral{Value: "branch-else"}
	elseBranch.SetDirective(ast_domain.DirectiveElse, &ast_domain.Directive{
		Type:     ast_domain.DirectiveElse,
		ChainKey: ifKey,
	})

	staticAside := ast_domain.NewElementNode("aside", nil, []*ast_domain.TemplateNode{
		ast_domain.NewTextNode("static footer"),
	})
	staticAside.GoAnnotations = &ast_domain.GoGeneratorAnnotation{
		IsStatic:             true,
		IsFullyPrerenderable: true,
	}

	loopText := &ast_domain.TemplateNode{NodeType: ast_domain.NodeText}
	loopText.SetRichText([]ast_domain.TextPart{
		{IsLiteral: true, Literal: "Item: "},
		{IsLiteral: false, Expression: typedIdent("item", "string")},
	})
	loopItem := ast_domain.NewElementNode("li", nil, []*ast_domain.TemplateNode{loopText})
	loopItem.SetDirective(ast_domain.DirectiveFor, &ast_domain.Directive{
		Type: ast_domain.DirectiveFor,
		Expression: &ast_domain.ForInExpression{
			IndexVariable: &ast_domain.Identifier{Name: "index"},
			ItemVariable:  &ast_domain.Identifier{Name: "item"},
			Collection:    typedIdent("items", "[]string"),
		},
	})

	svgIcon := ast_domain.NewElementNode(ast_domain.TagPikoSVG, []ast_domain.HTMLAttribute{
		{Name: "src", Value: "@/lib/icons/star.svg"},
		{Name: "class", Value: "icon"},
	}, nil)

	link := ast_domain.NewElementNode(ast_domain.TagPikoA, []ast_domain.HTMLAttribute{
		{Name: "href", Value: "/docs"},
	}, []*ast_domain.TemplateNode{ast_domain.NewTextNode("Docs")})

	comment := &ast_domain.TemplateNode{NodeType: ast_domain.NodeComment, TextContent: " stage comment "}

	return &ast_domain.TemplateAST{
		RootNodes: []*ast_domain.TemplateNode{
			ifBranch,
			ast_domain.NewTextNode(" "),
			elseIfBranch,
			elseBranch,
			staticAside,
			loopItem,
			svgIcon,
			link,
			comment,
		},
	}
}

func captureNormalisedOutput(t *testing.T, result *midend_dto.CompileResult) normalisedCompileOutput {
	t.Helper()

	require.NotNil(t, result)
	require.NotNil(t, result.Tree)

	output := normalisedCompileOutput{
		TreeDump:    ast_domain.DumpAST(t.Context(), result.Tree.Template),
		AttrPlans:   normaliseAttributePlans(result.Tree),
		IfChains:    normaliseIfChains(result.Tree.IfChains),
		PassReports: slices.Clone(result.PassReports),
		Stats:       result.Stats,
		Verdict:     result.Verdict,
	}

	if result.Stream != nil {
		output.StaticText = result.Stream.StaticText
		output.Ops = normaliseStreamOps(result.Stream.Ops)
		output.Capabilities = result.Stream.Capabilities
		output.BufferHint = result.Stream.BufferHint
		output.HoleCount = result.Stream.HoleCount
	}

	return output
}

func normaliseStreamOps(ops []midend_dto.StreamOp) []normalisedStreamOp {
	normalised := make([]normalisedStreamOp, len(ops))
	for index := range ops {
		op := &ops[index]
		exprText := ""
		if op.Expr != nil {
			exprText = op.Expr.String()
		}
		nodeTag := ""
		var nodeType ast_domain.NodeType
		hasNode := op.Node != nil
		if hasNode {
			nodeTag = op.Node.TagName
			nodeType = op.Node.NodeType
		}
		normalised[index] = normalisedStreamOp{
			Kind:       op.Kind,
			Format:     op.Format,
			Flags:      op.Flags,
			Name:       op.Name,
			TextOffset: op.TextOffset,
			TextLength: op.TextLength,
			MetaIndex:  op.MetaIndex,
			MatchIndex: op.MatchIndex,
			ExprText:   exprText,
			NodeTag:    nodeTag,
			NodeType:   nodeType,
			HasNode:    hasNode,
		}
	}
	return normalised
}

func normaliseIfChains(chains map[uint32]*midend_dto.IfChain) []normalisedIfChain {
	if len(chains) == 0 {
		return nil
	}
	ids := make([]uint32, 0, len(chains))
	for id := range chains {
		ids = append(ids, id)
	}
	slices.Sort(ids)

	normalised := make([]normalisedIfChain, 0, len(ids))
	for _, id := range ids {
		chain := chains[id]
		types := make([]ast_domain.DirectiveType, len(chain.Branches))
		conds := make([]string, len(chain.Branches))
		tags := make([]string, len(chain.Branches))
		for index, branch := range chain.Branches {
			types[index] = branch.DirectiveType
			if branch.Condition != nil {
				conds[index] = branch.Condition.String()
			}
			if branch.Node != nil {
				tags[index] = branch.Node.TagName
			}
		}
		normalised = append(normalised, normalisedIfChain{
			ChainID:       chain.ChainID,
			HasElse:       chain.HasElse,
			BranchTypes:   types,
			BranchConds:   conds,
			BranchTagName: tags,
		})
	}
	return normalised
}

func normaliseAttributePlans(unit *midend_dto.TreeUnit) []normalisedAttrPlan {
	if unit == nil || unit.Template == nil || len(unit.AttributePlans) == 0 {
		return nil
	}
	nodePaths := make(map[*ast_domain.TemplateNode]string)
	var indexNodes func(nodes []*ast_domain.TemplateNode, prefix string)
	indexNodes = func(nodes []*ast_domain.TemplateNode, prefix string) {
		for index, node := range nodes {
			if node == nil {
				continue
			}
			path := fmt.Sprintf("%s/%d:%s", prefix, index, node.TagName)
			nodePaths[node] = path
			indexNodes(node.Children, path)
		}
	}
	indexNodes(unit.Template.RootNodes, "")

	plans := make([]normalisedAttrPlan, 0, len(unit.AttributePlans))
	for node, plan := range unit.AttributePlans {
		slots := make([]normalisedAttrSlot, len(plan.Slots))
		for index, slot := range plan.Slots {
			slots[index] = normalisedAttrSlot{
				Kind:  slot.Kind,
				Name:  slot.Name,
				Value: slot.Value,
			}
		}
		plans = append(plans, normalisedAttrPlan{
			NodePath:     nodePaths[node],
			StaticCount:  plan.StaticCount,
			RuntimeCount: plan.RuntimeCount,
			WriterCount:  plan.WriterCount,
			Slots:        slots,
		})
	}
	slices.SortFunc(plans, func(left, right normalisedAttrPlan) int {
		return strings.Compare(left.NodePath, right.NodePath)
	})
	return plans
}

func assertNoAdjacentLiterals(t *testing.T, program *midend_dto.StreamProgram) {
	t.Helper()

	if program == nil {
		return
	}
	for index := 1; index < len(program.Ops); index++ {
		if program.Ops[index-1].Kind == midend_dto.OpLiteral && program.Ops[index].Kind == midend_dto.OpLiteral {
			require.FailNowf(t, "adjacent literals", "found adjacent OpLiteral instructions at indices %d and %d", index-1, index)
		}
	}
}

func newStaticRendererMock(html []byte, onRender func()) *midend_domain.MockStaticRenderer {
	return &midend_domain.MockStaticRenderer{
		RenderStaticNodeFunc: func(ctx context.Context, _ *ast_domain.TemplateNode, _ render_dto.StaticRenderOptions) ([]byte, error) {
			if onRender != nil {
				onRender()
			}
			if cause := context.Cause(ctx); cause != nil {
				return nil, cause
			}
			return html, nil
		},
		IsEnabledFunc: func() bool { return true },
	}
}

func newSVGCatalogueMock(snapshot *midend_dto.SVGCatalogueSnapshot) *midend_domain.MockSVGCatalogue {
	return &midend_domain.MockSVGCatalogue{
		SnapshotFunc:  func() *midend_dto.SVGCatalogueSnapshot { return snapshot },
		IsEnabledFunc: func() bool { return snapshot != nil },
	}
}
