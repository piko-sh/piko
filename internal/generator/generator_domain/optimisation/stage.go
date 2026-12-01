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

package optimisation

import (
	"context"
	"errors"
	"fmt"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
)

var (
	// ErrNoMainComponent reports a stage input without the component being emitted.
	ErrNoMainComponent = errors.New("the optimisation stage needs the component being emitted")
)

// Input is one component's annotated template and the facts the stage reads with it.
type Input struct {
	// Template is the annotated template. It is frozen and shared, and the stage never
	// writes it.
	Template *ast_domain.TemplateAST

	// MainComponent is the component being emitted.
	MainComponent *annotator_dto.VirtualComponent

	// Components maps every component of the build by its hashed name, for the partials the
	// template invokes.
	Components map[string]*annotator_dto.VirtualComponent

	// ClientScripts holds the annotator's client script facts, which decide whether an event
	// handler without a modifier becomes an attribute.
	ClientScripts annotator_dto.ClientScriptFacts

	// ComponentHash is the hashed name written to data-pk-partial beside a p-ref, or empty
	// to omit the attribute.
	ComponentHash string

	// Passes holds the rows selected for the component.
	Passes Set

	// StripHTMLComments leaves HTML comments out of the bytes the prerender row renders, as
	// the page render leaves them out.
	StripHTMLComments bool

	// RendersWithoutWriters preserves static class and style attributes for preview. It
	// removes p-ref and static event directives once their attributes are materialised.
	RendersWithoutWriters bool
}

// Report counts what each row did to one component.
type Report struct {
	// Rewrites counts the nodes each row rewrote.
	Rewrites [passCount]int

	// Refused counts the candidates each row left alone because a precondition failed.
	Refused [passCount]int
}

// Result is the optimised template of one component. It lives for one emission and is
// never cached or persisted.
type Result struct {
	// Template holds the normalised, rewritten tree. Changed nodes and their ancestors are
	// copied, and unchanged nodes are shared read-only with the input.
	Template *ast_domain.TemplateAST

	// Report counts the work of each row.
	Report Report

	// Passes holds the rows that were selected.
	Passes Set
}

// unit is the state one run of the stage works on.
type unit struct {
	// template holds the stage's private root slice and shares unchanged nodes read-only.
	//
	// The stage copies a node and its containing slice before modifying either.
	template *ast_domain.TemplateAST

	// mainComponent is the component being emitted.
	mainComponent *annotator_dto.VirtualComponent

	// components maps every component of the build by its hashed name.
	components map[string]*annotator_dto.VirtualComponent

	// slabs holds the node copies, children slices and attributes of the run.
	slabs *slabs

	// renderer renders the subtrees the prerender row folds, or nil when the row is not
	// selected.
	renderer StaticRenderer

	// report is the result's report, which a row writes its refusals into.
	report *Report

	// clientScripts holds the annotator's client script facts.
	clientScripts annotator_dto.ClientScriptFacts

	// componentHash is the hashed name written beside a p-ref.
	componentHash string

	// passes holds the rows selected for the run.
	passes Set

	// stripHTMLComments leaves HTML comments out of prerendered bytes.
	stripHTMLComments bool

	// rendersWithoutWriters keeps the static part of a written class or style as a static
	// attribute.
	rendersWithoutWriters bool
}

// Run normalises partial metadata, static attributes and text before applying the
// selected passes in order.
//
// It copies changed nodes and their ancestors and shares unchanged input read-only.
// Cancellation before copying or between passes returns the cause and publishes no
// result.
//
// Takes renderer (StaticRenderer) which renders the subtrees the prerender row folds, or
// nil only when the row is not selected.
// Takes input (Input) which holds the template, the facts it is read with and the
// selected rows.
//
// Returns *Result which holds the optimised copy, or a nil template when the input has
// none.
// Returns error when the context is cancelled, the main component or a selected row's
// renderer is missing, the template nests too deeply, or a row fails.
func Run(ctx context.Context, renderer StaticRenderer, input Input) (*Result, error) {
	if cause := context.Cause(ctx); cause != nil {
		return nil, fmt.Errorf("optimisation cut short before the copy: %w", cause)
	}
	if input.MainComponent == nil {
		return nil, ErrNoMainComponent
	}
	if input.Passes.Has(PrerenderStaticSubtrees) && renderer == nil {
		return nil, ErrMissingStaticRenderer
	}
	template := input.Template.Clone()
	result := &Result{Template: template, Report: Report{}, Passes: input.Passes}
	if template == nil {
		return result, nil
	}
	work := &unit{
		template:              template,
		mainComponent:         input.MainComponent,
		components:            input.Components,
		slabs:                 nil,
		renderer:              renderer,
		report:                &result.Report,
		clientScripts:         input.ClientScripts,
		componentHash:         input.ComponentHash,
		passes:                input.Passes,
		stripHTMLComments:     input.StripHTMLComments,
		rendersWithoutWriters: input.RendersWithoutWriters,
	}
	if err := normalisePartialMetadata(work); err != nil {
		return nil, fmt.Errorf("normalising the template of %s: %w", input.MainComponent.HashedName, err)
	}
	if err := materialiseStaticAttributes(work); err != nil {
		return nil, fmt.Errorf("materialising the static attributes of %s: %w", input.MainComponent.HashedName, err)
	}
	for name := range PassName(passCount) {
		if cause := context.Cause(ctx); cause != nil {
			return nil, fmt.Errorf("optimisation cut short before %s: %w", passes[name].name, cause)
		}
		if !input.Passes.Has(name) {
			continue
		}
		rewrites, rewriteErr := passes[name].rewrite(ctx, work)
		if rewriteErr != nil {
			return nil, fmt.Errorf("%s: %w", passes[name].name, rewriteErr)
		}
		result.Report.Rewrites[name] = rewrites
	}
	return result, nil
}

// planContext returns the facts the unit's attribute planner reads.
//
// Returns PlanContext which holds the unit's component facts. The query-prop fact is left
// out, because the static half of a plan and a static node's plan never read it.
func (unit *unit) planContext() PlanContext {
	return PlanContext{
		ClientScripts:          unit.clientScripts,
		MainComponent:          unit.mainComponent,
		Components:             unit.components,
		PartialsWithQueryProps: nil,
		ComponentHash:          unit.componentHash,
		RendersWithoutWriters:  unit.rendersWithoutWriters,
	}
}
