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
	"errors"
	"fmt"
	goparser "go/parser"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cespare/xxhash/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/ast/ast_test/annotationparity"
	"piko.sh/piko/internal/coordinator/coordinator_domain"
	"piko.sh/piko/internal/pagecontract/pagecontract_dto"
	"piko.sh/piko/internal/sfcparser"
	"piko.sh/piko/wdk/clock"
	"piko.sh/safedisk"
)

const (
	testBuildIdentity = "module\x1fv1.2.3\x1fh1:sum\x1fgo1.27"
	testEntryKey      = "0123456789abcdef"
	testEntryTemplate = `<div class="card" p-if="state.Visible"><p p-for="(index, item) in state.Items" p-key="item.ID">{{ item.Label }}</p>` +
		`<my-partial is="card" :title="state.Title"></my-partial></div>`
)

func newTestEntryStore(t *testing.T, directory string, options ...DiskAnnotationEntryStoreOption) *DiskAnnotationEntryStore {
	t.Helper()
	sandbox, err := safedisk.NewNoOpSandbox(directory, safedisk.ModeReadWrite)
	require.NoError(t, err)
	t.Cleanup(func() { _ = sandbox.Close() })
	store, err := NewDiskAnnotationEntryStore(sandbox, testBuildIdentity, options...)
	require.NoError(t, err)
	return store
}

func testAnnotationEntry(t *testing.T) *coordinator_domain.PersistedAnnotationEntry {
	t.Helper()
	tree, err := ast_domain.Parse(t.Context(), testEntryTemplate, "page.pk", nil)
	require.NoError(t, err)
	typeExpression, err := goparser.ParseExpr("[]Item")
	require.NoError(t, err)
	tree.Walk(func(node *ast_domain.TemplateNode) bool {
		ast_domain.WalkNodeExpressions(node, func(expression ast_domain.Expression) {
			expression.SetGoAnnotation(&ast_domain.GoGeneratorAnnotation{
				ResolvedType:       &ast_domain.ResolvedTypeInfo{TypeExpression: typeExpression, PackageAlias: "models"},
				BaseCodeGenVarName: new("state"),
				Stringability:      1,
			})
		})
		return true
	})
	return &coordinator_domain.PersistedAnnotationEntry{
		Result: &annotator_dto.AnnotationResult{
			EntryPointStyleBlocks: []sfcparser.Style{{Content: "a{}", Attributes: map[string]string{"scoped": ""}, Location: sfcparser.Location{Line: 2, Column: 1}}},
			AnnotatedAST:          tree,
			StyleBlock:            ".card{color:red}",
			ClientScript:          "export function f() {}",
			ClientScriptFacts:     annotator_dto.ClientScriptFacts{SourcePathHasClientScript: map[string]bool{"/p/page.pk": true}, HasClientScript: true},
			AssetRefs:             []pagecontract_dto.AssetRef{{Kind: "svg", Path: "icons/a.svg"}},
			CustomTags:            []string{"my-widget"},
			UniqueInvocations: []*annotator_dto.PartialInvocation{{
				InvocationKey:     "card_1",
				PartialAlias:      "card",
				PartialHashedName: "partials_card_1234",
				PassedProps: map[string]ast_domain.PropValue{
					"title": {Expression: &ast_domain.Identifier{Name: "title"}, GoFieldName: "Title"},
				},
				InvokerHashedName: "page_5678",
				DependsOn:         []string{"other_1"},
				Location:          ast_domain.Location{Line: 1, Column: 40},
			}},
			AssetDependencies: []*annotator_dto.StaticAssetDependency{{
				SourcePath: "lib/hero.jpg", AssetType: "img", TransformationParams: map[string]string{"width": "300"},
				OriginComponentPath: "/p/page.pk", Location: ast_domain.Location{Line: 3, Column: 2},
			}},
			SitemapImageURLs:   []string{"/_piko/assets/hero.jpg"},
			ImportedStylePaths: []string{"/p/styles/theme.css"},
			CheckedAssets: []annotator_dto.AssetCheck{
				{Path: "/p/lib/hero.jpg", State: annotator_dto.AssetPresent},
				{Path: "/p/lib/gone.svg", State: annotator_dto.AssetMissing},
			},
			ModalFacts: &annotator_dto.PageModalFacts{
				Modals:          []string{"confirm"},
				Selectors:       []annotator_dto.ModalSelectorUse{{SourcePath: "/p/partials/card.pk", Value: "[modal=quote]", Location: ast_domain.Location{Line: 2, Column: 9}}},
				HasDynamicModal: true,
			},
			SrcsetVariants: map[string][]string{"/assets/hero.png": {"w320", "w640"}},
			ScopedCSSSummary: annotator_dto.NewScopedCSSSummaryWithFilters(
				[]string{"s4k9a", "s9z1b"},
				[]annotator_dto.ScopeSelectorFilter{
					{
						ScopeID:   "s4k9a",
						Tags:      []string{"h1"},
						Classes:   []string{"showcase-hero"},
						AttrNames: []string{"data-highlight"},
					},
					{
						ScopeID:  "s9z1b",
						MatchAll: true,
					},
				},
			),
			UsesCaptcha:    true,
			SitemapNoindex: true,
		},
		StyleDigests:       map[string]string{"/p/styles/theme.css": "abc"},
		AssetIdentities:    map[string]string{"/p/lib/hero.jpg": "present:10:20", "/p/lib/gone.svg": "missing"},
		ShortScopeID:       "s4k9a",
		ClosureFingerprint: "abcdef0123456789",
		Diagnostics: []*ast_domain.Diagnostic{
			ast_domain.NewDiagnosticWithCode(ast_domain.Warning, "unused", "x", "T001", ast_domain.Location{Line: 1, Column: 2}, "/p/page.pk"),
		},
		PureRenderSummary: &annotator_dto.PureRenderSummary{
			Fields: []annotator_dto.PureRenderField{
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
			},
		},
		RenderPurity: annotator_dto.RenderPurityFacts{
			SafeStringFields: []string{"HomeClass", "JournalClass"},
			IsDefaultRender:  false,
			ReturnsEmptyMeta: true,
			ReturnsNilError:  true,
			IsSideEffectFree: true,
		},
		ClientRuntimeActive: true,
	}
}

func TestDiskAnnotationEntryStore_RoundTripLosesNothing(t *testing.T) {
	t.Parallel()
	store := newTestEntryStore(t, t.TempDir())
	original := testAnnotationEntry(t)

	require.NoError(t, store.Store(t.Context(), testEntryKey, original))
	loaded, err := store.Load(t.Context(), testEntryKey)
	require.NoError(t, err)

	assert.Empty(t, annotationparity.Difference(original, loaded))
	assert.Equal(t, ast_domain.SerialiseASTToGoFileContent(original.Result.AnnotatedAST, "test"),
		ast_domain.SerialiseASTToGoFileContent(loaded.Result.AnnotatedAST, "test"))
}

func TestDiskAnnotationEntryStore_LoadFactsLeavesOnlyTheTreeOut(t *testing.T) {
	t.Parallel()
	store := newTestEntryStore(t, t.TempDir())
	original := testAnnotationEntry(t)
	require.NoError(t, store.Store(t.Context(), testEntryKey, original))

	facts, err := store.LoadFacts(t.Context(), testEntryKey)
	require.NoError(t, err)

	assert.Nil(t, facts.Result.AnnotatedAST)
	assert.Nil(t, facts.Result.UniqueInvocations)
	assert.True(t, facts.Result.TreeReleased)
	expected := *original.Result
	expected.AnnotatedAST = nil
	expected.UniqueInvocations = nil
	expected.TreeReleased = true
	assert.Empty(t, annotationparity.Difference(
		&coordinator_domain.PersistedAnnotationEntry{
			Result:              &expected,
			StyleDigests:        original.StyleDigests,
			AssetIdentities:     original.AssetIdentities,
			ShortScopeID:        original.ShortScopeID,
			ClosureFingerprint:  original.ClosureFingerprint,
			Diagnostics:         original.Diagnostics,
			PureRenderSummary:   original.PureRenderSummary,
			RenderPurity:        original.RenderPurity,
			ClientRuntimeActive: original.ClientRuntimeActive,
		},
		facts), "every fact and diagnostic survives without the tree")
}

func TestDiskAnnotationEntryStore_EmptyAndNilSlicesSurvive(t *testing.T) {
	t.Parallel()
	store := newTestEntryStore(t, t.TempDir())
	original := testAnnotationEntry(t)
	original.Result.UniqueInvocations = []*annotator_dto.PartialInvocation{}
	original.Result.AssetDependencies = nil

	require.NoError(t, store.Store(t.Context(), testEntryKey, original))
	loaded, err := store.Load(t.Context(), testEntryKey)
	require.NoError(t, err)

	assert.Nil(t, loaded.Result.AssetDependencies)
	assert.NotNil(t, loaded.Result.UniqueInvocations)
	assert.Empty(t, loaded.Result.UniqueInvocations)
}

func TestDiskAnnotationEntryStore_MissingEntryIsNotFound(t *testing.T) {
	t.Parallel()
	store := newTestEntryStore(t, t.TempDir())

	_, err := store.Load(t.Context(), testEntryKey)

	require.ErrorIs(t, err, coordinator_domain.ErrAnnotationEntryNotFound)
}

func TestDiskAnnotationEntryStore_InvalidEntriesAreRejected(t *testing.T) {
	t.Parallel()
	for _, testCase := range []struct {
		corrupt func(data []byte) []byte
		name    string
	}{
		{name: "truncated", corrupt: func(data []byte) []byte { return data[:len(data)/2] }},
		{name: "empty", corrupt: func([]byte) []byte { return nil }},
		{name: "flipped byte", corrupt: func(data []byte) []byte { data[len(data)/2] ^= 0x40; return data }},
		{name: "foreign magic", corrupt: func(data []byte) []byte { data[0] = 'X'; return resealed(data) }},
		{name: "version 4 entry rejected by version 6 codec", corrupt: func(data []byte) []byte {
			binary.LittleEndian.PutUint32(data[len(annotationEntryMagic):], 4)
			return resealed(data)
		}},
		{name: "version 5 entry rejected by version 6 codec", corrupt: func(data []byte) []byte {
			binary.LittleEndian.PutUint32(data[len(annotationEntryMagic):], 5)
			return resealed(data)
		}},
		{name: "foreign format version", corrupt: func(data []byte) []byte {
			binary.LittleEndian.PutUint32(data[len(annotationEntryMagic):], annotationEntryFormatVersion+1)
			return resealed(data)
		}},
		{name: "trailing bytes", corrupt: func(data []byte) []byte {
			return resealed(append(slices.Clone(data[:len(data)-annotationEntryChecksumSize]), 0, 0, 0, 0, 0, 0, 0, 0, 1))
		}},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			directory := t.TempDir()
			store := newTestEntryStore(t, directory)
			require.NoError(t, store.Store(t.Context(), testEntryKey, testAnnotationEntry(t)))
			path := filepath.Join(directory, testEntryKey+annotationEntryExtension)
			data, err := os.ReadFile(path)
			require.NoError(t, err)
			require.NoError(t, os.WriteFile(path, testCase.corrupt(data), 0o600))

			_, err = store.Load(t.Context(), testEntryKey)

			require.Error(t, err)
			assert.NotErrorIs(t, err, coordinator_domain.ErrAnnotationEntryNotFound)
		})
	}
}

func resealed(data []byte) []byte {
	body := data[:len(data)-annotationEntryChecksumSize]
	return binary.LittleEndian.AppendUint64(slices.Clone(body), xxhash.Sum64(body))
}

func TestDiskAnnotationEntryStore_AnotherBuildIdentityIsRejected(t *testing.T) {
	t.Parallel()
	directory := t.TempDir()
	require.NoError(t, newTestEntryStore(t, directory).Store(t.Context(), testEntryKey, testAnnotationEntry(t)))
	sandbox, err := safedisk.NewNoOpSandbox(directory, safedisk.ModeReadWrite)
	require.NoError(t, err)
	t.Cleanup(func() { _ = sandbox.Close() })
	other, err := NewDiskAnnotationEntryStore(sandbox, "another build")
	require.NoError(t, err)

	_, err = other.Load(t.Context(), testEntryKey)

	require.ErrorIs(t, err, errAnnotationEntryInvalid)
}

func TestDiskAnnotationEntryStore_EntryRenamedToAnotherKeyIsRejected(t *testing.T) {
	t.Parallel()
	directory := t.TempDir()
	store := newTestEntryStore(t, directory)
	require.NoError(t, store.Store(t.Context(), testEntryKey, testAnnotationEntry(t)))
	require.NoError(t, os.Rename(filepath.Join(directory, testEntryKey+annotationEntryExtension), filepath.Join(directory, "ffff"+annotationEntryExtension)))

	_, err := store.Load(t.Context(), "ffff")

	require.ErrorIs(t, err, errAnnotationEntryInvalid)
}

func TestDiskAnnotationEntryStore_RefusesKeysThatAreNotDigests(t *testing.T) {
	t.Parallel()
	store := newTestEntryStore(t, t.TempDir())
	for _, key := range []string{"", "../escape", "ABCDEF", "abc/def", string(make([]byte, 200))} {
		_, err := store.Load(t.Context(), key)
		require.ErrorIs(t, err, errInvalidAnnotationEntryKey, key)
		require.ErrorIs(t, store.Store(t.Context(), key, testAnnotationEntry(t)), errInvalidAnnotationEntryKey, key)
	}
}

func TestDiskAnnotationEntryStore_RefusesIncompleteEntries(t *testing.T) {
	t.Parallel()
	store := newTestEntryStore(t, t.TempDir())
	withScopes := testAnnotationEntry(t)
	withScopes.Result.EditorScopes = annotator_dto.NewEditorScopeFrames(annotator_dto.EditorScopeFrameKey{}, &annotator_dto.EditorScope{})
	withCollection := testAnnotationEntry(t)
	withCollection.Result.AnnotatedAST.RootNodes[0].GoAnnotations = &ast_domain.GoGeneratorAnnotation{StaticCollectionData: []any{1}}

	require.Error(t, store.Store(t.Context(), testEntryKey, nil))
	require.Error(t, store.Store(t.Context(), testEntryKey, &coordinator_domain.PersistedAnnotationEntry{Result: &annotator_dto.AnnotationResult{}}))
	require.Error(t, store.Store(t.Context(), testEntryKey, withScopes))
	require.Error(t, store.Store(t.Context(), testEntryKey, withCollection))
	_, err := store.Load(t.Context(), testEntryKey)
	require.ErrorIs(t, err, coordinator_domain.ErrAnnotationEntryNotFound)
}

func TestDiskAnnotationEntryStore_OversizedEntriesAreNotPersisted(t *testing.T) {
	t.Parallel()
	store := newTestEntryStore(t, t.TempDir(), WithMaxAnnotationEntryBytes(64))

	require.ErrorIs(t, store.Store(t.Context(), testEntryKey, testAnnotationEntry(t)), errAnnotationEntryTooLarge)
}

func TestDiskAnnotationEntryStore_PrunesLeastRecentlyUsedBeyondTheEntryBound(t *testing.T) {
	t.Parallel()
	directory := t.TempDir()
	storeClock := clock.NewMockClock(time.Unix(1_000_000, 0))
	store := newTestEntryStore(t, directory, WithMaxAnnotationEntries(2), WithAnnotationStoreClock(storeClock))
	entry := testAnnotationEntry(t)

	require.NoError(t, store.Store(t.Context(), "aa", entry))
	storeClock.Advance(time.Second)
	require.NoError(t, store.Store(t.Context(), "bb", entry))
	storeClock.Advance(time.Second)
	_, err := store.Load(t.Context(), "aa")
	require.NoError(t, err)
	storeClock.Advance(time.Second)
	require.NoError(t, store.Store(t.Context(), "cc", entry))

	_, err = store.Load(t.Context(), "bb")
	require.ErrorIs(t, err, coordinator_domain.ErrAnnotationEntryNotFound, "the least recently used entry is pruned")
	for _, key := range []string{"aa", "cc"} {
		_, err = store.Load(t.Context(), key)
		require.NoError(t, err, key)
	}
}

func TestDiskAnnotationEntryStore_PrunesBeyondTheByteBound(t *testing.T) {
	t.Parallel()
	directory := t.TempDir()
	entry := testAnnotationEntry(t)
	probe := newTestEntryStore(t, t.TempDir())
	require.NoError(t, probe.Store(t.Context(), "aa", entry))
	size := probe.totalBytes
	store := newTestEntryStore(t, directory, WithMaxAnnotationStoreBytes(size*2+size/2))

	for index := range 5 {
		require.NoError(t, store.Store(t.Context(), fmt.Sprintf("%02x", index), entry))
	}

	files, err := os.ReadDir(directory)
	require.NoError(t, err)
	assert.Len(t, files, 2)
	assert.LessOrEqual(t, store.totalBytes, size*2+size/2)
}

func TestDiskAnnotationEntryStore_IndexesEntriesOfEarlierProcesses(t *testing.T) {
	t.Parallel()
	directory := t.TempDir()
	entry := testAnnotationEntry(t)
	earlier := newTestEntryStore(t, directory)
	for _, key := range []string{"aa", "bb", "cc"} {
		require.NoError(t, earlier.Store(t.Context(), key, entry))
	}
	abandoned := filepath.Join(directory, "entry-1.tmp")
	require.NoError(t, os.WriteFile(abandoned, []byte("partial"), 0o600))
	old := time.Now().Add(-2 * staleTemporaryEntryAge)
	require.NoError(t, os.Chtimes(abandoned, old, old))

	later := newTestEntryStore(t, directory, WithMaxAnnotationEntries(2))
	require.NoError(t, later.Store(t.Context(), "dd", entry))

	files, err := os.ReadDir(directory)
	require.NoError(t, err)
	assert.Len(t, files, 2, "earlier entries count towards the bound and abandoned temporary files are removed")
}

func TestNewDiskAnnotationEntryStore_ValidatesItsArguments(t *testing.T) {
	t.Parallel()
	sandbox, err := safedisk.NewNoOpSandbox(t.TempDir(), safedisk.ModeReadWrite)
	require.NoError(t, err)
	t.Cleanup(func() { _ = sandbox.Close() })
	readOnly, err := safedisk.NewNoOpSandbox(t.TempDir(), safedisk.ModeReadOnly)
	require.NoError(t, err)
	t.Cleanup(func() { _ = readOnly.Close() })

	_, err = NewDiskAnnotationEntryStore(nil, testBuildIdentity)
	require.ErrorIs(t, err, errNoAnnotationEntrySandbox)
	_, err = NewDiskAnnotationEntryStore(readOnly, testBuildIdentity)
	require.ErrorIs(t, err, errNoAnnotationEntrySandbox)
	_, err = NewDiskAnnotationEntryStore(sandbox, "")
	require.ErrorIs(t, err, errNoAnnotationEntryIdentity)
	_, err = NewDiskAnnotationEntryStore(sandbox, testBuildIdentity, WithMaxAnnotationEntries(0))
	require.ErrorIs(t, err, errInvalidAnnotationStoreLimit)
	_, err = NewDiskAnnotationEntryStore(sandbox, testBuildIdentity, WithMaxAnnotationStoreBytes(-1))
	require.ErrorIs(t, err, errInvalidAnnotationStoreLimit)
	_, err = NewDiskAnnotationEntryStore(sandbox, testBuildIdentity, WithMaxAnnotationEntryBytes(0))
	require.ErrorIs(t, err, errInvalidAnnotationStoreLimit)
}

func TestAnnotationResultFieldsArePersistedOrListed(t *testing.T) {
	t.Parallel()
	persisted := []string{
		"EntryPointStyleBlocks", "AnnotatedAST", "StyleBlock", "ClientScript", "ClientScriptFacts", "AssetRefs",
		"CustomTags", "UniqueInvocations", "AssetDependencies", "SitemapImageURLs", "ImportedStylePaths",
		"CheckedAssets", "ScopedCSSSummary", "UsesCaptcha", "SitemapNoindex",
	}
	notPersisted := []string{"EditorScopes", "VirtualModule", "ModalFacts", "SrcsetVariants", "Identity", "TreeReleased"}
	resultType := reflect.TypeFor[annotator_dto.AnnotationResult]()
	fields := make([]string, 0, resultType.NumField())
	for field := range resultType.Fields() {
		fields = append(fields, field.Name)
	}

	assert.ElementsMatch(t, fields, slices.Concat(persisted, notPersisted),
		"a new AnnotationResult field must be persisted by the annotation entry codec or listed as not persisted")
}

func TestAnnotationEntryCodec_EveryByteCorruptedIsAnErrorNotAPanic(t *testing.T) {
	t.Parallel()
	encoded, err := encodeAnnotationEntry(testBuildIdentity, testEntryKey, testAnnotationEntry(t))
	require.NoError(t, err)
	for position := range encoded {
		corrupted := slices.Clone(encoded)
		corrupted[position] ^= 0x01
		assert.NotPanics(t, func() {
			_, err := decodeAnnotationEntry(t.Context(), corrupted, testBuildIdentity, testEntryKey)
			assert.Error(t, err, "byte %d", position)
		})
	}
}

func TestDiskAnnotationEntryStore_ConcurrentStoresAndLoadsKeepTheBounds(t *testing.T) {
	t.Parallel()
	directory := t.TempDir()
	store := newTestEntryStore(t, directory, WithMaxAnnotationEntries(8))
	entry := testAnnotationEntry(t)
	var group sync.WaitGroup
	for worker := range 16 {
		group.Go(func() {
			for index := range 8 {
				key := fmt.Sprintf("%02x%02x", worker, index)
				assert.NoError(t, store.Store(t.Context(), key, entry))
				_, _ = store.Load(t.Context(), key)
			}
		})
	}
	group.Wait()

	files, err := os.ReadDir(directory)
	require.NoError(t, err)
	assert.Len(t, files, 8)
	assert.Len(t, store.index, 8)
}

func TestDiskAnnotationEntryStore_LoadDoesNotIndexAnEntryPrunedWhileItWasRead(t *testing.T) {
	t.Parallel()
	directory := t.TempDir()
	storeClock := clock.NewMockClock(time.Unix(1_000_000, 0))
	store := newTestEntryStore(t, directory, WithMaxAnnotationEntries(1), WithAnnotationStoreClock(storeClock))
	entry := testAnnotationEntry(t)
	require.NoError(t, store.Store(t.Context(), "aa", entry))
	storeClock.Advance(time.Second)
	store.hooks.beforeMarkUsed = func(key string) {
		if key == "aa" {
			assert.NoError(t, store.Store(t.Context(), "bb", entry))
		}
	}

	_, err := store.Load(t.Context(), "aa")
	require.NoError(t, err)

	assert.NotContains(t, store.index, "aa", "the pruned entry is not indexed again")
	assert.Len(t, store.index, 1)
	assert.Equal(t, store.index["bb"].size, store.totalBytes)
	assert.NoFileExists(t, filepath.Join(directory, "aa"+annotationEntryExtension))
}

func TestDiskAnnotationEntryStore_PruneDoesNotRemoveAnEntryStoredAgain(t *testing.T) {
	t.Parallel()
	directory := t.TempDir()
	storeClock := clock.NewMockClock(time.Unix(1_000_000, 0))
	store := newTestEntryStore(t, directory, WithMaxAnnotationEntries(1), WithAnnotationStoreClock(storeClock))
	entry := testAnnotationEntry(t)
	require.NoError(t, store.Store(t.Context(), "aa", entry))
	storeClock.Advance(time.Second)
	storeAgain := sync.OnceFunc(func() {
		storeClock.Advance(time.Second)
		assert.NoError(t, store.Store(t.Context(), "aa", entry))
	})
	store.hooks.beforeRemove = func(key string) {
		if key == "aa" {
			storeAgain()
		}
	}

	require.NoError(t, store.Store(t.Context(), "bb", entry))

	assert.Equal(t, []string{"aa"}, slices.Collect(maps.Keys(store.index)))
	assert.FileExists(t, filepath.Join(directory, "aa"+annotationEntryExtension), "the entry stored again keeps its file")
	_, err := store.Load(t.Context(), "aa")
	require.NoError(t, err)
	assert.NoFileExists(t, filepath.Join(directory, "bb"+annotationEntryExtension))
}

func TestDiskAnnotationEntryStore_StoreDuringARemovalKeepsTheEntry(t *testing.T) {
	t.Parallel()
	directory := t.TempDir()
	storeClock := clock.NewMockClock(time.Unix(1_000_000, 0))
	store := newTestEntryStore(t, directory, WithMaxAnnotationEntries(1), WithAnnotationStoreClock(storeClock))
	entry := testAnnotationEntry(t)
	require.NoError(t, store.Store(t.Context(), "aa", entry))
	storeClock.Advance(time.Second)
	storeAgain := sync.OnceFunc(func() {
		storeClock.Advance(time.Second)
		assert.NoError(t, store.Store(t.Context(), "aa", entry))
	})
	store.hooks.afterTombstone = func(key string) {
		if key == "aa" {
			storeAgain()
		}
	}

	require.NoError(t, store.Store(t.Context(), "bb", entry))

	assert.Equal(t, []string{"aa"}, slices.Collect(maps.Keys(store.index)))
	assert.FileExists(t, filepath.Join(directory, "aa"+annotationEntryExtension), "the entry stored during the removal keeps its file")
	_, err := store.Load(t.Context(), "aa")
	require.NoError(t, err)
	files, err := os.ReadDir(directory)
	require.NoError(t, err)
	assert.Len(t, files, 1, "no tombstone is left behind")
}

func TestDiskAnnotationEntryStore_RemovalDeletesItsTombstone(t *testing.T) {
	t.Parallel()
	directory := t.TempDir()
	storeClock := clock.NewMockClock(time.Unix(1_000_000, 0))
	store := newTestEntryStore(t, directory, WithMaxAnnotationEntries(1), WithAnnotationStoreClock(storeClock))
	entry := testAnnotationEntry(t)
	require.NoError(t, store.Store(t.Context(), "aa", entry))
	storeClock.Advance(time.Second)

	require.NoError(t, store.Store(t.Context(), "bb", entry))

	files, err := os.ReadDir(directory)
	require.NoError(t, err)
	require.Len(t, files, 1)
	assert.Equal(t, "bb"+annotationEntryExtension, files[0].Name())
}

func TestDiskAnnotationEntryStore_RejectsANilClock(t *testing.T) {
	t.Parallel()
	sandbox, err := safedisk.NewNoOpSandbox(t.TempDir(), safedisk.ModeReadWrite)
	require.NoError(t, err)
	t.Cleanup(func() { _ = sandbox.Close() })

	_, err = NewDiskAnnotationEntryStore(sandbox, testBuildIdentity, WithAnnotationStoreClock(nil))
	require.ErrorIs(t, err, errNoAnnotationStoreClock)
}

type chmodHookSandbox struct {
	safedisk.Sandbox
	onChmod func(name string) error
}

func (s *chmodHookSandbox) Chmod(name string, mode fs.FileMode) error {
	if s.onChmod != nil {
		if err := s.onChmod(name); err != nil {
			return err
		}
	}
	return s.Sandbox.Chmod(name, mode)
}

func newChmodHookEntryStore(t *testing.T, directory string, options ...DiskAnnotationEntryStoreOption) (*DiskAnnotationEntryStore, *chmodHookSandbox) {
	t.Helper()
	inner, err := safedisk.NewNoOpSandbox(directory, safedisk.ModeReadWrite)
	require.NoError(t, err)
	t.Cleanup(func() { _ = inner.Close() })
	sandbox := &chmodHookSandbox{Sandbox: inner, onChmod: nil}
	store, err := NewDiskAnnotationEntryStore(sandbox, testBuildIdentity, options...)
	require.NoError(t, err)
	return store, sandbox
}

func requireIndexMatchesEntryFiles(t *testing.T, store *DiskAnnotationEntryStore, directory string) {
	t.Helper()
	files, err := os.ReadDir(directory)
	require.NoError(t, err)
	var onDisk []string
	for _, file := range files {
		onDisk = append(onDisk, file.Name())
	}
	var indexed []string
	var indexedBytes int64
	for key, stored := range store.index {
		indexed = append(indexed, key+annotationEntryExtension)
		indexedBytes += stored.size
	}
	slices.Sort(onDisk)
	slices.Sort(indexed)
	require.Equal(t, indexed, onDisk, "every entry file on disk is indexed, and nothing else is left behind")
	require.Equal(t, indexedBytes, store.totalBytes)
}

func TestDiskAnnotationEntryStore_FailedStoreIndexesTheEntryAPruneSkipped(t *testing.T) {
	t.Parallel()
	directory := t.TempDir()
	storeClock := clock.NewMockClock(time.Unix(1_000_000, 0))
	store, sandbox := newChmodHookEntryStore(t, directory, WithMaxAnnotationEntries(1), WithAnnotationStoreClock(storeClock))
	entry := testAnnotationEntry(t)
	require.NoError(t, store.Store(t.Context(), "aa", entry))
	storeClock.Advance(time.Second)
	var triggered atomic.Bool
	sandbox.onChmod = func(string) error {
		if !triggered.CompareAndSwap(false, true) {
			return nil
		}
		assert.NoError(t, store.Store(t.Context(), "bb", entry))
		storeClock.Advance(time.Second)
		return errors.New("disk full")
	}

	require.Error(t, store.Store(t.Context(), "aa", entry))

	assert.Equal(t, []string{"aa"}, slices.Collect(maps.Keys(store.index)), "the entry the prune left on disk is indexed")
	requireIndexMatchesEntryFiles(t, store, directory)
	_, err := store.Load(t.Context(), "aa")
	require.NoError(t, err)
}

func TestDiskAnnotationEntryStore_FailedStoreDuringARemovalLeavesNoUnindexedEntry(t *testing.T) {
	t.Parallel()
	directory := t.TempDir()
	storeClock := clock.NewMockClock(time.Unix(1_000_000, 0))
	store, sandbox := newChmodHookEntryStore(t, directory, WithMaxAnnotationEntries(1), WithAnnotationStoreClock(storeClock))
	entry := testAnnotationEntry(t)
	require.NoError(t, store.Store(t.Context(), "aa", entry))
	storeClock.Advance(time.Second)
	var triggered atomic.Bool
	store.hooks.afterTombstone = func(key string) {
		if key != "aa" || !triggered.CompareAndSwap(false, true) {
			return
		}
		storeClock.Advance(time.Second)
		sandbox.onChmod = func(string) error { return errors.New("disk full") }
		assert.Error(t, store.Store(t.Context(), "aa", entry))
		sandbox.onChmod = nil
	}

	require.NoError(t, store.Store(t.Context(), "bb", entry))

	assert.Equal(t, []string{"aa"}, slices.Collect(maps.Keys(store.index)), "the restored entry is indexed")
	requireIndexMatchesEntryFiles(t, store, directory)
	_, err := store.Load(t.Context(), "aa")
	require.NoError(t, err)
}

func TestAnnotationEntryCodec_RejectsVersion4Entries(t *testing.T) {
	t.Parallel()

	encoded, err := encodeAnnotationEntry(testBuildIdentity, testEntryKey, testAnnotationEntry(t))
	require.NoError(t, err)

	v4Data := slices.Clone(encoded)
	binary.LittleEndian.PutUint32(v4Data[len(annotationEntryMagic):], 4)
	v4Data = resealed(v4Data)

	_, err = decodeAnnotationEntry(t.Context(), v4Data, testBuildIdentity, testEntryKey)
	require.ErrorIs(t, err, errAnnotationEntryInvalid)

	_, err = decodeAnnotationEntryFacts(t.Context(), v4Data, testBuildIdentity, testEntryKey)
	require.ErrorIs(t, err, errAnnotationEntryInvalid)

	directory := t.TempDir()
	store := newTestEntryStore(t, directory)
	path := filepath.Join(directory, testEntryKey+annotationEntryExtension)
	require.NoError(t, os.WriteFile(path, v4Data, 0o600))

	_, err = store.Load(t.Context(), testEntryKey)
	require.ErrorIs(t, err, errAnnotationEntryInvalid)

	_, err = store.LoadFacts(t.Context(), testEntryKey)
	require.ErrorIs(t, err, errAnnotationEntryInvalid)
}
