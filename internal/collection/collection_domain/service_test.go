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
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/collection/collection_dto"
	"piko.sh/piko/internal/resolver/resolver_domain"
	"piko.sh/piko/wdk/clock"
	"piko.sh/safedisk"
)

func mustCastToCollectionService(t *testing.T, service CollectionService) *collectionService {
	t.Helper()
	cs, ok := service.(*collectionService)
	require.True(t, ok, "expected *collectionService")
	return cs
}

func newTestProviderRegistry() *MockProviderRegistry {
	providers := make(map[string]CollectionProvider)
	return &MockProviderRegistry{
		RegisterFunc: func(provider CollectionProvider) error {
			providers[provider.Name()] = provider
			return nil
		},
		GetFunc: func(name string) (CollectionProvider, bool) {
			p, ok := providers[name]
			return p, ok
		},
		ListFunc: func() []string {
			names := make([]string, 0, len(providers))
			for name := range providers {
				names = append(names, name)
			}
			return names
		},
		HasFunc: func(name string) bool {
			_, ok := providers[name]
			return ok
		},
	}
}

func newTestHybridRegistry() *MockHybridRegistry {
	type entry struct {
		etag   string
		blob   []byte
		config collection_dto.HybridConfig
	}
	registered := make(map[string]entry)
	return &MockHybridRegistry{
		RegisterFunc: func(_ context.Context, providerName, collectionName string, blob []byte, etag string, config collection_dto.HybridConfig) {
			key := providerName + ":" + collectionName
			registered[key] = entry{blob: blob, etag: etag, config: config}
		},
		GetBlobFunc: func(_ context.Context, providerName, collectionName string) ([]byte, bool) {
			key := providerName + ":" + collectionName
			if e, ok := registered[key]; ok {
				return e.blob, false
			}
			return nil, false
		},
		GetETagFunc: func(providerName, collectionName string) string {
			key := providerName + ":" + collectionName
			if e, ok := registered[key]; ok {
				return e.etag
			}
			return ""
		},
		HasFunc: func(providerName, collectionName string) bool {
			key := providerName + ":" + collectionName
			_, ok := registered[key]
			return ok
		},
		ListFunc: func() []string {
			keys := make([]string, 0, len(registered))
			for key := range registered {
				keys = append(keys, key)
			}
			return keys
		},
		TriggerRevalidationFunc: func(_ context.Context, _, _ string) {},
	}
}

type mockResolverPort struct {
	FindModuleBoundaryFunc func(ctx context.Context, importPath string) (string, string, error)
	GetModuleDirFunc       func(ctx context.Context, modulePath string) (string, error)
}

var (
	_ resolver_domain.ResolverPort = (*mockResolverPort)(nil)
)

func (*mockResolverPort) DetectLocalModule(_ context.Context) error { return nil }
func (*mockResolverPort) GetModuleName() string                     { return "" }
func (*mockResolverPort) GetBaseDir() string                        { return "" }
func (*mockResolverPort) ResolvePKPath(_ context.Context, _, _ string) (string, error) {
	return "", nil
}
func (*mockResolverPort) ResolveCSSPath(_ context.Context, _, _ string) (string, error) {
	return "", nil
}
func (*mockResolverPort) ResolveAssetPath(_ context.Context, _, _ string) (string, error) {
	return "", nil
}
func (*mockResolverPort) ConvertEntryPointPathToManifestKey(_ string) string { return "" }

func (m *mockResolverPort) GetModuleDir(ctx context.Context, modulePath string) (string, error) {
	if m.GetModuleDirFunc != nil {
		return m.GetModuleDirFunc(ctx, modulePath)
	}
	return "", nil
}

func (m *mockResolverPort) FindModuleBoundary(ctx context.Context, importPath string) (string, string, error) {
	if m.FindModuleBoundaryFunc != nil {
		return m.FindModuleBoundaryFunc(ctx, importPath)
	}
	return "", "", nil
}

func TestNewCollectionService(t *testing.T) {
	registry := newTestProviderRegistry()

	service := NewCollectionService(context.Background(), registry)
	require.NotNil(t, service, "NewCollectionService() returned nil")
}

func TestNewCollectionService_withHybridRegistry(t *testing.T) {
	registry := newTestProviderRegistry()
	hybridRegistry := newTestHybridRegistry()

	service := NewCollectionService(context.Background(), registry, withHybridRegistry(hybridRegistry))
	require.NotNil(t, service, "NewCollectionService() returned nil")

	s := mustCastToCollectionService(t, service)
	assert.Same(t, hybridRegistry, s.hybridRegistry, "withHybridRegistry did not inject the mock registry")
}

func TestNewCollectionService_withEncoder(t *testing.T) {
	registry := newTestProviderRegistry()
	encoder := &MockEncoder{}

	service := NewCollectionService(context.Background(), registry, withEncoder(encoder))
	require.NotNil(t, service, "NewCollectionService() returned nil")

	s := mustCastToCollectionService(t, service)
	assert.Same(t, encoder, s.encoder, "withEncoder did not inject the mock encoder")
}

func TestNewCollectionService_withServiceClock(t *testing.T) {
	registry := newTestProviderRegistry()

	baseTime := time.Date(2025, 1, 15, 10, 0, 0, 0, time.UTC)
	mockClock := clock.NewMockClock(baseTime)

	service := NewCollectionService(context.Background(), registry, withServiceClock(mockClock))
	require.NotNil(t, service, "NewCollectionService() returned nil")

	s := mustCastToCollectionService(t, service)

	assert.Equal(t, baseTime, s.clock.Now())
}

func TestNewCollectionService_WithDefaultSandbox(t *testing.T) {
	registry := newTestProviderRegistry()
	sandbox := safedisk.NewMockSandbox("/project", safedisk.ModeReadOnly)
	defer func() { _ = sandbox.Close() }()

	service := NewCollectionService(context.Background(), registry, WithDefaultSandbox(sandbox))
	s := mustCastToCollectionService(t, service)
	assert.Same(t, sandbox, s.defaultSandbox, "WithDefaultSandbox did not inject the mock sandbox")
}

func TestNewCollectionService_WithResolver(t *testing.T) {
	registry := newTestProviderRegistry()
	resolver := &mockResolverPort{}

	service := NewCollectionService(context.Background(), registry, WithResolver(resolver))
	s := mustCastToCollectionService(t, service)
	assert.Same(t, resolver, s.resolver, "WithResolver did not inject the mock resolver")
}

func TestDefaultContentSource(t *testing.T) {
	registry := newTestProviderRegistry()
	sandbox := safedisk.NewMockSandbox("/project", safedisk.ModeReadOnly)
	defer func() { _ = sandbox.Close() }()

	service := NewCollectionService(context.Background(), registry, WithDefaultSandbox(sandbox))
	s := mustCastToCollectionService(t, service)

	source := s.defaultContentSource()
	assert.False(t, source.IsExternal, "expected IsExternal=false")
	assert.Same(t, sandbox, source.Sandbox, "expected defaultSandbox to be returned")
}

func TestServiceClose_NoSandboxes(t *testing.T) {
	registry := newTestProviderRegistry()
	service := NewCollectionService(context.Background(), registry)

	err := service.Close()
	require.NoError(t, err)
}

func TestServiceClose_ClosesAllSandboxes(t *testing.T) {
	registry := newTestProviderRegistry()
	service := NewCollectionService(context.Background(), registry)
	s := mustCastToCollectionService(t, service)

	sb1 := safedisk.NewMockSandbox("/mod1", safedisk.ModeReadOnly)
	sb2 := safedisk.NewMockSandbox("/mod2", safedisk.ModeReadOnly)

	s.trackExternalSandbox(sb1)
	s.trackExternalSandbox(sb2)

	err := service.Close()
	require.NoError(t, err)

	assert.Equal(t, 1, sb1.CallCounts["Close"], "expected sb1.Close called once")
	assert.Equal(t, 1, sb2.CallCounts["Close"], "expected sb2.Close called once")

	assert.Empty(t, s.externalSandboxes, "expected externalSandboxes to be empty after Close")
}

func TestServiceClose_ReturnsFirstError(t *testing.T) {
	registry := newTestProviderRegistry()
	service := NewCollectionService(context.Background(), registry)
	s := mustCastToCollectionService(t, service)

	sb1 := safedisk.NewMockSandbox("/mod1", safedisk.ModeReadOnly)
	sb1.CloseErr = errors.New("close failed")
	sb2 := safedisk.NewMockSandbox("/mod2", safedisk.ModeReadOnly)

	s.trackExternalSandbox(sb1)
	s.trackExternalSandbox(sb2)

	err := service.Close()
	require.Error(t, err, "expected error from Close")
	assert.EqualError(t, err, "close failed")

	assert.Equal(t, 1, sb2.CallCounts["Close"], "expected sb2.Close called even after sb1 error")
}

func TestTrackExternalSandbox_Concurrent(t *testing.T) {
	registry := newTestProviderRegistry()
	service := NewCollectionService(context.Background(), registry)
	s := mustCastToCollectionService(t, service)

	const goroutines = 20
	var wg sync.WaitGroup

	for range goroutines {
		wg.Go(func() {
			sb := safedisk.NewMockSandbox("/mod", safedisk.ModeReadOnly)
			s.trackExternalSandbox(sb)
		})
	}
	wg.Wait()

	assert.Len(t, s.externalSandboxes, goroutines)
}

func TestProcessCollectionDirective_ProviderNotFound(t *testing.T) {
	registry := newTestProviderRegistry()
	service := NewCollectionService(context.Background(), registry)

	directive := &collection_dto.CollectionDirectiveInfo{
		ProviderName:   "nonexistent",
		CollectionName: "blog",
		LayoutPath:     "/pages/blog/{slug}.pk",
	}

	_, err := service.ProcessCollectionDirective(context.Background(), directive)
	require.ErrorIs(t, err, collection_dto.ErrProviderNotFound)
}

func TestProcessCollectionDirective_StaticProvider(t *testing.T) {
	registry := newTestProviderRegistry()

	provider := &MockCollectionProvider{
		NameFunc: func() string { return "static-test" },
		TypeFunc: func() ProviderType { return ProviderTypeStatic },
		FetchStaticContentFunc: func(_ context.Context, _ string, _ collection_dto.ContentSource) ([]collection_dto.ContentItem, error) {
			return []collection_dto.ContentItem{
				{
					ID:       "post-1",
					URL:      "/blog/post-1",
					Slug:     "post-1",
					Metadata: map[string]any{"title": "Post 1"},
				},
				{
					ID:       "post-2",
					URL:      "/blog/post-2",
					Slug:     "post-2",
					Metadata: map[string]any{"title": "Post 2"},
				},
			}, nil
		},
	}
	_ = registry.Register(provider)

	service := NewCollectionService(context.Background(), registry)

	directive := &collection_dto.CollectionDirectiveInfo{
		ProviderName:   "static-test",
		CollectionName: "blog",
		LayoutPath:     "/pages/blog/{slug}.pk",
	}

	entryPoints, err := service.ProcessCollectionDirective(context.Background(), directive)
	require.NoError(t, err, "ProcessCollectionDirective() failed")

	require.Len(t, entryPoints, 2)

	for _, ep := range entryPoints {
		assert.True(t, ep.IsVirtual, "Expected IsVirtual to be true")
		assert.False(t, ep.IsDynamic, "Expected IsDynamic to be false for static provider")
		assert.Equal(t, "/pages/blog/{slug}.pk", ep.Path)
	}
}

func TestProcessCollectionDirective_DynamicProvider(t *testing.T) {
	registry := newTestProviderRegistry()

	provider := &MockCollectionProvider{
		NameFunc: func() string { return "dynamic-test" },
		TypeFunc: func() ProviderType { return ProviderTypeDynamic },
	}
	_ = registry.Register(provider)

	service := NewCollectionService(context.Background(), registry)

	directive := &collection_dto.CollectionDirectiveInfo{
		ProviderName:   "dynamic-test",
		CollectionName: "products",
		LayoutPath:     "/pages/products/{id}.pk",
		RoutePath:      "/products/{id}",
	}

	entryPoints, err := service.ProcessCollectionDirective(context.Background(), directive)
	require.NoError(t, err, "ProcessCollectionDirective() failed")

	require.Len(t, entryPoints, 1, "Expected 1 entry point for dynamic provider")

	ep := entryPoints[0]
	assert.True(t, ep.IsDynamic, "Expected IsDynamic to be true for dynamic provider")
	assert.Equal(t, "/products/{id}", ep.RoutePatternOverride)
}

func TestProcessCollectionDirective_HybridProvider(t *testing.T) {
	ResetHybridRegistry()

	registry := newTestProviderRegistry()
	hybridRegistry := newTestHybridRegistry()
	encoder := &MockEncoder{
		EncodeCollectionFunc: func(_ []collection_dto.ContentItem) ([]byte, error) {
			return []byte("encoded"), nil
		},
	}

	provider := &MockCollectionProvider{
		NameFunc: func() string { return "hybrid-test" },
		TypeFunc: func() ProviderType { return ProviderTypeHybrid },
		FetchStaticContentFunc: func(_ context.Context, _ string, _ collection_dto.ContentSource) ([]collection_dto.ContentItem, error) {
			return []collection_dto.ContentItem{
				{
					ID:       "item-1",
					URL:      "/hybrid/item-1",
					Slug:     "item-1",
					Metadata: map[string]any{"title": "Hybrid Item 1"},
				},
			}, nil
		},
		ComputeETagFunc: func(_ context.Context, _ string, _ collection_dto.ContentSource) (string, error) {
			return "etag-123", nil
		},
	}
	_ = registry.Register(provider)

	service := NewCollectionService(context.Background(), registry, withHybridRegistry(hybridRegistry), withEncoder(encoder))

	directive := &collection_dto.CollectionDirectiveInfo{
		ProviderName:   "hybrid-test",
		CollectionName: "content",
		LayoutPath:     "/pages/content/{slug}.pk",
	}

	entryPoints, err := service.ProcessCollectionDirective(context.Background(), directive)
	require.NoError(t, err, "ProcessCollectionDirective() failed")

	require.Len(t, entryPoints, 1)

	ep := entryPoints[0]
	assert.True(t, ep.IsHybrid, "Expected IsHybrid to be true for hybrid provider")

	assert.True(t, hybridRegistry.Has("hybrid-test", "content"), "Expected hybrid snapshot to be registered")
}

func TestProcessCollectionDirective_StaticFetchError(t *testing.T) {
	registry := newTestProviderRegistry()

	expectedErr := errors.New("fetch failed")
	provider := &MockCollectionProvider{
		NameFunc: func() string { return "error-test" },
		TypeFunc: func() ProviderType { return ProviderTypeStatic },
		FetchStaticContentFunc: func(_ context.Context, _ string, _ collection_dto.ContentSource) ([]collection_dto.ContentItem, error) {
			return nil, expectedErr
		},
	}
	_ = registry.Register(provider)

	service := NewCollectionService(context.Background(), registry)

	directive := &collection_dto.CollectionDirectiveInfo{
		ProviderName:   "error-test",
		CollectionName: "blog",
		LayoutPath:     "/pages/blog/{slug}.pk",
	}

	_, err := service.ProcessCollectionDirective(context.Background(), directive)
	assert.Error(t, err, "Expected error from fetch failure")
}

func TestProcessCollectionDirective_UnknownProviderType(t *testing.T) {
	registry := newTestProviderRegistry()

	provider := &MockCollectionProvider{
		NameFunc: func() string { return "unknown-type" },
		TypeFunc: func() ProviderType { return ProviderType("invalid") },
	}
	_ = registry.Register(provider)

	service := NewCollectionService(context.Background(), registry)

	directive := &collection_dto.CollectionDirectiveInfo{
		ProviderName:   "unknown-type",
		CollectionName: "test",
		LayoutPath:     "/pages/test.pk",
	}

	_, err := service.ProcessCollectionDirective(context.Background(), directive)
	assert.Error(t, err, "Expected error for unknown provider type")
}

func TestValidateConfiguration_NotImplemented(t *testing.T) {
	registry := newTestProviderRegistry()
	service := NewCollectionService(context.Background(), registry)

	err := service.ValidateConfiguration(context.Background(), nil)
	assert.NoError(t, err, "ValidateConfiguration() returned unexpected error")
}

func TestGetCacheKey(t *testing.T) {
	registry := newTestProviderRegistry()
	service := mustCastToCollectionService(t, NewCollectionService(context.Background(), registry))

	key := service.getCacheKey("provider", "collection")
	assert.Equal(t, "provider:collection", key)
}

func TestCacheOperations(t *testing.T) {
	registry := newTestProviderRegistry()
	service := mustCastToCollectionService(t, NewCollectionService(context.Background(), registry))

	_, found := service.getCachedContent("provider", "collection")
	assert.False(t, found, "Expected no cached content initially")

	items := []collection_dto.ContentItem{
		{ID: "item-1"},
	}
	service.setCachedContent("provider", "collection", items)

	cached, found := service.getCachedContent("provider", "collection")
	assert.True(t, found, "Expected to find cached content")

	assert.Len(t, cached, 1)
}

func TestParseGetCollectionOptions_Nil(t *testing.T) {
	registry := newTestProviderRegistry()
	service := mustCastToCollectionService(t, NewCollectionService(context.Background(), registry))

	options, err := service.parseGetCollectionOptions(nil)
	require.NoError(t, err, "parseGetCollectionOptions(nil) failed")

	assert.Empty(t, options.ProviderName)
}

func TestParseGetCollectionOptions_ValidOptions(t *testing.T) {
	registry := newTestProviderRegistry()
	service := mustCastToCollectionService(t, NewCollectionService(context.Background(), registry))

	input := collection_dto.FetchOptions{
		ProviderName: "test-provider",
		Locale:       "en-GB",
	}

	options, err := service.parseGetCollectionOptions(input)
	require.NoError(t, err, "parseGetCollectionOptions() failed")

	assert.Equal(t, "test-provider", options.ProviderName)
}

func TestParseGetCollectionOptions_InvalidType(t *testing.T) {
	registry := newTestProviderRegistry()
	service := mustCastToCollectionService(t, NewCollectionService(context.Background(), registry))

	_, err := service.parseGetCollectionOptions("not a FetchOptions")
	assert.Error(t, err, "Expected error for invalid type")
}

func TestResolveProviderName_WithExplicitName(t *testing.T) {
	registry := newTestProviderRegistry()
	service := mustCastToCollectionService(t, NewCollectionService(context.Background(), registry))

	options := &collection_dto.FetchOptions{ProviderName: "explicit"}
	name := service.resolveProviderName(context.Background(), options)

	assert.Equal(t, "explicit", name)
}

func TestResolveProviderName_Default(t *testing.T) {
	registry := newTestProviderRegistry()
	service := mustCastToCollectionService(t, NewCollectionService(context.Background(), registry))

	options := &collection_dto.FetchOptions{}
	name := service.resolveProviderName(context.Background(), options)

	assert.Equal(t, "markdown", name, "Expected default provider name")
}

func TestLookupProvider_NotFound(t *testing.T) {
	registry := newTestProviderRegistry()
	service := mustCastToCollectionService(t, NewCollectionService(context.Background(), registry))

	_, err := service.lookupProvider("nonexistent")
	require.ErrorIs(t, err, collection_dto.ErrProviderNotFound)
}

func TestLookupProvider_Found(t *testing.T) {
	registry := newTestProviderRegistry()

	provider := &MockCollectionProvider{
		NameFunc: func() string { return "found" },
	}
	_ = registry.Register(provider)

	service := mustCastToCollectionService(t, NewCollectionService(context.Background(), registry))

	found, err := service.lookupProvider("found")
	require.NoError(t, err, "lookupProvider() failed")

	assert.Equal(t, "found", found.Name())
}

func TestConvertItemMetadata(t *testing.T) {
	item := &collection_dto.ContentItem{
		ID:             "item-123",
		Slug:           "test-slug",
		Locale:         "en-GB",
		TranslationKey: "key-123",
		URL:            "/test/url",
		ReadingTime:    5,
		CreatedAt:      "2024-01-01T00:00:00Z",
		UpdatedAt:      "2024-01-02T00:00:00Z",
		PublishedAt:    "2024-01-03T00:00:00Z",
		Metadata: map[string]any{
			"title":  "Test Title",
			"tags":   []string{"go", "test"},
			"custom": 123,
		},
	}

	metadata := convertItemMetadata(item)

	assert.Equal(t, "item-123", metadata["ID"])
	assert.Equal(t, "test-slug", metadata["Slug"])
	assert.Equal(t, "en-GB", metadata["Locale"])
	assert.Equal(t, "key-123", metadata["TranslationKey"])
	assert.Equal(t, "/test/url", metadata["URL"])
	assert.Equal(t, 5, metadata["ReadingTime"])

	assert.Equal(t, "Test Title", metadata["title"])
	assert.Equal(t, 123, metadata["custom"])
}

func TestBuildHybridConfigFromDirective_Default(t *testing.T) {
	directive := &collection_dto.CollectionDirectiveInfo{}

	config := buildHybridConfigFromDirective(directive)

	defaultConfig := collection_dto.DefaultHybridConfig()
	assert.Equal(t, defaultConfig.RevalidationTTL, config.RevalidationTTL, "Expected default TTL")
}

func TestBuildHybridConfigFromDirective_WithTTL(t *testing.T) {
	directive := &collection_dto.CollectionDirectiveInfo{
		CacheConfig: &collection_dto.CacheConfig{
			TTL: 60,
		},
	}

	config := buildHybridConfigFromDirective(directive)

	assert.Equal(t, 60*time.Second, config.RevalidationTTL)
}

func TestBuildHybridConfigFromDirective_NoCache(t *testing.T) {
	directive := &collection_dto.CollectionDirectiveInfo{
		CacheConfig: &collection_dto.CacheConfig{
			Strategy: "no-cache",
		},
	}

	config := buildHybridConfigFromDirective(directive)

	assert.Equal(t, time.Duration(0), config.RevalidationTTL, "Expected TTL 0 for no-cache")
}

func TestProcessGetCollectionCall(t *testing.T) {
	makeTargetType := func() ast.Expr {
		return &ast.Ident{Name: "BlogPost"}
	}

	t.Run("StaticProvider", func(t *testing.T) {
		registry := newTestProviderRegistry()

		provider := &MockCollectionProvider{
			NameFunc: func() string { return "markdown" },
			TypeFunc: func() ProviderType { return ProviderTypeStatic },
			FetchStaticContentFunc: func(_ context.Context, _ string, _ collection_dto.ContentSource) ([]collection_dto.ContentItem, error) {
				return []collection_dto.ContentItem{
					{ID: "1", Slug: "post-1", URL: "/blog/post-1", Metadata: map[string]any{"title": "Post"}},
				}, nil
			},
		}
		_ = registry.Register(provider)
		service := NewCollectionService(context.Background(), registry)

		annotation, err := service.ProcessGetCollectionCall(
			context.Background(), "blog", "BlogPost", makeTargetType(), nil,
		)
		require.NoError(t, err)
		require.NotNil(t, annotation, "expected non-nil annotation")
		assert.True(t, annotation.IsStatic, "expected IsStatic=true for static provider")
		assert.True(t, annotation.IsCollectionCall, "expected IsCollectionCall=true")
	})

	t.Run("DynamicProvider", func(t *testing.T) {
		registry := newTestProviderRegistry()

		provider := &MockCollectionProvider{
			NameFunc: func() string { return "markdown" },
			TypeFunc: func() ProviderType { return ProviderTypeDynamic },
			GenerateRuntimeFetcherFunc: func(_ context.Context, _ string, _ ast.Expr, _ collection_dto.FetchOptions) (*collection_dto.RuntimeFetcherCode, error) {
				return &collection_dto.RuntimeFetcherCode{
					FetcherFunc: &ast.FuncDecl{Name: ast.NewIdent("GetBlogPosts")},
				}, nil
			},
		}
		_ = registry.Register(provider)
		service := NewCollectionService(context.Background(), registry)

		annotation, err := service.ProcessGetCollectionCall(
			context.Background(), "blog", "BlogPost", makeTargetType(), nil,
		)
		require.NoError(t, err)
		require.NotNil(t, annotation, "expected non-nil annotation")
		assert.False(t, annotation.IsStatic, "expected IsStatic=false for dynamic provider")
	})

	t.Run("HybridProvider", func(t *testing.T) {
		ResetHybridRegistry()

		registry := newTestProviderRegistry()
		hybridRegistry := newTestHybridRegistry()
		encoder := &MockEncoder{
			EncodeCollectionFunc: func(_ []collection_dto.ContentItem) ([]byte, error) {
				return []byte("encoded"), nil
			},
		}

		provider := &MockCollectionProvider{
			NameFunc: func() string { return "markdown" },
			TypeFunc: func() ProviderType { return ProviderTypeHybrid },
			FetchStaticContentFunc: func(_ context.Context, _ string, _ collection_dto.ContentSource) ([]collection_dto.ContentItem, error) {
				return []collection_dto.ContentItem{
					{ID: "1", Slug: "post-1", URL: "/blog/post-1", Metadata: map[string]any{"title": "Post"}},
				}, nil
			},
			ComputeETagFunc: func(_ context.Context, _ string, _ collection_dto.ContentSource) (string, error) {
				return "etag-abc", nil
			},
		}
		_ = registry.Register(provider)
		service := NewCollectionService(context.Background(), registry, withHybridRegistry(hybridRegistry), withEncoder(encoder))

		annotation, err := service.ProcessGetCollectionCall(
			context.Background(), "blog", "BlogPost", makeTargetType(), nil,
		)
		require.NoError(t, err)
		require.NotNil(t, annotation, "expected non-nil annotation")
		assert.True(t, annotation.IsHybridCollection, "expected IsHybridCollection=true for hybrid provider")
	})

	t.Run("NilOptions", func(t *testing.T) {
		registry := newTestProviderRegistry()

		provider := &MockCollectionProvider{
			NameFunc: func() string { return "markdown" },
			TypeFunc: func() ProviderType { return ProviderTypeStatic },
			FetchStaticContentFunc: func(_ context.Context, _ string, _ collection_dto.ContentSource) ([]collection_dto.ContentItem, error) {
				return nil, nil
			},
		}
		_ = registry.Register(provider)
		service := NewCollectionService(context.Background(), registry)

		annotation, err := service.ProcessGetCollectionCall(
			context.Background(), "blog", "BlogPost", makeTargetType(), nil,
		)
		require.NoError(t, err)
		require.NotNil(t, annotation, "expected non-nil annotation")
	})

	t.Run("InvalidOptionsType", func(t *testing.T) {
		registry := newTestProviderRegistry()

		provider := &MockCollectionProvider{
			NameFunc: func() string { return "markdown" },
			TypeFunc: func() ProviderType { return ProviderTypeStatic },
		}
		_ = registry.Register(provider)
		service := NewCollectionService(context.Background(), registry)

		_, err := service.ProcessGetCollectionCall(
			context.Background(), "blog", "BlogPost", makeTargetType(), "not-fetch-options",
		)
		assert.Error(t, err, "expected error for invalid options type")
	})

	t.Run("ProviderNotFound", func(t *testing.T) {
		registry := newTestProviderRegistry()
		service := NewCollectionService(context.Background(), registry)

		_, err := service.ProcessGetCollectionCall(
			context.Background(), "blog", "BlogPost", makeTargetType(), nil,
		)
		assert.Error(t, err, "expected error for missing provider")
	})

	t.Run("TargetTypeValidationFails", func(t *testing.T) {
		registry := newTestProviderRegistry()

		provider := &MockCollectionProvider{
			NameFunc: func() string { return "markdown" },
			TypeFunc: func() ProviderType { return ProviderTypeStatic },
			ValidateTargetTypeFunc: func(_ ast.Expr) error {
				return errors.New("invalid target type")
			},
		}
		_ = registry.Register(provider)
		service := NewCollectionService(context.Background(), registry)

		_, err := service.ProcessGetCollectionCall(
			context.Background(), "blog", "BlogPost", makeTargetType(), nil,
		)
		assert.Error(t, err, "expected error for invalid target type")
	})

	t.Run("UnknownProviderType", func(t *testing.T) {
		registry := newTestProviderRegistry()

		provider := &MockCollectionProvider{
			NameFunc: func() string { return "markdown" },
			TypeFunc: func() ProviderType { return ProviderType("unknown") },
		}
		_ = registry.Register(provider)
		service := NewCollectionService(context.Background(), registry)

		_, err := service.ProcessGetCollectionCall(
			context.Background(), "blog", "BlogPost", makeTargetType(), nil,
		)
		assert.Error(t, err, "expected error for unknown provider type")
	})
}

func TestValidateConfiguration(t *testing.T) {
	t.Run("NilConfig", func(t *testing.T) {
		registry := newTestProviderRegistry()
		service := NewCollectionService(context.Background(), registry)

		err := service.ValidateConfiguration(context.Background(), nil)
		assert.NoError(t, err, "expected nil error for nil config")
	})

	t.Run("DefaultProviderNotRegistered", func(t *testing.T) {
		registry := newTestProviderRegistry()
		service := NewCollectionService(context.Background(), registry)

		config := &Config{
			DefaultProvider: "nonexistent",
		}
		err := service.ValidateConfiguration(context.Background(), config)
		assert.Error(t, err, "expected error for unregistered default provider")
	})

	t.Run("ProviderNotRegistered", func(t *testing.T) {
		registry := newTestProviderRegistry()
		service := NewCollectionService(context.Background(), registry)

		config := &Config{
			Providers: map[string]ProviderConfigEntry{
				"missing": {Enabled: true},
			},
		}
		err := service.ValidateConfiguration(context.Background(), config)
		assert.Error(t, err, "expected error for unregistered provider")
	})

	t.Run("DisabledProviderSkipped", func(t *testing.T) {
		registry := newTestProviderRegistry()
		service := NewCollectionService(context.Background(), registry)

		config := &Config{
			Providers: map[string]ProviderConfigEntry{
				"missing": {Enabled: false},
			},
		}
		err := service.ValidateConfiguration(context.Background(), config)
		assert.NoError(t, err, "expected no error for disabled provider")
	})

	t.Run("CollectionProviderNotRegistered", func(t *testing.T) {
		registry := newTestProviderRegistry()
		service := NewCollectionService(context.Background(), registry)

		config := &Config{
			Collections: map[string]CollectionConfigEntry{
				"blog": {Provider: "nonexistent", Enabled: true},
			},
		}
		err := service.ValidateConfiguration(context.Background(), config)
		assert.Error(t, err, "expected error for collection with unregistered provider")
	})

	t.Run("CollectionUsesDefaultProvider", func(t *testing.T) {
		registry := newTestProviderRegistry()

		provider := &MockCollectionProvider{
			NameFunc: func() string { return "markdown" },
		}
		_ = registry.Register(provider)
		service := NewCollectionService(context.Background(), registry)

		config := &Config{
			DefaultProvider: "markdown",
			Collections: map[string]CollectionConfigEntry{
				"blog": {Enabled: true},
			},
		}
		err := service.ValidateConfiguration(context.Background(), config)
		assert.NoError(t, err, "expected no error when collection uses default")
	})

	t.Run("CollectionNoProviderNoDefault", func(t *testing.T) {
		registry := newTestProviderRegistry()
		service := NewCollectionService(context.Background(), registry)

		config := &Config{
			Collections: map[string]CollectionConfigEntry{
				"blog": {Enabled: true},
			},
		}
		err := service.ValidateConfiguration(context.Background(), config)
		assert.Error(t, err, "expected error when collection has no provider and no default")
	})

	t.Run("DisabledCollectionSkipped", func(t *testing.T) {
		registry := newTestProviderRegistry()
		service := NewCollectionService(context.Background(), registry)

		config := &Config{
			Collections: map[string]CollectionConfigEntry{
				"blog": {Provider: "nonexistent", Enabled: false},
			},
		}
		err := service.ValidateConfiguration(context.Background(), config)
		assert.NoError(t, err, "expected no error for disabled collection")
	})

	t.Run("MultipleErrors", func(t *testing.T) {
		registry := newTestProviderRegistry()
		service := NewCollectionService(context.Background(), registry)

		config := &Config{
			DefaultProvider: "nonexistent",
			Providers: map[string]ProviderConfigEntry{
				"also-missing": {Enabled: true},
			},
			Collections: map[string]CollectionConfigEntry{
				"blog": {Provider: "gone", Enabled: true},
			},
		}
		err := service.ValidateConfiguration(context.Background(), config)
		assert.Error(t, err, "expected error for multiple validation failures")
	})

	t.Run("AllValid", func(t *testing.T) {
		registry := newTestProviderRegistry()

		provider := &MockCollectionProvider{
			NameFunc: func() string { return "markdown" },
		}
		_ = registry.Register(provider)
		service := NewCollectionService(context.Background(), registry)

		config := &Config{
			DefaultProvider: "markdown",
			Providers: map[string]ProviderConfigEntry{
				"markdown": {Enabled: true},
			},
			Collections: map[string]CollectionConfigEntry{
				"blog": {Provider: "markdown", Enabled: true},
			},
		}
		err := service.ValidateConfiguration(context.Background(), config)
		assert.NoError(t, err, "expected no error for valid config")
	})
}

func TestDispatchProviderAnnotation(t *testing.T) {
	makeTargetType := func() ast.Expr {
		return &ast.Ident{Name: "BlogPost"}
	}

	t.Run("Static", func(t *testing.T) {
		registry := newTestProviderRegistry()

		provider := &MockCollectionProvider{
			NameFunc: func() string { return "test" },
			TypeFunc: func() ProviderType { return ProviderTypeStatic },
			FetchStaticContentFunc: func(_ context.Context, _ string, _ collection_dto.ContentSource) ([]collection_dto.ContentItem, error) {
				return []collection_dto.ContentItem{
					{ID: "1", Slug: "p", URL: "/p", Metadata: map[string]any{"title": "P"}},
				}, nil
			},
		}
		_ = registry.Register(provider)
		service := mustCastToCollectionService(t, NewCollectionService(context.Background(), registry))

		opts := &collection_dto.FetchOptions{}
		annotation, err := service.dispatchProviderAnnotation(context.Background(), provider, "blog", makeTargetType(), opts)
		require.NoError(t, err)
		assert.True(t, annotation.IsStatic, "expected IsStatic=true")
	})

	t.Run("Dynamic", func(t *testing.T) {
		registry := newTestProviderRegistry()

		provider := &MockCollectionProvider{
			NameFunc: func() string { return "test" },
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
		annotation, err := service.dispatchProviderAnnotation(context.Background(), provider, "blog", makeTargetType(), opts)
		require.NoError(t, err)
		assert.False(t, annotation.IsStatic, "expected IsStatic=false for dynamic")
	})

	t.Run("Hybrid", func(t *testing.T) {
		ResetHybridRegistry()

		registry := newTestProviderRegistry()
		hybridRegistry := newTestHybridRegistry()
		encoder := &MockEncoder{
			EncodeCollectionFunc: func(_ []collection_dto.ContentItem) ([]byte, error) {
				return []byte("encoded"), nil
			},
		}

		provider := &MockCollectionProvider{
			NameFunc: func() string { return "test" },
			TypeFunc: func() ProviderType { return ProviderTypeHybrid },
			FetchStaticContentFunc: func(_ context.Context, _ string, _ collection_dto.ContentSource) ([]collection_dto.ContentItem, error) {
				return []collection_dto.ContentItem{
					{ID: "1", Slug: "p", URL: "/p", Metadata: map[string]any{"title": "P"}},
				}, nil
			},
			ComputeETagFunc: func(_ context.Context, _ string, _ collection_dto.ContentSource) (string, error) {
				return "etag-1", nil
			},
		}
		_ = registry.Register(provider)
		service := mustCastToCollectionService(t, NewCollectionService(context.Background(), registry, withHybridRegistry(hybridRegistry), withEncoder(encoder)))

		opts := &collection_dto.FetchOptions{}
		annotation, err := service.dispatchProviderAnnotation(context.Background(), provider, "blog", makeTargetType(), opts)
		require.NoError(t, err)
		assert.True(t, annotation.IsHybridCollection, "expected IsHybridCollection=true")
	})

	t.Run("UnknownType", func(t *testing.T) {
		registry := newTestProviderRegistry()

		provider := &MockCollectionProvider{
			NameFunc: func() string { return "test" },
			TypeFunc: func() ProviderType { return ProviderType("bogus") },
		}
		_ = registry.Register(provider)
		service := mustCastToCollectionService(t, NewCollectionService(context.Background(), registry))

		opts := &collection_dto.FetchOptions{}
		_, err := service.dispatchProviderAnnotation(context.Background(), provider, "blog", makeTargetType(), opts)
		assert.Error(t, err, "expected error for unknown provider type")
	})
}
