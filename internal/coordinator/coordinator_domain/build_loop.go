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

	// coordinatorShutdownTimeout bounds how long Shutdown waits for the build loop to stop,
	// so a single pathological in-flight build cannot block process shutdown indefinitely.
	coordinatorShutdownTimeout = 30 * time.Second
)

// notifyWaiters signals every waiter for the just-built target.
//
// Waiters are matched by build signature, not by exact content hash, so a waiter whose
// own content edit was coalesced away by a newer same-target edit still receives the
// latest result rather than blocking until the build wait deadline. CompareAndDelete
// claims each waiter exactly once, so no done channel is double-closed.
//
// Takes signature (string) which identifies the target set that was built.
// Takes result (*annotator_dto.ProjectAnnotationResult) which is the build result to pass
// to waiters, nil when the build failed.
// Takes generation (coordinator_dto.BuildGeneration) which is the build's generation.
// Takes err (error) which is any error that occurred during the build.
func (s *coordinatorService) notifyWaiters(
	ctx context.Context,
	signature string,
	result *annotator_dto.ProjectAnnotationResult,
	generation coordinator_dto.BuildGeneration,
	err error,
) {
	notified := 0
	s.waiters.Range(func(key, value any) bool {
		waiter, waiterOK := value.(*buildWaiter)
		if !waiterOK {
			_, wl := logger_domain.From(ctx, log)
			wl.Error("Unexpected type in waiters map, expected *buildWaiter")
			return true
		}
		if waiter.signature != signature {
			return true
		}
		if !s.waiters.CompareAndDelete(key, value) {
			return true
		}
		waiter.result = result
		waiter.generation = generation
		waiter.err = err
		close(waiter.done)
		notified++
		return true
	})

	if notified > 0 {
		_, wl := logger_domain.From(ctx, log)
		wl.Trace("Notified synchronous waiter(s) for build.",
			logger_domain.Int("count", notified),
			logger_domain.String("signature", signature))
	}
}

// notifyAllWaiters releases every registered waiter with err, whatever build it awaits.
// Shutdown uses it so callers blocked in GetOrBuildProject return straight away instead
// of waiting out the build wait deadline.
//
// Takes err (error) which is delivered to each waiter.
func (s *coordinatorService) notifyAllWaiters(ctx context.Context, err error) {
	notified := 0
	s.waiters.Range(func(key, value any) bool {
		waiter, waiterOK := value.(*buildWaiter)
		if !waiterOK || !s.waiters.CompareAndDelete(key, value) {
			return true
		}
		waiter.err = err
		close(waiter.done)
		notified++
		return true
	})

	if notified > 0 {
		_, wl := logger_domain.From(ctx, log)
		wl.Internal("Released build waiters.", logger_domain.Int("count", notified), logger_domain.Error(err))
	}
}

// buildLoop is the sole initiator of builds.
//
// It processes build requests from the rebuild trigger channel in an infinite loop until
// shutdown is signalled.
func (s *coordinatorService) buildLoop(ctx context.Context) {
	defer s.wg.Done()
	loopCtx := context.WithoutCancel(ctx)
	defer goroutine.RecoverPanic(loopCtx, "coordinator.buildLoop")

	loopCtx, bl := logger_domain.From(loopCtx, log)

	for {
		select {
		case <-s.rebuildSignal:
			s.drainPendingBuilds(loopCtx)
		case <-s.shutdown:
			bl.Internal("Coordinator build loop shutting down.")
			return
		}
	}
}

// drainPendingBuilds builds every queued request, newest-per-target, until the queue
// empties.
//
// Each request is built and its waiters notified independently, so a single wake serves
// concurrent edits to many different files. Draining to empty under pendingMu (in
// takeNextPendingBuild) is also the point at which the loop may safely block again: a
// request queued after the final empty read always carries its own wake signal, so no
// build is lost to a coalesced signal.
func (s *coordinatorService) drainPendingBuilds(ctx context.Context) {
	for {
		select {
		case <-s.shutdown:
			return
		default:
		}

		if !s.buildNextPending(ctx) {
			return
		}
	}
}

// inFlightBuild identifies the build the loop is running.
type inFlightBuild struct {
	// signature is the running request's signature.
	signature string

	// inputHash holds the running build's input hash once its sources are prepared.
	inputHash string

	// epoch is the invalidation epoch the build started in.
	epoch uint64
}

// heldRequest is a waiter's request held while the running build hashes its sources.
type heldRequest struct {
	// request is the waiter's request.
	request *coordinator_dto.BuildRequest

	// prepared holds the sources the waiter prepared.
	prepared *preparedSources
}

// isInFlight reports whether the running build matches the request, sources and
// invalidation epoch.
//
// A build with an unknown input hash never matches. The loop clears its marker before
// notifying waiters.
//
// Takes signature (string) which is the request's signature.
// Takes inputHash (string) which is the request's input hash.
//
// Returns bool which is true when that exact build is running.
func (s *coordinatorService) isInFlight(signature, inputHash string) bool {
	running := s.inFlight.Load()
	return running != nil && running.inputHash != "" &&
		running.signature == signature && running.inputHash == inputHash &&
		running.epoch == s.invalidationEpoch.Load()
}

// buildNextPending builds the oldest queued request and notifies its waiters.
//
// Returns bool which is false when the queue was empty.
//
// Concurrent invalidation waits for buildMu, which is held through waiter notification.
func (s *coordinatorService) buildNextPending(ctx context.Context) bool {
	_, bl := logger_domain.From(ctx, log)

	s.buildMu.Lock()
	defer s.buildMu.Unlock()

	request, prepared, found := s.takeNextPendingBuild()
	if !found {
		return false
	}

	bl.Trace("Build loop triggered.")

	if request == nil {
		s.inFlight.Store(nil)
		bl.Warn("Build loop triggered, but no build request was found.")
		return true
	}

	prepared, err := s.preparedForPendingBuild(ctx, request, prepared)
	if err != nil {
		signature := buildRequestSignature(request)
		bl.Error("Build loop failed to calculate input hash", logger_domain.Error(err))

		s.inFlight.Store(nil)
		if s.releaseHeldRequests("") {
			s.wakeBuildLoop(ctx)
		}
		s.notifyWaiters(ctx, signature, nil, coordinator_dto.BuildGeneration{}, fmt.Errorf("calculating build input hash: %w", err))
		return true
	}
	signature := signatureOf(request, prepared)

	s.inFlight.Store(&inFlightBuild{signature: signature, inputHash: prepared.inputHash, epoch: s.invalidationEpoch.Load()})
	if s.releaseHeldRequests(prepared.inputHash) {
		s.wakeBuildLoop(ctx)
	}
	generation := prepared.generation
	buildCtx := withBuildGeneration(withBuildSnapshot(ctx, prepared.snapshot), generation)
	result, buildErr := s.executeBuild(buildCtx, prepared.inputHash, request, prepared.loadContents)

	s.inFlight.Store(nil)
	if errors.Is(buildErr, errSourceChangedDuringBuild) {
		bl.Internal("A source changed during the build; rebuilding over fresh sources", logger_domain.Error(buildErr))
		s.enqueuePreparedBuild(ctx, request, nil)
		s.wakeBuildLoop(ctx)
		return true
	}
	s.notifyWaiters(ctx, signature, result, generation, buildErr)

	if buildErr != nil {
		bl.Error("Asynchronous rebuild failed", logger_domain.Error(buildErr))
	} else {
		bl.Internal("Asynchronous rebuild completed successfully.")
	}
	return true
}

// triggerBuild queues a build and wakes the loop immediately.
//
// Takes request (*coordinator_dto.BuildRequest) which specifies the build to queue.
func (s *coordinatorService) triggerBuild(ctx context.Context, request *coordinator_dto.BuildRequest) {
	s.enqueuePreparedBuild(ctx, request, nil)
	s.signalRebuild(ctx)
}

// enqueueUnlessInFlight queues a prepared request unless a matching build is running.
//
// A request with matching inputs shares the running build. If the running build is still
// hashing its sources, the request waits for the hash comparison.
//
// Takes request (*coordinator_dto.BuildRequest) which selects the build to queue.
// Takes prepared (*preparedSources) which carries its input hash.
//
// Returns bool which reports whether the request entered the queue immediately.
//
// Concurrency: The queue lock protects both the duplicate check and insertion.
func (s *coordinatorService) enqueueUnlessInFlight(ctx context.Context, request *coordinator_dto.BuildRequest, prepared *preparedSources) bool {
	signature := signatureOf(request, prepared)
	s.pendingMu.Lock()
	defer s.pendingMu.Unlock()
	if s.isInFlight(signature, prepared.inputHash) {
		_, tl := logger_domain.From(ctx, log)
		tl.Trace("This exact build is already running; the waiter will be notified by it.")
		return false
	}
	if s.isUnhashedInFlight(signature) {
		s.heldForRunning = append(s.heldForRunning, heldRequest{request: request, prepared: prepared})
		return false
	}
	s.enqueuePreparedLocked(signature, request, prepared)
	return true
}

// isUnhashedInFlight reports whether a matching build in the current epoch is still
// hashing its sources.
//
// Takes signature (string) which is the request's signature.
//
// Returns bool which is true while such a build is preparing its sources.
func (s *coordinatorService) isUnhashedInFlight(signature string) bool {
	running := s.inFlight.Load()
	return running != nil && running.inputHash == "" && running.signature == signature &&
		running.epoch == s.invalidationEpoch.Load()
}

// releaseHeldRequests queues held requests whose inputs the running build does not cover.
//
// Takes inputHash (string) which is the running build's input hash, empty when hashing
// failed (then every held request is queued).
//
// Returns bool which is true when any request was queued.
//
// Concurrency: The queue lock protects held and pending requests during transfer.
func (s *coordinatorService) releaseHeldRequests(inputHash string) bool {
	s.pendingMu.Lock()
	defer s.pendingMu.Unlock()
	queued := false
	for _, held := range s.heldForRunning {
		if inputHash != "" && held.prepared.inputHash == inputHash {
			continue
		}
		s.enqueuePreparedLocked(signatureOf(held.request, held.prepared), held.request, held.prepared)
		queued = true
	}
	s.heldForRunning = nil
	return queued
}

// enqueuePreparedBuild queues a request and its source snapshot.
//
// A newer request with the same signature replaces both the queued request and its
// snapshot.
//
// Takes request (*coordinator_dto.BuildRequest) which specifies the build to queue.
// Takes prepared (*preparedSources) which supplies the source snapshot, or is nil to
// prepare sources on the build loop.
//
// Concurrency: The queue lock protects the request and its snapshot during replacement.
func (s *coordinatorService) enqueuePreparedBuild(ctx context.Context, request *coordinator_dto.BuildRequest, prepared *preparedSources) {
	_, tl := logger_domain.From(ctx, log)
	signature := signatureOf(request, prepared)
	s.pendingMu.Lock()
	superseded := s.enqueuePreparedLocked(signature, request, prepared)
	s.pendingMu.Unlock()
	if superseded {
		tl.Trace("Superseded a queued build request for the same target with a newer one.")
	}
}

// enqueuePreparedLocked queues a request, replacing a queued one with the same signature.
//
// Callers must hold pendingMu.
//
// Takes signature (string) which is the request's signature, computed before the lock.
// Takes request (*coordinator_dto.BuildRequest) which selects the build to queue.
// Takes prepared (*preparedSources) which the build reuses, or nil.
//
// Returns bool which is true when a queued request was replaced.
func (s *coordinatorService) enqueuePreparedLocked(signature string, request *coordinator_dto.BuildRequest, prepared *preparedSources) bool {
	if s.pendingBuilds == nil {
		s.pendingBuilds = make(map[string]*coordinator_dto.BuildRequest)
	}
	if s.pendingPrepared == nil {
		s.pendingPrepared = make(map[*coordinator_dto.BuildRequest]*preparedSources)
	}
	previous, superseded := s.pendingBuilds[signature]
	if superseded {
		delete(s.pendingPrepared, previous)
	}
	if prepared != nil {
		s.pendingPrepared[request] = prepared
	}
	s.pendingBuilds[signature] = request
	if !superseded {
		s.pendingOrder = append(s.pendingOrder, signature)
	}
	return superseded
}

// signalRebuild wakes the build loop without blocking. The wake is coalesced (the signal
// has capacity one), which is safe because the loop drains every pending build per wake:
// a skipped signal is always covered by the pending wake that will drain the just-queued
// request.
func (s *coordinatorService) signalRebuild(ctx context.Context) {
	_, tl := logger_domain.From(ctx, log)
	select {
	case s.rebuildSignal <- struct{}{}:
		tl.Trace("Build loop signalled.")
	default:
		tl.Trace("Build loop already signalled; wake coalesced.")
	}
}

// takeNextPendingBuild removes the oldest queued request, including a queued nil request.
//
// Returns *coordinator_dto.BuildRequest which is the dequeued request and may be nil.
// Returns *preparedSources which holds its prepared sources, or is nil when none were
// queued.
// Returns bool which reports whether a request was dequeued.
//
// Concurrency: The build loop holds buildMu while this method locks the pending queue.
func (s *coordinatorService) takeNextPendingBuild() (*coordinator_dto.BuildRequest, *preparedSources, bool) {
	s.pendingMu.Lock()
	defer s.pendingMu.Unlock()
	for len(s.pendingOrder) > 0 {
		signature := s.pendingOrder[0]
		s.pendingOrder = s.pendingOrder[1:]
		request, queued := s.pendingBuilds[signature]
		if !queued {
			continue
		}
		delete(s.pendingBuilds, signature)
		return s.markDequeuedLocked(signature, request)
	}
	for signature, request := range s.pendingBuilds {
		delete(s.pendingBuilds, signature)
		return s.markDequeuedLocked(signature, request)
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
func (s *coordinatorService) markDequeuedLocked(signature string, request *coordinator_dto.BuildRequest) (*coordinator_dto.BuildRequest, *preparedSources, bool) {
	prepared := s.takePreparedLocked(request)
	inputHash := ""
	if prepared != nil {
		inputHash = prepared.inputHash
	}
	s.inFlight.Store(&inFlightBuild{signature: signature, inputHash: inputHash, epoch: s.invalidationEpoch.Load()})
	return request, prepared, true
}

// takePreparedLocked removes and returns the sources prepared for a request, if any.
//
// Callers must hold pendingMu.
//
// Takes request (*coordinator_dto.BuildRequest) which is the dequeued request.
//
// Returns *preparedSources which is nil when the caller prepared none.
func (s *coordinatorService) takePreparedLocked(request *coordinator_dto.BuildRequest) *preparedSources {
	prepared := s.pendingPrepared[request]
	delete(s.pendingPrepared, request)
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
// resolver. A nil request has an empty signature.
//
// Takes request (*coordinator_dto.BuildRequest) which is identified.
//
// Returns string which holds the fingerprint, or is empty for a nil request.
func buildRequestSignature(request *coordinator_dto.BuildRequest) string {
	if request == nil {
		return ""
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
