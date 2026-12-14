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

package inspector_domain

import (
	"context"

	"piko.sh/piko/internal/inspector/inspector_dto"
	"piko.sh/piko/internal/quickpackages"
	"piko.sh/piko/internal/workbudget"
)

// WithWorkBudget shares type-checking and encoding slots across the default loader and
// encoder. Custom loaders and encoders keep their own scheduling.
//
// Takes budget (*workbudget.Budget) which supplies the slots.
//
// Returns TypeBuilderOption which configures the builder.
func WithWorkBudget(budget *workbudget.Budget) TypeBuilderOption {
	return func(m *TypeBuilder) {
		if m.loader == nil {
			m.loader = &defaultLoader{budget: budget}
		}
		if m.encoder == nil {
			m.encoder = &defaultEncoder{budget: budget}
		}
	}
}

// typeCheckLoadOptions uses the request's priority and any slot it already holds when
// scheduling type checks. A request holding a slot does not wait for another.
//
// Takes budget (*workbudget.Budget) which supplies the slots, or nil to keep the loader's
// GOMAXPROCS limit.
//
// Returns quickpackages.LoadOptions which carries the acquirer, and records only the
// definitions the encoder reads.
func typeCheckLoadOptions(ctx context.Context, budget *workbudget.Budget) quickpackages.LoadOptions {
	if budget == nil {
		return quickpackages.LoadOptions{
			AcquireTypeCheckSlot:  nil,
			ExportCacheDirectory:  "",
			RecordDefinitionsOnly: true,
			Scope:                 quickpackages.LoadScopeDirectImports,
			DisableListingCache:   false,

			DisableExportCacheCompression: false,
		}
	}
	return quickpackages.LoadOptions{
		AcquireTypeCheckSlot: func(context.Context) (func(), error) {
			return budget.AcquireSlot(ctx)
		},
		ExportCacheDirectory:  "",
		RecordDefinitionsOnly: true,
		Scope:                 quickpackages.LoadScopeDirectImports,
		DisableListingCache:   false,

		DisableExportCacheCompression: false,
	}
}

// configLoadOptions combines the type-check budget with the configured export cache, its
// compression setting and package load limits.
//
// Takes config (inspector_dto.Config) which names the export data cache and bounds the
// load.
// Takes budget (*workbudget.Budget) which supplies the slots, or nil to keep the loader's
// GOMAXPROCS limit.
//
// Returns quickpackages.LoadOptions which applies the budget and loader settings.
func configLoadOptions(ctx context.Context, config inspector_dto.Config, budget *workbudget.Budget) quickpackages.LoadOptions {
	options := typeCheckLoadOptions(ctx, budget)
	options.ExportCacheDirectory = config.ExportCacheDirectory
	options.DisableListingCache = config.DisableListingCache
	options.DisableExportCacheCompression = config.DisableExportCacheCompression
	return options.WithLimits(
		quickpackages.WithGoListTimeout(config.GoListTimeout),
		quickpackages.WithMaxGoListOutputBytes(config.MaxGoListOutputBytes),
		quickpackages.WithLoadWorkers(config.LoadWorkers),
		quickpackages.WithMaxExportCacheBytes(config.MaxExportCacheBytes),
		quickpackages.WithMaxExportEntryBytes(config.MaxExportEntryBytes),
	)
}
