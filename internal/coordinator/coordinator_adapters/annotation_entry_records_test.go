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

package coordinator_adapters

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/coordinator/coordinator_domain"
)

func TestAnnotationEntryRecords_EmptyFactsStayEmpty(t *testing.T) {
	t.Parallel()

	codec := newTestEntryCodec(t, true)
	entry := &coordinator_domain.PersistedAnnotationEntry{
		Result: &annotator_dto.AnnotationResult{AnnotatedAST: &ast_domain.TemplateAST{}},
	}
	encoded, err := codec.encode(testBuildIdentity, testEntryKey, entry)
	require.NoError(t, err)

	decoded, err := codec.decode(t.Context(), encoded, testBuildIdentity, testEntryKey)
	require.NoError(t, err)
	result := decoded.Result
	assert.Nil(t, result.ModalFacts)
	assert.Nil(t, result.SrcsetVariants)
	assert.Nil(t, result.AssetRefs)
	assert.Nil(t, result.AssetDependencies)
	assert.Nil(t, result.CheckedAssets)
	assert.Nil(t, result.EntryPointStyleBlocks)
	assert.Nil(t, result.CustomTags)
	assert.Nil(t, result.UniqueInvocations)
	assert.Nil(t, result.ClientScriptFacts.SourcePathHasClientScript)
	assert.Nil(t, decoded.StyleDigests)
	assert.Nil(t, decoded.PureRenderSummary)
	assert.Empty(t, decoded.Diagnostics)
	assert.Empty(t, result.ScopedCSSSummary.StyledScopeIDs)
}

func TestAnnotationEntryRecords_PureValueTreesRoundTrip(t *testing.T) {
	t.Parallel()

	leaf := &annotator_dto.PureValueExpr{Kind: annotator_dto.PureExprIntLit, IntVal: 7}
	summary := &annotator_dto.PureRenderSummary{Fields: []annotator_dto.PureRenderField{
		{Name: "Binary", Expr: &annotator_dto.PureValueExpr{Kind: annotator_dto.PureExprBinary, Op: "+", Left: leaf, Right: leaf}},
		{Name: "Flag", Expr: &annotator_dto.PureValueExpr{Kind: annotator_dto.PureExprBoolLit, BoolVal: true}},
	}}
	codec := newTestEntryCodec(t, true)
	entry := testAnnotationEntry(t)
	entry.PureRenderSummary = summary

	encoded, err := codec.encode(testBuildIdentity, testEntryKey, entry)
	require.NoError(t, err)
	decoded, err := codec.decodeFacts(t.Context(), encoded, testBuildIdentity, testEntryKey)
	require.NoError(t, err)
	assert.Equal(t, summary, decoded.PureRenderSummary)
}
