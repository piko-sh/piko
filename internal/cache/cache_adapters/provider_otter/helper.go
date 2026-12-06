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

package provider_otter

import (
	"context"
	"fmt"
	"reflect"

	"piko.sh/piko/internal/cache/cache_domain"
	"piko.sh/piko/internal/cache/cache_dto"
	"piko.sh/piko/internal/logger/logger_domain"
)

var (
	// typedFactories holds the namespace constructors for K/V pairs registered through
	// RegisterTypes.
	typedFactories cache_domain.TypedNamespaceFactories[*OtterProvider]
)

// RegisterTypes makes the Otter provider able to create caches for the K/V pair.
//
// Go cannot instantiate a generic function from a type-erased value, so the provider's
// type-erased CreateNamespaceTyped needs each K/V pair to be seen once by code that knows
// the types statically. The public generic entry points in piko.sh/piko/wdk/cache
// (CreateNamespace, NewCache, NewCacheBuilder and their FromDefault variants) call this
// for every K/V they are given, so any comparable key and any value type work through
// them. Calling it again for the same pair is cheap and has no further effect.
func RegisterTypes[K comparable, V any]() {
	cache_domain.RegisterTypedNamespaceFactory(&typedFactories, createNamespaceGeneric[K, V])
}

// createOtterCacheGeneric uses type assertions to call the Otter cache factory with the
// correct types, making it possible to work with type-erased Options[K, V] and still
// create properly typed caches.
//
// Takes provider (*OtterProvider) which owns the namespace.
// Takes namespace (string) which identifies the cache namespace.
// Takes optionsAny (any) which provides type-erased cache options.
//
// Returns any which is the created cache instance.
// Returns error when the K/V pair is unknown or the factory fails to create the cache.
func createOtterCacheGeneric(ctx context.Context, provider *OtterProvider, namespace string, optionsAny any) (any, error) {
	cache, err := callOtterFactory(provider, namespace, optionsAny)
	if err != nil {
		return nil, err
	}

	_, l := logger_domain.From(ctx, log)
	l.Internal(ctx, "Created new Otter namespace",
		logger_domain.String("namespace", namespace))

	return cache, nil
}

// callOtterFactory calls OtterProviderFactory using type assertion on the options
// parameter. Common K/V pairs are handled by a type switch, any pair registered through
// RegisterTypes is handled by its stored constructor, and anything else is an error.
//
// Takes provider (*OtterProvider) which owns the namespace.
// Takes namespace (string) which identifies the cache namespace.
// Takes optionsAny (any) which contains cache options with generic type parameters.
//
// Returns any which is the created cache provider.
// Returns error when the K/V pair is unknown or the factory fails to create the provider.
func callOtterFactory(provider *OtterProvider, namespace string, optionsAny any) (any, error) {
	switch opts := optionsAny.(type) {
	case cache_dto.Options[string, []byte]:
		return OtterProviderFactory[string, []byte](opts)
	case cache_dto.Options[string, string]:
		return OtterProviderFactory[string, string](opts)
	case cache_dto.Options[string, int64]:
		return OtterProviderFactory[string, int64](opts)
	case cache_dto.Options[int, string]:
		return OtterProviderFactory[int, string](opts)
	case cache_dto.Options[string, any]:
		return OtterProviderFactory[string, any](opts)
	case cache_dto.Options[int, int]:
		return OtterProviderFactory[int, int](opts)
	case cache_dto.Options[int, any]:
		return OtterProviderFactory[int, any](opts)
	}
	if created, found, err := typedFactories.Create(provider, namespace, optionsAny); found {
		return created, err
	}
	return nil, unsupportedTypeError(optionsAny)
}

// createNamespaceGeneric builds an Otter cache for one K/V pair. It is the constructor
// RegisterTypes stores for the pair.
//
// Takes options (cache_dto.Options[K, V]) which configures the cache.
//
// Returns cache_domain.Cache[K, V] which is the created cache.
// Returns error when the options are invalid or the cache cannot be created.
func createNamespaceGeneric[K comparable, V any](
	_ *OtterProvider,
	_ string,
	options cache_dto.Options[K, V],
) (cache_domain.Cache[K, V], error) {
	return OtterProviderFactory[K, V](options)
}

// unsupportedTypeError returns the error for a K/V pair that was never registered.
//
// This is reached only when code passes a type-erased options value whose K/V pair was
// not seen by a public wdk/cache generic entry point. Such callers should use those entry
// points, call RegisterTypes for the pair, or register a ProviderFactoryBlueprint via
// cache.RegisterProviderFactory.
//
// Takes optionsAny (any) which is the cache options that no constructor handles.
//
// Returns error which names the unsupported options type.
func unsupportedTypeError(optionsAny any) error {
	return fmt.Errorf(
		"unsupported cache type %v for the otter provider: create the cache through "+
			"piko.sh/piko/wdk/cache (CreateNamespace, NewCache or NewCacheBuilder), which "+
			"registers the key and value types automatically, or register a factory with "+
			"cache.RegisterProviderFactory",
		reflect.TypeOf(optionsAny),
	)
}
