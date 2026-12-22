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
package bootstrap

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	cache_provider_mock "piko.sh/piko/internal/cache/cache_adapters/provider_mock"
	cache_adapters_otter "piko.sh/piko/internal/cache/cache_adapters/provider_otter"
	"piko.sh/piko/internal/cache/cache_domain"
)

func TestGetCacheService_DefaultsToOtter(t *testing.T) {
	writeBuildTestProject(t, nil)
	c := NewContainer()

	service, err := c.GetCacheService()

	require.NoError(t, err)
	require.NotNil(t, service)
	again, err := c.GetCacheService()
	require.NoError(t, err)
	assert.Same(t, service, again)
}

func TestGetCacheService_RegisteredProviders(t *testing.T) {
	testCases := []struct {
		name            string
		defaultProvider string
		wantErr         bool
	}{
		{name: "explicit default", defaultProvider: "secondary"},
		{name: "implicit default"},
		{name: "unknown default", defaultProvider: "missing", wantErr: true},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			writeBuildTestProject(t, nil)
			c := NewContainer()
			c.AddCacheProvider("primary", cache_adapters_otter.NewOtterProvider())
			c.AddCacheProvider("secondary", cache_adapters_otter.NewOtterProvider())
			c.SetCacheDefaultProvider(testCase.defaultProvider)

			service, err := c.GetCacheService()

			if testCase.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			require.NotNil(t, service)
		})
	}
}

func TestGetCacheService_RejectsAnUnnamedProvider(t *testing.T) {
	writeBuildTestProject(t, nil)
	c := NewContainer()
	c.AddCacheProvider("", cache_adapters_otter.NewOtterProvider())

	service, err := c.GetCacheService()

	require.Error(t, err)
	assert.NotNil(t, service)
}

func TestGetCacheService_KeepsASuppliedService(t *testing.T) {
	t.Parallel()

	service := cache_domain.NewService(sharedCacheProviderName)
	require.NoError(t, service.RegisterProvider(t.Context(), sharedCacheProviderName, cache_provider_mock.NewMockProvider()))
	t.Cleanup(func() { _ = service.Close(context.Background()) })

	container := NewContainer()
	container.SetCacheService(service)

	got, err := container.GetCacheService()

	require.NoError(t, err)
	assert.Same(t, service, got, "a cache service supplied with WithCacheService must not be replaced")
}
