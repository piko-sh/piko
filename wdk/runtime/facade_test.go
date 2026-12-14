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

package runtime_test

import (
	"context"
	"crypto/rand"
	"errors"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/apitest"
	"piko.sh/piko/internal/templater/templater_dto"
	"piko.sh/piko/wdk/runtime"
)

func TestRuntimeFacadeAPI(t *testing.T) {

	surface := apitest.Surface{

		"TemplateAST":       runtime.TemplateAST{},
		"TemplateNode":      runtime.TemplateNode{},
		"HTMLAttribute":     runtime.HTMLAttribute{},
		"Directive":         runtime.Directive{},
		"NodeType":          runtime.NodeType(0),
		"InternalMetadata":  runtime.InternalMetadata{},
		"AssetRef":          runtime.AssetRef{},
		"ActionPayload":     runtime.ActionPayload{},
		"ActionArgument":    runtime.ActionArgument{},
		"RuntimeDiagnostic": runtime.RuntimeDiagnostic{},
		"Severity":          runtime.Severity(0),
		"DirectEmitContext": runtime.DirectEmitContext{},

		"NodeElement":  runtime.NodeElement,
		"NodeText":     runtime.NodeText,
		"NodeComment":  runtime.NodeComment,
		"NodeFragment": runtime.NodeFragment,
		"Debug":        runtime.Debug,
		"Info":         runtime.Info,
		"Warning":      runtime.Warning,
		"Error":        runtime.Error,

		"EvaluateTruthiness":       runtime.EvaluateTruthiness,
		"EvaluateStringTruthiness": runtime.EvaluateStringTruthiness,
		"EvaluateStrictEquality":   runtime.EvaluateStrictEquality,
		"EvaluateLooseEquality":    runtime.EvaluateLooseEquality,

		"ValueToString": runtime.ValueToString,
		"F":             runtime.F,

		"ClassesFromString":            runtime.ClassesFromString,
		"ClassesFromSlice":             runtime.ClassesFromSlice,
		"ClassesFromMapStringBool":     runtime.ClassesFromMapStringBool,
		"MergeClasses":                 runtime.MergeClasses,
		"StylesFromString":             runtime.StylesFromString,
		"StylesFromStringMap":          runtime.StylesFromStringMap,
		"MergeStyles":                  runtime.MergeStyles,
		"AppendStyleAttrFromString":    runtime.AppendStyleAttrFromString,
		"AppendClassAttrFromString":    runtime.AppendClassAttrFromString,
		"AppendMergedClassAttrStrings": runtime.AppendMergedClassAttrStrings,

		"AppendDiagnostic": runtime.AppendDiagnostic,

		"RegisterASTFunc":              runtime.RegisterASTFunc,
		"RegisterDirectRenderFunc":     runtime.RegisterDirectRenderFunc,
		"RegisterCachePolicyFunc":      runtime.RegisterCachePolicyFunc,
		"RegisterMiddlewareFunc":       runtime.RegisterMiddlewareFunc,
		"RegisterSupportedLocalesFunc": runtime.RegisterSupportedLocalesFunc,
	}

	apitest.Check(t, surface, filepath.Join("facade_test.golden.yaml"))
}

type facadeTestPage struct {
	Title string `json:"title"`
	Order int    `json:"order"`
}

func newCollectionRequest(t *testing.T, collectionData any) *templater_dto.RequestData {
	t.Helper()

	return templater_dto.NewRequestDataBuilder().
		WithContext(t.Context()).
		WithCollectionData(collectionData).
		Build()
}

func TestGetData_ConvertsThePageEntryToTheRequestedType(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name           string
		collectionData any
		want           facadeTestPage
	}{
		{
			name:           "a page map is converted",
			collectionData: map[string]any{"page": map[string]any{"title": "Guide", "order": 3}},
			want:           facadeTestPage{Title: "Guide", Order: 3},
		},
		{
			name:           "missing collection data gives the zero value",
			collectionData: nil,
			want:           facadeTestPage{},
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			request := newCollectionRequest(t, testCase.collectionData)

			assert.Equal(t, testCase.want, runtime.GetData[facadeTestPage](request))

			linked := runtime.GetDataLink(reflect.TypeFor[facadeTestPage](), request)
			require.True(t, linked.IsValid())
			assert.Equal(t, testCase.want, linked.Interface())
		})
	}
}

func TestSortedMapKeys_ReturnsKeysInAscendingOrder(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name  string
		input map[string]int
		want  []string
	}{
		{name: "an empty map", input: map[string]int{}, want: []string{}},
		{name: "several keys", input: map[string]int{"c": 3, "a": 1, "b": 2}, want: []string{"a", "b", "c"}},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			assert.ElementsMatch(t, testCase.want, runtime.SortedMapKeys(testCase.input))
			assert.IsNonDecreasing(t, runtime.SortedMapKeys(testCase.input))
		})
	}
}

func TestSortedMapKeysLink_MatchesSortedMapKeys(t *testing.T) {
	t.Parallel()

	type level int
	type levels map[level]string
	input := levels{30: "high", -1: "none", 10: "low"}

	linked := runtime.SortedMapKeysLink(
		reflect.TypeFor[level](),
		reflect.TypeFor[string](),
		input,
	)

	require.Equal(t, reflect.TypeFor[[]level](), linked.Type())
	assert.Equal(t, runtime.SortedMapKeys(input), linked.Interface())
}

func TestSortedMapKeysLink_ReturnsNilSliceForEmptyMap(t *testing.T) {
	t.Parallel()

	linked := runtime.SortedMapKeysLink(
		reflect.TypeFor[string](),
		reflect.TypeFor[int](),
		map[string]int{},
	)

	require.Equal(t, reflect.TypeFor[[]string](), linked.Type())
	assert.True(t, linked.IsNil())
}

func TestDecodeCollectionBlob_HandlesEmptyAndCorruptBlobs(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name    string
		blob    []byte
		wantErr bool
	}{
		{name: "an empty blob decodes to nothing", blob: nil, wantErr: false},
		{name: "a corrupt blob is rejected", blob: []byte("not a periwinkle buffer"), wantErr: true},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			items, err := runtime.DecodeCollectionBlob[facadeTestPage](t.Context(), testCase.blob)

			if testCase.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Empty(t, items)
		})
	}
}

func uniqueFacadeTestName(t *testing.T, base string) string {
	t.Helper()

	return base + "-" + rand.Text()
}

func TestRegisterHybridSnapshot_MakesTheCollectionVisible(t *testing.T) {
	t.Parallel()

	providerName := uniqueFacadeTestName(t, "facade-test-hybrid-provider")
	collectionName := uniqueFacadeTestName(t, "facade-test-hybrid-collection")

	assert.False(t, runtime.HasHybridCollection(providerName, collectionName))

	runtime.RegisterHybridSnapshot(t.Context(), providerName, collectionName, []byte("snapshot"), "etag-1", runtime.HybridConfig{})

	assert.True(t, runtime.HasHybridCollection(providerName, collectionName))
	assert.Equal(t, "etag-1", runtime.GetHybridETag(providerName, collectionName))
	blob, _ := runtime.GetHybridBlob(t.Context(), providerName, collectionName)
	assert.Equal(t, []byte("snapshot"), blob)
}

func TestTriggerHybridRevalidation_IgnoresUnregisteredCollections(t *testing.T) {
	t.Parallel()

	const providerName = "facade-test-unregistered-provider"
	const collectionName = "facade-test-unregistered-collection"

	runtime.TriggerHybridRevalidation(t.Context(), providerName, collectionName)

	assert.False(t, runtime.HasHybridCollection(providerName, collectionName))
	assert.Empty(t, runtime.GetHybridETag(providerName, collectionName))
}

type facadeTestRuntimeProvider struct {
	name      string
	fetchErr  error
	collected []string
}

func (p *facadeTestRuntimeProvider) Name() string { return p.name }

func (p *facadeTestRuntimeProvider) Fetch(_ context.Context, collectionName string, _ *runtime.FetchOptions, target any) error {
	p.collected = append(p.collected, collectionName)
	if p.fetchErr != nil {
		return p.fetchErr
	}
	pages, ok := target.(*[]facadeTestPage)
	if !ok {
		return errors.New("unexpected target type")
	}
	*pages = append(*pages, facadeTestPage{Title: collectionName})
	return nil
}

func TestFetchCollection_DelegatesToTheRegisteredProvider(t *testing.T) {
	t.Parallel()

	provider := &facadeTestRuntimeProvider{name: uniqueFacadeTestName(t, "facade-test-fetch-provider")}
	failing := &facadeTestRuntimeProvider{name: uniqueFacadeTestName(t, "facade-test-failing-provider"), fetchErr: errors.New("backend down")}
	require.NoError(t, runtime.RegisterRuntimeProvider(provider))
	require.NoError(t, runtime.RegisterRuntimeProvider(failing))

	testCases := []struct {
		name         string
		providerName string
		wantErr      string
		wantPages    []facadeTestPage
	}{
		{name: "a registered provider fills the target", providerName: provider.name, wantPages: []facadeTestPage{{Title: "blog"}}},
		{name: "a failing provider reports its error", providerName: failing.name, wantErr: "backend down"},
		{name: "an unknown provider is rejected", providerName: "facade-test-missing-provider", wantErr: "fetching collection 'blog'"},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			var pages []facadeTestPage

			err := runtime.FetchCollection(t.Context(), testCase.providerName, "blog", &runtime.FetchOptions{}, &pages)

			if testCase.wantErr != "" {
				require.Error(t, err)
				assert.Contains(t, err.Error(), testCase.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, testCase.wantPages, pages)
		})
	}
}

func TestRegisterRuntimeProvider_RejectsDuplicateNames(t *testing.T) {
	t.Parallel()

	provider := &facadeTestRuntimeProvider{name: uniqueFacadeTestName(t, "facade-test-duplicate-provider")}

	require.NoError(t, runtime.RegisterRuntimeProvider(provider))
	err := runtime.RegisterRuntimeProvider(provider)

	require.Error(t, err)
	assert.Contains(t, err.Error(), "already registered")
}

func TestStaticCollectionLookups_ReportUnknownCollections(t *testing.T) {
	t.Parallel()

	const collectionName = "facade-test-missing-static-collection"

	t.Run("GetStaticCollectionItem", func(t *testing.T) {
		t.Parallel()

		metadata, contentAST, excerptAST, err := runtime.GetStaticCollectionItem(t.Context(), collectionName, "/missing")

		require.Error(t, err)
		assert.Nil(t, metadata)
		assert.Nil(t, contentAST)
		assert.Nil(t, excerptAST)
	})

	t.Run("GetAllCollectionItems", func(t *testing.T) {
		t.Parallel()

		items, err := runtime.GetAllCollectionItems(t.Context(), collectionName)

		require.Error(t, err)
		assert.Nil(t, items)
	})

	t.Run("GetCollectionNavigation", func(t *testing.T) {
		t.Parallel()

		navigation, err := runtime.GetCollectionNavigation(t.Context(), collectionName, runtime.DefaultNavigationConfig())

		require.Error(t, err)
		assert.Nil(t, navigation)
	})
}

func TestRegisterSearchIndex_ValidatesTheMode(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name    string
		mode    string
		wantErr bool
	}{
		{name: "the fast mode is accepted", mode: "fast", wantErr: false},
		{name: "the smart mode is accepted", mode: "smart", wantErr: false},
		{name: "an unknown mode is rejected", mode: "slow", wantErr: true},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			collectionName := "facade-test-search-index-" + testCase.mode
			err := runtime.RegisterSearchIndex(collectionName, testCase.mode, []byte("index"))

			if testCase.wantErr {
				require.Error(t, err)
				assert.NotContains(t, runtime.ListSearchIndexes(), collectionName)
				return
			}
			require.NoError(t, err)
			assert.Contains(t, runtime.ListSearchIndexes()[collectionName], testCase.mode)
		})
	}
}

func TestAdvancedSearch_ReportsAMissingIndex(t *testing.T) {
	t.Parallel()

	results, err := runtime.AdvancedSearch[facadeTestPage](t.Context(), "facade-test-unindexed-collection", "query",
		runtime.WithMode(runtime.SearchModeFast),
		runtime.WithAdvancedSearchLimit(5),
	)

	require.Error(t, err)
	assert.Contains(t, err.Error(), "failed to get search index")
	assert.Nil(t, results)
}
