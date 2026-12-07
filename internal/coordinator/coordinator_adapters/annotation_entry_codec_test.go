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
	"encoding/binary"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/annotator/annotator_dto"
)

func TestAnnotationEntryCodec_Version6RoundTripsAllSeamDTOFields(t *testing.T) {
	t.Parallel()

	original := testAnnotationEntry(t)
	original.PureRenderSummary = &annotator_dto.PureRenderSummary{
		Fields: []annotator_dto.PureRenderField{
			{
				Name: "Active",
				Expr: &annotator_dto.PureValueExpr{
					Kind:    annotator_dto.PureExprBoolLit,
					BoolVal: true,
				},
			},
			{
				Name: "Article",
				Expr: &annotator_dto.PureValueExpr{
					Kind:      annotator_dto.PureExprPropField,
					PropField: "Article",
				},
			},
			{
				Name: "HomeClass",
				Expr: &annotator_dto.PureValueExpr{
					Kind: annotator_dto.PureExprIf,
					Cond: &annotator_dto.PureValueExpr{
						Kind:  annotator_dto.PureExprBinary,
						Op:    "==",
						Left:  &annotator_dto.PureValueExpr{Kind: annotator_dto.PureExprPropField, PropField: "Current"},
						Right: &annotator_dto.PureValueExpr{Kind: annotator_dto.PureExprStringLit, StringVal: "Home"},
					},
					Then: &annotator_dto.PureValueExpr{Kind: annotator_dto.PureExprStringLit, StringVal: "nav-link current"},
					Else: &annotator_dto.PureValueExpr{Kind: annotator_dto.PureExprStringLit, StringVal: "nav-link"},
				},
			},
			{
				Name: "Offset",
				Expr: &annotator_dto.PureValueExpr{
					Kind: annotator_dto.PureExprUnary,
					Op:   "-",
					Left: &annotator_dto.PureValueExpr{Kind: annotator_dto.PureExprIntLit, IntVal: 42},
				},
			},
		},
	}

	encoded, err := encodeAnnotationEntry(testBuildIdentity, testEntryKey, original)
	require.NoError(t, err)
	assert.Equal(t, uint32(6), binary.LittleEndian.Uint32(encoded[len(annotationEntryMagic):len(annotationEntryMagic)+annotationEntryVersionSize]))

	decodedFull, err := decodeAnnotationEntry(t.Context(), encoded, testBuildIdentity, testEntryKey)
	require.NoError(t, err)
	assert.Equal(t, original.RenderPurity, decodedFull.RenderPurity)
	assert.True(t, decodedFull.RenderPurity.IsSideEffectFree)
	assert.True(t, decodedFull.RenderPurity.IsSafeStringField("HomeClass"))
	assert.Equal(t, original.PureRenderSummary, decodedFull.PureRenderSummary)
	assert.Equal(t, original.Result.ScopedCSSSummary, decodedFull.Result.ScopedCSSSummary)

	filter, ok := decodedFull.Result.ScopedCSSSummary.FilterFor("s4k9a")
	require.True(t, ok)
	assert.Equal(t, []string{"h1"}, filter.Tags)
	assert.Equal(t, []string{"showcase-hero"}, filter.Classes)
	assert.Equal(t, []string{"data-highlight"}, filter.AttrNames)

	decodedFacts, err := decodeAnnotationEntryFacts(t.Context(), encoded, testBuildIdentity, testEntryKey)
	require.NoError(t, err)
	assert.Equal(t, original.RenderPurity, decodedFacts.RenderPurity)
	assert.Equal(t, original.PureRenderSummary, decodedFacts.PureRenderSummary)
	assert.Equal(t, original.Result.ScopedCSSSummary, decodedFacts.Result.ScopedCSSSummary)
}

func TestAnnotationEntryCodec_RejectsVersion5Entries(t *testing.T) {
	t.Parallel()

	encoded, err := encodeAnnotationEntry(testBuildIdentity, testEntryKey, testAnnotationEntry(t))
	require.NoError(t, err)

	v5Data := slices.Clone(encoded)
	binary.LittleEndian.PutUint32(v5Data[len(annotationEntryMagic):], 5)
	v5Data = resealed(v5Data)

	_, err = decodeAnnotationEntry(t.Context(), v5Data, testBuildIdentity, testEntryKey)
	require.ErrorIs(t, err, errAnnotationEntryInvalid)

	_, err = decodeAnnotationEntryFacts(t.Context(), v5Data, testBuildIdentity, testEntryKey)
	require.ErrorIs(t, err, errAnnotationEntryInvalid)

	directory := t.TempDir()
	store := newTestEntryStore(t, directory)
	path := filepath.Join(directory, testEntryKey+annotationEntryExtension)
	require.NoError(t, os.WriteFile(path, v5Data, 0o600))

	_, err = store.Load(t.Context(), testEntryKey)
	require.ErrorIs(t, err, errAnnotationEntryInvalid)

	_, err = store.LoadFacts(t.Context(), testEntryKey)
	require.ErrorIs(t, err, errAnnotationEntryInvalid)
}

func TestAnnotationEntryCodec_ValidatesAndNormalisesDeserialisedFacts(t *testing.T) {
	t.Parallel()

	t.Run("re-normalises unsorted ScopedCSSSummary for binary search", func(t *testing.T) {
		t.Parallel()

		facts, err := unmarshalAnnotationFacts([]byte(`{
			"scopedCSSSummary": {
				"styledScopeIDs": ["z_scope", "a_scope", "z_scope", ""],
				"selectorFilters": [
					{"scopeID": "z_scope", "tags": ["SPAN", "div"]},
					{"scopeID": "a_scope", "classes": ["btn", "active"]}
				]
			}
		}`))
		require.NoError(t, err)
		assert.Equal(t, []string{"a_scope", "z_scope"}, facts.ScopedCSSSummary.StyledScopeIDs)
		assert.True(t, facts.ScopedCSSSummary.HasStyledScope("a_scope"))
		assert.True(t, facts.ScopedCSSSummary.HasStyledScope("z_scope"))

		filter, ok := facts.ScopedCSSSummary.FilterFor("z_scope")
		require.True(t, ok)
		assert.Equal(t, []string{"div", "span"}, filter.Tags)
	})

	t.Run("rejects unsorted, duplicate, or empty SafeStringFields", func(t *testing.T) {
		t.Parallel()

		for _, payload := range []string{
			`{"renderPurity": {"safeStringFields": ["Zebra", "Alpha"]}}`,
			`{"renderPurity": {"safeStringFields": ["Alpha", "Alpha"]}}`,
			`{"renderPurity": {"safeStringFields": [""]}}`,
		} {
			_, err := unmarshalAnnotationFacts([]byte(payload))
			require.ErrorIs(t, err, errAnnotationEntryInvalid, payload)
		}
	})

	t.Run("rejects unsorted PureRenderSummary fields", func(t *testing.T) {
		t.Parallel()

		_, err := unmarshalAnnotationFacts([]byte(`{
			"pureRenderSummary": {
				"fields": [
					{"name": "Zebra", "expr": {"kind": 1, "stringVal": "z"}},
					{"name": "Alpha", "expr": {"kind": 1, "stringVal": "a"}}
				]
			}
		}`))
		require.ErrorIs(t, err, errAnnotationEntryInvalid)
	})

	t.Run("rejects invalid PureRenderSummary field bounds, names, kinds, children, and operators", func(t *testing.T) {
		t.Parallel()

		validLeaf := &annotator_dto.PureValueExpr{Kind: annotator_dto.PureExprStringLit, StringVal: "ok"}
		tooManyFields := make([]annotator_dto.PureRenderField, maxPersistedPureSummaryNodes+1)
		for index := range tooManyFields {
			tooManyFields[index] = annotator_dto.PureRenderField{
				Name: string(rune('a'+(index/26))) + string(rune('a'+(index%26))),
				Expr: validLeaf,
			}
		}

		invalidCases := []struct {
			name    string
			summary *annotator_dto.PureRenderSummary
		}{
			{
				name:    "empty fields slice",
				summary: &annotator_dto.PureRenderSummary{Fields: []annotator_dto.PureRenderField{}},
			},
			{
				name:    "too many fields",
				summary: &annotator_dto.PureRenderSummary{Fields: tooManyFields},
			},
			{
				name: "empty field name",
				summary: &annotator_dto.PureRenderSummary{
					Fields: []annotator_dto.PureRenderField{{Name: "", Expr: validLeaf}},
				},
			},
			{
				name: "duplicate field name",
				summary: &annotator_dto.PureRenderSummary{
					Fields: []annotator_dto.PureRenderField{
						{Name: "Dup", Expr: validLeaf},
						{Name: "Dup", Expr: validLeaf},
					},
				},
			},
			{
				name: "nil field expr",
				summary: &annotator_dto.PureRenderSummary{
					Fields: []annotator_dto.PureRenderField{{Name: "Missing", Expr: nil}},
				},
			},
			{
				name: "zero expression kind",
				summary: &annotator_dto.PureRenderSummary{
					Fields: []annotator_dto.PureRenderField{{Name: "BadKind", Expr: &annotator_dto.PureValueExpr{Kind: 0}}},
				},
			},
			{
				name: "unknown expression kind",
				summary: &annotator_dto.PureRenderSummary{
					Fields: []annotator_dto.PureRenderField{{Name: "BadKind", Expr: &annotator_dto.PureValueExpr{Kind: 99}}},
				},
			},
			{
				name: "prop field with empty name",
				summary: &annotator_dto.PureRenderSummary{
					Fields: []annotator_dto.PureRenderField{{Name: "Prop", Expr: &annotator_dto.PureValueExpr{Kind: annotator_dto.PureExprPropField}}},
				},
			},
			{
				name: "leaf with unexpected child",
				summary: &annotator_dto.PureRenderSummary{
					Fields: []annotator_dto.PureRenderField{{
						Name: "LeafChild",
						Expr: &annotator_dto.PureValueExpr{Kind: annotator_dto.PureExprStringLit, StringVal: "x", Left: validLeaf},
					}},
				},
			},
			{
				name: "unary missing left operand",
				summary: &annotator_dto.PureRenderSummary{
					Fields: []annotator_dto.PureRenderField{{
						Name: "UnaryNil",
						Expr: &annotator_dto.PureValueExpr{Kind: annotator_dto.PureExprUnary, Op: "!"},
					}},
				},
			},
			{
				name: "unary invalid operator",
				summary: &annotator_dto.PureRenderSummary{
					Fields: []annotator_dto.PureRenderField{{
						Name: "UnaryOp",
						Expr: &annotator_dto.PureValueExpr{Kind: annotator_dto.PureExprUnary, Op: "+", Left: validLeaf},
					}},
				},
			},
			{
				name: "binary missing right operand",
				summary: &annotator_dto.PureRenderSummary{
					Fields: []annotator_dto.PureRenderField{{
						Name: "BinNil",
						Expr: &annotator_dto.PureValueExpr{Kind: annotator_dto.PureExprBinary, Op: "==", Left: validLeaf},
					}},
				},
			},
			{
				name: "binary invalid operator",
				summary: &annotator_dto.PureRenderSummary{
					Fields: []annotator_dto.PureRenderField{{
						Name: "BinOp",
						Expr: &annotator_dto.PureValueExpr{Kind: annotator_dto.PureExprBinary, Op: "/", Left: validLeaf, Right: validLeaf},
					}},
				},
			},
			{
				name: "if missing else branch",
				summary: &annotator_dto.PureRenderSummary{
					Fields: []annotator_dto.PureRenderField{{
						Name: "IfNil",
						Expr: &annotator_dto.PureValueExpr{Kind: annotator_dto.PureExprIf, Cond: validLeaf, Then: validLeaf},
					}},
				},
			},
		}

		for _, testCase := range invalidCases {
			t.Run(testCase.name, func(t *testing.T) {
				t.Parallel()
				err := validatePersistedPureRenderSummary(testCase.summary)
				require.ErrorIs(t, err, errAnnotationEntryInvalid)
			})
		}
	})

	t.Run("rejects PureRenderSummary exceeding max node cap", func(t *testing.T) {
		t.Parallel()

		root := &annotator_dto.PureValueExpr{Kind: annotator_dto.PureExprStringLit, StringVal: "leaf"}
		for range maxPersistedPureSummaryNodes {
			root = &annotator_dto.PureValueExpr{
				Kind: annotator_dto.PureExprUnary,
				Op:   "!",
				Left: root,
			}
		}
		err := validatePersistedPureRenderSummary(&annotator_dto.PureRenderSummary{
			Fields: []annotator_dto.PureRenderField{{Name: "Deep", Expr: root}},
		})
		require.ErrorIs(t, err, errAnnotationEntryInvalid)
	})
}

func FuzzDecodeAnnotationEntry(f *testing.F) {
	f.Add([]byte(""))
	f.Add([]byte(annotationEntryMagic))
	f.Add([]byte("PKANNENT\x06\x00\x00\x00\xff\xff\xff\xff\xff\xff\xff\xff\xff\x01"))

	f.Fuzz(func(t *testing.T, data []byte) {
		_, _ = decodeAnnotationEntry(t.Context(), data, testBuildIdentity, testEntryKey)
		_, _ = decodeAnnotationEntryFacts(t.Context(), data, testBuildIdentity, testEntryKey)
	})
}
