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
	"testing"

	"github.com/stretchr/testify/assert"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/coordinator/coordinator_dto"
	"piko.sh/piko/internal/resolver/resolver_domain"
)

func preparedTestEntries() []annotator_dto.EntryPoint {
	return []annotator_dto.EntryPoint{
		{Path: "m/pages/index.pk", IsPage: true, IsPublic: true},
		{Path: "m/partials/card.pk"},
	}
}

func TestPreparedRequestConstructors(t *testing.T) {
	t.Parallel()

	all := preparedTestEntries()
	changed := all[:1]
	resolver := &resolver_domain.MockResolver{GetBaseDirFunc: func() string { return "/module" }}

	testCases := []struct {
		request           coordinator_dto.PreparedRequest
		name              string
		wantKind          coordinator_dto.RequestKind
		wantTargeted      bool
		wantFaultTolerant bool
	}{
		{name: "full", request: coordinator_dto.NewFullBuild(all, "c"), wantKind: coordinator_dto.RequestFull},
		{name: "targeted", request: coordinator_dto.NewTargetedBuild(changed, all, "c"),
			wantKind: coordinator_dto.RequestTargeted, wantTargeted: true},
		{name: "editor", request: coordinator_dto.NewEditorAnalysis(all, resolver, "c"),
			wantKind: coordinator_dto.RequestEditor, wantFaultTolerant: true},
		{name: "editor targeted", request: coordinator_dto.NewEditorTargetedAnalysis(changed, all, resolver, "c"),
			wantKind: coordinator_dto.RequestEditorTargeted, wantTargeted: true, wantFaultTolerant: true},
	}

	fingerprints := make(map[string]string)
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.wantKind, tc.request.BuildRequest().RequestKind())
			assert.Equal(t, tc.wantTargeted, tc.request.BuildRequest().IsTargeted())
			assert.Equal(t, tc.wantFaultTolerant, tc.request.BuildRequest().FaultTolerant)
			assert.Equal(t, tc.wantTargeted, tc.request.BuildRequest().IsTargeted())
		})
		fingerprints[tc.name] = requestFingerprint(tc.request.BuildRequest())
	}
	assert.Len(t, uniqueValues(fingerprints), len(testCases), "every kind fingerprints differently")
}

func TestRequestFingerprintCoversEverySemanticInput(t *testing.T) {
	t.Parallel()

	base := requestFingerprint(coordinator_dto.NewFullBuild(preparedTestEntries(), "c").BuildRequest())
	assert.Equal(t, base, requestFingerprint(coordinator_dto.NewFullBuild(preparedTestEntries(), "other-cause").BuildRequest()),
		"the causation does not change what is built")

	for name, mutate := range map[string]func(*annotator_dto.EntryPoint){
		"error page":   func(e *annotator_dto.EntryPoint) { e.IsErrorPage, e.ErrorStatusCode = true, 404 },
		"email":        func(e *annotator_dto.EntryPoint) { e.IsEmail = true },
		"pdf":          func(e *annotator_dto.EntryPoint) { e.IsPdf = true },
		"public":       func(e *annotator_dto.EntryPoint) { e.IsPublic = false },
		"e2e only":     func(e *annotator_dto.EntryPoint) { e.IsE2EOnly = true },
		"catch-all":    func(e *annotator_dto.EntryPoint) { e.IsCatchAllError = true },
		"status range": func(e *annotator_dto.EntryPoint) { e.ErrorStatusCodeMin = 400 },
	} {
		entries := preparedTestEntries()
		mutate(&entries[0])
		assert.NotEqual(t, base, requestFingerprint(coordinator_dto.NewFullBuild(entries, "c").BuildRequest()),
			"%s must change the fingerprint", name)
	}

	moduleA := &resolver_domain.MockResolver{GetBaseDirFunc: func() string { return "/a" }}
	moduleB := &resolver_domain.MockResolver{GetBaseDirFunc: func() string { return "/b" }}
	assert.NotEqual(t,
		requestFingerprint(coordinator_dto.NewEditorAnalysis(preparedTestEntries(), moduleA, "c").BuildRequest()),
		requestFingerprint(coordinator_dto.NewEditorAnalysis(preparedTestEntries(), moduleB, "c").BuildRequest()),
		"the resolver root must change the fingerprint")
}

func uniqueValues(values map[string]string) map[string]struct{} {
	unique := make(map[string]struct{}, len(values))
	for _, value := range values {
		unique[value] = struct{}{}
	}
	return unique
}

func TestRequestRebuildForWaiter_DoesNotQueueTheBuildAlreadyRunning(t *testing.T) {
	t.Parallel()

	service := newTargetedTestService(&mockAnnotator{})
	request := coordinator_dto.NewFullBuild(preparedTestEntries(), "c").BuildRequest()
	prepared := &preparedSources{inputHash: "hash-1"}

	service.lanes.primary.inFlight.Store(&inFlightBuild{signature: buildRequestSignature(request), inputHash: "hash-1", epoch: service.invalidationEpoch.Load()})
	service.requestRebuildForWaiter(t.Context(), request, prepared)
	assert.Empty(t, service.lanes.primary.pendingOrder, "the running build will notify the waiter")

	service.lanes.primary.inFlight.Store(&inFlightBuild{signature: buildRequestSignature(request), inputHash: "older-hash", epoch: service.invalidationEpoch.Load()})
	service.requestRebuildForWaiter(t.Context(), request, prepared)
	assert.Len(t, service.lanes.primary.pendingOrder, 1, "a running build over older sources does not satisfy the waiter")
}

func TestRequestRebuildForWaiter_HoldsTheRequestUntilTheRunningBuildIsHashed(t *testing.T) {
	t.Parallel()

	service := newTargetedTestService(&mockAnnotator{})
	request := coordinator_dto.NewFullBuild(preparedTestEntries(), "c").BuildRequest()
	running := &inFlightBuild{signature: buildRequestSignature(request), inputHash: "", epoch: service.invalidationEpoch.Load()}

	service.lanes.primary.inFlight.Store(running)
	service.requestRebuildForWaiter(t.Context(), request, &preparedSources{inputHash: "newer-hash"})
	assert.Empty(t, service.lanes.primary.pendingOrder, "the request waits for the running build's hash")
	assert.True(t, service.lanes.primary.releaseHeldRequests("older-hash"), "the running build turned out to cover older sources")
	assert.Len(t, service.lanes.primary.pendingOrder, 1, "so the waiter's own build is queued")

	other := newTargetedTestService(&mockAnnotator{})
	other.lanes.primary.inFlight.Store(&inFlightBuild{signature: buildRequestSignature(request), inputHash: "", epoch: other.invalidationEpoch.Load()})
	other.requestRebuildForWaiter(t.Context(), request, &preparedSources{inputHash: "same-hash"})
	assert.False(t, other.lanes.primary.releaseHeldRequests("same-hash"), "the running build covers the waiter's sources")
	assert.Empty(t, other.lanes.primary.pendingOrder)
}

func TestRequestRebuildForWaiter_QueuesAfterInvalidate(t *testing.T) {
	t.Parallel()

	service := newTargetedTestService(&mockAnnotator{})
	request := coordinator_dto.NewFullBuild(preparedTestEntries(), "c").BuildRequest()
	service.lanes.primary.inFlight.Store(&inFlightBuild{signature: buildRequestSignature(request), inputHash: "hash-1", epoch: service.invalidationEpoch.Load()})

	service.invalidationEpoch.Add(1)
	service.requestRebuildForWaiter(t.Context(), request, &preparedSources{inputHash: "hash-1"})

	assert.Len(t, service.lanes.primary.pendingOrder, 1, "a build overtaken by Invalidate cannot satisfy a waiter that arrived after it")
}
