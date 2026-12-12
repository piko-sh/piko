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
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"

	"piko.sh/piko/internal/config"
	"piko.sh/piko/internal/generator/generator_adapters"
	"piko.sh/piko/internal/generator/generator_adapters/driven_code_emitter_go_literal"
	"piko.sh/piko/internal/generator/generator_adapters/driven_code_emitter_go_stream"
	"piko.sh/piko/internal/generator/generator_domain"
	"piko.sh/piko/internal/generator/generator_dto"
	"piko.sh/piko/internal/lifecycle/lifecycle_adapters"
	"piko.sh/piko/internal/midend/midend_adapters"
	"piko.sh/piko/internal/midend/midend_domain"
	"piko.sh/piko/internal/midend/midend_dto"
	"piko.sh/piko/internal/render/render_domain"
	"piko.sh/safedisk"
)

var (
	// ErrUnsupportedOptimisationKindsPass reports that WithOptimisationKinds was called with
	// a pass that is unknown or not configurable per component kind.
	ErrUnsupportedOptimisationKindsPass = errors.New("unsupported optimisation pass for WithOptimisationKinds")
)

// emissionSettings returns the configured emission options.
//
// Returns generator_dto.EmissionSettings which the production and interpreted policies
// are built from.
func (c *Container) emissionSettings() generator_dto.EmissionSettings {
	return generator_dto.EmissionSettings{
		DisabledPasses:       slices.Clone(c.disabledPasses),
		StaticHoisting:       c.optimisationKindsFor(midend_dto.PassHoistStaticSubtrees),
		Prerendering:         c.optimisationKindsFor(midend_dto.PassPrerenderStaticSubtrees),
		FoldClassObjects:     c.optimisationKindsFor(midend_dto.PassFoldClassObjects),
		FoldStyleObjects:     c.optimisationKindsFor(midend_dto.PassFoldStyleObjects),
		ElideHydrationKeys:   c.optimisationKindsFor(midend_dto.PassElideHydrationKeys),
		ElideScopeAttributes: c.optimisationKindsFor(midend_dto.PassElideScopeAttributes),
		ShortenScopes:        c.optimisationKindsFor(midend_dto.PassShortenScopes),
		PruneTreeOffline:     c.optimisationKindsFor(midend_dto.PassPruneTreeOffline),
		Targets:              c.emissionTargets,
		StripHTMLComments:    c.experimentalCommentStripping,
		DwarfLineDirectives:  c.experimentalDwarfLineDirectives,
		FormatGeneratedCode:  c.formatGeneratedCode,
		VerifyGeneratedCode:  c.verifyGeneratedCode,
	}
}

// validateOptimisationKinds checks that every pass configured through
// WithOptimisationKinds is a known per-kind configurable pass.
//
// Returns error wrapping ErrUnsupportedOptimisationKindsPass when any configured pass is
// unknown or only supports toggling through WithDisabledPasses.
func (c *Container) validateOptimisationKinds() error {
	for _, pass := range slices.Sorted(maps.Keys(c.optimisationKinds)) {
		switch pass {
		case midend_dto.PassHoistStaticSubtrees,
			midend_dto.PassPrerenderStaticSubtrees,
			midend_dto.PassFoldClassObjects,
			midend_dto.PassFoldStyleObjects,
			midend_dto.PassElideHydrationKeys,
			midend_dto.PassElideScopeAttributes,
			midend_dto.PassShortenScopes,
			midend_dto.PassPruneTreeOffline:
			continue
		case midend_dto.PassOptimiseSVGRegistration,
			midend_dto.PassDeduplicateStreamExpressions,
			midend_dto.PassHoistLoopInvariants,
			midend_dto.PassEliminateDeadStreamCode,
			midend_dto.PassElideStreamEscapes,
			midend_dto.PassSpecialisePartials:
			return fmt.Errorf("optimisation pass %q cannot be configured per component kind with WithOptimisationKinds; use WithDisabledPasses instead: %w",
				pass, ErrUnsupportedOptimisationKindsPass)
		default:
			return fmt.Errorf("unknown optimisation pass %q passed to WithOptimisationKinds: %w",
				pass, ErrUnsupportedOptimisationKindsPass)
		}
	}
	return nil
}

// IsExperimentalPrerenderingEnabled returns whether static HTML prerendering is enabled
// at generation time.
//
// Returns bool which is true when prerendering is active.
func (c *Container) IsExperimentalPrerenderingEnabled() bool {
	return c.optimisationKindsFor(midend_dto.PassPrerenderStaticSubtrees) != midend_dto.NoKinds
}

// optimisationKindsFor returns the component kinds an optimisation pass runs for.
//
// Takes pass (midend_dto.PassID) which names the pass.
//
// Returns midend_dto.ComponentKinds which holds the configured kinds, or the pass's
// default when no option set them.
func (c *Container) optimisationKindsFor(pass midend_dto.PassID) midend_dto.ComponentKinds {
	if kinds, configured := c.optimisationKinds[pass]; configured {
		return kinds
	}
	return defaultOptimisationKinds(pass)
}

// setOptimisationKinds records the component kinds an optimisation pass runs for.
//
// Takes pass (midend_dto.PassID) which names the pass.
// Takes kinds (midend_dto.ComponentKinds) which holds the kinds it runs for.
func (c *Container) setOptimisationKinds(pass midend_dto.PassID, kinds midend_dto.ComponentKinds) {
	if c.optimisationKinds == nil {
		c.optimisationKinds = make(map[midend_dto.PassID]midend_dto.ComponentKinds)
	}
	c.optimisationKinds[pass] = kinds
}

// newInterpretedEmission creates an interpreted emitter with its own client script sink.
//
// Takes baseDirectory (string) which is the project root.
// Takes moduleName (string) which is the project module name.
//
// Returns *lifecycle_adapters.InterpretedEmission which emits build results.
// Returns error when the emission settings turn on an optimisation without one it
// requires, or the client script emitter or the component builder cannot be created.
func (c *Container) newInterpretedEmission(baseDirectory, moduleName string) (*lifecycle_adapters.InterpretedEmission, error) {
	if err := c.validateOptimisationKinds(); err != nil {
		return nil, fmt.Errorf("creating the interpreted emission: %w", err)
	}
	policy := generator_dto.InterpretedPolicy(c.emissionSettings())
	if err := midend_domain.ValidatePolicy(generator_domain.MidendPolicyFromEmissionSettings(policy.EmissionSettings)); err != nil {
		return nil, fmt.Errorf("creating the interpreted emission: %w", err)
	}
	svgSandbox, err := c.createSandbox("interpreted-svg-catalogue", baseDirectory, safedisk.ModeReadOnly)
	if err != nil {
		return nil, fmt.Errorf("creating the interpreted svg catalogue sandbox: %w", err)
	}
	svgCatalogueLoader, catalogueErr := generator_adapters.NewSVGCatalogueAdapter(
		svgSandbox,
		generator_adapters.WithSVGModuleName(moduleName),
		generator_adapters.WithSVGProjectRoots(c.svgProjectRoots()...),
		generator_adapters.WithSVGSourceDirectories(c.svgSourceDirectories()...),
	)
	if catalogueErr != nil {
		return nil, errors.Join(
			fmt.Errorf("creating the interpreted svg catalogue loader: %w", catalogueErr),
			svgSandbox.Close(),
		)
	}
	jsEmitter, err := c.createPKJSEmitter()
	if err != nil {
		return nil, errors.Join(err, svgSandbox.Close())
	}
	builder, err := generator_domain.NewComponentArtefactBuilder(driven_code_emitter_go_literal.NewEmitterFactory(), newStaticRenderer(), jsEmitter, c.getWorkBudget(), baseDirectory, moduleName)
	if err != nil {
		return nil, errors.Join(
			fmt.Errorf("creating the interpreted component builder: %w", err),
			svgSandbox.Close(),
		)
	}
	c.registerResettableCloser("interpreted svg catalogue sandbox", func(context.Context) error {
		return svgSandbox.Close()
	})
	builder = builder.
		WithSVGCatalogueLoader(svgCatalogueLoader).
		WithSVGCatalogueHelperEmitter(driven_code_emitter_go_stream.EmitSVGCatalogueHelper).
		WithI18nEnabled(generator_domain.IsI18nEnabled(c.websiteConfig.I18n))
	return lifecycle_adapters.NewInterpretedEmission(builder, jsEmitter, policy), nil
}

// defaultOptimisationKinds returns the component kinds a pass runs for when no option set
// them. Hoisting, folding, wire passes, and offline pruning run wherever they are
// supported, and prerendering is off.
//
// Takes pass (midend_dto.PassID) which names the pass.
//
// Returns midend_dto.ComponentKinds which holds the default kinds.
func defaultOptimisationKinds(pass midend_dto.PassID) midend_dto.ComponentKinds {
	switch pass {
	case midend_dto.PassHoistStaticSubtrees:
		if !config.CompilerEnableStaticHoisting {
			return midend_dto.NoKinds
		}
		return midend_domain.SupportedPassKinds(pass)
	case midend_dto.PassFoldClassObjects,
		midend_dto.PassFoldStyleObjects,
		midend_dto.PassElideHydrationKeys:
		return midend_domain.SupportedPassKinds(pass)
	case midend_dto.PassElideScopeAttributes,
		midend_dto.PassShortenScopes:
		return midend_dto.KindsOf(midend_dto.ComponentPage, midend_dto.ComponentPartial)
	case midend_dto.PassPruneTreeOffline:
		return midend_dto.KindsOf(midend_dto.ComponentEmail, midend_dto.ComponentPDF)
	default:
		return midend_dto.NoKinds
	}
}

// newStaticRenderer creates a renderer that applies each build's static rendering
// options.
//
// Returns midend_domain.StaticRenderer which renders static subtrees.
func newStaticRenderer() midend_domain.StaticRenderer {
	return midend_adapters.NewStaticRendererAdapter(render_domain.NewRenderOrchestrator(nil, nil, nil, nil))
}

// svgProjectRoots returns the directories the whole-project SVG catalogue scans: the
// configured SVG project roots, or the asset source directory when none are set.
//
// Returns []string which lists the sandbox-relative scan roots.
func (c *Container) svgProjectRoots() []string {
	if roots := c.serverConfig.Paths.SVGProjectRoots; len(roots) > 0 {
		return slices.Clone(roots)
	}
	return []string{deref(c.serverConfig.Paths.AssetsSourceDir, "lib")}
}

// svgSourceDirectories returns the directories a piko:svg src can resolve into: the asset
// and component source directories and the module's lib. The SVG catalogue looks only at
// these when warning about SVGs outside the project roots.
//
// Returns []string which lists the sandbox-relative source directories.
func (c *Container) svgSourceDirectories() []string {
	return []string{
		deref(c.serverConfig.Paths.AssetsSourceDir, "lib"),
		deref(c.serverConfig.Paths.ComponentsSourceDir, "components"),
		"lib",
	}
}
