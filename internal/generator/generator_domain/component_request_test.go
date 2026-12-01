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
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/config"
	"piko.sh/piko/internal/generator/generator_dto"
)

func TestComponentRequestParity(t *testing.T) {
	t.Parallel()

	production := generator_dto.EmissionPolicy{
		EnableStaticHoisting:      config.CompilerEnableStaticHoisting,
		EnablePrerendering:        true,
		StripHTMLComments:         true,
		EnableDwarfLineDirectives: true,
		FormatGeneratedCode:       true,
		VerifyGeneratedCode:       true,
	}
	components := []*annotator_dto.VirtualComponent{
		builderTestComponent("page"),
		{HashedName: "email", IsEmail: true, VirtualGoFilePath: "/test/dist/email.go", Source: &annotator_dto.ParsedComponent{SourcePath: "/test/emails/welcome.pk"}},
		{HashedName: "pdf", IsPdf: true, VirtualGoFilePath: "/test/dist/pdf.go", Source: &annotator_dto.ParsedComponent{SourcePath: "/test/pdfs/invoice.pk"}},
	}

	compiledEmitters := &countingEmitterFactory{}
	compiled := newTestService(func(s *generatorService) {
		s.policy = production
		s.codeEmitterFactory = compiledEmitters
	})
	for _, vc := range components {
		request := newComponentRequest(vc, compiled.policy, compiled.baseDir, compiled.resolver.GetModuleName())
		_, err := compiled.generateSingleArtefact(t.Context(), request, &annotator_dto.AnnotationResult{}, vc)
		require.NoError(t, err)
	}

	interpretedEmitters := &countingEmitterFactory{}
	interpreted := NewComponentArtefactBuilder(interpretedEmitters, nil, compiled.baseDir, compiled.resolver.GetModuleName(), "")
	result := &annotator_dto.ProjectAnnotationResult{
		VirtualModule:    &annotator_dto.VirtualModule{ComponentsByHash: map[string]*annotator_dto.VirtualComponent{}},
		ComponentResults: map[string]*annotator_dto.AnnotationResult{},
	}
	for _, vc := range components {
		result.VirtualModule.ComponentsByHash[vc.HashedName] = vc
		result.ComponentResults[vc.HashedName] = &annotator_dto.AnnotationResult{}
	}
	_, _, err := interpreted.Build(t.Context(), result, production)
	require.NoError(t, err)

	require.Len(t, interpretedEmitters.requests, len(components))
	assert.ElementsMatch(t, compiledEmitters.requests, interpretedEmitters.requests)
	for _, request := range interpretedEmitters.requests {
		if request.IsEmail || request.IsPdf {
			assert.False(t, request.EnablePrerendering, "emails and PDFs are never prerendered")
		}
	}
}
