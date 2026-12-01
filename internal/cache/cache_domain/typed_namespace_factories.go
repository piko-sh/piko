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
	"fmt"
	"reflect"
	"sync"

	"piko.sh/piko/internal/cache/cache_dto"
)

var (
	// errTypedFactoryMismatch is returned by Create when the entry stored for an options
	// type is not a constructor for the registry's provider type.
	errTypedFactoryMismatch = errors.New("typed namespace factory has an unexpected type")
)

// TypedNamespaceFactories holds, for one provider type P, a namespace constructor for
// each key/value pair that has been registered with RegisterTypedNamespaceFactory.
//
// A provider's CreateNamespaceTyped receives its options type-erased, and Go cannot
// instantiate a generic adapter from a type-erased value. Code that knows K and V
// statically therefore registers a constructor once, and the provider looks it up by the
// dynamic type of the options it receives.
//
// The zero value is ready to use. Safe for concurrent use.
type TypedNamespaceFactories[P any] struct {
	// factories maps the reflect.Type of a cache_dto.Options[K, V] value to a
	// typedNamespaceFactory[P] for that K/V pair.
	factories sync.Map
}

// typedNamespaceFactory creates a namespace for one provider from type-erased options.
type typedNamespaceFactory[P any] func(provider P, namespace string, options any) (any, error)

// RegisterTypedNamespaceFactory records the constructor that creates a namespace with key
// type K and value type V for providers of type P.
//
// Registering the same K/V pair again is cheap and keeps the first constructor.
//
// Takes registry (*TypedNamespaceFactories[P]) which receives the constructor.
// Takes create (func(provider P, namespace string, options cache_dto.Options[K, V])
// (Cache[K, V], error)) which builds the typed namespace.
func RegisterTypedNamespaceFactory[P any, K comparable, V any](
	registry *TypedNamespaceFactories[P],
	create func(provider P, namespace string, options cache_dto.Options[K, V]) (Cache[K, V], error),
) {
	key := reflect.TypeFor[cache_dto.Options[K, V]]()
	if _, ok := registry.factories.Load(key); ok {
		return
	}
	registry.factories.LoadOrStore(key, typedNamespaceFactory[P](func(provider P, namespace string, optionsAny any) (any, error) {
		options, ok := optionsAny.(cache_dto.Options[K, V])
		if !ok {
			return nil, fmt.Errorf("unexpected options type %T", optionsAny)
		}
		return create(provider, namespace, options)
	}))
}

// Create builds a namespace with the constructor registered for the dynamic type of
// options.
//
// Takes provider (P) which is the provider that owns the namespace.
// Takes namespace (string) which names the namespace to create.
// Takes options (any) which is a cache_dto.Options[K, V] value.
//
// Returns any which is the created cache when a constructor was found.
// Returns bool which is false when no constructor is registered for the options type.
// Returns error when the registered constructor fails or the stored entry is not a
// constructor for P.
func (r *TypedNamespaceFactories[P]) Create(provider P, namespace string, options any) (any, bool, error) {
	stored, ok := r.factories.Load(reflect.TypeOf(options))
	if !ok {
		return nil, false, nil
	}
	factory, ok := stored.(typedNamespaceFactory[P])
	if !ok {
		return nil, true, fmt.Errorf("%w: stored %T for options %T", errTypedFactoryMismatch, stored, options)
	}
	created, err := factory(provider, namespace, options)
	return created, true, err
}
