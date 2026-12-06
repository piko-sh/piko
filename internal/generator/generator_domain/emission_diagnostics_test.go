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
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/annotator/annotator_domain"
	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/generator/generator_dto"
)

func TestCheckEmissionDiagnostics(t *testing.T) {
	t.Parallel()

	warning := ast_domain.NewDiagnostic(ast_domain.Warning, "deprecated", "", ast_domain.Location{Line: 3, Column: 7}, "/project/pages/a.pk")
	failure := ast_domain.NewDiagnostic(ast_domain.Error, "unresolved", "", ast_domain.Location{}, "/project/pages/a.pk")

	tests := []struct {
		name        string
		diagnostics []*ast_domain.Diagnostic
		wantFailure bool
	}{
		{name: "no diagnostics pass", diagnostics: nil, wantFailure: false},
		{name: "warnings are reported and pass", diagnostics: []*ast_domain.Diagnostic{warning, warning}, wantFailure: false},
		{name: "an error fails", diagnostics: []*ast_domain.Diagnostic{failure}, wantFailure: true},
		{name: "an error among warnings fails", diagnostics: []*ast_domain.Diagnostic{warning, failure}, wantFailure: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			err := CheckEmissionDiagnostics(t.Context(), "/project/pages/a.pk", tt.diagnostics)

			if !tt.wantFailure {
				require.NoError(t, err)
				return
			}
			semanticErr, ok := errors.AsType[*annotator_domain.SemanticError](err)
			require.True(t, ok, "an emission failure carries every diagnostic")
			assert.Equal(t, tt.diagnostics, semanticErr.Diagnostics)
		})
	}
}

func TestDescribeFirstDiagnostic_ToleratesANilDiagnostic(t *testing.T) {
	t.Parallel()

	assert.Empty(t, describeFirstDiagnostic([]*ast_domain.Diagnostic{nil}))
}

func TestOneDiagnosticRule_ProductionAndInterpretedAgree(t *testing.T) {
	t.Parallel()

	for _, severity := range []ast_domain.Severity{ast_domain.Warning, ast_domain.Error} {
		t.Run(severity.String(), func(t *testing.T) {
			t.Parallel()
			diagnostic := ast_domain.NewDiagnostic(severity, "finding", "", ast_domain.Location{}, "/project/pages/a.pk")
			factory := &countingEmitterFactory{diagnostics: []*ast_domain.Diagnostic{diagnostic}}
			production := newTestService(func(s *generatorService) { s.codeEmitterFactory = factory })
			vc := builderTestComponent("a")
			request := newComponentRequest(vc, production.policy, production.baseDir, production.resolver.GetModuleName())
			_, productionErr := production.generateSingleArtefact(t.Context(), request, &annotator_dto.AnnotationResult{}, vc)

			_, interpretedDiagnostics, buildErr := newTestBuilder(t, factory).Build(t.Context(), builderTestResult([]string{"a"}, "a"),
				generator_dto.InterpretedPolicy(generator_dto.EmissionSettings{}))
			require.NoError(t, buildErr)
			interpretedErr := CheckEmissionDiagnostics(t.Context(), "", interpretedDiagnostics)

			assert.Equal(t, productionErr == nil, interpretedErr == nil, "production and dev-i apply one diagnostic rule")
			assert.Equal(t, severity == ast_domain.Error, productionErr != nil)
		})
	}
}

func TestEmitProject_RejectsAnIncompleteComponentLikeEveryOrigin(t *testing.T) {
	t.Parallel()

	s := newTestService()
	result := builderTestResult([]string{"a"}, "a", "orphan")

	_, err := s.emitProject(t.Context(), result, nil, newGenerationStage(1, "/test"))

	require.ErrorIs(t, err, errIncompleteComponent)
	assert.ErrorContains(t, err, "orphan")
}

func TestIncompleteComponentRuleIsOneForEveryOrigin(t *testing.T) {
	t.Parallel()

	tests := []struct {
		breakResult func(result *annotator_dto.ProjectAnnotationResult)
		name        string
		want        string
	}{
		{
			name: "a virtual component without a source",
			breakResult: func(result *annotator_dto.ProjectAnnotationResult) {
				result.VirtualModule.ComponentsByHash["b"].Source = nil
			},
			want: "virtual component b",
		},
		{
			name:        "a nil virtual component",
			breakResult: func(result *annotator_dto.ProjectAnnotationResult) { result.VirtualModule.ComponentsByHash["b"] = nil },
			want:        "virtual component b",
		},
		{
			name:        "a nil annotation result",
			breakResult: func(result *annotator_dto.ProjectAnnotationResult) { result.ComponentResults["b"] = nil },
			want:        "annotation result b",
		},
		{
			name: "an annotation result without a virtual component",
			breakResult: func(result *annotator_dto.ProjectAnnotationResult) {
				result.ComponentResults["orphan"] = &annotator_dto.AnnotationResult{}
			},
			want: "annotation result orphan",
		},
		{
			name: "a virtual component without a source and no annotation",
			breakResult: func(result *annotator_dto.ProjectAnnotationResult) {
				result.VirtualModule.ComponentsByHash["c"] = &annotator_dto.VirtualComponent{HashedName: "c"}
			},
			want: "virtual component c",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			productionResult := builderTestResult([]string{"a", "b"}, "a", "b")
			tt.breakResult(productionResult)
			interpretedResult := builderTestResult([]string{"a", "b"}, "a", "b")
			tt.breakResult(interpretedResult)

			production := newTestService(func(s *generatorService) { s.codeEmitterFactory = &countingEmitterFactory{} })
			_, productionErr := production.emitProject(t.Context(), productionResult, nil, newGenerationStage(1, "/test"))
			builder := newTestBuilder(t, &countingEmitterFactory{})
			_, _, interpretedErr := builder.Build(t.Context(), interpretedResult, generator_dto.InterpretedPolicy(generator_dto.EmissionSettings{}))

			require.ErrorIs(t, productionErr, errIncompleteComponent)
			require.ErrorIs(t, interpretedErr, errIncompleteComponent)
			assert.ErrorContains(t, productionErr, tt.want)
			assert.ErrorContains(t, interpretedErr, tt.want)
		})
	}
}

func TestWitness_AWarningFailsNoOrigin(t *testing.T) {
	warning := ast_domain.NewDiagnostic(ast_domain.Warning, "unused binding", "", ast_domain.Location{}, "/project/pages/a.pk")
	factory := &countingEmitterFactory{diagnostics: []*ast_domain.Diagnostic{warning}}
	production := newTestService(func(s *generatorService) { s.codeEmitterFactory = factory })
	vc := builderTestComponent("a")
	request := newComponentRequest(vc, production.policy, production.baseDir, production.resolver.GetModuleName())

	_, err := production.generateSingleArtefact(t.Context(), request, &annotator_dto.AnnotationResult{}, vc)

	assert.NoError(t, err, "a warning is reported and never fails emission")
}
