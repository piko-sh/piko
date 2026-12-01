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

package bootstrap

import (
	"fmt"

	"piko.sh/piko/internal/config"
	"piko.sh/piko/internal/generator/generator_adapters/driven_code_emitter_go_literal"
	"piko.sh/piko/internal/generator/generator_domain"
	"piko.sh/piko/internal/generator/generator_domain/optimisation"
	"piko.sh/piko/internal/generator/generator_dto"
	"piko.sh/piko/internal/lifecycle/lifecycle_adapters"
	"piko.sh/piko/internal/render/render_domain"
)

// emissionSettings returns the configured emission options.
//
// Returns generator_dto.EmissionSettings which the production and interpreted policies
// are built from.
func (c *Container) emissionSettings() generator_dto.EmissionSettings {
	return generator_dto.EmissionSettings{
		StaticHoisting:      config.CompilerEnableStaticHoisting && !c.staticHoistingDisabled,
		Prerendering:        c.experimentalPrerendering,
		FoldClassObjects:    !c.classObjectFoldingDisabled,
		FoldStyleObjects:    !c.styleObjectFoldingDisabled,
		StripHTMLComments:   c.experimentalCommentStripping,
		DwarfLineDirectives: c.experimentalDwarfLineDirectives,
		FormatGeneratedCode: c.formatGeneratedCode,
		VerifyGeneratedCode: c.verifyGeneratedCode,
	}
}

// newStaticRenderer creates a renderer that applies each build's static rendering
// options.
//
// Returns optimisation.StaticRenderer which renders static subtrees.
func newStaticRenderer() optimisation.StaticRenderer {
	return render_domain.NewRenderOrchestrator(nil, nil, nil, nil)
}

// newInterpretedEmission creates an interpreted emitter with its own client script sink.
//
// Takes baseDir (string) which is the project root.
// Takes moduleName (string) which is the project module name.
//
// Returns *lifecycle_adapters.InterpretedEmission which emits build results.
// Returns error when the emission settings turn on an optimisation without one it
// requires, or the client script emitter or the component builder cannot be created.
func (c *Container) newInterpretedEmission(baseDir, moduleName string) (*lifecycle_adapters.InterpretedEmission, error) {
	policy := generator_dto.InterpretedPolicy(c.emissionSettings())
	if _, err := optimisation.Select(policy, optimisation.ComponentPage); err != nil {
		return nil, fmt.Errorf("creating the interpreted emission: %w", err)
	}
	jsEmitter, err := c.createPKJSEmitter()
	if err != nil {
		return nil, err
	}
	builder, err := generator_domain.NewComponentArtefactBuilder(driven_code_emitter_go_literal.NewEmitterFactory(), newStaticRenderer(), jsEmitter, c.getWorkBudget(), baseDir, moduleName)
	if err != nil {
		return nil, fmt.Errorf("creating the interpreted component builder: %w", err)
	}
	return lifecycle_adapters.NewInterpretedEmission(builder, jsEmitter, policy), nil
}
