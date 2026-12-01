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

package generator_domain

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/generator/generator_dto"
	"piko.sh/piko/internal/logger/logger_domain"
)

var (
	// errNoVirtualModule reports that the build supplied no virtual module for emission.
	errNoVirtualModule = errors.New("build result has no virtual module")

	// errIncompleteComponent reports a component without a source or annotation.
	errIncompleteComponent = errors.New("component has no source or annotation result")
)

// ComponentArtefactBuilder emits Go code and client scripts from annotated components.
//
// Each component uses a fresh emitter, including during overlapping builds.
type ComponentArtefactBuilder struct {
	// emitterFactory creates a fresh code emitter per component.
	emitterFactory CodeEmitterFactoryPort

	// jsEmitter transpiles and stores client scripts when configured.
	jsEmitter PKJSEmitterPort

	// baseDir is the project root.
	baseDir string

	// moduleName is the project module name.
	moduleName string

	// jsOutputDir is passed to the client script emitter.
	jsOutputDir string
}

// NewComponentArtefactBuilder creates a builder.
//
// Takes emitterFactory (CodeEmitterFactoryPort) which creates code emitters.
// Takes jsEmitter (PKJSEmitterPort) which handles client scripts, or is nil to skip them.
// Takes baseDir (string) which is the project root.
// Takes moduleName (string) which is the project module name.
// Takes jsOutputDir (string) which is passed to the client script emitter.
//
// Returns *ComponentArtefactBuilder which emits components.
func NewComponentArtefactBuilder(
	emitterFactory CodeEmitterFactoryPort,
	jsEmitter PKJSEmitterPort,
	baseDir, moduleName, jsOutputDir string,
) *ComponentArtefactBuilder {
	return &ComponentArtefactBuilder{
		emitterFactory: emitterFactory,
		jsEmitter:      jsEmitter,
		baseDir:        baseDir,
		moduleName:     moduleName,
		jsOutputDir:    jsOutputDir,
	}
}

// Build emits project components in sorted component-hash order.
//
// Entries missing their annotation, virtual component or source are skipped. When a
// component annotation lacks its virtual module, Build supplies one on a shallow copy.
//
// Takes result (*annotator_dto.ProjectAnnotationResult) which holds the annotated
// components and their virtual module.
// Takes policy (generator_dto.EmissionPolicy) which shapes the emitted code.
//
// Returns []*generator_dto.GeneratedArtefact which lists the emitted artefacts in
// component-hash order.
// Returns []*ast_domain.Diagnostic which collects diagnostics from the emitted
// components.
// Returns error when the result or virtual module is missing, the build is cancelled or
// an emitter fails.
func (b *ComponentArtefactBuilder) Build(
	ctx context.Context,
	result *annotator_dto.ProjectAnnotationResult,
	policy generator_dto.EmissionPolicy,
) ([]*generator_dto.GeneratedArtefact, []*ast_domain.Diagnostic, error) {
	if result == nil || result.VirtualModule == nil {
		return nil, nil, errNoVirtualModule
	}
	ctx, l := logger_domain.From(ctx, log)

	artefacts := make([]*generator_dto.GeneratedArtefact, 0, len(result.ComponentResults))
	var diagnostics []*ast_domain.Diagnostic
	for _, hashedName := range slices.Sorted(maps.Keys(result.ComponentResults)) {
		if ctx.Err() != nil {
			return nil, nil, fmt.Errorf("emitting components: %w", context.Cause(ctx))
		}
		annotationResult := result.ComponentResults[hashedName]
		vc, ok := result.VirtualModule.ComponentsByHash[hashedName]
		if !ok || vc == nil || vc.Source == nil || annotationResult == nil {
			l.Warn("Skipping an annotation result without a complete virtual component", logger_domain.String("hashed_name", hashedName))
			continue
		}
		if annotationResult.VirtualModule == nil {
			withModule := *annotationResult
			withModule.VirtualModule = result.VirtualModule
			annotationResult = &withModule
		}
		artefact, componentDiagnostics, err := b.buildComponent(ctx, vc, annotationResult, policy)
		if err != nil {
			return nil, nil, fmt.Errorf("generating artefact for component %s: %w", hashedName, err)
		}
		diagnostics = append(diagnostics, componentDiagnostics...)
		artefacts = append(artefacts, artefact)
	}
	return artefacts, diagnostics, nil
}

// buildComponent emits one component with a fresh emitter.
//
// Takes vc (*annotator_dto.VirtualComponent) which identifies the virtual component to
// emit.
// Takes annotationResult (*annotator_dto.AnnotationResult) which is its annotation.
// Takes policy (generator_dto.EmissionPolicy) which shapes the emitted code.
//
// Returns *generator_dto.GeneratedArtefact which holds the code and client script ID.
// Returns []*ast_domain.Diagnostic which holds the emitter's diagnostics.
// Returns error when the component or its annotation is missing, or the emitter fails
// outright.
func (b *ComponentArtefactBuilder) buildComponent(
	ctx context.Context,
	vc *annotator_dto.VirtualComponent,
	annotationResult *annotator_dto.AnnotationResult,
	policy generator_dto.EmissionPolicy,
) (*generator_dto.GeneratedArtefact, []*ast_domain.Diagnostic, error) {
	if vc == nil || vc.Source == nil || annotationResult == nil {
		return nil, nil, errIncompleteComponent
	}
	return b.emitRequest(ctx, newComponentRequest(vc, policy, b.baseDir, b.moduleName), annotationResult, vc)
}

// emitRequest emits a component with a fresh emitter using the supplied generation
// request.
//
// Takes request (generator_dto.GenerateRequest) which specifies the generation.
// Takes annotationResult (*annotator_dto.AnnotationResult) which is the annotation.
// Takes vc (*annotator_dto.VirtualComponent) which identifies the virtual component to
// emit.
//
// Returns *generator_dto.GeneratedArtefact which holds the code and client script ID.
// Returns []*ast_domain.Diagnostic which holds the emitter's diagnostics.
// Returns error when the emitter fails outright.
func (b *ComponentArtefactBuilder) emitRequest(
	ctx context.Context,
	request generator_dto.GenerateRequest,
	annotationResult *annotator_dto.AnnotationResult,
	vc *annotator_dto.VirtualComponent,
) (*generator_dto.GeneratedArtefact, []*ast_domain.Diagnostic, error) {
	code, diagnostics, err := b.emitterFactory.NewEmitter().EmitCode(ctx, annotationResult, request)
	if err != nil {
		return nil, nil, fmt.Errorf("fatal error emitting code for %s: %w", request.SourcePath, err)
	}
	logCodeEmissionDebug(ctx, request.SourcePath, code)

	return &generator_dto.GeneratedArtefact{
		Result:        annotationResult,
		Component:     vc,
		SuggestedPath: request.OutputPath,
		Content:       code,
		JSArtefactID:  b.emitClientScript(ctx, vc, annotationResult),
	}, diagnostics, nil
}

// emitClientScript emits a component's client script and returns its artefact ID.
//
// Takes vc (*annotator_dto.VirtualComponent) which identifies the component that owns the
// client script.
// Takes annotationResult (*annotator_dto.AnnotationResult) which holds the script.
//
// Returns string which is the artefact ID, or "" when there is no script or it could not
// be emitted.
func (b *ComponentArtefactBuilder) emitClientScript(
	ctx context.Context,
	vc *annotator_dto.VirtualComponent,
	annotationResult *annotator_dto.AnnotationResult,
) string {
	if b.jsEmitter == nil || annotationResult.ClientScript == "" {
		return ""
	}
	ctx, l := logger_domain.From(ctx, log)
	if vc == nil || vc.Source == nil {
		l.Warn("Skipping client-side JS of a component without a source")
		return ""
	}
	target, err := generator_dto.ClientScriptTargetFor(vc)
	if err != nil {
		l.Warn("Failed to decide the target of the client-side JS, continuing without it",
			logger_domain.String(logger_domain.KeySource, vc.Source.SourcePath), logger_domain.Error(err))
		return ""
	}
	pagePath := componentPagePath(vc.Source.SourcePath, b.baseDir)
	jsPath, err := b.jsEmitter.EmitJS(ctx, annotationResult.ClientScript, pagePath, target, b.moduleName, b.jsOutputDir, false)
	if err != nil {
		l.Warn("Failed to emit client-side JS, continuing without it",
			logger_domain.String(logger_domain.KeySource, vc.Source.SourcePath), logger_domain.Error(err))
		return ""
	}
	return jsPath
}
