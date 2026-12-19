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

package collection_domain

import (
	"context"
	"errors"
	"go/ast"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/collection/collection_dto"
)

func TestGenerateStaticAnnotation(t *testing.T) {
	makeTargetType := func() ast.Expr { return &ast.Ident{Name: "Post"} }

	t.Run("Success", func(t *testing.T) {
		registry := newTestProviderRegistry()

		provider := &MockCollectionProvider{
			NameFunc: func() string { return "md" },
			TypeFunc: func() ProviderType { return ProviderTypeStatic },
			FetchStaticContentFunc: func(_ context.Context, _ string, _ collection_dto.ContentSource) ([]collection_dto.ContentItem, error) {
				return []collection_dto.ContentItem{
					{ID: "1", Slug: "a", URL: "/a", Metadata: map[string]any{"title": "A"}},
				}, nil
			},
		}
		_ = registry.Register(provider)
		service := mustCastToCollectionService(t, NewCollectionService(context.Background(), registry))

		opts := &collection_dto.FetchOptions{}
		annotation, err := service.generateStaticCollectionAnnotation(context.Background(), provider, "blog", makeTargetType(), opts)
		require.NoError(t, err)
		assert.True(t, annotation.IsStatic, "expected IsStatic=true")
		assert.True(t, annotation.IsCollectionCall, "expected IsCollectionCall=true")
		assert.NotNil(t, annotation.StaticCollectionLiteral)
	})

	t.Run("FetchError", func(t *testing.T) {
		registry := newTestProviderRegistry()

		provider := &MockCollectionProvider{
			NameFunc: func() string { return "md" },
			TypeFunc: func() ProviderType { return ProviderTypeStatic },
			FetchStaticContentFunc: func(_ context.Context, _ string, _ collection_dto.ContentSource) ([]collection_dto.ContentItem, error) {
				return nil, errors.New("fetch failed")
			},
		}
		_ = registry.Register(provider)
		service := mustCastToCollectionService(t, NewCollectionService(context.Background(), registry))

		opts := &collection_dto.FetchOptions{}
		_, err := service.generateStaticCollectionAnnotation(context.Background(), provider, "blog", makeTargetType(), opts)
		assert.Error(t, err, "expected error for fetch failure")
	})

	t.Run("CacheHit", func(t *testing.T) {
		registry := newTestProviderRegistry()

		callCount := 0
		provider := &MockCollectionProvider{
			NameFunc: func() string { return "md" },
			TypeFunc: func() ProviderType { return ProviderTypeStatic },
			FetchStaticContentFunc: func(_ context.Context, _ string, _ collection_dto.ContentSource) ([]collection_dto.ContentItem, error) {
				callCount++
				return []collection_dto.ContentItem{
					{ID: "1", Slug: "a", URL: "/a", Metadata: map[string]any{"title": "A"}},
				}, nil
			},
		}
		_ = registry.Register(provider)
		service := mustCastToCollectionService(t, NewCollectionService(context.Background(), registry))

		opts := &collection_dto.FetchOptions{}
		_, err := service.generateStaticCollectionAnnotation(context.Background(), provider, "blog", makeTargetType(), opts)
		require.NoError(t, err, "first call")

		_, err = service.generateStaticCollectionAnnotation(context.Background(), provider, "blog", makeTargetType(), opts)
		require.NoError(t, err, "second call")

		assert.Equal(t, 1, callCount, "expected fetch called once (cached)")
	})

	t.Run("EmptyCollection", func(t *testing.T) {
		registry := newTestProviderRegistry()

		provider := &MockCollectionProvider{
			NameFunc: func() string { return "md" },
			TypeFunc: func() ProviderType { return ProviderTypeStatic },
			FetchStaticContentFunc: func(_ context.Context, _ string, _ collection_dto.ContentSource) ([]collection_dto.ContentItem, error) {
				return nil, nil
			},
		}
		_ = registry.Register(provider)
		service := mustCastToCollectionService(t, NewCollectionService(context.Background(), registry))

		opts := &collection_dto.FetchOptions{}
		annotation, err := service.generateStaticCollectionAnnotation(context.Background(), provider, "blog", makeTargetType(), opts)
		require.NoError(t, err)
		assert.True(t, annotation.IsStatic, "expected IsStatic=true for empty collection")
	})

	t.Run("WithQueryFiltering", func(t *testing.T) {
		registry := newTestProviderRegistry()

		provider := &MockCollectionProvider{
			NameFunc: func() string { return "md" },
			TypeFunc: func() ProviderType { return ProviderTypeStatic },
			FetchStaticContentFunc: func(_ context.Context, _ string, _ collection_dto.ContentSource) ([]collection_dto.ContentItem, error) {
				return []collection_dto.ContentItem{
					{ID: "1", Locale: "en", Slug: "a", URL: "/a", Metadata: map[string]any{"title": "A"}},
					{ID: "2", Locale: "fr", Slug: "b", URL: "/b", Metadata: map[string]any{"title": "B"}},
				}, nil
			},
		}
		_ = registry.Register(provider)
		service := mustCastToCollectionService(t, NewCollectionService(context.Background(), registry))

		opts := &collection_dto.FetchOptions{Locale: "en", Filters: map[string]any{}}
		annotation, err := service.generateStaticCollectionAnnotation(context.Background(), provider, "blog", makeTargetType(), opts)
		require.NoError(t, err)
		assert.Len(t, annotation.StaticCollectionData, 1, "expected 1 filtered item")
	})
}

func TestFetchOrCacheStaticContent(t *testing.T) {
	t.Run("FirstFetch", func(t *testing.T) {
		registry := newTestProviderRegistry()

		provider := &MockCollectionProvider{
			NameFunc: func() string { return "md" },
			FetchStaticContentFunc: func(_ context.Context, _ string, _ collection_dto.ContentSource) ([]collection_dto.ContentItem, error) {
				return []collection_dto.ContentItem{{ID: "1"}}, nil
			},
		}
		_ = registry.Register(provider)
		service := mustCastToCollectionService(t, NewCollectionService(context.Background(), registry))

		items, err := service.fetchOrCacheStaticContent(context.Background(), provider, "blog", collection_dto.ContentSource{})
		require.NoError(t, err)
		assert.Len(t, items, 1)
	})

	t.Run("CachedRetrieval", func(t *testing.T) {
		registry := newTestProviderRegistry()

		callCount := 0
		provider := &MockCollectionProvider{
			NameFunc: func() string { return "md" },
			FetchStaticContentFunc: func(_ context.Context, _ string, _ collection_dto.ContentSource) ([]collection_dto.ContentItem, error) {
				callCount++
				return []collection_dto.ContentItem{{ID: "1"}}, nil
			},
		}
		_ = registry.Register(provider)
		service := mustCastToCollectionService(t, NewCollectionService(context.Background(), registry))

		_, _ = service.fetchOrCacheStaticContent(context.Background(), provider, "blog", collection_dto.ContentSource{})
		_, _ = service.fetchOrCacheStaticContent(context.Background(), provider, "blog", collection_dto.ContentSource{})

		assert.Equal(t, 1, callCount, "expected 1 fetch call")
	})

	t.Run("FetchError", func(t *testing.T) {
		registry := newTestProviderRegistry()

		provider := &MockCollectionProvider{
			NameFunc: func() string { return "md" },
			FetchStaticContentFunc: func(_ context.Context, _ string, _ collection_dto.ContentSource) ([]collection_dto.ContentItem, error) {
				return nil, errors.New("broken")
			},
		}
		_ = registry.Register(provider)
		service := mustCastToCollectionService(t, NewCollectionService(context.Background(), registry))

		_, err := service.fetchOrCacheStaticContent(context.Background(), provider, "blog", collection_dto.ContentSource{})
		assert.Error(t, err)
	})
}

func TestGenerateDynamicAnnotation(t *testing.T) {
	makeTargetType := func() ast.Expr { return &ast.Ident{Name: "Post"} }

	t.Run("Success", func(t *testing.T) {
		registry := newTestProviderRegistry()

		provider := &MockCollectionProvider{
			NameFunc: func() string { return "api" },
			TypeFunc: func() ProviderType { return ProviderTypeDynamic },
			GenerateRuntimeFetcherFunc: func(_ context.Context, _ string, _ ast.Expr, _ collection_dto.FetchOptions) (*collection_dto.RuntimeFetcherCode, error) {
				return &collection_dto.RuntimeFetcherCode{
					FetcherFunc: &ast.FuncDecl{Name: ast.NewIdent("GetPosts")},
				}, nil
			},
		}
		_ = registry.Register(provider)
		service := mustCastToCollectionService(t, NewCollectionService(context.Background(), registry))

		opts := &collection_dto.FetchOptions{}
		annotation, err := service.generateDynamicAnnotation(context.Background(), provider, "blog", makeTargetType(), opts)
		require.NoError(t, err)
		assert.False(t, annotation.IsStatic, "expected IsStatic=false")
		assert.True(t, annotation.IsCollectionCall, "expected IsCollectionCall=true")
		assert.NotNil(t, annotation.DynamicCollectionInfo)
	})

	t.Run("FetcherError", func(t *testing.T) {
		registry := newTestProviderRegistry()

		provider := &MockCollectionProvider{
			NameFunc: func() string { return "api" },
			TypeFunc: func() ProviderType { return ProviderTypeDynamic },
			GenerateRuntimeFetcherFunc: func(_ context.Context, _ string, _ ast.Expr, _ collection_dto.FetchOptions) (*collection_dto.RuntimeFetcherCode, error) {
				return nil, errors.New("generator broke")
			},
		}
		_ = registry.Register(provider)
		service := mustCastToCollectionService(t, NewCollectionService(context.Background(), registry))

		opts := &collection_dto.FetchOptions{}
		_, err := service.generateDynamicAnnotation(context.Background(), provider, "blog", makeTargetType(), opts)
		assert.Error(t, err, "expected error from fetcher generation failure")
	})
}

func TestBuildStaticAnnotation(t *testing.T) {
	service := newTestCollectionService(t)
	targetType := &ast.Ident{Name: "Post"}
	sliceLit := &ast.CompositeLit{}
	items := []collection_dto.ContentItem{{ID: "1"}, {ID: "2"}}

	annotation := service.buildStaticAnnotation(targetType, sliceLit, items)

	assert.True(t, annotation.IsStatic, "expected IsStatic=true")
	assert.True(t, annotation.IsCollectionCall, "expected IsCollectionCall=true")
	assert.False(t, annotation.IsHybridCollection, "expected IsHybridCollection=false")
	assert.Same(t, sliceLit, annotation.StaticCollectionLiteral, "expected StaticCollectionLiteral to match")
	assert.Len(t, annotation.StaticCollectionData, 2)
	assert.NotNil(t, annotation.ResolvedType)
}

func TestBuildDynamicAnnotation(t *testing.T) {
	service := newTestCollectionService(t)
	targetType := &ast.Ident{Name: "Post"}
	dynamicInfo := &collection_dto.DynamicCollectionInfo{
		ProviderName:   "api",
		CollectionName: "blog",
	}

	annotation := service.buildDynamicAnnotation(targetType, dynamicInfo)

	assert.False(t, annotation.IsStatic, "expected IsStatic=false")
	assert.True(t, annotation.IsCollectionCall, "expected IsCollectionCall=true")
	assert.Same(t, dynamicInfo, annotation.DynamicCollectionInfo, "expected DynamicCollectionInfo to match")
	assert.Nil(t, annotation.StaticCollectionLiteral, "expected nil StaticCollectionLiteral for dynamic")
}

func TestCollectionAnnotationConstructors(t *testing.T) {
	resolvedType := &ast_domain.ResolvedTypeInfo{}
	dynamicInfo := &collection_dto.DynamicCollectionInfo{}
	sliceLiteral := &ast.CompositeLit{}
	staticData := []any{"item"}

	testCases := []struct {
		annotation          *ast_domain.GoGeneratorAnnotation
		expectedDynamicInfo any
		expectedLiteral     ast.Expr
		name                string
		expectedData        []any
		expectStatic        bool
		expectHybrid        bool
	}{
		{
			name:            "static collection",
			annotation:      newStaticCollectionAnnotation(resolvedType, sliceLiteral, staticData),
			expectedLiteral: sliceLiteral,
			expectedData:    staticData,
			expectStatic:    true,
			expectHybrid:    false,
		},
		{
			name:                "dynamic collection",
			annotation:          newDynamicCollectionAnnotation(resolvedType, dynamicInfo),
			expectedDynamicInfo: dynamicInfo,
			expectStatic:        false,
			expectHybrid:        false,
		},
		{
			name:                "hybrid collection",
			annotation:          newHybridCollectionAnnotation(resolvedType, dynamicInfo, sliceLiteral, staticData),
			expectedDynamicInfo: dynamicInfo,
			expectedLiteral:     sliceLiteral,
			expectedData:        staticData,
			expectStatic:        true,
			expectHybrid:        true,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Same(t, resolvedType, tc.annotation.ResolvedType)
			assert.True(t, tc.annotation.IsCollectionCall)
			assert.Equal(t, tc.expectStatic, tc.annotation.IsStatic)
			assert.Equal(t, tc.expectStatic, tc.annotation.IsStructurallyStatic)
			assert.Equal(t, tc.expectHybrid, tc.annotation.IsHybridCollection)
			assert.Equal(t, tc.expectedDynamicInfo, tc.annotation.DynamicCollectionInfo)
			assert.Equal(t, tc.expectedLiteral, tc.annotation.StaticCollectionLiteral)
			assert.Equal(t, tc.expectedData, tc.annotation.StaticCollectionData)
		})
	}
}

func TestBuildDynamicCollectionInfo(t *testing.T) {
	targetType := &ast.Ident{Name: "Post"}
	fetcherCode := &collection_dto.RuntimeFetcherCode{
		FetcherFunc: &ast.FuncDecl{Name: ast.NewIdent("Fetch")},
	}

	info := buildDynamicCollectionInfo(fetcherCode, targetType, "api", "blog")

	assert.Equal(t, "api", info.ProviderName)
	assert.Equal(t, "blog", info.CollectionName)
	assert.False(t, info.HybridMode, "expected HybridMode=false for dynamic")
	assert.Same(t, fetcherCode, info.FetcherCode, "expected FetcherCode to match")
	assert.Same(t, targetType, info.TargetType, "expected TargetType to match")
}

func TestCreateSliceTypeInfo(t *testing.T) {
	service := newTestCollectionService(t)
	targetType := &ast.Ident{Name: "Post"}

	resolvedType := service.createSliceTypeInfo(targetType)

	require.NotNil(t, resolvedType, "expected non-nil ResolvedTypeInfo")
	arrayType, ok := resolvedType.TypeExpression.(*ast.ArrayType)
	require.True(t, ok, "expected ArrayType expression")
	assert.Same(t, targetType, arrayType.Elt, "expected element type to match target type")
}

func TestConvertItemsToAny(t *testing.T) {
	t.Run("Empty", func(t *testing.T) {
		result := convertItemsToAny(nil)
		assert.Empty(t, result)
	})

	t.Run("Multiple", func(t *testing.T) {
		items := []collection_dto.ContentItem{{ID: "1"}, {ID: "2"}}
		result := convertItemsToAny(items)
		require.Len(t, result, 2)
		first, ok := result[0].(collection_dto.ContentItem)
		require.True(t, ok, "expected ContentItem type")
		assert.Equal(t, "1", first.ID)
	})
}

func TestLogStaticAnnotationDiagnostics(t *testing.T) {
	service := newTestCollectionService(t)
	targetType := &ast.Ident{Name: "Post"}

	t.Run("WithLiteral", func(t *testing.T) {
		annotation := service.buildStaticAnnotation(targetType, &ast.CompositeLit{}, nil)
		service.logStaticAnnotationDiagnostics(context.Background(), annotation, nil)
	})

	t.Run("WithoutLiteral", func(t *testing.T) {
		annotation := service.buildStaticAnnotation(targetType, nil, nil)
		annotation.StaticCollectionLiteral = nil
		service.logStaticAnnotationDiagnostics(context.Background(), annotation, nil)
	})
}

func TestLogDynamicAnnotationDiagnostics(t *testing.T) {
	service := newTestCollectionService(t)
	targetType := &ast.Ident{Name: "Post"}

	fetcherCode := &collection_dto.RuntimeFetcherCode{
		FetcherFunc: &ast.FuncDecl{Name: ast.NewIdent("Fetch")},
	}
	dynamicInfo := buildDynamicCollectionInfo(fetcherCode, targetType, "api", "blog")
	annotation := service.buildDynamicAnnotation(targetType, dynamicInfo)

	service.logDynamicAnnotationDiagnostics(context.Background(), annotation, dynamicInfo, "api", "blog", fetcherCode)
}
