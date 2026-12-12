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
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/midend/midend_domain"
	"piko.sh/piko/internal/midend/midend_domain/verify"
	"piko.sh/piko/internal/midend/midend_dto"
)

func TestBisection_EveryOptionalPassCanBeDisabledCleanly(t *testing.T) {
	t.Parallel()

	renderer := newStaticRendererMock([]byte("<aside>prerendered</aside>"), nil)
	catalogue := sampleSVGCatalogue()
	table := midend_domain.PassTable()
	require.NotEmpty(t, table)

	optionalCount := 0
	for _, meta := range table {
		if meta.Mandatory {
			continue
		}
		optionalCount++

		t.Run(meta.ID.String(), func(t *testing.T) {
			t.Parallel()

			kind := selectSupportedKind(t, meta.SupportedKinds)
			component := componentForKind(kind, "bisect_"+string(meta.ID))

			var targetsToTest []midend_dto.Target
			if meta.Targets.Allows(midend_dto.TargetTree) {
				targetsToTest = append(targetsToTest, midend_dto.TargetTree)
			}
			if meta.Targets.Allows(midend_dto.TargetHTML) && midend_domain.SupportedTargetKinds(midend_dto.TargetHTML).Has(kind) {
				targetsToTest = append(targetsToTest, midend_dto.TargetHTML)
			}
			require.NotEmpty(t, targetsToTest)

			for _, target := range targetsToTest {
				template := buildRichStageTemplate()
				snapshot, err := verify.CaptureTreeSnapshot(template)
				require.NoError(t, err)

				baselinePolicy := policyEnablingPass(meta.ID, kind, target)
				deps := midend_domain.CompilerDependencies{
					StaticRenderer: renderer,
					SVGCatalogue:   newSVGCatalogueMock(catalogue),
				}

				baselineResult, err := midend_domain.Compile(t.Context(), deps, midend_dto.CompileRequest{
					Template:            template,
					MainComponent:       component,
					SVGCatalogue:        catalogue,
					Policy:              baselinePolicy,
					Kind:                kind,
					ClientRuntimeActive: true,
					I18nEnabled:         true,
				})
				require.NoError(t, err)
				baselineReport := findPassReport(t, baselineResult.PassReports, meta.ID)
				assert.True(t, baselineReport.Ran, "baseline should execute optional pass %s on %s", meta.ID, target)
				assert.False(t, baselineReport.Skipped)

				disabledPolicy := baselinePolicy
				disabledPolicy.DisabledPasses = midend_dto.NewDisabledPasses(meta.ID)

				disabledResult, err := midend_domain.Compile(t.Context(), deps, midend_dto.CompileRequest{
					Template:            template,
					MainComponent:       component,
					SVGCatalogue:        catalogue,
					Policy:              disabledPolicy,
					Kind:                kind,
					ClientRuntimeActive: true,
					I18nEnabled:         true,
				})
				require.NoError(t, err)
				require.NotNil(t, disabledResult)

				disabledReport := findPassReport(t, disabledResult.PassReports, meta.ID)
				assert.True(t, disabledReport.Skipped, "disabled pass %s must be marked Skipped", meta.ID)
				assert.False(t, disabledReport.Ran, "disabled pass %s must have Ran=false", meta.ID)
				assert.False(t, disabledReport.Changed)
				assert.Zero(t, disabledReport.Rewrites)

				if disabledResult.Stream != nil {
					assertNoAdjacentLiterals(t, disabledResult.Stream)
				}
				require.NoError(t, snapshot.VerifyUnchanged(template))
			}
		})
	}

	assert.Positive(t, optionalCount, "PassTable must expose optional passes for bisection")
}

func TestBisection_DisablingMandatoryPassReturnsSentinelError(t *testing.T) {
	t.Parallel()

	template := buildRichStageTemplate()
	component := &annotator_dto.VirtualComponent{HashedName: "page_mandatory", IsPage: true}

	mandatoryCount := 0
	for _, meta := range midend_domain.PassTable() {
		if !meta.Mandatory {
			continue
		}
		mandatoryCount++

		t.Run(meta.ID.String(), func(t *testing.T) {
			t.Parallel()

			policy := midend_dto.DefaultPolicy()
			policy.DisabledPasses = midend_dto.NewDisabledPasses(meta.ID)

			require.ErrorIs(t, midend_domain.ValidatePolicy(policy), midend_domain.ErrMandatoryPassDisabled)

			result, err := midend_domain.Compile(t.Context(), midend_domain.DefaultCompilerDependencies(nil), midend_dto.CompileRequest{
				Template:      template,
				MainComponent: component,
				Policy:        policy,
				Kind:          midend_dto.ComponentPage,
			})
			require.ErrorIs(t, err, midend_domain.ErrMandatoryPassDisabled)
			assert.Nil(t, result)
		})
	}

	assert.Positive(t, mandatoryCount, "PassTable must expose mandatory passes")
}

func TestBisection_DisablingPrerequisitePassReturnsRequirementError(t *testing.T) {
	t.Parallel()

	table := midend_domain.PassTable()
	byID := make(map[midend_dto.PassID]midend_domain.PassMeta, len(table))
	for _, meta := range table {
		byID[meta.ID] = meta
	}

	template := buildRichStageTemplate()
	renderer := newStaticRendererMock([]byte("<aside>prerendered</aside>"), nil)

	checkedEdges := 0
	for _, dependent := range table {
		if dependent.Mandatory {
			continue
		}
		for _, requiredID := range dependent.Requires {
			prerequisite, ok := byID[requiredID]
			if !ok || prerequisite.Mandatory {
				continue
			}
			checkedEdges++

			t.Run(dependent.ID.String()+"_without_"+prerequisite.ID.String(), func(t *testing.T) {
				t.Parallel()

				kind := selectSupportedKind(t, dependent.SupportedKinds)
				policy := policyEnablingPass(dependent.ID, kind, midend_dto.TargetTree)
				policy.DisabledPasses = midend_dto.NewDisabledPasses(prerequisite.ID)

				require.ErrorIs(t, midend_domain.ValidatePolicy(policy), midend_domain.ErrPassRequirement)

				result, err := midend_domain.Compile(t.Context(), midend_domain.DefaultCompilerDependencies(renderer), midend_dto.CompileRequest{
					Template:      template,
					MainComponent: componentForKind(kind, "req_edge"),
					Policy:        policy,
					Kind:          kind,
				})
				require.ErrorIs(t, err, midend_domain.ErrPassRequirement)
				assert.Nil(t, result)
			})
		}
	}

	assert.Positive(t, checkedEdges, "PassTable should contain at least one optional pass dependency edge")
}

func TestBisection_StreamOptimiserPassesCanBeDisabledCleanly(t *testing.T) {
	t.Parallel()

	streamOptPasses := []midend_dto.PassID{
		midend_dto.PassOptimiseSVGRegistration,
		midend_dto.PassDeduplicateStreamExpressions,
		midend_dto.PassHoistLoopInvariants,
		midend_dto.PassEliminateDeadStreamCode,
		midend_dto.PassElideStreamEscapes,
		midend_dto.PassSpecialisePartials,
	}

	catalogue := sampleSVGCatalogue()
	component := componentForKind(midend_dto.ComponentPage, "bisect_stream_opts")

	for _, passID := range streamOptPasses {
		t.Run(passID.String(), func(t *testing.T) {
			t.Parallel()

			template := buildRichStageTemplate()
			snapshot, err := verify.CaptureTreeSnapshot(template)
			require.NoError(t, err)

			policy := midend_dto.DefaultPolicy()
			policy.Targets = policy.Targets.With(midend_dto.TargetHTML, midend_dto.KindsOf(midend_dto.ComponentPage))
			policy.VerifyAfterPasses = true
			policy.DisabledPasses = midend_dto.NewDisabledPasses(passID)

			require.NoError(t, midend_domain.ValidatePolicy(policy))

			deps := midend_domain.CompilerDependencies{
				StaticRenderer: midend_domain.DisabledStaticRenderer(),
				SVGCatalogue:   newSVGCatalogueMock(catalogue),
			}

			result, err := midend_domain.Compile(t.Context(), deps, midend_dto.CompileRequest{
				Template:            template,
				MainComponent:       component,
				SVGCatalogue:        catalogue,
				Policy:              policy,
				Kind:                midend_dto.ComponentPage,
				ClientRuntimeActive: true,
				I18nEnabled:         true,
			})
			require.NoError(t, err)
			require.NotNil(t, result)
			require.NotNil(t, result.Stream)
			assertNoAdjacentLiterals(t, result.Stream)
			require.NoError(t, snapshot.VerifyUnchanged(template))
		})
	}
}

func selectSupportedKind(t *testing.T, kinds midend_dto.ComponentKinds) midend_dto.ComponentKind {
	t.Helper()

	for kind := midend_dto.ComponentPage; kind <= midend_dto.ComponentPDF; kind++ {
		if kinds.Has(kind) {
			return kind
		}
	}
	require.FailNowf(t, "no supported component kind", "no supported component kind found in %s", kinds)
	return midend_dto.ComponentPage
}

func componentForKind(kind midend_dto.ComponentKind, name string) *annotator_dto.VirtualComponent {
	switch kind {
	case midend_dto.ComponentPage:
		return &annotator_dto.VirtualComponent{HashedName: name, IsPage: true}
	case midend_dto.ComponentPartial:
		return &annotator_dto.VirtualComponent{HashedName: name, PartialName: name, PartialSrc: "/_piko/partial/" + name}
	case midend_dto.ComponentEmail:
		return &annotator_dto.VirtualComponent{HashedName: name, IsEmail: true}
	case midend_dto.ComponentPDF:
		return &annotator_dto.VirtualComponent{HashedName: name, IsPdf: true}
	default:
		return &annotator_dto.VirtualComponent{HashedName: name, IsPage: true}
	}
}

func policyEnablingPass(id midend_dto.PassID, kind midend_dto.ComponentKind, target midend_dto.Target) midend_dto.Policy {
	policy := midend_dto.DefaultPolicy()
	policy.Targets = policy.Targets.With(target, midend_dto.KindsOf(kind))
	policy.VerifyAfterPasses = true

	policy.Prerendering = midend_dto.NoKinds

	switch id {
	case midend_dto.PassElideHydrationKeys:
		policy.ElideHydrationKeys = midend_dto.KindsOf(kind)
	case midend_dto.PassElideScopeAttributes:
		policy.ElideScopeAttributes = midend_dto.KindsOf(kind)
	case midend_dto.PassShortenScopes:
		policy.ShortenScopes = midend_dto.KindsOf(kind)
	case midend_dto.PassPruneTreeOffline:
		policy.PruneTreeOffline = midend_dto.KindsOf(kind)
	case midend_dto.PassFoldClassObjects:
		policy.FoldClassObjects = midend_dto.KindsOf(kind)
	case midend_dto.PassFoldStyleObjects:
		policy.FoldStyleObjects = midend_dto.KindsOf(kind)
	case midend_dto.PassHoistStaticSubtrees:
		policy.StaticHoisting = midend_dto.KindsOf(kind)
	case midend_dto.PassPrerenderStaticSubtrees:
		policy.StaticHoisting = midend_dto.KindsOf(kind)
		policy.Prerendering = midend_dto.KindsOf(kind)
	default:
	}

	return policy
}

func findPassReport(t *testing.T, reports []midend_dto.PassReport, id midend_dto.PassID) midend_dto.PassReport {
	t.Helper()

	for _, report := range reports {
		if report.Pass == id {
			return report
		}
	}
	require.FailNowf(t, "missing pass report", "pass report for %s not found", id)
	return midend_dto.PassReport{}
}
