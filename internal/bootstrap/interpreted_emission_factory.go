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
	"piko.sh/piko/internal/config"
	"piko.sh/piko/internal/generator/generator_adapters/driven_code_emitter_go_literal"
	"piko.sh/piko/internal/generator/generator_domain"
	"piko.sh/piko/internal/generator/generator_dto"
	"piko.sh/piko/internal/lifecycle/lifecycle_adapters"
	"piko.sh/piko/internal/render/render_domain"
)

// emissionPolicy configures template code generation from production settings.
//
// Returns generator_dto.EmissionPolicy which shapes emitted code.
func (c *Container) emissionPolicy() generator_dto.EmissionPolicy {
	return generator_dto.EmissionPolicy{
		EnableStaticHoisting:      config.CompilerEnableStaticHoisting,
		EnablePrerendering:        c.experimentalPrerendering,
		StripHTMLComments:         c.experimentalCommentStripping,
		EnableDwarfLineDirectives: c.experimentalDwarfLineDirectives,
		FormatGeneratedCode:       c.formatGeneratedCode,
		VerifyGeneratedCode:       c.verifyGeneratedCode,
	}
}

// newCodeEmitterFactory creates the factory that hands out a fresh code emitter per
// component.
//
// Returns generator_domain.CodeEmitterFactoryPort which creates emitters.
func (c *Container) newCodeEmitterFactory() generator_domain.CodeEmitterFactoryPort {
	prerenderer := render_domain.NewRenderOrchestrator(nil, nil, nil, nil,
		render_domain.WithStripHTMLComments(c.experimentalCommentStripping),
	)
	return driven_code_emitter_go_literal.NewEmitterFactory(prerenderer)
}

// newInterpretedEmission creates the emitter for interpreted builds.
//
// Takes baseDir (string) which is the project root.
// Takes moduleName (string) which is the project module name.
//
// Returns *lifecycle_adapters.InterpretedEmission which emits build results.
func (c *Container) newInterpretedEmission(baseDir, moduleName string) *lifecycle_adapters.InterpretedEmission {
	builder := generator_domain.NewComponentArtefactBuilder(c.newCodeEmitterFactory(), c.createPKJSEmitter(), baseDir, moduleName, "")
	return lifecycle_adapters.NewInterpretedEmission(builder, c.emissionPolicy())
}
