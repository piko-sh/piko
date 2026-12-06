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

package lsp_domain

import (
	"context"

	"piko.sh/piko/internal/coordinator/coordinator_dto"
	"piko.sh/piko/internal/resolver/resolver_domain"
)

// watchModule asks the attached source index to watch a module's local replace targets.
//
// Takes moduleRoot (string) which holds the module's go.mod.
func (c *DocumentCache) watchModule(ctx context.Context, moduleRoot string) {
	if c.sourceIndex != nil {
		c.sourceIndex.WatchModule(ctx, moduleRoot)
	}
}

// changeSetSince returns the files the attached source index reports changed since a
// version, as a change set for the coordinator.
//
// Takes base (uint64) which is the version the previous analysis's change set extended
// to, or zero for none.
//
// Returns coordinator_dto.ChangeSet which carries no base when the index cannot answer
// for base, so the coordinator compares every file.
// Returns bool which is false when the cache has no index.
func (c *DocumentCache) changeSetSince(base uint64) (coordinator_dto.ChangeSet, bool) {
	if c.sourceIndex == nil {
		return coordinator_dto.ChangeSet{}, false
	}
	paths, head, known := c.sourceIndex.ChangesSince(base)
	if !known || base == 0 {
		return coordinator_dto.ChangeSet{Paths: nil, Base: 0, Head: head}, true
	}
	return coordinator_dto.ChangeSet{Paths: paths, Base: base, Head: head}, true
}

// withChangeSet attaches changes since the module's previous analysis. If the
// coordinator's cached base differs, it compares all files.
//
// Takes request (coordinator_dto.PreparedRequest) which is the analysis request.
// Takes resolver (resolver_domain.ResolverPort) which identifies the module.
//
// Returns coordinator_dto.PreparedRequest which carries the change set when one is known.
// Returns uint64 which is the version the change set extends to.
// Returns bool which is true when a change set was attached.
//
// Concurrency: Safe for concurrent use. Takes the workspace mutex to read the module's
// change base.
func (w *workspace) withChangeSet(
	request coordinator_dto.PreparedRequest,
	resolver resolver_domain.ResolverPort,
) (coordinator_dto.PreparedRequest, uint64, bool) {
	if w.docCache == nil || resolver == nil {
		return request, 0, false
	}
	moduleRoot := resolver.GetBaseDir()
	w.mu.Lock()
	base := w.moduleStateLocked(moduleRoot).changeBase
	w.mu.Unlock()
	changeSet, ok := w.docCache.changeSetSince(base)
	if !ok {
		return request, 0, false
	}
	return request.WithChangeSet(changeSet), changeSet.Head, true
}

// recordChangeBase records the last source-index version covered by a module analysis.
//
// Takes resolver (resolver_domain.ResolverPort) which identifies the module.
// Takes head (uint64) which is the version.
//
// Concurrency: Safe for concurrent use. Takes the workspace mutex.
func (w *workspace) recordChangeBase(resolver resolver_domain.ResolverPort, head uint64) {
	if resolver == nil {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.moduleStateLocked(resolver.GetBaseDir()).changeBase = head
}
