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

package driver_registry

import (
	"context"
	"go/ast"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/collection/collection_domain"
	"piko.sh/piko/internal/collection/collection_dto"
)

type mockProvider struct {
	name         string
	providerType collection_domain.ProviderType
}

func (m *mockProvider) Name() string {
	return m.name
}

func (m *mockProvider) Type() collection_domain.ProviderType {
	return m.providerType
}

func (m *mockProvider) DiscoverCollections(
	ctx context.Context,
	config collection_dto.ProviderConfig,
) ([]collection_dto.CollectionInfo, error) {
	return nil, nil
}

func (m *mockProvider) ValidateTargetType(targetType ast.Expr) error {
	return nil
}

func (m *mockProvider) FetchStaticContent(
	ctx context.Context,
	collectionName string,
	source collection_dto.ContentSource,
) ([]collection_dto.ContentItem, error) {
	return nil, nil
}

func (m *mockProvider) GenerateRuntimeFetcher(
	ctx context.Context,
	collectionName string,
	targetType ast.Expr,
	options collection_dto.FetchOptions,
) (*collection_dto.RuntimeFetcherCode, error) {
	return nil, nil
}

func (m *mockProvider) ComputeETag(
	ctx context.Context,
	collectionName string,
	source collection_dto.ContentSource,
) (string, error) {
	return "mock-etag", nil
}

func (m *mockProvider) ValidateETag(
	ctx context.Context,
	collectionName string,
	expectedETag string,
	source collection_dto.ContentSource,
) (string, bool, error) {
	return expectedETag, false, nil
}

func (m *mockProvider) GenerateRevalidator(
	ctx context.Context,
	collectionName string,
	targetType ast.Expr,
	config collection_dto.HybridConfig,
) (*collection_dto.RuntimeFetcherCode, error) {
	return nil, nil
}

func TestNewMemoryRegistry(t *testing.T) {
	registry := NewMemoryRegistry()

	require.NotNil(t, registry, "NewMemoryRegistry returned nil")

	assert.NotNil(t, registry.providers, "providers map was not initialised")
	assert.Equal(t, 0, registry.count(), "new registry should be empty")
}

func TestRegister_Success(t *testing.T) {
	registry := NewMemoryRegistry()
	provider := &mockProvider{name: "markdown", providerType: collection_domain.ProviderTypeStatic}

	err := registry.Register(provider)
	require.NoError(t, err, "Register failed")

	assert.Equal(t, 1, registry.count(), "expected count=1 after registration")
	assert.True(t, registry.Has("markdown"), "registry should contain 'markdown' provider")
}

func TestRegister_NilProvider(t *testing.T) {
	registry := NewMemoryRegistry()

	err := registry.Register(nil)
	require.Error(t, err, "expected error when registering nil provider")
	assert.EqualError(t, err, "cannot register nil provider")
	assert.Equal(t, 0, registry.count(), "registry should be empty after failed registration")
}

func TestRegister_EmptyName(t *testing.T) {
	registry := NewMemoryRegistry()
	provider := &mockProvider{name: "", providerType: collection_domain.ProviderTypeStatic}

	err := registry.Register(provider)
	require.Error(t, err, "expected error when registering provider with empty name")
	assert.EqualError(t, err, "provider name cannot be empty")
	assert.Equal(t, 0, registry.count(), "registry should be empty after failed registration")
}

func TestRegister_Duplicate(t *testing.T) {
	registry := NewMemoryRegistry()
	provider1 := &mockProvider{name: "markdown", providerType: collection_domain.ProviderTypeStatic}
	provider2 := &mockProvider{name: "markdown", providerType: collection_domain.ProviderTypeDynamic}

	err := registry.Register(provider1)
	require.NoError(t, err, "first Register failed")

	err = registry.Register(provider2)
	require.Error(t, err, "expected error when registering duplicate provider")
	assert.EqualError(t, err, "provider 'markdown' is already registered")
	assert.Equal(t, 1, registry.count(), "registry should have count=1 after duplicate attempt")
}

func TestGet_Found(t *testing.T) {
	registry := NewMemoryRegistry()
	expected := &mockProvider{name: "cms", providerType: collection_domain.ProviderTypeDynamic}

	err := registry.Register(expected)
	require.NoError(t, err, "Register failed")

	provider, ok := registry.Get("cms")
	require.True(t, ok, "Get returned ok=false for registered provider")
	require.NotNil(t, provider, "Get returned nil provider")

	assert.Equal(t, expected.Name(), provider.Name(), "provider name")
	assert.Equal(t, expected.Type(), provider.Type(), "provider type")
}

func TestGet_NotFound(t *testing.T) {
	registry := NewMemoryRegistry()

	provider, ok := registry.Get("nonexistent")
	assert.False(t, ok, "Get returned ok=true for nonexistent provider")
	assert.Nil(t, provider, "Get returned non-nil provider for nonexistent name")
}

func TestList_Empty(t *testing.T) {
	registry := NewMemoryRegistry()

	names := registry.List()
	require.NotNil(t, names, "List returned nil")

	assert.Empty(t, names, "expected empty list")
}

func TestList_Multiple(t *testing.T) {
	registry := NewMemoryRegistry()

	providers := []*mockProvider{
		{name: "markdown", providerType: collection_domain.ProviderTypeStatic},
		{name: "cms", providerType: collection_domain.ProviderTypeDynamic},
		{name: "database", providerType: collection_domain.ProviderTypeHybrid},
	}

	for _, p := range providers {
		require.NoError(t, registry.Register(p), "Register failed")
	}

	names := registry.List()
	require.Len(t, names, 3, "expected 3 provider names")

	nameMap := make(map[string]bool)
	for _, name := range names {
		nameMap[name] = true
	}

	for _, p := range providers {
		assert.True(t, nameMap[p.name], "expected provider %q to be in list", p.name)
	}
}

func TestHas(t *testing.T) {
	registry := NewMemoryRegistry()
	provider := &mockProvider{name: "markdown", providerType: collection_domain.ProviderTypeStatic}

	assert.False(t, registry.Has("markdown"), "Has returned true for unregistered provider")

	err := registry.Register(provider)
	require.NoError(t, err, "Register failed")

	assert.True(t, registry.Has("markdown"), "Has returned false for registered provider")
	assert.False(t, registry.Has("nonexistent"), "Has returned true for non-existent provider")
}

func Test_count(t *testing.T) {
	registry := NewMemoryRegistry()

	assert.Equal(t, 0, registry.count(), "expected count=0 for empty registry")

	providers := []string{"markdown", "cms", "database", "api"}
	for _, name := range providers {
		p := &mockProvider{name: name, providerType: collection_domain.ProviderTypeStatic}
		require.NoError(t, registry.Register(p), "Register failed")
	}

	assert.Equal(t, len(providers), registry.count())
}

func Test_clear(t *testing.T) {
	registry := NewMemoryRegistry()

	for i := range 5 {
		p := &mockProvider{
			name:         string(rune('a' + i)),
			providerType: collection_domain.ProviderTypeStatic,
		}
		require.NoError(t, registry.Register(p), "Register failed")
	}

	require.Equal(t, 5, registry.count(), "expected count=5 before clear")

	registry.clear()

	assert.Equal(t, 0, registry.count(), "expected count=0 after clear")
	assert.Empty(t, registry.List(), "expected empty list after clear")

	p := &mockProvider{name: "newprovider", providerType: collection_domain.ProviderTypeStatic}
	assert.NoError(t, registry.Register(p), "Register failed after clear")
	assert.Equal(t, 1, registry.count(), "expected count=1 after registering post-clear")
}

func TestConcurrentRegister(t *testing.T) {
	registry := NewMemoryRegistry()
	const numGoroutines = 100

	var wg sync.WaitGroup

	for id := range numGoroutines {
		wg.Go(func() {
			p := &mockProvider{
				name:         string(rune('A' + id)),
				providerType: collection_domain.ProviderTypeStatic,
			}
			_ = registry.Register(p)
		})
	}

	wg.Wait()

	assert.Equal(t, numGoroutines, registry.count(), "count after concurrent registration")
}

func TestConcurrentGet(t *testing.T) {
	registry := NewMemoryRegistry()

	for i := range 10 {
		p := &mockProvider{
			name:         string(rune('a' + i)),
			providerType: collection_domain.ProviderTypeStatic,
		}
		require.NoError(t, registry.Register(p), "Register failed")
	}

	const numGoroutines = 100
	var wg sync.WaitGroup

	for id := range numGoroutines {
		wg.Go(func() {
			name := string(rune('a' + (id % 10)))
			provider, ok := registry.Get(name)
			assert.True(t, ok, "Get returned ok=false for registered provider %q", name)
			assert.NotNil(t, provider, "Get returned nil provider for %q", name)
		})
	}

	wg.Wait()
}

func TestConcurrentMixedOperations(t *testing.T) {
	registry := NewMemoryRegistry()

	for i := range 5 {
		p := &mockProvider{
			name:         string(rune('a' + i)),
			providerType: collection_domain.ProviderTypeStatic,
		}
		require.NoError(t, registry.Register(p), "Register failed")
	}

	const numGoroutines = 100
	var wg sync.WaitGroup

	for id := range numGoroutines {
		wg.Go(func() {
			switch id % 4 {
			case 0:
				name := string(rune('a' + (id % 5)))
				_, _ = registry.Get(name)
			case 1:
				_ = registry.List()
			case 2:
				name := string(rune('a' + (id % 5)))
				_ = registry.Has(name)
			case 3:
				_ = registry.count()
			}
		})
	}

	wg.Wait()

	assert.Equal(t, 5, registry.count(), "expected count=5 after concurrent mixed operations")
}
