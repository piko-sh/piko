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

package storage_provider_disk

import (
	"context"

	"piko.sh/piko/internal/storage/storage_adapters/provider_disk"
	"piko.sh/piko/wdk/storage"
)

// Config holds settings for the disk storage provider.
type Config = provider_disk.Config

// Durability selects when the disk provider makes writes durable. Set it through
// Config.Durability.
type Durability = provider_disk.Durability

const (
	// DurabilityImmediate syncs each object and its directory before Put returns. It is the
	// default.
	DurabilityImmediate = provider_disk.DurabilityImmediate

	// DurabilityDeferred postpones filesystem synchronisation until Flush or Close.
	//
	// Writes remain atomic, but a power or kernel failure before the flush may lose them.
	// Platforms without support fall back to DurabilityImmediate.
	DurabilityDeferred = provider_disk.DurabilityDeferred
)

// Flusher makes deferred disk writes durable before shutdown.
//
// The provider returned by NewDiskProvider implements Flusher and flushes on Close. In
// immediate mode Flush does nothing.
type Flusher interface {
	// Flush makes every object written so far durable.
	//
	// Returns error when the filesystem cannot be synced.
	Flush(ctx context.Context) error
}

var (
	_ Flusher = (*provider_disk.DiskProvider)(nil)
)

// NewDiskProvider creates a new disk-based storage provider. It stores objects on the
// local filesystem within the configured base directory.
//
// Takes config (Config) which specifies the storage settings including the base directory
// path.
// Takes opts (...storage.ProviderOption) which provides optional behaviour controls.
//
// Returns storage.ProviderPort which is the configured storage provider ready for use.
// Returns error when the configuration is invalid or the provider cannot be created.
func NewDiskProvider(config Config, opts ...storage.ProviderOption) (storage.ProviderPort, error) {
	return provider_disk.NewDiskProvider(config, opts...)
}
