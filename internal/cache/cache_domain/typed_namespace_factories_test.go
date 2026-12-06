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

package cache_domain

import (
	"errors"
	"reflect"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/piko/internal/cache/cache_dto"
)

type typedFactoryTestProvider struct {
	name string
}

type typedFactoryTestValue struct {
	Label string
}

func TestTypedNamespaceFactories_UnregisteredPairIsNotFound(t *testing.T) {
	t.Parallel()

	var registry TypedNamespaceFactories[*typedFactoryTestProvider]

	created, found, err := registry.Create(&typedFactoryTestProvider{}, "ns", cache_dto.Options[string, typedFactoryTestValue]{})

	assert.Nil(t, created)
	assert.False(t, found)
	assert.NoError(t, err)
}

func TestTypedNamespaceFactories_DispatchesToRegisteredPair(t *testing.T) {
	t.Parallel()

	var registry TypedNamespaceFactories[*typedFactoryTestProvider]
	sentinel := errors.New("sentinel")
	var gotProvider, gotNamespace string
	var gotMaximum int
	RegisterTypedNamespaceFactory(&registry, func(provider *typedFactoryTestProvider, namespace string, options cache_dto.Options[string, typedFactoryTestValue]) (Cache[string, typedFactoryTestValue], error) {
		gotProvider = provider.name
		gotNamespace = namespace
		gotMaximum = options.MaximumEntries
		return nil, sentinel
	})
	RegisterTypedNamespaceFactory(&registry, func(*typedFactoryTestProvider, string, cache_dto.Options[string, typedFactoryTestValue]) (Cache[string, typedFactoryTestValue], error) {
		t.Fatal("a repeated registration must keep the first constructor")
		return nil, nil
	})

	_, found, err := registry.Create(&typedFactoryTestProvider{name: "p"}, "customers", cache_dto.Options[string, typedFactoryTestValue]{MaximumEntries: 42})

	require.True(t, found)
	require.ErrorIs(t, err, sentinel)
	assert.Equal(t, "p", gotProvider)
	assert.Equal(t, "customers", gotNamespace)
	assert.Equal(t, 42, gotMaximum)

	_, found, _ = registry.Create(&typedFactoryTestProvider{}, "other", cache_dto.Options[int, typedFactoryTestValue]{})
	assert.False(t, found, "a different key type must not match the registered pair")
}

func TestTypedNamespaceFactories_MismatchedEntryIsReported(t *testing.T) {
	t.Parallel()

	var registry TypedNamespaceFactories[*typedFactoryTestProvider]
	registry.factories.Store(reflect.TypeFor[cache_dto.Options[string, typedFactoryTestValue]](), "not a constructor")

	created, found, err := registry.Create(&typedFactoryTestProvider{}, "ns", cache_dto.Options[string, typedFactoryTestValue]{})

	assert.Nil(t, created)
	assert.True(t, found)
	assert.ErrorIs(t, err, errTypedFactoryMismatch)
}
