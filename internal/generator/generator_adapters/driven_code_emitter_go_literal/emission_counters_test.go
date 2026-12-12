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
	"piko.sh/piko/internal/generator/generator_dto"
	"piko.sh/piko/internal/midend/midend_dto"
)

func TestEmitCode_ReportsEmissionStatsPerCall(t *testing.T) {
	codeEmitter := NewEmitter()
	request := generator_dto.GenerateRequest{
		SourcePath:             "/test/component.pk",
		PackageName:            "testpkg",
		HashedName:             "test_hash",
		CanonicalGoPackagePath: "test.com/pkg",
		BaseDir:                "/test",
		IsPage:                 true,
		Policy:                 generator_dto.EmissionPolicy{EmissionSettings: generator_dto.EmissionSettings{StaticHoisting: midend_dto.AllKinds}},
	}

	_, _, err := emitThroughStage(t.Context(), t, codeEmitter, createAnnotationResultWithAST("test_hash"), request)
	require.NoError(t, err)
	first := codeEmitter.EmissionStats()
	assert.Equal(t, 1, first.ComponentsEmitted)

	_, _, err = emitThroughStage(t.Context(), t, codeEmitter, createAnnotationResultWithAST("test_hash"), request)
	require.NoError(t, err)
	assert.Equal(t, first, codeEmitter.EmissionStats(), "a second emission starts its counters from zero")

	_, _, err = emitThroughStage(t.Context(), t, codeEmitter, createMinimalAnnotationResult("other_hash"), request)
	require.Error(t, err)
	assert.Zero(t, codeEmitter.EmissionStats().ComponentsEmitted, "a failed emission emits no component")
}
