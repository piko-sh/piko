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

package cache_test

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/apitest"
	"piko.sh/piko/wdk/cache"
	"piko.sh/piko/wdk/cache/cache_provider_otter"
)

func TestCacheFacadeAPI(t *testing.T) {

	surface := apitest.Surface{

		"Cache": (*cache.Cache[string, string])(nil),

		"Service": (*cache.Service)(nil),

		"Provider": (*cache.Provider)(nil),

		"ProviderPort": (*cache.ProviderPort[string, string])(nil),

		"Transactional": (*cache.Transactional[string, string])(nil),

		"TransactionCache": (*cache.TransactionCache[string, string])(nil),

		"TransactionOption": cache.TransactionOption(nil),

		"BeginTransaction": cache.BeginTransaction[string, string],

		"WithTransactionClock": cache.WithTransactionClock,

		"EncoderPort": (*cache.EncoderPort[string])(nil),

		"AnyEncoder": (*cache.AnyEncoder)(nil),

		"TransformerPort": (*cache.TransformerPort)(nil),

		"Builder": (*cache.Builder[string, string])(nil),

		"Options":          cache.Options[string, string]{},
		"CauseRejected":    cache.CauseRejected,
		"ErrDoNotStore":    cache.ErrDoNotStore,
		"NoLimit":          cache.NoLimit,
		"ErrEntryTooLarge": cache.ErrEntryTooLarge,

		"Entry": cache.Entry[string, string]{},

		"DeletionEvent": cache.DeletionEvent[string, string]{},

		"Loader": (*cache.Loader[string, string])(nil),

		"LoaderFunc": cache.LoaderFunc[string, string](nil),

		"BulkLoader": (*cache.BulkLoader[string, string])(nil),

		"BulkLoaderFunc": cache.BulkLoaderFunc[string, string](nil),

		"LoadResult": cache.LoadResult[string]{},

		"ExpiryCalculator": (*cache.ExpiryCalculator[string, string])(nil),

		"RefreshCalculator": (*cache.RefreshCalculator[string, string])(nil),

		"Clock": (*cache.Clock)(nil),

		"Logger": (*cache.Logger)(nil),

		"TransformConfig": cache.TransformConfig{},

		"Stats":           cache.Stats{},
		"AggregateWeight": cache.AggregateWeight{},

		"StatsRecorder": (*cache.StatsRecorder)(nil),

		"DeletionCause":     cache.DeletionCause(0),
		"CauseInvalidation": cache.CauseInvalidation,
		"CauseReplacement":  cache.CauseReplacement,
		"CauseOverflow":     cache.CauseOverflow,
		"CauseExpiration":   cache.CauseExpiration,

		"ComputeAction":       cache.ComputeAction(0),
		"ComputeActionSet":    cache.ComputeActionSet,
		"ComputeActionDelete": cache.ComputeActionDelete,
		"ComputeActionNoop":   cache.ComputeActionNoop,

		"TransformerType":        cache.TransformerType(""),
		"TransformerCompression": cache.TransformerCompression,
		"TransformerEncryption":  cache.TransformerEncryption,
		"TransformerCustom":      cache.TransformerCustom,

		"ErrNotFound": cache.ErrNotFound,

		"NewService": cache.NewService,

		"NewCache": cache.NewCache[string, string],

		"NewCacheBuilder": cache.NewCacheBuilder[string, string],

		"GetDefaultService": cache.GetDefaultService,

		"NewCacheFromDefault": cache.NewCacheFromDefault[string, string],

		"NewCacheBuilderFromDefault": cache.NewCacheBuilderFromDefault[string, string],
	}

	apitest.Check(t, surface, filepath.Join("facade_test.golden.yaml"))
}

type facadeCustomer struct {
	Name string
}

type facadeProductID struct {
	SKU string
}

func TestOtterProvider_StructValuesThroughPublicAPI(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	service := cache.NewService("otter")
	require.NoError(t, service.RegisterProvider(ctx, "otter", cache_provider_otter.NewOtterProvider()))

	customers, err := cache.CreateNamespace[string, facadeCustomer](ctx, service, "otter", "customers",
		cache.Options[string, facadeCustomer]{MaximumEntries: 100})
	require.NoError(t, err)
	require.NoError(t, customers.Set(ctx, "c1", facadeCustomer{Name: "Ada"}))
	customer, found, err := customers.GetIfPresent(ctx, "c1")
	require.NoError(t, err)
	assert.True(t, found)
	assert.Equal(t, "Ada", customer.Name)

	builder, err := cache.NewCacheBuilder[facadeProductID, *facadeCustomer](service)
	require.NoError(t, err)
	products, err := builder.Provider("otter").Namespace("products").MaximumEntries(100).Build(ctx)
	require.NoError(t, err)
	require.NoError(t, products.Set(ctx, facadeProductID{SKU: "a"}, &facadeCustomer{Name: "Grace"}))
	product, found, err := products.GetIfPresent(ctx, facadeProductID{SKU: "a"})
	require.NoError(t, err)
	assert.True(t, found)
	assert.Equal(t, "Grace", product.Name)
}

func TestNewCacheWithStructValues(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	service := cache.NewService("otter")
	require.NoError(t, service.RegisterProvider(ctx, "otter", cache_provider_otter.NewOtterProvider()))

	orders, err := cache.NewCache[facadeProductID, facadeCustomer](service, cache.Options[facadeProductID, facadeCustomer]{
		Namespace:      "orders",
		MaximumEntries: 100,
	})
	require.NoError(t, err)
	require.NoError(t, orders.Set(ctx, facadeProductID{SKU: "o1"}, facadeCustomer{Name: "Lin"}))
	order, found, err := orders.GetIfPresent(ctx, facadeProductID{SKU: "o1"})
	require.NoError(t, err)
	assert.True(t, found)
	assert.Equal(t, "Lin", order.Name)
}

func TestBeginTransactionRollsBackThroughPublicAPI(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	service := cache.NewService("otter")
	require.NoError(t, service.RegisterProvider(ctx, "otter", cache_provider_otter.NewOtterProvider()))

	customers, err := cache.CreateNamespace[string, facadeCustomer](ctx, service, "otter", "transactional",
		cache.Options[string, facadeCustomer]{MaximumEntries: 100})
	require.NoError(t, err)
	require.NoError(t, customers.Set(ctx, "kept", facadeCustomer{Name: "Ada"}))

	transaction := cache.BeginTransaction[string, facadeCustomer](ctx, customers, cache.WithTransactionClock(nil))
	require.NoError(t, transaction.Set(ctx, "kept", facadeCustomer{Name: "Changed"}))
	require.NoError(t, transaction.Set(ctx, "added", facadeCustomer{Name: "Grace"}))
	require.NoError(t, transaction.Rollback(ctx))

	kept, found, err := customers.GetIfPresent(ctx, "kept")
	require.NoError(t, err)
	assert.True(t, found)
	assert.Equal(t, "Ada", kept.Name, "rollback restores the earlier value")
	_, found, err = customers.GetIfPresent(ctx, "added")
	require.NoError(t, err)
	assert.False(t, found, "rollback removes keys the transaction added")
}
