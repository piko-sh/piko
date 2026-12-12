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

package driven_code_emitter_go_literal

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/generator/generator_domain"
	"piko.sh/piko/internal/generator/generator_dto"
	"piko.sh/piko/internal/midend/midend_dto"
)

func TestNewEmitterFactory(t *testing.T) {
	t.Parallel()

	factory := NewEmitterFactory()

	require.NotNil(t, factory, "NewEmitterFactory should return non-nil")
}

func TestEmitterFactory_ImplementsCodeEmitterFactoryPort(t *testing.T) {
	t.Parallel()

	factory := NewEmitterFactory()

	var _ generator_domain.CodeEmitterFactoryPort = factory
	assert.NotNil(t, factory)
}

func TestEmitterFactory_NewEmitter(t *testing.T) {
	t.Parallel()

	factory := NewEmitterFactory()

	em := factory.NewEmitter()

	require.NotNil(t, em, "NewEmitter should return non-nil")

	var _ generator_domain.CodeEmitterPort = em
}

func TestEmitterFactory_NewEmitter_ReturnsNewInstances(t *testing.T) {
	t.Parallel()

	factory := NewEmitterFactory()

	emitter1 := factory.NewEmitter()
	emitter2 := factory.NewEmitter()

	require.NotNil(t, emitter1)
	require.NotNil(t, emitter2)
	assert.NotSame(t, emitter1, emitter2, "Each call should return a new instance")
}

func TestEmitter_EmissionWithoutTheStageResultIsAnError(t *testing.T) {
	t.Parallel()

	em := NewEmitterFactory().NewEmitter()
	request := generator_dto.GenerateRequest{SourcePath: "/project/pages/main.pk"}

	_, _, err := em.EmitCode(t.Context(), &annotator_dto.AnnotationResult{}, nil, request)

	require.ErrorIs(t, err, errNoOptimisedTemplate)
}

func TestEmitter_RefusesATargetItDoesNotLower(t *testing.T) {
	t.Parallel()

	em := NewEmitterFactory().NewEmitter()
	request := generator_dto.GenerateRequest{SourcePath: "/project/pages/main.pk", IsPage: true}
	optimised := &midend_dto.CompileResult{Tree: &midend_dto.TreeUnit{Template: &ast_domain.TemplateAST{}}, Target: midend_dto.TargetHTML + 1}

	_, _, err := em.EmitCode(t.Context(), &annotator_dto.AnnotationResult{}, optimised, request)

	require.ErrorIs(t, err, ErrTargetNotLowered)
	assert.ErrorContains(t, err, "unknown target")
}
