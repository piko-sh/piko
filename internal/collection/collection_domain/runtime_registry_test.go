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
	"fmt"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/piko/internal/collection/collection_dto"
)

func TestRegisterProvider(t *testing.T) {
	ResetRuntimeProviderRegistry()

	provider := &MockRuntimeProvider{
		NameFunc: func() string { return "test-provider" },
	}

	err := RegisterProvider(provider)
	require.NoError(t, err, "RegisterProvider() failed")

	retrieved, err := GetProvider("test-provider")
	require.NoError(t, err, "GetProvider() failed")

	assert.Equal(t, "test-provider", retrieved.Name())
}

func TestRegisterProvider_DuplicateFails(t *testing.T) {
	ResetRuntimeProviderRegistry()

	provider1 := &MockRuntimeProvider{
		NameFunc: func() string { return "duplicate" },
	}
	provider2 := &MockRuntimeProvider{
		NameFunc: func() string { return "duplicate" },
	}

	err := RegisterProvider(provider1)
	require.NoError(t, err, "first RegisterProvider() failed")

	err = RegisterProvider(provider2)
	require.Error(t, err, "expected error for duplicate registration")

	assert.EqualError(t, err, "runtime provider 'duplicate' already registered")
}

func TestRegisterProvider_MultipleProviders(t *testing.T) {
	ResetRuntimeProviderRegistry()

	providers := []string{"provider-a", "provider-b", "provider-c"}

	for _, name := range providers {
		n := name
		err := RegisterProvider(&MockRuntimeProvider{
			NameFunc: func() string { return n },
		})
		require.NoError(t, err, "RegisterProvider(%q) failed", name)
	}

	for _, name := range providers {
		_, err := GetProvider(name)
		assert.NoError(t, err, "GetProvider(%q) failed", name)
	}
}

func TestGetProvider_NotFound(t *testing.T) {
	ResetRuntimeProviderRegistry()

	_, err := GetProvider("nonexistent")
	require.Error(t, err, "expected error for nonexistent provider")

	assert.ErrorContains(t, err, "nonexistent", "error message should contain provider name")
}

func TestGetProvider_Success(t *testing.T) {
	ResetRuntimeProviderRegistry()

	provider := &MockRuntimeProvider{
		NameFunc: func() string { return "my-provider" },
	}
	require.NoError(t, RegisterProvider(provider), "RegisterProvider() failed")

	retrieved, err := GetProvider("my-provider")
	require.NoError(t, err, "GetProvider() failed")

	assert.Same(t, provider, retrieved, "GetProvider() returned different instance than registered")
}

func TestFetchCollection_Success(t *testing.T) {
	ResetRuntimeProviderRegistry()

	fetchCalled := false
	provider := &MockRuntimeProvider{
		NameFunc: func() string { return "fetch-provider" },
		FetchFunc: func(_ context.Context, collectionName string, _ *collection_dto.FetchOptions, _ any) error {
			fetchCalled = true
			assert.Equal(t, "blog", collectionName)
			return nil
		},
	}

	require.NoError(t, RegisterProvider(provider), "RegisterProvider() failed")

	var target []any
	err := FetchCollection(context.Background(), "fetch-provider", "blog", nil, &target)
	require.NoError(t, err, "FetchCollection() failed")

	assert.True(t, fetchCalled, "provider Fetch() was not called")
}

func TestFetchCollection_ProviderNotFound(t *testing.T) {
	ResetRuntimeProviderRegistry()

	var target []any
	err := FetchCollection(context.Background(), "nonexistent", "blog", nil, &target)
	assert.Error(t, err, "expected error for nonexistent provider")
}

func TestFetchCollection_ProviderFetchError(t *testing.T) {
	ResetRuntimeProviderRegistry()

	expectedErr := errors.New("fetch failed")
	provider := &MockRuntimeProvider{
		NameFunc: func() string { return "error-provider" },
		FetchFunc: func(_ context.Context, _ string, _ *collection_dto.FetchOptions, _ any) error {
			return expectedErr
		},
	}

	require.NoError(t, RegisterProvider(provider), "RegisterProvider() failed")

	var target []any
	err := FetchCollection(context.Background(), "error-provider", "blog", nil, &target)
	require.Error(t, err, "expected error from provider fetch")

	assert.ErrorIs(t, err, expectedErr)
}

func TestFetchCollection_WithOptions(t *testing.T) {
	ResetRuntimeProviderRegistry()

	var receivedOptions *collection_dto.FetchOptions
	provider := &MockRuntimeProvider{
		NameFunc: func() string { return "options-provider" },
		FetchFunc: func(_ context.Context, _ string, options *collection_dto.FetchOptions, _ any) error {
			receivedOptions = options
			return nil
		},
	}

	require.NoError(t, RegisterProvider(provider), "RegisterProvider() failed")

	options := &collection_dto.FetchOptions{
		Locale: "en-GB",
	}

	var target []any
	err := FetchCollection(context.Background(), "options-provider", "blog", options, &target)
	require.NoError(t, err, "FetchCollection() failed")

	require.NotNil(t, receivedOptions, "provider did not receive options")

	assert.Equal(t, "en-GB", receivedOptions.Locale)
}

func TestDefaultRuntimeProviderRegistry_Register(t *testing.T) {
	ResetRuntimeProviderRegistry()

	registry := NewDefaultRuntimeProviderRegistry()

	provider := &MockRuntimeProvider{
		NameFunc: func() string { return "default-test" },
	}
	err := registry.Register(provider)
	require.NoError(t, err, "Register() failed")

	_, err = GetProvider("default-test")
	assert.NoError(t, err, "provider not accessible via GetProvider")
}

func TestDefaultRuntimeProviderRegistry_Get(t *testing.T) {
	ResetRuntimeProviderRegistry()

	provider := &MockRuntimeProvider{
		NameFunc: func() string { return "get-test" },
	}
	require.NoError(t, RegisterProvider(provider), "RegisterProvider() failed")

	registry := NewDefaultRuntimeProviderRegistry()
	retrieved, err := registry.Get("get-test")
	require.NoError(t, err, "Get() failed")

	assert.Equal(t, "get-test", retrieved.Name())
}

func TestDefaultRuntimeProviderRegistry_List(t *testing.T) {
	ResetRuntimeProviderRegistry()

	providers := []string{"list-a", "list-b", "list-c"}
	for _, name := range providers {
		n := name
		err := RegisterProvider(&MockRuntimeProvider{
			NameFunc: func() string { return n },
		})
		require.NoError(t, err, "RegisterProvider() failed")
	}

	registry := NewDefaultRuntimeProviderRegistry()
	names := registry.List()

	assert.Len(t, names, len(providers))

	for _, expected := range providers {
		assert.Contains(t, names, expected, "expected provider %q in list", expected)
	}
}

func TestDefaultRuntimeProviderRegistry_Has(t *testing.T) {
	ResetRuntimeProviderRegistry()

	registry := NewDefaultRuntimeProviderRegistry()

	assert.False(t, registry.Has("nonexistent"), "Has() returned true for nonexistent provider")

	err := RegisterProvider(&MockRuntimeProvider{
		NameFunc: func() string { return "has-test" },
	})
	require.NoError(t, err, "RegisterProvider() failed")

	assert.True(t, registry.Has("has-test"), "Has() returned false for existing provider")
}

func TestDefaultRuntimeProviderRegistry_Fetch(t *testing.T) {
	ResetRuntimeProviderRegistry()

	fetchCalled := false
	provider := &MockRuntimeProvider{
		NameFunc: func() string { return "registry-fetch" },
		FetchFunc: func(_ context.Context, _ string, _ *collection_dto.FetchOptions, _ any) error {
			fetchCalled = true
			return nil
		},
	}

	require.NoError(t, RegisterProvider(provider), "RegisterProvider() failed")

	registry := NewDefaultRuntimeProviderRegistry()
	var target []any
	err := registry.Fetch(context.Background(), "registry-fetch", "collection", nil, &target)
	require.NoError(t, err, "Fetch() failed")

	assert.True(t, fetchCalled, "provider Fetch() was not called")
}

func TestRegisterProvider_Concurrent(t *testing.T) {
	ResetRuntimeProviderRegistry()

	var wg sync.WaitGroup
	numGoroutines := 50

	for i := range numGoroutines {
		index := i
		wg.Go(func() {
			n := "concurrent-" + string(rune('A'+index%26))
			provider := &MockRuntimeProvider{
				NameFunc: func() string { return n },
			}

			_ = RegisterProvider(provider)
		})
	}

	wg.Wait()

	registry := NewDefaultRuntimeProviderRegistry()
	names := registry.List()
	assert.NotEmpty(t, names, "expected at least one provider to be registered")
}

func TestGetProvider_Concurrent(t *testing.T) {
	ResetRuntimeProviderRegistry()

	err := RegisterProvider(&MockRuntimeProvider{
		NameFunc: func() string { return "concurrent-get" },
	})
	require.NoError(t, err, "RegisterProvider() failed")

	var wg sync.WaitGroup
	numGoroutines := 100

	for range numGoroutines {
		wg.Go(func() {
			provider, err := GetProvider("concurrent-get")
			if !assert.NoError(t, err, "GetProvider() failed") {
				return
			}
			assert.Equal(t, "concurrent-get", provider.Name(), "got wrong provider name")
		})
	}

	wg.Wait()
}

func TestFetchCollection_Concurrent(t *testing.T) {
	ResetRuntimeProviderRegistry()

	var fetchCount int
	var mu sync.Mutex

	provider := &MockRuntimeProvider{
		NameFunc: func() string { return "concurrent-fetch" },
		FetchFunc: func(_ context.Context, _ string, _ *collection_dto.FetchOptions, _ any) error {
			mu.Lock()
			fetchCount++
			mu.Unlock()
			return nil
		},
	}

	require.NoError(t, RegisterProvider(provider), "RegisterProvider() failed")

	var wg sync.WaitGroup
	numGoroutines := 100

	for range numGoroutines {
		wg.Go(func() {
			var target []any
			err := FetchCollection(context.Background(), "concurrent-fetch", "blog", nil, &target)
			assert.NoError(t, err, "FetchCollection() failed")
		})
	}

	wg.Wait()

	mu.Lock()
	got := fetchCount
	mu.Unlock()
	assert.Equal(t, numGoroutines, got)
}

func TestResetRuntimeProviderRegistry(t *testing.T) {
	ResetRuntimeProviderRegistry()

	for _, name := range []string{"reset-a", "reset-b"} {
		n := name
		err := RegisterProvider(&MockRuntimeProvider{
			NameFunc: func() string { return n },
		})
		require.NoError(t, err, "RegisterProvider() failed")
	}

	registry := NewDefaultRuntimeProviderRegistry()
	require.Len(t, registry.List(), 2, "expected 2 providers before reset")

	ResetRuntimeProviderRegistry()

	assert.Empty(t, registry.List(), "expected 0 providers after reset")
}

func TestRegisterProvider_ConcurrentWithReadersLosesNoProvider(t *testing.T) {
	ResetRuntimeProviderRegistry()
	t.Cleanup(ResetRuntimeProviderRegistry)

	const writers = 64

	err := RegisterProvider(&MockRuntimeProvider{NameFunc: func() string { return "base" }})
	require.NoError(t, err, "RegisterProvider() failed")

	stop := make(chan struct{})
	var readers sync.WaitGroup
	for range 4 {
		readers.Go(func() {
			for {
				select {
				case <-stop:
					return
				default:
				}
				if _, err := GetProvider("base"); !assert.NoError(t, err, "a registered provider must stay visible during writes") {
					return
				}
			}
		})
	}

	var writersDone sync.WaitGroup
	for index := range writers {
		writersDone.Go(func() {
			name := fmt.Sprintf("provider-%d", index)
			err := RegisterProvider(&MockRuntimeProvider{NameFunc: func() string { return name }})
			assert.NoError(t, err, "RegisterProvider(%q) failed", name)
		})
	}
	writersDone.Wait()
	close(stop)
	readers.Wait()

	require.Len(t, NewDefaultRuntimeProviderRegistry().List(), writers+1, "unexpected provider count after concurrent registration")

}

func BenchmarkGetProvider_Parallel(b *testing.B) {
	ResetRuntimeProviderRegistry()
	b.Cleanup(ResetRuntimeProviderRegistry)

	for _, name := range []string{"cms", "search", "feeds", "shop"} {
		if err := RegisterProvider(&MockRuntimeProvider{NameFunc: func() string { return name }}); err != nil {
			b.Fatal(err)
		}
	}

	b.ReportAllocs()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			if _, err := GetProvider("search"); err != nil {
				b.Error(err)
				return
			}
		}
	})
}
