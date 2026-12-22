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

package registry_domain

import (
	"context"
	"errors"
	"fmt"

	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/piko/internal/registry/registry_dto"
)

var (
	errInvalidBlobBatch = errors.New("invalid blob collection batch")
)

// blobHoldChecker is supported by registries which can pause collection during publication.
type blobHoldChecker interface {
	BlobGCHeld(ctx context.Context) (bool, error)
}

// BlobCollectionHeld keeps the current blobs if a publication hold cannot be read.
func BlobCollectionHeld(ctx context.Context, registry RegistryService) bool {
	checker, ok := registry.(blobHoldChecker)
	if !ok {
		return false
	}

	held, err := checker.BlobGCHeld(ctx)
	if err != nil {
		if ctx.Err() == nil {
			_, l := logger_domain.From(ctx, log)
			l.Warn(ctx, "Could not read the blob GC hold, skipping collection", logger_domain.Error(err))
		}
		return true
	}

	return held
}

// CollectBlobHints processes one batch and returns the numbers popped and deleted.
// A hint can predate a newer release with the same content key.
func CollectBlobHints(ctx context.Context, registry RegistryService, limit int) (popped, deleted int, err error) {
	if err := context.Cause(ctx); err != nil {
		return 0, 0, err
	}
	if registry == nil || limit <= 0 {
		return 0, 0, errInvalidBlobBatch
	}
	if BlobCollectionHeld(ctx, registry) {
		return 0, 0, context.Cause(ctx)
	}

	limit = min(limit, registry_dto.MaxGCHintPageSize)
	hints, err := registry.PopGCHints(ctx, limit)
	if err != nil {
		return 0, 0, fmt.Errorf("popping GC hints: %w", err)
	}

	if len(hints) > limit {
		return 0, 0, fmt.Errorf("%w: got %d hints, requested %d", errInvalidBlobBatch, len(hints), limit)
	}

	popped = len(hints)
	for _, hint := range hints {
		if err := context.Cause(ctx); err != nil {
			return popped, deleted, err
		}
		if collectHint(ctx, registry, hint) {
			deleted++
		}
	}

	return popped, deleted, context.Cause(ctx)
}

// collectHint only deletes a blob whose store and zero reference count are both confirmed.
func collectHint(ctx context.Context, registry RegistryService, hint registry_dto.GCHint) bool {
	ctx, l := logger_domain.From(ctx, log)
	store, err := registry.GetBlobStore(hint.BackendID)
	if err != nil || store == nil {
		l.Warn(ctx, "Blob store unavailable during collection",
			logger_domain.String("backend_id", hint.BackendID), logger_domain.Error(err))
		return false
	}

	count, err := registry.GetBlobRefCount(ctx, hint.StorageKey)
	if err != nil {
		l.Warn(ctx, "Could not confirm blob reference count, keeping the blob",
			logger_domain.String(logKeyStorageKey, hint.StorageKey), logger_domain.Error(err))
		return false
	}
	if count != 0 {
		l.Trace(ctx, "Keeping a referenced blob",
			logger_domain.String(logKeyStorageKey, hint.StorageKey), logger_domain.Int("ref_count", count))
		return false
	}

	if ctx.Err() != nil {
		return false
	}
	if err := store.Delete(ctx, hint.StorageKey); err != nil {
		l.Warn(ctx, "Could not delete an obsolete blob",
			logger_domain.String("backend_id", hint.BackendID),
			logger_domain.String(logKeyStorageKey, hint.StorageKey), logger_domain.Error(err))
		return false
	}

	return true
}
