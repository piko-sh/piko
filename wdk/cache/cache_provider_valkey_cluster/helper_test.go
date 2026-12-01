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

package cache_provider_valkey_cluster

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/piko/wdk/cache"
)

type registerTypesTestValue struct {
	Name  string
	Count int
}

type registerTypesTestKey struct {
	Tenant string
	ID     int64
}

func newRegisterTypesTestProvider() *ValkeyClusterProvider {
	return &ValkeyClusterProvider{
		caches: make(map[string]any),
		config: Config{Registry: cache.NewEncodingRegistry(nil)},
	}
}

func TestCreateNamespaceTyped_UnregisteredPairNamesRegisterTypes(t *testing.T) {
	t.Parallel()

	provider := newRegisterTypesTestProvider()

	_, err := provider.CreateNamespaceTyped("unregistered", cache.Options[int64, registerTypesTestValue]{})

	require.ErrorIs(t, err, errUnsupportedCacheType)
	assert.Contains(t, err.Error(), "cache_provider_valkey_cluster.RegisterTypes")
}

func TestCreateNamespaceTyped_RegisteredStructValue(t *testing.T) {
	t.Parallel()

	RegisterTypes[string, registerTypesTestValue]()
	RegisterTypes[string, registerTypesTestValue]()
	provider := newRegisterTypesTestProvider()

	created, err := provider.CreateNamespaceTyped("customers", cache.Options[string, registerTypesTestValue]{})

	require.NoError(t, err)
	_, ok := created.(cache.Cache[string, registerTypesTestValue])
	assert.True(t, ok, "expected cache.Cache[string, registerTypesTestValue], got %T", created)
}

func TestCreateNamespaceTyped_RegisteredStructKey(t *testing.T) {
	t.Parallel()

	RegisterTypes[registerTypesTestKey, *registerTypesTestValue]()
	provider := newRegisterTypesTestProvider()

	created, err := provider.CreateNamespaceTyped("by-tenant", cache.Options[registerTypesTestKey, *registerTypesTestValue]{})

	require.NoError(t, err)
	_, ok := created.(cache.Cache[registerTypesTestKey, *registerTypesTestValue])
	assert.True(t, ok, "expected cache.Cache[registerTypesTestKey, *registerTypesTestValue], got %T", created)
}

func TestCreateNamespaceTyped_CounterPairNeedsNoRegistration(t *testing.T) {
	t.Parallel()

	provider := newRegisterTypesTestProvider()

	created, err := provider.CreateNamespaceTyped("counters", cache.Options[string, int64]{})

	require.NoError(t, err)
	_, ok := created.(cache.Cache[string, int64])
	assert.True(t, ok, "expected cache.Cache[string, int64], got %T", created)
}
