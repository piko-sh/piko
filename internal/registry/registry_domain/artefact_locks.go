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
	"hash/fnv"
)

const (
	// artefactLockStripeCount is the number of stripes artefact writes are spread over. Two
	// artefacts that share a stripe only wait for each other, so the count bounds memory
	// without an entry per artefact.
	artefactLockStripeCount = 64
)

// artefactLockStripes serialises the read-modify-write updates of one artefact within
// this process.
//
// UpsertArtefact reads the artefact before its transaction to merge desired profiles and
// resolve variants, so two writers of one artefact that interleave would each write their
// own copy and the later one would drop the other's change, such as a desired profile
// whose compilation task is already queued. Holding the artefact's stripe for the read
// and the transaction keeps them apart.
//
// Each stripe is a channel with room for one token, so a writer waiting for a stripe can
// give up when its context ends.
type artefactLockStripes [artefactLockStripeCount]chan struct{}

// lock takes the stripe for artefactID and returns the function that releases it.
//
// Takes artefactID (string) which identifies the artefact being updated.
//
// Returns func() which releases the stripe and must be called exactly once.
// Returns error when ctx ends before the stripe is free, wrapping the cause of the
// cancellation.
func (stripes *artefactLockStripes) lock(ctx context.Context, artefactID string) (func(), error) {
	hasher := fnv.New32a()
	_, _ = hasher.Write([]byte(artefactID))
	stripe := stripes[hasher.Sum32()%artefactLockStripeCount]
	select {
	case stripe <- struct{}{}:
		return func() { <-stripe }, nil
	case <-ctx.Done():
		return nil, fmt.Errorf("waiting for the update lock of artefact %q: %w", artefactID, context.Cause(ctx))
	}
}

// newArtefactLockStripes creates the stripes, each free to take.
//
// Returns artefactLockStripes which holds one channel per stripe.
func newArtefactLockStripes() artefactLockStripes {
	var stripes artefactLockStripes
	for i := range stripes {
		stripes[i] = make(chan struct{}, 1)
	}
	return stripes
}
