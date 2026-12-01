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
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/coordinator/coordinator_dto"
	"piko.sh/piko/internal/logger/logger_domain"
)

const (
	// defaultMaxBuildWaitDuration is the default longest time a caller will wait for a build
	// result before timing out. This stops goroutines from waiting forever when debouncing
	// replaces their build request with a newer one.
	defaultMaxBuildWaitDuration = 5 * time.Minute
)

// GetOrBuildProject is the primary synchronous, blocking method for consumers that need a
// build result to proceed.
//
// Actions are auto-discovered from the actions/ directory during annotation.
//
// Takes preparedRequest (coordinator_dto.PreparedRequest) which describes the build.
//
// Returns *annotator_dto.ProjectAnnotationResult which contains the build result, either
// from cache or a fresh build, or nil when there are no entry points to build.
// Returns error when the hash calculation or build fails.
func (s *coordinatorService) GetOrBuildProject(
	ctx context.Context,
	preparedRequest coordinator_dto.PreparedRequest,
) (*annotator_dto.ProjectAnnotationResult, error) {
	outcome, err := s.GetOrBuildGeneration(ctx, preparedRequest)
	return outcome.Result, err
}

// GetOrBuildGeneration retrieves or builds an annotation result with its generation.
//
// Takes preparedRequest (coordinator_dto.PreparedRequest) which describes the build.
//
// Returns coordinator_dto.BuildOutcome which pairs the annotation with its generation, or
// is empty for a request without entry points.
// Returns error when preparing inputs, building or waiting for the result fails.
func (s *coordinatorService) GetOrBuildGeneration(
	ctx context.Context,
	preparedRequest coordinator_dto.PreparedRequest,
) (coordinator_dto.BuildOutcome, error) {
	ctx, l := logger_domain.From(ctx, log)
	ctx, span, l := l.Span(ctx, "CoordinatorService.GetOrBuildGeneration")
	defer span.End()

	request := preparedRequest.BuildRequest()
	if len(request.EntryPoints) == 0 {
		l.Trace(ctx, "Skipping build with no entry points")
		return coordinator_dto.BuildOutcome{}, nil
	}

	prepared, err := s.calculateHashForBuild(ctx, span, request)
	if err != nil {
		return coordinator_dto.BuildOutcome{}, fmt.Errorf("calculating hash for build: %w", err)
	}

	if outcome, hit := s.checkCacheHit(ctx, span, prepared, request); hit {
		return outcome, nil
	}

	return s.waitForBuildResult(ctx, prepared, request)
}

// calculateHashForBuild calculates the input hash, handling context cancellation
// gracefully.
//
// A failure while ctx is done is reported as ctx.Err(), whatever cause the hashing
// wrapped, so a superseded caller sees a cancellation rather than a failed build.
//
// Takes span (trace.Span) which records tracing attributes for the build.
// Takes request (*coordinator_dto.BuildRequest) which describes the build.
//
// Returns *preparedSources which holds the snapshot and the calculated input hash.
// Returns error when hash calculation fails or the context is cancelled.
func (s *coordinatorService) calculateHashForBuild(
	ctx context.Context,
	span trace.Span,
	request *coordinator_dto.BuildRequest,
) (*preparedSources, error) {
	ctx, l := logger_domain.From(ctx, log)
	prepared, err := s.prepareSources(ctx, request)
	if err != nil {
		if errors.Is(err, context.Canceled) || ctx.Err() != nil {
			cause := context.Cause(ctx)
			if cause == nil {
				cause = err
			}
			l.Trace(ctx, "Input hash calculation cancelled (expected during rapid edits).",
				logger_domain.String("cause", cause.Error()))
			return nil, ctx.Err()
		}
		l.ReportError(ctx, span, err, "Failed to calculate input hash")
		return nil, fmt.Errorf("failed to calculate build input hash: %w", err)
	}
	span.SetAttributes(attribute.String("build.input_hash", prepared.inputHash))
	l.Trace(ctx, "Calculated build input hash")
	return prepared, nil
}

// checkCacheHit looks up cached annotation for the prepared sources.
//
// A hit carries the generation assigned to this read of the sources.
//
// Takes span (trace.Span) which records cache status attributes.
// Takes prepared (*preparedSources) which holds the input hash and generation.
// Takes request (*coordinator_dto.BuildRequest) which provides the causation and
// targeting for status updates.
//
// Returns coordinator_dto.BuildOutcome which is the cached result and its generation.
// Returns bool which is false when no cache entry exists.
func (s *coordinatorService) checkCacheHit(
	ctx context.Context,
	span trace.Span,
	prepared *preparedSources,
	request *coordinator_dto.BuildRequest,
) (coordinator_dto.BuildOutcome, bool) {
	ctx, l := logger_domain.From(ctx, log)
	cachedResult, err := s.cache.Get(ctx, prepared.inputHash)
	if err != nil {
		return coordinator_dto.BuildOutcome{}, false
	}
	l.Trace(ctx, "Cache HIT (fast path).")
	span.SetAttributes(attribute.String("cache.status", "HIT"))
	if prepared.snapshot != nil {
		prepared.snapshot.stats.tier2Hits.Add(1)
		reportBuildStats(prepared.snapshot, request)
	}
	s.markReadyFor(withBuildGeneration(ctx, prepared.generation), cachedResult, request)
	return coordinator_dto.BuildOutcome{Result: cachedResult, Generation: prepared.generation}, true
}

// waitForBuildResult registers a waiter and blocks until the build completes or context
// cancels.
//
// Takes prepared (*preparedSources) which identifies the build to wait for and carries
// the snapshot its input hash was derived from, so the build reuses it.
// Takes request (*coordinator_dto.BuildRequest) which is queued if this is the first
// request for these inputs.
//
// Returns coordinator_dto.BuildOutcome which contains the build's result and generation
// when the waiter is notified.
// Returns error when the build fails, the wait ends, the build is invalidated or the
// stored waiter has an unexpected type.
func (s *coordinatorService) waitForBuildResult(
	ctx context.Context,
	prepared *preparedSources,
	request *coordinator_dto.BuildRequest,
) (coordinator_dto.BuildOutcome, error) {
	ctx, l := logger_domain.From(ctx, log)
	inputHash := prepared.inputHash
	waiter := &buildWaiter{
		result:     nil,
		err:        nil,
		done:       make(chan struct{}),
		signature:  signatureOf(request, prepared),
		generation: coordinator_dto.BuildGeneration{},
		callers:    0,
	}
	actualWaiter, loaded := s.joinWaiter(inputHash, waiter)

	if !loaded {
		l.Trace(ctx, "This is the first request for this build hash. Triggering build unless it is already running.")
		s.requestRebuildForWaiter(ctx, request, prepared)
	} else {
		l.Trace(ctx, "Another request for this build hash is already in progress. Waiting.")
	}

	timeout := s.clock.NewTimer(s.maxBuildWaitDuration)
	defer timeout.Stop()

	select {
	case <-actualWaiter.done:
		l.Trace(ctx, "Received build result from waiting channel.")
		return coordinator_dto.BuildOutcome{Result: actualWaiter.result, Generation: actualWaiter.generation}, actualWaiter.err
	case <-ctx.Done():
		l.Trace(ctx, "Caller context cancelled while waiting for build result (expected during rapid edits).")
		s.leaveWaiter(ctx, inputHash, actualWaiter)
		return coordinator_dto.BuildOutcome{}, ctx.Err()
	case <-s.shutdown:
		l.Trace(ctx, "Coordinator shut down while waiting for build result.")
		s.leaveWaiter(ctx, inputHash, actualWaiter)
		return coordinator_dto.BuildOutcome{}, ErrBuildInvalidated
	case <-timeout.C():
		l.Warn(ctx, "Build wait timed out. Request likely superseded by newer build due to debouncing.")
		s.leaveWaiter(ctx, inputHash, actualWaiter)
		return coordinator_dto.BuildOutcome{}, context.DeadlineExceeded
	}
}

// joinWaiter registers a caller on the waiter for inputHash, storing candidate when no
// waiter is registered yet.
//
// Takes inputHash (string) which keys the waiter.
// Takes candidate (*buildWaiter) which is stored when the hash has no waiter.
//
// Returns *buildWaiter which is the waiter the caller now waits on.
// Returns bool which is true when the caller joined an existing waiter.
//
// Concurrency: Holds waitersMu while joining.
func (s *coordinatorService) joinWaiter(inputHash string, candidate *buildWaiter) (*buildWaiter, bool) {
	s.waitersMu.Lock()
	defer s.waitersMu.Unlock()
	waiter, loaded := s.waiters.get(inputHash)
	if !loaded {
		waiter = candidate
		s.waiters.add(inputHash, waiter)
	}
	waiter.callers++
	return waiter, loaded
}

// leaveWaiter withdraws one caller from a shared build.
//
// When the last caller leaves, the waiter is removed and a running editor build with that
// signature is cancelled.
//
// Takes inputHash (string) which keys the waiter.
// Takes waiter (*buildWaiter) which the caller no longer needs.
//
// Concurrency: Holds waitersMu while leaving.
func (s *coordinatorService) leaveWaiter(ctx context.Context, inputHash string, waiter *buildWaiter) {
	s.waitersMu.Lock()
	defer s.waitersMu.Unlock()
	waiter.callers--
	if waiter.callers > 0 {
		return
	}
	if s.waiters.removeIfCurrent(inputHash, waiter) && !s.waiters.hasSignature(waiter.signature) {
		s.abandonUnwaitedBuild(ctx, waiter.signature)
	}
}

// updateStatus records a build's status unless invalidation has overtaken the build.
//
// Only builds of the coordinator's own module, on its primary lane, record the status and
// the last results. A build on another module's lane must never be served as this
// module's last result. A ready result notifies subscribers whatever its lane.
//
// Takes st (state) which is the new build state.
// Takes result (*annotator_dto.ProjectAnnotationResult) which holds the build output.
// Takes buildErr (error) which holds any build failure.
// Takes causationID (string) which tracks the original request.
//
// Concurrency: The coordinator locks its status for the update and releases it before
// notifying subscribers.
func (s *coordinatorService) updateStatus(ctx context.Context, st state, result *annotator_dto.ProjectAnnotationResult, buildErr error, causationID string) {
	if s.isStaleBuild(ctx) {
		_, l := logger_domain.From(ctx, log)
		l.Trace(ctx, "Dropping a status update from a build overtaken by Invalidate.")
		return
	}

	if s.recordsStatus(ctx) {
		s.mu.Lock()
		s.results.record(st, result)
		s.status = buildStatus{
			State:          st,
			Result:         s.results.current,
			LastBuildError: buildErr,
			LastBuildTime:  time.Now(),
		}
		s.mu.Unlock()
	}

	if st == stateReady && result != nil {
		s.publish(ctx, BuildNotification{
			Result:      result,
			CausationID: causationID,
			Generation:  generationOf(ctx),
			Targeted:    false,
		})
	}
}

// buildEpochKey is the context key carrying the invalidation epoch a build started in.
type buildEpochKey struct{}

// buildLaneKey is the context key carrying whether a build runs on the primary lane.
//
// Storing only the flag keeps longer-lived caches and loggers from retaining the build
// lane and its coordinator.
type buildLaneKey struct{}

// recordsStatus reports whether the build runs in the primary lane or outside a lane and
// therefore updates global status.
//
// Returns bool which is false for a build on another module's lane.
func (*coordinatorService) recordsStatus(ctx context.Context) bool {
	primary, onLane := ctx.Value(buildLaneKey{}).(bool)
	return !onLane || primary
}

// isStaleBuild reports whether ctx belongs to a build that started before the latest
// Invalidate, or one abandoned because every caller waiting for it left. Contexts that
// carry no build epoch are stale only when abandoned.
//
// Returns bool which is true when the build's result must not be recorded or published.
func (s *coordinatorService) isStaleBuild(ctx context.Context) bool {
	epoch, ok := ctx.Value(buildEpochKey{}).(uint64)
	return (ok && epoch != s.invalidationEpoch.Load()) || isAbandonedBuild(ctx)
}

// markReady records a successful build and notifies subscribers.
//
// Targeted builds leave the last full-build result unchanged and mark their notifications
// as Targeted.
//
// Takes result (*annotator_dto.ProjectAnnotationResult) which holds the build output.
// Takes causationID (string) which tracks the original request.
// Takes targeted (bool) which is true for a targeted build.
//
// Concurrent status access is protected by mu.
func (s *coordinatorService) markReady(ctx context.Context, result *annotator_dto.ProjectAnnotationResult, causationID string, targeted bool) {
	if !targeted {
		s.updateStatus(ctx, stateReady, result, nil, causationID)
		return
	}
	if s.isStaleBuild(ctx) {
		return
	}

	if s.recordsStatus(ctx) {
		s.mu.Lock()
		s.status = buildStatus{
			State:          stateReady,
			Result:         s.status.Result,
			LastBuildError: nil,
			LastBuildTime:  time.Now(),
		}
		s.mu.Unlock()
	}

	if result != nil {
		s.publish(ctx, BuildNotification{
			Result:      result,
			CausationID: causationID,
			Generation:  generationOf(ctx),
			Targeted:    true,
		})
	}
}

// markReadyWithoutResult marks the build ready and notifies subscribers while retaining
// the last full-build results.
//
// Takes result (*annotator_dto.ProjectAnnotationResult) which holds the build output.
// Takes causationID (string) which identifies the original request.
//
// Concurrency: The coordinator updates the status under mu.
func (s *coordinatorService) markReadyWithoutResult(ctx context.Context, result *annotator_dto.ProjectAnnotationResult, causationID string) {
	if s.isStaleBuild(ctx) {
		return
	}
	if s.recordsStatus(ctx) {
		s.mu.Lock()
		s.status = buildStatus{
			State:          stateReady,
			Result:         s.status.Result,
			LastBuildError: nil,
			LastBuildTime:  time.Now(),
		}
		s.mu.Unlock()
	}
	if result != nil {
		s.publish(ctx, BuildNotification{
			Result:      result,
			CausationID: causationID,
			Generation:  generationOf(ctx),
			Targeted:    false,
		})
	}
}

// keepsResult reports whether the coordinator retains the result and caches it.
//
// Full editor analyses and single-use builds leave ownership with the caller.
//
// Takes request (*coordinator_dto.BuildRequest) which is the build request.
//
// Returns bool which is false for a full editor analysis and a used-once build.
func keepsResult(request *coordinator_dto.BuildRequest) bool {
	return request.RequestKind() != coordinator_dto.RequestEditor && !request.Lifetime.UsedOnce()
}

// withBuildEpoch returns a context recording the invalidation epoch a build started in,
// so status updates made by the build can be dropped once Invalidate has moved past it.
//
// Takes epoch (uint64) which is the epoch the build started in.
//
// Returns context.Context which carries the epoch.
func withBuildEpoch(ctx context.Context, epoch uint64) context.Context {
	return context.WithValue(ctx, buildEpochKey{}, epoch)
}
