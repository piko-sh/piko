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

package orchestrator_adapters

import (
	"sync"

	"piko.sh/piko/internal/registry/registry_dto"
)

const (
	// maxRefreshedVariants bounds how many refreshed variants the bridge remembers. When
	// the record is full it starts again, so a variant may be refreshed once more after
	// many other refreshes, which still cannot loop.
	maxRefreshedVariants = 4096
)

// refreshKey identifies one built variant: the artefact, the profile and the content hash
// of the variant that was built.
type refreshKey struct {
	// artefactID identifies the artefact.
	artefactID string

	// profile names the profile the variant was built for.
	profile string

	// contentHash is the hash of the variant's content.
	contentHash string
}

// refreshedVariants records the variants the bridge has already asked to rebuild, so a
// rebuild that produces the same content is never asked for again. It is safe for
// concurrent use.
type refreshedVariants struct {
	// keys holds the recorded variants; guarded by mu.
	keys map[refreshKey]struct{}

	// mu guards keys.
	mu sync.Mutex
}

// contains reports whether a variant has already been refreshed.
//
// Takes key (refreshKey) which identifies the variant.
//
// Returns bool which is true when the variant was recorded.
func (r *refreshedVariants) contains(key refreshKey) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	_, ok := r.keys[key]
	return ok
}

// record notes that a variant has been asked to rebuild.
//
// Takes key (refreshKey) which identifies the variant.
func (r *refreshedVariants) record(key refreshKey) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.keys == nil || len(r.keys) >= maxRefreshedVariants {
		r.keys = make(map[refreshKey]struct{})
	}
	r.keys[key] = struct{}{}
}

// WithReadyVariantRefresh lets the bridge rebuild a READY variant once when optional
// generation metadata is missing for it.
//
// The callback reports whether the variant built for a profile should be rebuilt. It must
// be safe for concurrent use and should return false when it cannot tell, for example when
// it fails to read what it checks. It runs on the bridge's event path, so it should be
// quick. The bridge asks for at most one rebuild for each artefact, profile and content
// hash, so a rebuild that produces the same content is not repeated. The callback is
// checked again after the dispatcher claims the profile's deduplication key.
//
// Takes refresh (func(*registry_dto.ArtefactMeta, string) bool) which reports whether the
// READY variant of the named profile should be rebuilt.
//
// Returns BridgeOption which sets the callback.
func WithReadyVariantRefresh(refresh func(*registry_dto.ArtefactMeta, string) bool) BridgeOption {
	return func(b *ArtefactWorkflowBridge) { b.refreshReadyVariant = refresh }
}

// readyVariantRefresh reports whether the READY variant of a profile should be rebuilt.
//
// Takes artefact (*registry_dto.ArtefactMeta) which is the artefact's current state.
// Takes profile (string) which names the profile.
//
// Returns refreshKey which identifies the variant to record once a rebuild is dispatched.
// Returns bool which is true when the variant should be rebuilt and has not been already.
func (b *ArtefactWorkflowBridge) readyVariantRefresh(artefact *registry_dto.ArtefactMeta, profile string) (refreshKey, bool) {
	if b.refreshReadyVariant == nil {
		return refreshKey{}, false
	}
	variant := findVariantByID(artefact.ActualVariants, profile)
	if variant == nil {
		return refreshKey{}, false
	}
	key := refreshKey{artefactID: artefact.ID, profile: profile, contentHash: variant.ContentHash}
	if b.refreshed.contains(key) {
		return refreshKey{}, false
	}
	return key, b.refreshReadyVariant(artefact, profile)
}

// profileAlreadyReady reports whether a profile's variant is READY and needs no rebuild.
//
// Takes artefact (*registry_dto.ArtefactMeta) which is the artefact's current state.
// Takes statuses (map[string]registry_dto.VariantStatus) which maps variant IDs to their
// status.
// Takes profile (string) which names the profile.
//
// Returns bool which is true when the profile is built and up to date.
func (b *ArtefactWorkflowBridge) profileAlreadyReady(
	artefact *registry_dto.ArtefactMeta,
	statuses map[string]registry_dto.VariantStatus,
	profile string,
) bool {
	if !isProfileAlreadyReady(statuses, profile) {
		return false
	}
	_, refresh := b.readyVariantRefresh(artefact, profile)
	return !refresh
}

// shouldBuildProfile reports whether a profile remains desired, needs building and has
// every dependency READY.
//
// A READY variant needs building only when the refresh callback asks for it. In that
// case the variant is recorded as refreshed, so the same content is not rebuilt again.
//
// Takes artefact (*registry_dto.ArtefactMeta) which is the artefact's current state.
// Takes profile (string) which names the profile.
//
// Returns bool which is true when the profile should be built now.
func (b *ArtefactWorkflowBridge) shouldBuildProfile(artefact *registry_dto.ArtefactMeta, profile string) bool {
	if profileNeedsBuild(artefact, profile) {
		return true
	}
	statuses := buildVariantStatusMap(artefact.ActualVariants)
	if !isProfileAlreadyReady(statuses, profile) {
		return false
	}
	key, wanted := b.readyVariantRefresh(artefact, profile)
	if !wanted || !desiredProfileBuildable(artefact, statuses, profile) {
		return false
	}
	b.refreshed.record(key)
	return true
}
