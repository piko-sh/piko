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
	"errors"
	"fmt"
	"strings"
	"time"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/coordinator/coordinator_dto"
	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/piko/wdk/goroutine"
)

const (
	// defaultDebounceDuration is the default wait time before processing changes.
	defaultDebounceDuration = 750 * time.Millisecond

	// defaultEditorDebounceDuration is the default wait before an editor analysis that
	// arrives within the debounce window of the previous one. The language server already
	// supersedes stale analyses, so the wait only has to outlast the gap between keystrokes
	// of a burst, not a file watcher's burst of events.
	defaultEditorDebounceDuration = 100 * time.Millisecond

	// DefaultShutdownTimeout is the default bound on Shutdown's waits for the build lanes
	// and the persist writer together, so a build or a write that ignores its cancellation
	// cannot block process shutdown indefinitely.
	DefaultShutdownTimeout = 30 * time.Second
)

// notifyWaiters delivers the build result to every waiter with the same target signature.
//
// A waiter whose edit was superseded receives the latest result for its target.
//
// Takes signature (string) which identifies the target set that was built.
// Takes result (*annotator_dto.ProjectAnnotationResult) which is the build result to pass
// to waiters, nil when the build failed.
// Takes generation (coordinator_dto.BuildGeneration) which is the build's generation.
// Takes err (error) which is any error that occurred during the build.
//
// Concurrency: The coordinator unregisters each waiter under waitersMu before releasing
// it.
func (s *coordinatorService) notifyWaiters(
	ctx context.Context,
	signature string,
	result *annotator_dto.ProjectAnnotationResult,
	generation coordinator_dto.BuildGeneration,
	err error,
) {
	s.waitersMu.Lock()
	notified := s.waiters.takeMatching(func(waiter *buildWaiter) bool { return waiter.signature == signature })
	for _, waiter := range notified {
		waiter.result = result
		waiter.generation = generation
		waiter.err = err
		close(waiter.done)
	}
	s.waitersMu.Unlock()

	if len(notified) > 0 {
		_, l := logger_domain.From(ctx, log)
		l.Trace(ctx, "Notified synchronous waiter(s) for build.",
			logger_domain.Int("count", len(notified)),
			logger_domain.String("signature", signature))
	}
}

// notifyAllWaiters releases every registered waiter with the shutdown error.
//
// Takes err (error) which is delivered to each waiter.
//
// Concurrency: Holds waitersMu while taking and releasing the waiters.
func (s *coordinatorService) notifyAllWaiters(ctx context.Context, err error) {
	s.waitersMu.Lock()
	notified := s.waiters.takeMatching(func(*buildWaiter) bool { return true })
	for _, waiter := range notified {
		waiter.err = err
		close(waiter.done)
	}
	s.waitersMu.Unlock()

	if len(notified) > 0 {
		_, l := logger_domain.From(ctx, log)
		l.Internal(ctx, "Released build waiters.", logger_domain.Int("count", len(notified)), logger_domain.Error(err))
	}
}

// startBuildLoop starts the primary lane's loop, the sole initiator of builds for the
// coordinator's own module root, and the starter of the other modules' lanes, each on a
// goroutine tracked by the service's wait group. They run until shutdown is signalled.
func (s *coordinatorService) startBuildLoop(ctx context.Context) {
	s.wg.Go(func() { s.lanes.primary.run(ctx, 0) })
	s.wg.Go(func() { s.lanes.startLanes(ctx) })
}

// drainPendingBuilds builds every queued request, newest-per-target, until the queue
// empties.
//
// Each request is built and its waiters notified independently, so a single wake serves
// concurrent edits to many different files. Draining to empty under pendingMu (in
// takeNextPendingBuild) is also the point at which the loop may safely block again: a
// request queued after the final empty read always carries its own wake signal, so no
// build is lost to a coalesced signal.
func (lane *buildLane) drainPendingBuilds(ctx context.Context) {
	for {
		select {
		case <-lane.service.shutdown:
			return
		default:
		}

		if !lane.buildNextPending(ctx) {
			return
		}
	}
}

// inFlightBuild identifies the build a lane is running.
type inFlightBuild struct {
	// abandon cancels the build with errBuildAbandoned, or nil until the build's context
	// exists and for a build that may not be abandoned.
	abandon context.CancelCauseFunc

	// signature is the running request's signature.
	signature string

	// inputHash holds the running build's input hash once its sources are prepared.
	inputHash string

	// epoch is the invalidation epoch the build started in.
	epoch uint64

	// attended is true for an editor build only waiting callers asked for, which is
	// abandoned once they have all left.
	attended bool
}

// heldRequest is a waiter's request held while the running build hashes its sources.
type heldRequest struct {
	// request is the waiter's request.
	request *coordinator_dto.BuildRequest

	// prepared holds the sources the waiter prepared.
	prepared *preparedSources
}

// isInFlight reports whether the lane's running build matches the request, sources and
// invalidation epoch.
//
// A build with an unknown input hash never matches. The loop clears its marker before
// notifying waiters.
//
// Takes signature (string) which is the request's signature.
// Takes inputHash (string) which is the request's input hash.
//
// Returns bool which is true when that exact build is running.
func (lane *buildLane) isInFlight(signature, inputHash string) bool {
	running := lane.inFlight.Load()
	return running != nil && running.inputHash != "" &&
		running.signature == signature && running.inputHash == inputHash &&
		running.epoch == lane.service.invalidationEpoch.Load()
}

// buildNextPending builds the oldest queued request and notifies its waiters.
//
// Returns bool which is false when the queue was empty.
//
// Concurrency: The lane holds buildMu through waiter notification so invalidation cannot
// overtake the build.
func (lane *buildLane) buildNextPending(ctx context.Context) bool {
	_, bl := logger_domain.From(ctx, log)
	service := lane.service

	lane.buildMu.Lock()
	defer lane.buildMu.Unlock()

	request, prepared, found := lane.takeNextPendingBuild()
	if !found {
		return false
	}

	bl.Trace(ctx, "Build loop triggered.")

	if request == nil {
		lane.inFlight.Store(nil)
		bl.Warn(ctx, "Build loop triggered, but no build request was found.")
		return true
	}

	buildCtx, attended := lane.armAbandonment(ctx)
	prepared, err := service.preparedForPendingBuild(buildCtx, request, prepared)
	if err != nil {
		lane.failPreparation(ctx, buildCtx, request, err)
		return true
	}
	signature := signatureOf(request, prepared)

	lane.markHashed(signature, prepared.inputHash)
	if lane.releaseHeldRequests(prepared.inputHash) {
		lane.wakeBuildLoop(ctx, service.debounceFor(request))
	}
	generation := prepared.generation
	result, buildErr := goroutine.SafeCall1(buildCtx, "coordinator.build", func() (*annotator_dto.ProjectAnnotationResult, error) {
		return service.executeBuild(withBuildGeneration(buildCtx, generation), prepared.inputHash, request, prepared.loadContents, prepared.snapshot)
	})
	if _, panicked := errors.AsType[*goroutine.PanicError](buildErr); panicked {
		buildErr = fmt.Errorf("%w: %w", errBuildPanicked, buildErr)
	}

	lane.inFlight.Store(nil)
	if isAbandonedBuild(buildCtx) {
		lane.settleAbandonedBuild(ctx, signature, request)
		return true
	}
	if errors.Is(buildErr, errSourceChangedDuringBuild) {
		bl.Internal(ctx, "A source changed during the build; rebuilding over fresh sources", logger_domain.Error(buildErr))
		lane.requeueBuild(ctx, request, attended)
		return true
	}
	service.notifyWaiters(ctx, signature, result, generation, buildErr)

	if buildErr != nil {
		bl.Error(ctx, "Asynchronous rebuild failed", logger_domain.Error(buildErr))
	} else {
		bl.Internal(ctx, "Asynchronous rebuild completed successfully.")
	}
	return true
}

// failPreparation ends a build whose sources could not be prepared, failing its waiters
// unless every one of them had already left.
//
// Takes request (*coordinator_dto.BuildRequest) which is the build's request.
// Takes err (error) which is the preparation failure.
func (lane *buildLane) failPreparation(ctx context.Context, buildCtx context.Context, request *coordinator_dto.BuildRequest, err error) {
	ctx, l := logger_domain.From(ctx, log)
	signature := buildRequestSignature(request)
	lane.inFlight.Store(nil)
	if lane.releaseHeldRequests("") {
		lane.wakeBuildLoop(ctx, lane.service.debounceFor(request))
	}
	if isAbandonedBuild(buildCtx) {
		lane.settleAbandonedBuild(ctx, signature, request)
		return
	}
	l.Error(ctx, "Build loop failed to calculate input hash", logger_domain.Error(err))
	lane.service.notifyWaiters(ctx, signature, nil, coordinator_dto.BuildGeneration{}, fmt.Errorf("calculating build input hash: %w", err))
}

// triggerBuild queues a build on its module's lane and wakes that lane immediately.
//
// Takes request (*coordinator_dto.BuildRequest) which specifies the build to queue.
func (s *coordinatorService) triggerBuild(ctx context.Context, request *coordinator_dto.BuildRequest) {
	for {
		lane := s.lanes.laneFor(request)
		if lane.enqueuePreparedBuild(ctx, request, nil) {
			lane.signalRebuild(ctx)
			return
		}
	}
}

// enqueueUnlessInFlight queues a prepared request unless a matching build is running.
//
// A request with matching inputs shares the running build. If the running build is still
// hashing its sources, the request waits for the hash comparison.
//
// Takes request (*coordinator_dto.BuildRequest) which selects the build to queue.
// Takes prepared (*preparedSources) which carries its input hash.
//
// Returns laneAdmission which says whether the request was queued, covered by the running
// build, or refused by a retired lane.
//
// Concurrency: The queue lock protects both the duplicate check and insertion.
func (lane *buildLane) enqueueUnlessInFlight(ctx context.Context, request *coordinator_dto.BuildRequest, prepared *preparedSources) laneAdmission {
	signature := signatureOf(request, prepared)
	lane.pendingMu.Lock()
	defer lane.pendingMu.Unlock()
	if lane.retired {
		return admissionRetired
	}
	if lane.isInFlight(signature, prepared.inputHash) {
		_, tl := logger_domain.From(ctx, log)
		tl.Trace(ctx, "This exact build is already running; the waiter will be notified by it.")
		return admissionCovered
	}
	if lane.isUnhashedInFlight(signature) {
		lane.heldForRunning = append(lane.heldForRunning, heldRequest{request: request, prepared: prepared})
		return admissionCovered
	}
	lane.enqueuePreparedLocked(signature, request, prepared, true)
	return admissionQueued
}

// isUnhashedInFlight reports whether a matching build in the current epoch is still
// hashing its sources.
//
// Takes signature (string) which is the request's signature.
//
// Returns bool which is true while such a build is preparing its sources.
func (lane *buildLane) isUnhashedInFlight(signature string) bool {
	running := lane.inFlight.Load()
	return running != nil && running.inputHash == "" && running.signature == signature &&
		running.epoch == lane.service.invalidationEpoch.Load()
}

// releaseHeldRequests queues held requests whose inputs the running build does not cover.
//
// Takes inputHash (string) which is the running build's input hash, empty when hashing
// failed (then every held request is queued).
//
// Returns bool which is true when any request was queued.
//
// Concurrency: The queue lock protects held and pending requests during transfer.
func (lane *buildLane) releaseHeldRequests(inputHash string) bool {
	lane.pendingMu.Lock()
	defer lane.pendingMu.Unlock()
	queued := false
	for _, held := range lane.heldForRunning {
		if inputHash != "" && held.prepared.inputHash == inputHash {
			continue
		}
		lane.enqueuePreparedLocked(signatureOf(held.request, held.prepared), held.request, held.prepared, true)
		queued = true
	}
	lane.heldForRunning = nil
	return queued
}

// enqueuePreparedBuild queues a prepared request, replacing the pending request and its
// snapshot together under the queue lock.
//
// Takes request (*coordinator_dto.BuildRequest) which specifies the build to queue.
// Takes prepared (*preparedSources) which supplies the source snapshot, or is nil to
// prepare sources on the build loop.
//
// Returns bool which is false when the lane was retired and the request not queued.
func (lane *buildLane) enqueuePreparedBuild(ctx context.Context, request *coordinator_dto.BuildRequest, prepared *preparedSources) bool {
	return lane.enqueueBuild(ctx, request, prepared, false)
}

// requeueBuild queues a build again after its run ended without a result to deliver, and
// wakes the lane.
//
// Takes request (*coordinator_dto.BuildRequest) which is the build to run again.
// Takes attended (bool) which is true when only waiting callers asked for the build.
func (lane *buildLane) requeueBuild(ctx context.Context, request *coordinator_dto.BuildRequest, attended bool) {
	lane.enqueueBuild(ctx, request, nil, attended)
	lane.wakeBuildLoop(ctx, lane.service.debounceFor(request))
}

// enqueueBuild queues a request and its source snapshot.
//
// Takes request (*coordinator_dto.BuildRequest) which specifies the build to queue.
// Takes prepared (*preparedSources) which supplies the source snapshot, or is nil.
// Takes attended (bool) which is true when a waiting caller asked for the build.
//
// Returns bool which is false when the lane was retired and the request not queued.
//
// Concurrency: The queue lock protects the request and its snapshot during replacement.
func (lane *buildLane) enqueueBuild(ctx context.Context, request *coordinator_dto.BuildRequest, prepared *preparedSources, attended bool) bool {
	_, tl := logger_domain.From(ctx, log)
	signature := signatureOf(request, prepared)
	lane.pendingMu.Lock()
	if lane.retired {
		lane.pendingMu.Unlock()
		return false
	}
	superseded := lane.enqueuePreparedLocked(signature, request, prepared, attended)
	lane.pendingMu.Unlock()
	if superseded {
		tl.Trace(ctx, "Superseded a queued build request for the same target with a newer one.")
	}
	return true
}

// enqueuePreparedLocked queues a request, replacing a queued one with the same signature.
//
// A signature queued once without a waiting caller stays unattended until it is dequeued,
// so a waiter's request replacing it cannot make its build abandonable.
//
// Callers must hold pendingMu.
//
// Takes signature (string) which is the request's signature, computed before the lock.
// Takes request (*coordinator_dto.BuildRequest) which selects the build to queue.
// Takes prepared (*preparedSources) which the build reuses, or nil.
// Takes attended (bool) which is true when a waiting caller asked for the build.
//
// Returns bool which is true when a queued request was replaced.
func (lane *buildLane) enqueuePreparedLocked(signature string, request *coordinator_dto.BuildRequest, prepared *preparedSources, attended bool) bool {
	previous, superseded := lane.pendingBuilds[signature]
	if superseded {
		delete(lane.pendingPrepared, previous)
	}
	if prepared != nil {
		lane.pendingPrepared[request] = prepared
	}
	if !attended || !request.RequestKind().IsEditor() {
		lane.pendingUnattended[signature] = struct{}{}
	}
	lane.pendingBuilds[signature] = request
	if !superseded {
		lane.pendingOrder = append(lane.pendingOrder, signature)
	}
	return superseded
}

// takeNextPendingBuild removes the oldest queued request, including a queued nil request.
//
// Returns *coordinator_dto.BuildRequest which is the dequeued request and may be nil.
// Returns *preparedSources which holds its prepared sources, or is nil when none were
// queued.
// Returns bool which reports whether a request was dequeued.
//
// Concurrency: The lane's loop holds buildMu while this method locks the pending queue.
func (lane *buildLane) takeNextPendingBuild() (*coordinator_dto.BuildRequest, *preparedSources, bool) {
	lane.pendingMu.Lock()
	defer lane.pendingMu.Unlock()
	for len(lane.pendingOrder) > 0 {
		signature := lane.pendingOrder[0]
		lane.pendingOrder = lane.pendingOrder[1:]
		request, queued := lane.pendingBuilds[signature]
		if !queued {
			continue
		}
		delete(lane.pendingBuilds, signature)
		return lane.markDequeuedLocked(signature, request)
	}
	for signature, request := range lane.pendingBuilds {
		delete(lane.pendingBuilds, signature)
		return lane.markDequeuedLocked(signature, request)
	}
	return nil, nil, false
}

// markDequeuedLocked marks the dequeued request as running with its prepared input hash,
// if available.
//
// Callers must hold pendingMu.
//
// Takes signature (string) which is the request's signature.
// Takes request (*coordinator_dto.BuildRequest) which was dequeued.
//
// Returns *coordinator_dto.BuildRequest which is request.
// Returns *preparedSources which is nil when the caller prepared none.
// Returns bool which is always true.
func (lane *buildLane) markDequeuedLocked(signature string, request *coordinator_dto.BuildRequest) (*coordinator_dto.BuildRequest, *preparedSources, bool) {
	prepared := lane.takePreparedLocked(request)
	inputHash := ""
	if prepared != nil {
		inputHash = prepared.inputHash
	}
	_, unattended := lane.pendingUnattended[signature]
	delete(lane.pendingUnattended, signature)
	lane.inFlight.Store(&inFlightBuild{
		abandon:   nil,
		signature: signature,
		inputHash: inputHash,
		epoch:     lane.service.invalidationEpoch.Load(),
		attended:  !unattended,
	})
	return request, prepared, true
}

// takePreparedLocked removes and returns the sources prepared for a request, if any.
//
// Callers must hold pendingMu.
//
// Takes request (*coordinator_dto.BuildRequest) which is the dequeued request.
//
// Returns *preparedSources which is nil when the caller prepared none.
func (lane *buildLane) takePreparedLocked(request *coordinator_dto.BuildRequest) *preparedSources {
	prepared := lane.pendingPrepared[request]
	delete(lane.pendingPrepared, request)
	return prepared
}

// preparedForPendingBuild returns the build's prepared sources, preparing them when the
// request arrived without any.
//
// Takes request (*coordinator_dto.BuildRequest) which is the build to run.
// Takes prepared (*preparedSources) which the caller prepared, or nil.
//
// Returns *preparedSources which holds the snapshot and input hash.
// Returns error when preparing fails.
func (s *coordinatorService) preparedForPendingBuild(
	ctx context.Context,
	request *coordinator_dto.BuildRequest,
	prepared *preparedSources,
) (*preparedSources, error) {
	if prepared != nil {
		return prepared, nil
	}
	return s.prepareSources(ctx, request)
}

// buildRequestSignature identifies equivalent build requests independently of file
// contents.
//
// The signature covers targets, classification, request kind, fault tolerance and
// resolver. A single-use request has its own sink and never shares a build. A nil request
// has an empty signature.
//
// Takes request (*coordinator_dto.BuildRequest) which is identified.
//
// Returns string which holds the fingerprint, or is empty for a nil request.
func buildRequestSignature(request *coordinator_dto.BuildRequest) string {
	if request == nil {
		return ""
	}
	if request.Lifetime.UsedOnce() {
		return combineHashes(requestFingerprint(request), fmt.Sprintf("used-once:%p", request))
	}
	return requestFingerprint(request)
}

// entryPointIdentity returns a stable, content-independent identity for one entry point.
// File-backed entry points are identified by their path; virtual (collection-generated)
// pages additionally fold in the collection route identity so distinct virtual pages that
// share a template path do not collide.
//
// Takes entryPoint (annotator_dto.EntryPoint) to identify.
//
// Returns the identity string.
func entryPointIdentity(entryPoint annotator_dto.EntryPoint) string {
	if entryPoint.VirtualPageSource == nil {
		return entryPoint.Path
	}
	source := entryPoint.VirtualPageSource
	return strings.Join([]string{
		entryPoint.Path,
		source.TemplatePath,
		source.CollectionName,
		source.ProviderName,
		source.RouteOverride,
	}, "\x1f")
}
