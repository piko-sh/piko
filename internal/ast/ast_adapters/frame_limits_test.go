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

package ast_adapters

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/periwinkle/wire"

	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/ast/ast_schema/template_ast_pwk"
)

func TestUnconfiguredTemplateFramesEnforceTheirPreset(t *testing.T) {
	resetFrameLimits()
	t.Cleanup(resetFrameLimits)

	unsealed, err := template_ast_pwk.EncodeDiagnosticList(nil, &template_ast_pwk.DiagnosticList{},
		wire.WithEncodeLimits(wire.VerifyLimits{}))
	require.NoError(t, err)
	_, err = template_ast_pwk.OpenDiagnosticList(unsealed, new(wire.DefaultVerifyLimits()))
	require.NoError(t, err, "the standard limits accept a frame without a checksum")

	_, err = openDiagnosticListFrame(unsealed)
	require.ErrorIs(t, err, errCorruptAST, "an unconfigured package still requires a checksum")

	limits := templateASTDefault.Limits()
	assert.True(t, limits.RequireFingerprint)
	assert.Greater(t, limits.MaxDepth, wire.DefaultVerifyLimits().MaxDepth, "deep templates keep the AST depth budget")
}

func TestConfigureFrameLimitsBoundsTemplateFrames(t *testing.T) {
	t.Cleanup(resetFrameLimits)
	tree, err := ast_domain.Parse(t.Context(), "<div><span>text</span></div>", "page.pk", nil)
	require.NoError(t, err)

	ConfigureFrameLimits(FrameLimits{MaxFrameBytes: 64})
	_, err = encodeTemplateFrame(nil, false, tree, nil, nil)
	require.ErrorIs(t, err, wire.ErrLimitExceeded)

	ConfigureFrameLimits(FrameLimits{})
	frame, err := encodeTemplateFrame(nil, false, tree, nil, nil)
	require.NoError(t, err)
	_, err = openTemplateFrame(frame)
	require.NoError(t, err)
}

func TestASTLimitsPreset(t *testing.T) {
	t.Parallel()

	limits := astLimits(FrameLimits{})
	defaults := wire.DefaultVerifyLimits()

	assert.Equal(t, uint64(256<<20), limits.MaxBytes)
	assert.Equal(t, uint32(20_000), limits.MaxDepth)
	assert.Equal(t, uint32(1<<20), limits.MaxDAGNodes)
	assert.Equal(t, uint64(1<<24), limits.MaxDAGExpandedPaths)
	assert.Greater(t, limits.MaxDAGNodes, defaults.MaxDAGNodes)
	assert.Greater(t, limits.MaxDAGExpandedPaths, defaults.MaxDAGExpandedPaths)
	assert.Equal(t, uint32(64<<20), limits.MaxStringBytes)
	assert.Equal(t, uint32(64<<20), limits.MaxBlobBytes)
	assert.Equal(t, uint32(1<<22), limits.MaxSliceLength)
	assert.True(t, limits.VerifyChecksum)
	assert.True(t, limits.RequireChecksum, "AST frames only live in the build cache, so a checksum is required")
	assert.True(t, limits.RequireFingerprint, "a cached AST from another version must be rejected")
	assert.Equal(t, wire.VerifyCompatible, limits.Mode)
}

func TestASTLimitsAppliesConfiguredSizeAndOptions(t *testing.T) {
	t.Parallel()

	assert.Equal(t, uint64(1024), astLimits(FrameLimits{MaxFrameBytes: 1024}).MaxBytes)
	assert.Equal(t, uint64(256<<20), astLimits(FrameLimits{MaxFrameBytes: -1}).MaxBytes)
	assert.Equal(t, uint32(10), astLimits(FrameLimits{}, wire.WithMaxDepth(10)).MaxDepth)
}

func resetFrameLimits() {
	templateASTDefault.Reset()
	diagnosticListDefault.Reset()
}
