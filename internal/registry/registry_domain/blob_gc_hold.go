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
	"fmt"
	"time"
)

const (
	// DefaultBlobGCHoldGrace gives running releases time to republish after a migration
	// removes their artefact layers.
	DefaultBlobGCHoldGrace = 24 * time.Hour
)

// BlobGCHoldStore reports holds on blob garbage collection for stores that support them.
type BlobGCHoldStore interface {
	// LatestBlobGCHold returns when the newest hold was recorded.
	//
	// Returns time.Time which is the hold time.
	// Returns bool which is false when no hold exists.
	// Returns error when the hold cannot be read.
	LatestBlobGCHold(ctx context.Context) (time.Time, bool, error)
}

// WithBlobGCHoldGrace sets how long a recorded hold pauses blob garbage collection.
//
// Takes grace (time.Duration) which sets the pause if positive. Other values leave the
// current grace period unchanged.
//
// Returns RegistryServiceOption which sets the grace period.
func WithBlobGCHoldGrace(grace time.Duration) RegistryServiceOption {
	return func(s *registryService) {
		if grace > 0 {
			s.blobGCHoldGrace = grace
		}
	}
}

// BlobGCHeld reports whether to pause blob garbage collection.
//
// A hold expires at the end of its grace period. Stores without hold support never
// pause collection.
//
// Returns bool which is true during the grace period or if the hold cannot be read.
// Returns error when the store cannot read the latest hold.
func (s *registryService) BlobGCHeld(ctx context.Context) (bool, error) {
	holds, ok := s.metaStore.(BlobGCHoldStore)
	if !ok {
		return false, nil
	}
	heldSince, found, err := holds.LatestBlobGCHold(ctx)
	if err != nil {
		return true, fmt.Errorf("checking the blob GC hold: %w", err)
	}
	if !found {
		return false, nil
	}
	return s.clock.Now().Before(heldSince.Add(s.blobGCHoldGrace)), nil
}
