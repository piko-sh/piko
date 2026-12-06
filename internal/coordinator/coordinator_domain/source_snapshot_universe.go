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

package coordinator_domain

import (
	"context"
	"fmt"

	"piko.sh/piko/internal/inspector/inspector_dto"
	"piko.sh/piko/internal/resolver/resolver_domain"
)

// universeKeyOf returns the type universe key of a build, computing it at most once per
// snapshot.
//
// The key is computed while the request's sources are prepared and carried on the
// snapshot, so the Tier-2 key, the Tier-1 key and every later stage of one request share
// one value.
//
// Takes snapshot (*sourceSnapshot) which carries the key for the request.
// Takes resolver (resolver_domain.ResolverPort) which identifies the module, or is nil.
//
// Returns string which is the key's form for other keys, empty without a fingerprint port
// or resolver.
// Returns error when the type universe cannot be fingerprinted.
func (s *coordinatorService) universeKeyOf(ctx context.Context, snapshot *sourceSnapshot, resolver resolver_domain.ResolverPort) (string, error) {
	if s.typeUniverse == nil || resolver == nil {
		return "", nil
	}
	if key, ok := snapshot.universeKey(); ok {
		return key.String(), nil
	}
	snapshot.stats.universeFingerprints.Add(1)
	key, err := s.typeUniverse.UniverseKey(ctx, resolver.GetBaseDir(), resolver.GetModuleName())
	if err != nil {
		return "", fmt.Errorf("fingerprinting the type universe: %w", err)
	}
	return snapshot.recordUniverseKey(key).String(), nil
}

// universeKey returns the type universe key recorded for the snapshot's request.
//
// Returns inspector_dto.UniverseKey which is the recorded key.
// Returns bool which is false when no key was recorded.
//
// Concurrency: The snapshot lock protects access during concurrent builds.
func (s *sourceSnapshot) universeKey() (inspector_dto.UniverseKey, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.universe == nil {
		return inspector_dto.UniverseKey{}, false
	}
	return *s.universe, true
}

// recordUniverseKey records the request's type universe key unless one is already
// recorded.
//
// Takes key (inspector_dto.UniverseKey) which is the computed key.
//
// Returns inspector_dto.UniverseKey which is the key the snapshot carries.
//
// Concurrency: The snapshot lock protects access during concurrent builds.
func (s *sourceSnapshot) recordUniverseKey(key inspector_dto.UniverseKey) inspector_dto.UniverseKey {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.universe == nil {
		s.universe = &key
	}
	return *s.universe
}
