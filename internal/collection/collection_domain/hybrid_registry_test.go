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
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/piko/internal/collection/collection_dto"
	"piko.sh/piko/wdk/clock"
)

func mustCastToDefaultHybridRegistry(t *testing.T, reg HybridRegistryPort) *defaultHybridRegistry {
	t.Helper()
	hr, ok := reg.(*defaultHybridRegistry)
	require.True(t, ok, "expected *defaultHybridRegistry")
	return hr
}

func TestRegisterHybridSnapshot(t *testing.T) {
	ResetHybridRegistry()

	config := collection_dto.DefaultHybridConfig()
	blob := []byte("test blob data")
	etag := "md-abc123"

	RegisterHybridSnapshot(context.Background(), "markdown", "blog", blob, etag, config)

	assert.True(t, HasHybridCollection("markdown", "blog"), "expected hybrid collection to be registered")

	assert.False(t, HasHybridCollection("markdown", "nonexistent"), "expected nonexistent collection to not be registered")
}

func TestGetHybridBlob(t *testing.T) {
	ResetHybridRegistry()

	config := collection_dto.DefaultHybridConfig()
	blob := []byte("test blob data")
	etag := "md-abc123"

	RegisterHybridSnapshot(context.Background(), "markdown", "blog", blob, etag, config)

	retrievedBlob, needsRevalidation := GetHybridBlob(context.Background(), "markdown", "blog")

	assert.Equal(t, string(blob), string(retrievedBlob))

	assert.False(t, needsRevalidation, "expected needsRevalidation to be false immediately after registration")

	nilBlob, needsRevalidation := GetHybridBlob(context.Background(), "markdown", "nonexistent")
	assert.Nil(t, nilBlob, "expected nil blob for nonexistent collection")
	assert.False(t, needsRevalidation, "expected needsRevalidation to be false for nonexistent collection")
}

func TestGetHybridETag(t *testing.T) {
	ResetHybridRegistry()

	config := collection_dto.DefaultHybridConfig()
	blob := []byte("test blob data")
	etag := "md-abc123"

	RegisterHybridSnapshot(context.Background(), "markdown", "blog", blob, etag, config)

	retrievedETag := GetHybridETag("markdown", "blog")
	assert.Equal(t, etag, retrievedETag)

	emptyETag := GetHybridETag("markdown", "nonexistent")
	assert.Empty(t, emptyETag, "expected empty ETag for nonexistent collection")
}

func TestListHybridCollections(t *testing.T) {
	ResetHybridRegistry()

	config := collection_dto.DefaultHybridConfig()
	blob := []byte("test blob")

	RegisterHybridSnapshot(context.Background(), "markdown", "blog", blob, "etag1", config)
	RegisterHybridSnapshot(context.Background(), "markdown", "docs", blob, "etag2", config)
	RegisterHybridSnapshot(context.Background(), "cms", "products", blob, "etag3", config)

	keys := ListHybridCollections()

	assert.Len(t, keys, 3)

	expectedKeys := []string{"markdown:blog", "markdown:docs", "cms:products"}
	for _, expected := range expectedKeys {
		assert.Contains(t, keys, expected, "expected key %q to be in list", expected)
	}
}

func TestMakeHybridKey(t *testing.T) {
	testCases := []struct {
		name           string
		providerName   string
		collectionName string
		expectedKey    string
	}{
		{
			name:           "simple key",
			providerName:   "markdown",
			collectionName: "blog",
			expectedKey:    "markdown:blog",
		},
		{
			name:           "empty provider",
			providerName:   "",
			collectionName: "blog",
			expectedKey:    ":blog",
		},
		{
			name:           "empty collection",
			providerName:   "markdown",
			collectionName: "",
			expectedKey:    "markdown:",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			key := makeHybridKey(tc.providerName, tc.collectionName)
			assert.Equal(t, tc.expectedKey, key)
		})
	}
}

func TestShouldRevalidate_TTLExpired(t *testing.T) {

	baseTime := time.Date(2025, 1, 1, 12, 0, 0, 0, time.UTC)
	mockClock := clock.NewMockClock(baseTime)

	config := collection_dto.HybridConfig{
		RevalidationTTL: 100 * time.Millisecond,
		StaleIfError:    true,
	}

	entry := HybridCacheValue{
		LastRevalidated: baseTime.Add(-200 * time.Millisecond),
		Config:          config,
	}

	assert.True(t, shouldRevalidate(entry, mockClock), "expected shouldRevalidate to return true for expired TTL")
}

func TestShouldRevalidate_TTLNotExpired(t *testing.T) {

	baseTime := time.Date(2025, 1, 1, 12, 0, 0, 0, time.UTC)
	mockClock := clock.NewMockClock(baseTime)

	config := collection_dto.HybridConfig{
		RevalidationTTL: 10 * time.Second,
		StaleIfError:    true,
	}

	entry := HybridCacheValue{
		LastRevalidated: baseTime,
		Config:          config,
	}

	assert.False(t, shouldRevalidate(entry, mockClock), "expected shouldRevalidate to return false for non-expired TTL")
}

func TestShouldRevalidate_ZeroTTL(t *testing.T) {

	baseTime := time.Date(2025, 1, 1, 12, 0, 0, 0, time.UTC)
	mockClock := clock.NewMockClock(baseTime)

	config := collection_dto.HybridConfig{
		RevalidationTTL: 0,
		StaleIfError:    true,
	}

	entry := HybridCacheValue{
		LastRevalidated: baseTime,
		Config:          config,
	}

	assert.True(t, shouldRevalidate(entry, mockClock), "expected shouldRevalidate to return true for zero TTL")
}

func TestShouldRevalidate_ClockAdvance(t *testing.T) {

	baseTime := time.Date(2025, 1, 1, 12, 0, 0, 0, time.UTC)
	mockClock := clock.NewMockClock(baseTime)

	config := collection_dto.HybridConfig{
		RevalidationTTL: 1 * time.Minute,
		StaleIfError:    true,
	}

	entry := HybridCacheValue{
		LastRevalidated: baseTime,
		Config:          config,
	}

	assert.False(t, shouldRevalidate(entry, mockClock), "expected shouldRevalidate to return false initially")

	mockClock.Advance(30 * time.Second)
	assert.False(t, shouldRevalidate(entry, mockClock), "expected shouldRevalidate to return false at 30 seconds")

	mockClock.Advance(31 * time.Second)
	assert.True(t, shouldRevalidate(entry, mockClock), "expected shouldRevalidate to return true after TTL expires")
}

func TestConcurrentRegistration(t *testing.T) {
	ResetHybridRegistry()

	config := collection_dto.DefaultHybridConfig()

	var wg sync.WaitGroup
	numGoroutines := 100

	for range numGoroutines {
		wg.Go(func() {
			blob := []byte("blob")
			etag := "etag"
			RegisterHybridSnapshot(context.Background(), "provider", "collection", blob, etag, config)
		})
	}

	wg.Wait()

	assert.True(t, HasHybridCollection("provider", "collection"), "expected hybrid collection to be registered")
}

func TestConcurrentGetHybridBlob(t *testing.T) {
	ResetHybridRegistry()

	config := collection_dto.DefaultHybridConfig()
	blob := []byte("concurrent test blob")
	etag := "md-concurrent"

	RegisterHybridSnapshot(context.Background(), "markdown", "concurrent", blob, etag, config)

	var wg sync.WaitGroup
	numGoroutines := 100

	for range numGoroutines {
		wg.Go(func() {
			retrievedBlob, _ := GetHybridBlob(context.Background(), "markdown", "concurrent")
			assert.Equal(t, string(blob), string(retrievedBlob), "concurrent access returned wrong blob")
		})
	}

	wg.Wait()
}

func TestTriggerHybridRevalidation_NotRegistered(t *testing.T) {
	ResetHybridRegistry()

	ctx := context.Background()

	TriggerHybridRevalidation(ctx, "nonexistent", "collection")
}

func TestTriggerHybridRevalidation_ConcurrentCalls(t *testing.T) {
	ResetHybridRegistry()
	t.Cleanup(ResetHybridRegistry)

	config := collection_dto.HybridConfig{
		RevalidationTTL: 0,
		StaleIfError:    true,
	}
	blob := []byte("test blob")
	etag := "md-test"

	RegisterHybridSnapshot(context.Background(), "markdown", "test", blob, etag, config)

	ctx := context.Background()
	var wg sync.WaitGroup
	numGoroutines := 10

	for range numGoroutines {
		wg.Go(func() {
			TriggerHybridRevalidation(ctx, "markdown", "test")
		})
	}

	wg.Wait()
}

func TestNewDefaultHybridRegistry(t *testing.T) {
	registry := newDefaultHybridRegistry()
	require.NotNil(t, registry, "newDefaultHybridRegistry() returned nil")
}

func TestNewDefaultHybridRegistry_WithRuntimeRegistry(t *testing.T) {
	mockRegistry := &MockRuntimeProviderRegistry{}
	registry := newDefaultHybridRegistry(withHybridRuntimeRegistry(mockRegistry))

	require.NotNil(t, registry, "newDefaultHybridRegistry() returned nil")

	r := mustCastToDefaultHybridRegistry(t, registry)
	assert.Same(t, mockRegistry, r.runtimeRegistry, "withHybridRuntimeRegistry did not inject the mock registry")
}

func TestNewDefaultHybridRegistry_WithEncoder(t *testing.T) {
	encoder := &MockEncoder{
		EncodeCollectionFunc: func(_ []collection_dto.ContentItem) ([]byte, error) {
			return []byte("encoded"), nil
		},
	}
	registry := newDefaultHybridRegistry(withHybridEncoder(encoder))

	require.NotNil(t, registry, "newDefaultHybridRegistry() returned nil")

	r := mustCastToDefaultHybridRegistry(t, registry)
	assert.Same(t, encoder, r.encoder, "withHybridEncoder did not inject the mock encoder")
}

func TestNewDefaultHybridRegistry_MultipleOptions(t *testing.T) {
	mockRegistry := &MockRuntimeProviderRegistry{}
	encoder := &MockEncoder{
		EncodeCollectionFunc: func(_ []collection_dto.ContentItem) ([]byte, error) {
			return []byte("encoded"), nil
		},
	}

	registry := newDefaultHybridRegistry(
		withHybridRuntimeRegistry(mockRegistry),
		withHybridEncoder(encoder),
	)

	require.NotNil(t, registry, "newDefaultHybridRegistry() returned nil")

	r := mustCastToDefaultHybridRegistry(t, registry)
	assert.Same(t, mockRegistry, r.runtimeRegistry, "runtimeRegistry not injected")
	assert.Same(t, encoder, r.encoder, "encoder not injected")
}

func TestNewDefaultHybridRegistry_WithHybridClock(t *testing.T) {
	baseTime := time.Date(2025, 1, 15, 10, 0, 0, 0, time.UTC)
	mockClock := clock.NewMockClock(baseTime)

	registry := newDefaultHybridRegistry(withHybridClock(mockClock))

	require.NotNil(t, registry, "newDefaultHybridRegistry() returned nil")

	r := mustCastToDefaultHybridRegistry(t, registry)
	assert.Same(t, mockClock, r.clock, "withHybridClock did not inject the mock clock")

	assert.Equal(t, baseTime, r.clock.Now())
}

func Test_setHybridClock(t *testing.T) {

	originalClock := defaultHybridClock
	defer func() {
		defaultHybridClock = originalClock
	}()

	baseTime := time.Date(2025, 6, 1, 12, 0, 0, 0, time.UTC)
	mockClock := clock.NewMockClock(baseTime)

	setHybridClock(mockClock)

	assert.Same(t, mockClock, defaultHybridClock, "setHybridClock did not set the package-level clock")

	setHybridClock(clock.RealClock())
	assert.NotEqual(t, mockClock, defaultHybridClock, "setHybridClock did not reset to real clock")
}

func Test_setHybridClock_AffectsRegistration(t *testing.T) {
	ResetHybridRegistry()

	originalClock := defaultHybridClock
	defer func() {
		defaultHybridClock = originalClock
	}()

	baseTime := time.Date(2025, 3, 15, 14, 30, 0, 0, time.UTC)
	mockClock := clock.NewMockClock(baseTime)
	setHybridClock(mockClock)

	config := collection_dto.HybridConfig{
		RevalidationTTL: 1 * time.Minute,
		StaleIfError:    true,
	}

	RegisterHybridSnapshot(context.Background(), "test", "collection", []byte("data"), "etag", config)

	_, needsRevalidation := GetHybridBlob(context.Background(), "test", "collection")
	assert.False(t, needsRevalidation, "expected no revalidation needed immediately after registration")

	mockClock.Advance(2 * time.Minute)

	_, needsRevalidation = GetHybridBlob(context.Background(), "test", "collection")
	assert.True(t, needsRevalidation, "expected revalidation needed after TTL expired")
}

func TestDefaultHybridRegistry_Register(t *testing.T) {
	ResetHybridRegistry()

	registry := newDefaultHybridRegistry()
	config := collection_dto.DefaultHybridConfig()

	registry.Register(context.Background(), "provider", "collection", []byte("data"), "etag", config)

	assert.True(t, HasHybridCollection("provider", "collection"), "expected collection to be registered")
}

func TestDefaultHybridRegistry_GetBlob(t *testing.T) {
	ResetHybridRegistry()

	config := collection_dto.DefaultHybridConfig()
	blob := []byte("interface test blob")
	RegisterHybridSnapshot(context.Background(), "provider", "collection", blob, "etag", config)

	registry := newDefaultHybridRegistry()
	retrievedBlob, _ := registry.GetBlob(context.Background(), "provider", "collection")

	assert.Equal(t, string(blob), string(retrievedBlob))
}

func TestDefaultHybridRegistry_GetETag(t *testing.T) {
	ResetHybridRegistry()

	config := collection_dto.DefaultHybridConfig()
	RegisterHybridSnapshot(context.Background(), "provider", "collection", []byte("data"), "test-etag", config)

	registry := newDefaultHybridRegistry()
	etag := registry.GetETag("provider", "collection")

	assert.Equal(t, "test-etag", etag)
}

func TestDefaultHybridRegistry_Has(t *testing.T) {
	ResetHybridRegistry()

	registry := newDefaultHybridRegistry()

	assert.False(t, registry.Has("provider", "collection"), "expected Has to return false for unregistered collection")

	config := collection_dto.DefaultHybridConfig()
	RegisterHybridSnapshot(context.Background(), "provider", "collection", []byte("data"), "etag", config)

	assert.True(t, registry.Has("provider", "collection"), "expected Has to return true for registered collection")
}

func TestDefaultHybridRegistry_List(t *testing.T) {
	ResetHybridRegistry()

	config := collection_dto.DefaultHybridConfig()
	RegisterHybridSnapshot(context.Background(), "provider1", "coll1", []byte("data"), "etag1", config)
	RegisterHybridSnapshot(context.Background(), "provider2", "coll2", []byte("data"), "etag2", config)

	registry := newDefaultHybridRegistry()
	keys := registry.List()

	assert.Len(t, keys, 2)
}

func TestHybridError_Error(t *testing.T) {
	err := &hybridError{message: "test error message"}

	assert.EqualError(t, err, "test error message")
}

func TestErrProviderNotFound(t *testing.T) {
	err := errProviderNotFound("test-provider")

	assert.EqualError(t, err, "hybrid provider not found: test-provider")
}

func TestErrProviderNotHybridCapable(t *testing.T) {
	err := errProviderNotHybridCapable("test-provider")

	assert.EqualError(t, err, "provider does not support hybrid mode: test-provider")
}

func TestGetHybridCapableProviderFromRegistry_ProviderNotFound(t *testing.T) {
	ResetRuntimeProviderRegistry()

	mockRegistry := NewDefaultRuntimeProviderRegistry()

	_, err := getHybridCapableProviderFromRegistry("nonexistent", mockRegistry)
	assert.Error(t, err, "expected error for nonexistent provider")
}

func TestGetHybridCapableProviderFromRegistry_NotHybridCapable(t *testing.T) {
	ResetRuntimeProviderRegistry()

	provider := &MockRuntimeProvider{
		NameFunc: func() string { return "non-hybrid" },
	}
	_ = RegisterProvider(provider)

	mockRegistry := NewDefaultRuntimeProviderRegistry()

	_, err := getHybridCapableProviderFromRegistry("non-hybrid", mockRegistry)
	assert.Error(t, err, "expected error for non-hybrid-capable provider")
}

func TestApplyRevalidationResultWithEncoder_Error(t *testing.T) {

	fixedTime := time.Date(2025, 1, 1, 12, 0, 0, 0, time.UTC)

	entry := HybridCacheValue{
		ProviderName:   "test",
		CollectionName: "test",
		Config:         collection_dto.HybridConfig{StaleIfError: true},
	}

	result := &collection_dto.HybridRevalidationResult{
		Error:         errProviderNotFound("test"),
		RevalidatedAt: fixedTime,
	}

	newVal, err := applyRevalidationResult(context.Background(), entry, result, nil)
	require.NoError(t, err, "applyRevalidationResult() returned error")

	assert.Equal(t, result.RevalidatedAt, newVal.LastRevalidated, "expected LastRevalidated to be updated")
}

func TestApplyRevalidationResultWithEncoder_NoChange(t *testing.T) {

	fixedTime := time.Date(2025, 1, 1, 12, 0, 0, 0, time.UTC)

	entry := HybridCacheValue{
		ProviderName:   "test",
		CollectionName: "test",
		CurrentBlob:    []byte("original"),
		CurrentETag:    "original-etag",
	}

	result := &collection_dto.HybridRevalidationResult{
		ETagChanged:   false,
		RevalidatedAt: fixedTime,
	}

	newVal, err := applyRevalidationResult(context.Background(), entry, result, nil)
	require.NoError(t, err, "applyRevalidationResult() returned error")

	assert.Equal(t, "original", string(newVal.CurrentBlob), "expected blob to remain unchanged")
	assert.Equal(t, "original-etag", newVal.CurrentETag, "expected etag to remain unchanged")
}

func TestApplyRevalidationResultWithEncoder_EmptyItems(t *testing.T) {

	fixedTime := time.Date(2025, 1, 1, 12, 0, 0, 0, time.UTC)

	entry := HybridCacheValue{
		ProviderName:   "test",
		CollectionName: "test",
		CurrentBlob:    []byte("original"),
	}

	result := &collection_dto.HybridRevalidationResult{
		ETagChanged:   true,
		NewItems:      []collection_dto.ContentItem{},
		RevalidatedAt: fixedTime,
	}

	newVal, err := applyRevalidationResult(context.Background(), entry, result, nil)
	require.NoError(t, err, "applyRevalidationResult() returned error")

	assert.Equal(t, "original", string(newVal.CurrentBlob), "expected blob to remain unchanged for empty items")
}

func TestApplyRevalidationResultWithEncoder_Success(t *testing.T) {

	fixedTime := time.Date(2025, 1, 1, 12, 0, 0, 0, time.UTC)

	entry := HybridCacheValue{
		ProviderName:   "test",
		CollectionName: "test",
		CurrentBlob:    []byte("original"),
		CurrentETag:    "original-etag",
	}

	encoder := &MockEncoder{
		EncodeCollectionFunc: func(_ []collection_dto.ContentItem) ([]byte, error) {
			return []byte("new-encoded-data"), nil
		},
	}

	result := &collection_dto.HybridRevalidationResult{
		ETagChanged: true,
		NewETag:     "new-etag",
		NewItems: []collection_dto.ContentItem{
			{ID: "item-1"},
		},
		RevalidatedAt: fixedTime,
	}

	newVal, err := applyRevalidationResult(context.Background(), entry, result, encoder)
	require.NoError(t, err, "applyRevalidationResult() returned error")

	assert.Equal(t, "new-encoded-data", string(newVal.CurrentBlob))
	assert.Equal(t, "new-etag", newVal.CurrentETag)
}

func TestEncodeItemsToBlob(t *testing.T) {
	encoder := &MockEncoder{
		EncodeCollectionFunc: func(_ []collection_dto.ContentItem) ([]byte, error) {
			return []byte("encoded"), nil
		},
	}

	items := []collection_dto.ContentItem{{ID: "test"}}

	blob, err := encodeItemsToBlob(items, encoder)
	require.NoError(t, err, "encodeItemsToBlob() failed")

	assert.Equal(t, "encoded", string(blob))
}

type mockHybridCapableProvider struct {
	validateETagFunc func(ctx context.Context, collectionName, expectedETag string) (string, bool, error)
	fetchStaticFunc  func(ctx context.Context, collectionName string) ([]collection_dto.ContentItem, error)
}

func (m *mockHybridCapableProvider) ValidateETag(ctx context.Context, collectionName, expectedETag string) (string, bool, error) {
	if m.validateETagFunc != nil {
		return m.validateETagFunc(ctx, collectionName, expectedETag)
	}
	return expectedETag, false, nil
}

func (m *mockHybridCapableProvider) FetchStaticContent(ctx context.Context, collectionName string) ([]collection_dto.ContentItem, error) {
	if m.fetchStaticFunc != nil {
		return m.fetchStaticFunc(ctx, collectionName)
	}
	return nil, nil
}

func TestValidateAndFetchIfChanged_ETagUnchanged(t *testing.T) {
	provider := &mockHybridCapableProvider{
		validateETagFunc: func(_ context.Context, _, expectedETag string) (string, bool, error) {
			return expectedETag, false, nil
		},
	}

	entry := HybridCacheValue{
		ProviderName:   "test",
		CollectionName: "collection",
		CurrentETag:    "etag-123",
	}

	result := &collection_dto.HybridRevalidationResult{}

	finalResult := validateAndFetchIfChanged(context.Background(), provider, entry, result)

	assert.False(t, finalResult.ETagChanged)

	assert.Equal(t, "etag-123", finalResult.NewETag)

	assert.Nil(t, finalResult.NewItems, "expected NewItems to be nil when ETag unchanged")
}

func TestValidateAndFetchIfChanged_ETagValidationError(t *testing.T) {
	expectedErr := errProviderNotFound("test")
	provider := &mockHybridCapableProvider{
		validateETagFunc: func(_ context.Context, _, _ string) (string, bool, error) {
			return "", false, expectedErr
		},
	}

	entry := HybridCacheValue{
		ProviderName:   "test",
		CollectionName: "collection",
		CurrentETag:    "etag-123",
	}

	result := &collection_dto.HybridRevalidationResult{}

	finalResult := validateAndFetchIfChanged(context.Background(), provider, entry, result)

	assert.Error(t, finalResult.Error, "expected error from validation failure")
}

func TestValidateAndFetchIfChanged_ETagChanged(t *testing.T) {
	provider := &mockHybridCapableProvider{
		validateETagFunc: func(_ context.Context, _, _ string) (string, bool, error) {
			return "new-etag", true, nil
		},
		fetchStaticFunc: func(_ context.Context, _ string) ([]collection_dto.ContentItem, error) {
			return []collection_dto.ContentItem{
				{ID: "item-1"},
				{ID: "item-2"},
			}, nil
		},
	}

	entry := HybridCacheValue{
		ProviderName:   "test",
		CollectionName: "collection",
		CurrentETag:    "old-etag",
	}

	result := &collection_dto.HybridRevalidationResult{}

	finalResult := validateAndFetchIfChanged(context.Background(), provider, entry, result)

	assert.True(t, finalResult.ETagChanged)

	assert.Equal(t, "new-etag", finalResult.NewETag)

	assert.Len(t, finalResult.NewItems, 2)
}

func TestFetchFreshContent_Success(t *testing.T) {
	expectedItems := []collection_dto.ContentItem{
		{ID: "item-1"},
		{ID: "item-2"},
		{ID: "item-3"},
	}

	provider := &mockHybridCapableProvider{
		fetchStaticFunc: func(_ context.Context, _ string) ([]collection_dto.ContentItem, error) {
			return expectedItems, nil
		},
	}

	entry := HybridCacheValue{
		ProviderName:   "test",
		CollectionName: "collection",
		CurrentETag:    "old-etag",
	}

	result := &collection_dto.HybridRevalidationResult{}

	finalResult := fetchFreshContent(context.Background(), provider, entry, "new-etag", result)

	require.NoError(t, finalResult.Error, "fetchFreshContent() returned error")

	assert.Len(t, finalResult.NewItems, 3)
}

func TestFetchFreshContent_Error(t *testing.T) {
	expectedErr := errProviderNotFound("test")
	provider := &mockHybridCapableProvider{
		fetchStaticFunc: func(_ context.Context, _ string) ([]collection_dto.ContentItem, error) {
			return nil, expectedErr
		},
	}

	entry := HybridCacheValue{
		ProviderName:   "test",
		CollectionName: "collection",
		CurrentETag:    "old-etag",
	}

	result := &collection_dto.HybridRevalidationResult{}

	finalResult := fetchFreshContent(context.Background(), provider, entry, "new-etag", result)

	assert.Error(t, finalResult.Error, "expected error from fetch failure")

	assert.Nil(t, finalResult.NewItems, "expected NewItems to be nil on error")
}

func TestRevalidateHybridCollectionWithDependencies_ProviderNotFound(t *testing.T) {
	baseTime := time.Date(2025, 1, 1, 12, 0, 0, 0, time.UTC)
	mockClock := clock.NewMockClock(baseTime)

	entry := HybridCacheValue{
		ProviderName:   "nonexistent",
		CollectionName: "collection",
		CurrentETag:    "etag",
	}

	mockRegistry := &MockRuntimeProviderRegistry{
		GetFunc: func(name string) (RuntimeProvider, error) {
			return nil, errProviderNotFound(name)
		},
	}

	result := revalidateCollection(
		context.Background(),
		entry,
		mockRegistry,
		mockClock,
	)

	assert.Error(t, result.Error, "expected error for nonexistent provider")

	assert.Equal(t, baseTime, result.RevalidatedAt)
}

func TestRevalidateHybridCollectionWithDependencies_ProviderNotHybridCapable(t *testing.T) {
	ResetRuntimeProviderRegistry()

	baseTime := time.Date(2025, 1, 1, 12, 0, 0, 0, time.UTC)
	mockClock := clock.NewMockClock(baseTime)

	provider := &MockRuntimeProvider{
		NameFunc: func() string { return "non-hybrid" },
	}
	_ = RegisterProvider(provider)

	entry := HybridCacheValue{
		ProviderName:   "non-hybrid",
		CollectionName: "collection",
		CurrentETag:    "etag",
	}

	mockRegistry := NewDefaultRuntimeProviderRegistry()

	result := revalidateCollection(
		context.Background(),
		entry,
		mockRegistry,
		mockClock,
	)

	assert.Error(t, result.Error, "expected error for non-hybrid-capable provider")
}

func TestTryResetHybridRegistry_Success(t *testing.T) {
	require.NoError(t, TryResetHybridRegistry(), "TryResetHybridRegistry returned unexpected error")

	config := collection_dto.DefaultHybridConfig()
	RegisterHybridSnapshot(context.Background(), "provider", "collection", []byte("data"), "etag", config)

	require.True(t, HasHybridCollection("provider", "collection"), "expected collection to be registered before reset")

	require.NoError(t, TryResetHybridRegistry(), "TryResetHybridRegistry returned unexpected error")

	assert.False(t, HasHybridCollection("provider", "collection"), "expected collection to be cleared after reset")

}

func TestResetHybridRegistry_NoPanicOnRepeatedReset(t *testing.T) {
	for range 3 {
		ResetHybridRegistry()
	}
}
