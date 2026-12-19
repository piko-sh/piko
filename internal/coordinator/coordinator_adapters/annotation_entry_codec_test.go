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
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/periwinkle/wire"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/coordinator/coordinator_domain"
	"piko.sh/piko/internal/coordinator/coordinator_schema/annotation_entry_pwk"
)

const (
	testZstdMagic = "\x28\xb5\x2f\xfd"
)

func TestAnnotationEntryCodec_RoundTripsAllSeamDTOFields(t *testing.T) {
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

	codec := newTestEntryCodec(t, true)
	encoded, err := codec.encode(testBuildIdentity, testEntryKey, original)
	require.NoError(t, err)
	assert.True(t, bytes.HasPrefix(encoded, []byte(testZstdMagic)), "entries are compressed by default")

	decodedFull, err := codec.decode(t.Context(), encoded, testBuildIdentity, testEntryKey)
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

	decodedFacts, err := codec.decodeFacts(t.Context(), encoded, testBuildIdentity, testEntryKey)
	require.NoError(t, err)
	assert.Equal(t, original.RenderPurity, decodedFacts.RenderPurity)
	assert.Equal(t, original.PureRenderSummary, decodedFacts.PureRenderSummary)
	assert.Equal(t, original.Result.ScopedCSSSummary, decodedFacts.Result.ScopedCSSSummary)
}

func TestAnnotationEntryCodec_ReadsPlainAndCompressedEntries(t *testing.T) {
	t.Parallel()

	plain := newTestEntryCodec(t, false)
	compressed := newTestEntryCodec(t, true)

	plainEntry, err := plain.encode(testBuildIdentity, testEntryKey, testAnnotationEntry(t))
	require.NoError(t, err)
	assert.True(t, bytes.HasPrefix(plainEntry, []byte("PWK1")))
	compressedEntry, err := compressed.encode(testBuildIdentity, testEntryKey, testAnnotationEntry(t))
	require.NoError(t, err)
	assert.Less(t, len(compressedEntry), len(plainEntry))

	for name, testCase := range map[string]struct {
		codec *annotationEntryCodec
		data  []byte
	}{
		"plain by compressing":      {codec: compressed, data: plainEntry},
		"compressed by plain":       {codec: plain, data: compressedEntry},
		"compressed by compressing": {codec: compressed, data: compressedEntry},
	} {
		_, err := testCase.codec.decode(t.Context(), testCase.data, testBuildIdentity, testEntryKey)
		require.NoError(t, err, name)
	}
}

func TestAnnotationEntryCodec_LegacyEntriesAreACacheMiss(t *testing.T) {
	t.Parallel()

	codec := newTestEntryCodec(t, true)
	_, err := codec.decode(t.Context(), legacyAnnotationEntry(), testBuildIdentity, testEntryKey)
	require.ErrorIs(t, err, errAnnotationEntryInvalid)
	_, err = codec.decodeFacts(t.Context(), legacyAnnotationEntry(), testBuildIdentity, testEntryKey)
	require.ErrorIs(t, err, errAnnotationEntryInvalid)

	directory := t.TempDir()
	store := newTestEntryStore(t, directory)
	path := filepath.Join(directory, testEntryKey+annotationEntryExtension)
	require.NoError(t, os.WriteFile(path, legacyAnnotationEntry(), 0o600))

	_, err = store.Load(t.Context(), testEntryKey)
	require.ErrorIs(t, err, errAnnotationEntryInvalid)
	_, err = store.LoadFacts(t.Context(), testEntryKey)
	require.ErrorIs(t, err, errAnnotationEntryInvalid)

	require.NoError(t, store.Store(t.Context(), testEntryKey, testAnnotationEntry(t)))
	_, err = store.Load(t.Context(), testEntryKey)
	require.NoError(t, err, "a new entry replaces the legacy one")
}

func TestAnnotationEntryCodec_EncodeRejectsIncompleteEntries(t *testing.T) {
	t.Parallel()

	codec := newTestEntryCodec(t, true)
	for name, testCase := range map[string]struct {
		mutate   func(entry *coordinator_domain.PersistedAnnotationEntry)
		identity string
	}{
		"no entry result": {mutate: func(entry *coordinator_domain.PersistedAnnotationEntry) { entry.Result = nil }},
		"no annotated template": {mutate: func(entry *coordinator_domain.PersistedAnnotationEntry) {
			entry.Result.AnnotatedAST = nil
		}},
		"nil invocation": {mutate: func(entry *coordinator_domain.PersistedAnnotationEntry) {
			entry.Result.UniqueInvocations = []*annotator_dto.PartialInvocation{nil}
		}},
		"nil asset dependency": {mutate: func(entry *coordinator_domain.PersistedAnnotationEntry) {
			entry.Result.AssetDependencies = []*annotator_dto.StaticAssetDependency{nil}
		}},
		"pure render field without an expression": {mutate: func(entry *coordinator_domain.PersistedAnnotationEntry) {
			entry.PureRenderSummary = &annotator_dto.PureRenderSummary{Fields: []annotator_dto.PureRenderField{{Name: "A"}}}
		}},
		"overlong build identity": {
			mutate:   func(*coordinator_domain.PersistedAnnotationEntry) {},
			identity: string(make([]byte, maxAnnotationEntryIdentityLength+1)),
		},
	} {
		entry := testAnnotationEntry(t)
		testCase.mutate(entry)
		identity := testBuildIdentity
		if testCase.identity != "" {
			identity = testCase.identity
		}
		_, err := codec.encode(identity, testEntryKey, entry)
		require.ErrorIs(t, err, errAnnotationEntryInvalid, name)
	}
	_, err := codec.encode(testBuildIdentity, testEntryKey, nil)
	require.ErrorIs(t, err, errAnnotationEntryInvalid)
}

func TestAnnotationEntryCodec_EncodeAppliesTheReaderLimits(t *testing.T) {
	t.Cleanup(annotationEntryDefault.Reset)
	codec := newTestEntryCodec(t, true)
	stored, err := codec.encode(testBuildIdentity, testEntryKey, testAnnotationEntry(t))
	require.NoError(t, err)

	ConfigureFrameLimits(FrameLimits{MaxEntryBytes: 1024})
	_, err = codec.encode(testBuildIdentity, testEntryKey, testAnnotationEntry(t))
	require.ErrorIs(t, err, errAnnotationEntryTooLarge)

	ConfigureFrameLimits(FrameLimits{MaxStringBytes: 4})
	_, err = codec.encode(testBuildIdentity, testEntryKey, testAnnotationEntry(t))
	require.Error(t, err)
	_, err = codec.decodeFacts(t.Context(), stored, testBuildIdentity, testEntryKey)
	require.ErrorIs(t, err, errAnnotationEntryInvalid, "readers apply the same limits")

	directory := t.TempDir()
	store := newTestEntryStore(t, directory)
	require.Error(t, store.Store(t.Context(), testEntryKey, testAnnotationEntry(t)))
}

func TestAnnotationEntryCodec_StoreWithCompressionOff(t *testing.T) {
	t.Parallel()

	directory := t.TempDir()
	store := newTestEntryStore(t, directory, WithAnnotationEntryCompression(false))
	require.NoError(t, store.Store(t.Context(), testEntryKey, testAnnotationEntry(t)))

	data, err := os.ReadFile(filepath.Join(directory, testEntryKey+annotationEntryExtension))
	require.NoError(t, err)
	assert.True(t, bytes.HasPrefix(data, []byte("PWK1")))

	_, err = newTestEntryStore(t, directory).Load(t.Context(), testEntryKey)
	require.NoError(t, err, "a compressing store reads plain entries")
}

func TestAnnotationEntryCodec_RejectsMismatchedInvocations(t *testing.T) {
	t.Parallel()

	codec := newTestEntryCodec(t, true)
	for name, mutate := range map[string]func(record *annotation_entry_pwk.AnnotationEntry){
		"more invocation facts than invocations": func(record *annotation_entry_pwk.AnnotationEntry) {
			record.Invocations = append(record.Invocations, annotation_entry_pwk.Invocation{PartialHashedName: "extra"})
		},
		"invocation facts flagged as absent": func(record *annotation_entry_pwk.AnnotationEntry) {
			record.HasInvocations = false
		},
	} {
		data := encodeTestEntryRecord(t, codec, mutate)
		_, err := codec.decode(t.Context(), data, testBuildIdentity, testEntryKey)
		require.ErrorIs(t, err, errAnnotationEntryInvalid, name)
	}
}

func TestAnnotationEntryCodec_RejectsMalformedEmbeddedFrames(t *testing.T) {
	t.Parallel()

	codec := newTestEntryCodec(t, true)
	for name, testCase := range map[string]struct {
		mutate func(record *annotation_entry_pwk.AnnotationEntry)

		factsIgnoreIt bool
	}{
		"diagnostics": {mutate: func(record *annotation_entry_pwk.AnnotationEntry) {
			record.Diagnostics = []byte("not a frame")
		}},
		"diagnostics holding a template frame": {mutate: func(record *annotation_entry_pwk.AnnotationEntry) {
			record.Diagnostics = record.Template
		}},
		"annotated template": {factsIgnoreIt: true, mutate: func(record *annotation_entry_pwk.AnnotationEntry) {
			record.Template = []byte("not a frame")
		}},
	} {
		data := encodeTestEntryRecord(t, codec, testCase.mutate)
		_, err := codec.decode(t.Context(), data, testBuildIdentity, testEntryKey)
		require.ErrorIs(t, err, errAnnotationEntryInvalid, name)
		if !testCase.factsIgnoreIt {
			_, err = codec.decodeFacts(t.Context(), data, testBuildIdentity, testEntryKey)
			require.ErrorIs(t, err, errAnnotationEntryInvalid, name)
		}
	}
}

func TestAnnotationEntryCodec_ValidatesAndNormalisesDeserialisedFacts(t *testing.T) {
	t.Parallel()

	codec := newTestEntryCodec(t, true)

	t.Run("re-normalises unsorted ScopedCSSSummary for binary search", func(t *testing.T) {
		t.Parallel()

		data := encodeTestEntryRecord(t, codec, func(record *annotation_entry_pwk.AnnotationEntry) {
			record.StyledScopeIDs = []string{"z_scope", "a_scope", "z_scope", ""}
			record.SelectorFilters = []annotation_entry_pwk.ScopeSelectorFilter{
				{ScopeID: "z_scope", Tags: []string{"SPAN", "div"}},
				{ScopeID: "a_scope", Classes: []string{"btn", "active"}},
			}
		})
		facts, err := codec.decodeFacts(t.Context(), data, testBuildIdentity, testEntryKey)
		require.NoError(t, err)
		summary := facts.Result.ScopedCSSSummary
		assert.Equal(t, []string{"a_scope", "z_scope"}, summary.StyledScopeIDs)
		assert.True(t, summary.HasStyledScope("a_scope"))
		assert.True(t, summary.HasStyledScope("z_scope"))

		filter, ok := summary.FilterFor("z_scope")
		require.True(t, ok)
		assert.Equal(t, []string{"div", "span"}, filter.Tags)
	})

	t.Run("rejects unsorted, duplicate, or empty SafeStringFields", func(t *testing.T) {
		t.Parallel()

		for _, fields := range [][]string{{"Zebra", "Alpha"}, {"Alpha", "Alpha"}, {""}} {
			data := encodeTestEntryRecord(t, codec, func(record *annotation_entry_pwk.AnnotationEntry) {
				record.RenderPurity.SafeStringFields = fields
			})
			_, err := codec.decodeFacts(t.Context(), data, testBuildIdentity, testEntryKey)
			require.ErrorIs(t, err, errAnnotationEntryInvalid, fields)
		}
	})

	t.Run("rejects unsorted PureRenderSummary fields", func(t *testing.T) {
		t.Parallel()

		data := encodeTestEntryRecord(t, codec, func(record *annotation_entry_pwk.AnnotationEntry) {
			leaf := func(value string) *annotation_entry_pwk.PureValueExpression {
				return &annotation_entry_pwk.PureValueExpression{Kind: uint8(annotator_dto.PureExprStringLit), StringValue: value}
			}
			record.PureRenderSummary = &annotation_entry_pwk.PureRenderSummary{Fields: []annotation_entry_pwk.PureRenderField{
				{Name: "Zebra", Expression: leaf("z")},
				{Name: "Alpha", Expression: leaf("a")},
			}}
		})
		_, err := codec.decodeFacts(t.Context(), data, testBuildIdentity, testEntryKey)
		require.ErrorIs(t, err, errAnnotationEntryInvalid)
	})

	t.Run("rejects PureRenderSummary deeper than the frame depth limit", func(t *testing.T) {
		t.Parallel()

		unchecked := wire.ApplyEncodeOptions(wire.WithChecksum(true), wire.WithEncodeLimits(wire.DefaultVerifyLimits()))
		data := encodeTestEntryRecordWith(t, codec, unchecked, func(record *annotation_entry_pwk.AnnotationEntry) {
			root := &annotation_entry_pwk.PureValueExpression{Kind: uint8(annotator_dto.PureExprStringLit), StringValue: "leaf"}
			for range maxPersistedPureSummaryDepth + 2 {
				root = &annotation_entry_pwk.PureValueExpression{Kind: uint8(annotator_dto.PureExprUnary), Operator: "!", Left: root}
			}
			record.PureRenderSummary = &annotation_entry_pwk.PureRenderSummary{
				Fields: []annotation_entry_pwk.PureRenderField{{Name: "Deep", Expression: root}},
			}
		})
		_, err := codec.decodeFacts(t.Context(), data, testBuildIdentity, testEntryKey)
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
			summary *annotator_dto.PureRenderSummary
			name    string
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
	codec := newAnnotationEntryCodec(true)
	f.Cleanup(func() { _ = codec.close() })
	f.Add([]byte(""))
	f.Add([]byte("PWK1"))
	f.Add([]byte(testZstdMagic))
	f.Add(legacyAnnotationEntry())

	f.Fuzz(func(t *testing.T, data []byte) {
		_, _ = codec.decode(t.Context(), data, testBuildIdentity, testEntryKey)
		_, _ = codec.decodeFacts(t.Context(), data, testBuildIdentity, testEntryKey)
	})
}

func newTestEntryCodec(t *testing.T, compress bool) *annotationEntryCodec {
	t.Helper()
	codec := newAnnotationEntryCodec(compress)
	t.Cleanup(func() { assert.NoError(t, codec.close()) })
	return codec
}

func encodeTestEntryRecord(
	t *testing.T,
	codec *annotationEntryCodec,
	mutate func(record *annotation_entry_pwk.AnnotationEntry),
) []byte {
	t.Helper()
	return encodeTestEntryRecordWith(t, codec, annotationEntryEncodeOptions, mutate)
}

func encodeTestEntryRecordWith(
	t *testing.T,
	codec *annotationEntryCodec,
	options wire.EncodeOptions,
	mutate func(record *annotation_entry_pwk.AnnotationEntry),
) []byte {
	t.Helper()
	record, err := buildAnnotationEntryRecord(testBuildIdentity, testEntryKey, testAnnotationEntry(t))
	require.NoError(t, err)
	mutate(record)
	frame, err := annotation_entry_pwk.EncodeAnnotationEntryWithOptions(nil, record, options)
	require.NoError(t, err)
	stored, err := codec.frames.Encode(frame)
	require.NoError(t, err)
	return stored
}

func legacyAnnotationEntry() []byte {
	return []byte("PKANNENT\x07\x00\x00\x00\x04test\x02ab\x00\x00\x00\x01\x02\x03\x04\x05\x06\x07\x08")
}
