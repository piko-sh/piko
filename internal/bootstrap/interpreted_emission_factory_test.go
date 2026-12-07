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
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/generator/generator_dto"
	"piko.sh/piko/internal/midend/midend_domain"
	"piko.sh/piko/internal/midend/midend_dto"
	"piko.sh/safedisk"
)

func TestContainer_EmissionSettings(t *testing.T) {
	t.Parallel()

	emailAndPDF := midend_dto.KindsOf(midend_dto.ComponentEmail, midend_dto.ComponentPDF)
	webKinds := midend_dto.KindsOf(midend_dto.ComponentPage, midend_dto.ComponentPartial)
	defaultTargets := midend_dto.TargetSelection{}.With(
		midend_dto.TargetHTML,
		webKinds,
	)

	testCases := []struct {
		name    string
		options []Option
		want    generator_dto.EmissionSettings
	}{
		{
			name: "hoisting, folds, wire passes, offline pruning, and html target are on by default",
			want: generator_dto.EmissionSettings{
				ElideHydrationKeys:   midend_dto.AllKinds,
				ElideScopeAttributes: webKinds,
				ShortenScopes:        webKinds,
				PruneTreeOffline:     emailAndPDF,
				StaticHoisting:       midend_dto.AllKinds,
				FoldClassObjects:     midend_dto.AllKinds,
				FoldStyleObjects:     midend_dto.AllKinds,
				Targets:              defaultTargets,
			},
		},
		{
			name:    "static hoisting can be turned off",
			options: []Option{WithStaticHoisting(false)},
			want: generator_dto.EmissionSettings{
				ElideHydrationKeys:   midend_dto.AllKinds,
				ElideScopeAttributes: webKinds,
				ShortenScopes:        webKinds,
				PruneTreeOffline:     emailAndPDF,
				FoldClassObjects:     midend_dto.AllKinds,
				FoldStyleObjects:     midend_dto.AllKinds,
				Targets:              defaultTargets,
			},
		},
		{
			name:    "the class fold can be turned off",
			options: []Option{WithClassObjectFolding(false)},
			want: generator_dto.EmissionSettings{
				ElideHydrationKeys:   midend_dto.AllKinds,
				ElideScopeAttributes: webKinds,
				ShortenScopes:        webKinds,
				PruneTreeOffline:     emailAndPDF,
				StaticHoisting:       midend_dto.AllKinds,
				FoldStyleObjects:     midend_dto.AllKinds,
				Targets:              defaultTargets,
			},
		},
		{
			name:    "the style fold can be turned off",
			options: []Option{WithStyleObjectFolding(false)},
			want: generator_dto.EmissionSettings{
				ElideHydrationKeys:   midend_dto.AllKinds,
				ElideScopeAttributes: webKinds,
				ShortenScopes:        webKinds,
				PruneTreeOffline:     emailAndPDF,
				StaticHoisting:       midend_dto.AllKinds,
				FoldClassObjects:     midend_dto.AllKinds,
				Targets:              defaultTargets,
			},
		},
		{
			name:    "prerendering follows its experimental option",
			options: []Option{WithExperimentalPrerendering(true)},
			want: generator_dto.EmissionSettings{
				ElideHydrationKeys:   midend_dto.AllKinds,
				ElideScopeAttributes: webKinds,
				ShortenScopes:        webKinds,
				PruneTreeOffline:     emailAndPDF,
				StaticHoisting:       midend_dto.AllKinds,
				Prerendering:         webKinds,
				FoldClassObjects:     midend_dto.AllKinds,
				FoldStyleObjects:     midend_dto.AllKinds,
				Targets:              defaultTargets,
			},
		},
		{
			name:    "a pass can be turned on for chosen kinds only",
			options: []Option{WithOptimisationKinds(midend_dto.PassFoldClassObjects, midend_dto.ComponentPage, midend_dto.ComponentEmail)},
			want: generator_dto.EmissionSettings{
				ElideHydrationKeys:   midend_dto.AllKinds,
				ElideScopeAttributes: webKinds,
				ShortenScopes:        webKinds,
				PruneTreeOffline:     emailAndPDF,
				StaticHoisting:       midend_dto.AllKinds,
				FoldClassObjects:     midend_dto.KindsOf(midend_dto.ComponentPage, midend_dto.ComponentEmail),
				FoldStyleObjects:     midend_dto.AllKinds,
				Targets:              defaultTargets,
			},
		},
		{
			name:    "naming no kinds turns a pass off",
			options: []Option{WithOptimisationKinds(midend_dto.PassHoistStaticSubtrees)},
			want: generator_dto.EmissionSettings{
				ElideHydrationKeys:   midend_dto.AllKinds,
				ElideScopeAttributes: webKinds,
				ShortenScopes:        webKinds,
				PruneTreeOffline:     emailAndPDF,
				FoldClassObjects:     midend_dto.AllKinds,
				FoldStyleObjects:     midend_dto.AllKinds,
				Targets:              defaultTargets,
			},
		},
		{
			name:    "a target can be overridden back to tree for chosen kinds",
			options: []Option{WithEmissionTarget(midend_dto.TargetTree, midend_dto.ComponentPage, midend_dto.ComponentPartial)},
			want: generator_dto.EmissionSettings{
				ElideHydrationKeys:   midend_dto.AllKinds,
				ElideScopeAttributes: webKinds,
				ShortenScopes:        webKinds,
				PruneTreeOffline:     emailAndPDF,
				StaticHoisting:       midend_dto.AllKinds,
				FoldClassObjects:     midend_dto.AllKinds,
				FoldStyleObjects:     midend_dto.AllKinds,
				Targets:              midend_dto.TargetSelection{}.With(midend_dto.TargetTree, webKinds),
			},
		},
		{
			name:    "the last option for a pass wins",
			options: []Option{WithOptimisationKinds(midend_dto.PassHoistStaticSubtrees, midend_dto.ComponentPDF), WithStaticHoisting(true)},
			want: generator_dto.EmissionSettings{
				ElideHydrationKeys:   midend_dto.AllKinds,
				ElideScopeAttributes: webKinds,
				ShortenScopes:        webKinds,
				PruneTreeOffline:     emailAndPDF,
				StaticHoisting:       midend_dto.AllKinds,
				FoldClassObjects:     midend_dto.AllKinds,
				FoldStyleObjects:     midend_dto.AllKinds,
				Targets:              defaultTargets,
			},
		},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, testCase.want, NewContainer(testCase.options...).emissionSettings())
		})
	}
}

func TestContainer_NewInterpretedEmissionRejectsPrerenderingWithoutHoisting(t *testing.T) {
	t.Parallel()

	container := NewContainer(WithStaticHoisting(false), WithExperimentalPrerendering(true))

	_, err := container.newInterpretedEmission(t.TempDir(), "example.org/project")

	require.ErrorIs(t, err, midend_domain.ErrPassRequirement)
}

func TestContainer_NewInterpretedEmissionRejectsAPassForAnUnsupportedKind(t *testing.T) {
	t.Parallel()

	c := NewContainer(WithOptimisationKinds(midend_dto.PassPrerenderStaticSubtrees, midend_dto.ComponentPage, midend_dto.ComponentEmail))

	_, err := c.newInterpretedEmission(t.TempDir(), "example.com/project")

	require.ErrorIs(t, err, midend_domain.ErrPassUnsupported)
}

func TestContainer_NewInterpretedEmissionRejectsATargetForAnUnsupportedKind(t *testing.T) {
	t.Parallel()

	c := NewContainer(WithEmissionTarget(midend_dto.TargetHTML, midend_dto.ComponentEmail))

	_, err := c.newInterpretedEmission(t.TempDir(), "example.com/project")

	require.ErrorIs(t, err, midend_domain.ErrTargetUnsupported)
}

func TestContainer_WithOptimisationKindsValidation(t *testing.T) {
	t.Parallel()

	nonKindPasses := []midend_dto.PassID{
		midend_dto.PassOptimiseSVGRegistration,
		midend_dto.PassDeduplicateStreamExpressions,
		midend_dto.PassHoistLoopInvariants,
		midend_dto.PassEliminateDeadStreamCode,
		midend_dto.PassElideStreamEscapes,
		midend_dto.PassSpecialisePartials,
	}

	for _, pass := range nonKindPasses {
		t.Run("rejects non-kind-configurable pass "+string(pass), func(t *testing.T) {
			t.Parallel()

			container := NewContainer(WithOptimisationKinds(pass, midend_dto.ComponentPage))

			err := container.ValidateProviderConfiguration()
			require.ErrorIs(t, err, ErrUnsupportedOptimisationKindsPass)
			assert.ErrorContains(t, err, "WithDisabledPasses")

			_, emissionErr := container.newInterpretedEmission(t.TempDir(), "example.com/project")
			require.ErrorIs(t, emissionErr, ErrUnsupportedOptimisationKindsPass)
		})
	}

	for _, pass := range []midend_dto.PassID{"", midend_dto.PassID("unknown-pass")} {
		t.Run("rejects unknown pass "+string(pass), func(t *testing.T) {
			t.Parallel()

			container := NewContainer(WithOptimisationKinds(pass, midend_dto.ComponentPage))

			err := container.ValidateProviderConfiguration()
			require.ErrorIs(t, err, ErrUnsupportedOptimisationKindsPass)
			assert.ErrorContains(t, err, "unknown optimisation pass")

			_, emissionErr := container.newInterpretedEmission(t.TempDir(), "example.com/project")
			require.ErrorIs(t, emissionErr, ErrUnsupportedOptimisationKindsPass)
		})
	}

	t.Run("accepts all kind-configurable passes", func(t *testing.T) {
		t.Parallel()

		container := NewContainer(
			WithOptimisationKinds(midend_dto.PassHoistStaticSubtrees, midend_dto.ComponentPage),
			WithOptimisationKinds(midend_dto.PassPrerenderStaticSubtrees, midend_dto.ComponentPage),
			WithOptimisationKinds(midend_dto.PassFoldClassObjects, midend_dto.ComponentPage),
			WithOptimisationKinds(midend_dto.PassFoldStyleObjects, midend_dto.ComponentPage),
			WithOptimisationKinds(midend_dto.PassElideHydrationKeys, midend_dto.ComponentPage),
			WithOptimisationKinds(midend_dto.PassElideScopeAttributes, midend_dto.ComponentPage),
			WithOptimisationKinds(midend_dto.PassShortenScopes, midend_dto.ComponentPage),
			WithOptimisationKinds(midend_dto.PassPruneTreeOffline, midend_dto.ComponentEmail),
		)

		require.NoError(t, container.ValidateProviderConfiguration())
	})
}

func TestContainer_NewInterpretedEmissionReturnsSandboxErrors(t *testing.T) {
	t.Parallel()

	sandboxErr := errors.New("sandbox creation failed")
	container := NewContainer(
		WithMemoryRegistryCache(),
		WithSandboxFactory(func(string, string, safedisk.Mode) (safedisk.Sandbox, error) {
			return nil, sandboxErr
		}),
	)

	_, err := container.newInterpretedEmission(t.TempDir(), "example.com/project")
	require.ErrorIs(t, err, sandboxErr)
}

func TestSVGProjectRoots_DefaultsToTheAssetSourceDirectory(t *testing.T) {
	t.Parallel()

	container := NewContainer()
	container.serverConfig.Paths.AssetsSourceDir = new("assets")

	assert.Equal(t, []string{"assets"}, container.svgProjectRoots())
}

func TestSVGProjectRoots_UsesTheConfiguredRoots(t *testing.T) {
	t.Parallel()

	container := NewContainer()
	container.serverConfig.Paths.AssetsSourceDir = new("assets")
	container.serverConfig.Paths.SVGProjectRoots = []string{"assets", "components/icons"}

	roots := container.svgProjectRoots()
	roots[0] = "changed"

	assert.Equal(t, []string{"assets", "components/icons"}, container.serverConfig.Paths.SVGProjectRoots)
	assert.Equal(t, "components/icons", roots[1])
}

func TestSVGSourceDirectories_NamesTheAssetComponentAndLibDirectories(t *testing.T) {
	t.Parallel()

	container := NewContainer()
	container.serverConfig.Paths.AssetsSourceDir = new("assets")
	container.serverConfig.Paths.ComponentsSourceDir = new("ui")

	assert.Equal(t, []string{"assets", "ui", "lib"}, container.svgSourceDirectories())
}
