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

	"piko.sh/piko/internal/coordinator/coordinator_dto"
	"piko.sh/piko/internal/logger/logger_domain"
)

// armAbandonment gives the lane's dequeued build its own cancellable context, so shutdown
// can abandon any build, and a build only waiting callers asked for is cancelled once
// they have all left.
//
// An attended build whose callers left while it was queued is cancelled at once.
//
// Returns context.Context which is the build's context.
// Returns bool which is true when the build is attended, so it is abandoned once its
// callers leave.
//
// Concurrency: Holds the coordinator's waitersMu while publishing the cancel function, so
// a caller leaving at the same time either sees it or is seen to have left.
func (lane *buildLane) armAbandonment(ctx context.Context) (context.Context, bool) {
	running := lane.inFlight.Load()
	if running == nil {
		return ctx, false
	}
	buildCtx, abandon := context.WithCancelCause(ctx)
	armed := *running
	armed.abandon = abandon

	service := lane.service
	service.waitersMu.Lock()
	defer service.waitersMu.Unlock()
	lane.inFlight.Store(&armed)
	if service.isShuttingDown() {
		abandon(errCoordinatorShuttingDown)
	} else if running.attended && !service.waiters.hasSignature(running.signature) {
		abandon(errBuildAbandoned)
	}
	return buildCtx, running.attended
}

// markHashed records the running build's input hash once its sources are prepared,
// keeping its abandonment.
//
// Takes signature (string) which is the build's signature.
// Takes inputHash (string) which is its input hash.
func (lane *buildLane) markHashed(signature, inputHash string) {
	hashed := inFlightBuild{
		abandon:   nil,
		signature: signature,
		inputHash: inputHash,
		epoch:     lane.service.invalidationEpoch.Load(),
		attended:  false,
	}
	if running := lane.inFlight.Load(); running != nil {
		hashed.abandon = running.abandon
		hashed.attended = running.attended
	}
	lane.inFlight.Store(&hashed)
}

// abandonIfRunning cancels the lane's running build when it has the signature and may be
// abandoned.
//
// Takes signature (string) which identifies the build nobody waits for.
//
// Returns bool which is true when the running build was cancelled.
func (lane *buildLane) abandonIfRunning(signature string) bool {
	running := lane.inFlight.Load()
	if running == nil || running.abandon == nil || !running.attended || running.signature != signature {
		return false
	}
	running.abandon(errBuildAbandoned)
	return true
}

// abandonForShutdown cancels the lane's running build, attended or not, with
// errCoordinatorShuttingDown, so shutdown does not wait for it to finish.
//
// Concurrency: Holds the coordinator's waitersMu, as armAbandonment does while it
// publishes the cancel function, so a build armed at the same time sees the shutdown.
func (lane *buildLane) abandonForShutdown() {
	lane.service.waitersMu.Lock()
	defer lane.service.waitersMu.Unlock()
	if running := lane.inFlight.Load(); running != nil && running.abandon != nil {
		running.abandon(errCoordinatorShuttingDown)
	}
}

// settleAbandonedBuild reschedules a cancelled build if a new caller still needs its
// result.
//
// Takes signature (string) which is the abandoned build's signature.
// Takes request (*coordinator_dto.BuildRequest) which is the abandoned request.
//
// Concurrency: The waiters and the pending queue are checked under their respective
// locks.
func (lane *buildLane) settleAbandonedBuild(ctx context.Context, signature string, request *coordinator_dto.BuildRequest) {
	ctx, l := logger_domain.From(ctx, log)
	service := lane.service
	if service.isShuttingDown() {
		l.Trace(ctx, "Dropped the result of a build cancelled by shutdown.")
		return
	}
	service.waitersMu.Lock()
	awaited := service.waiters.hasSignature(signature)
	service.waitersMu.Unlock()
	if !awaited {
		l.Trace(ctx, "Dropped the result of a build every waiting caller left.")
		return
	}
	lane.pendingMu.Lock()
	_, queued := lane.pendingBuilds[signature]
	lane.pendingMu.Unlock()
	if queued {
		return
	}
	l.Trace(ctx, "A caller joined a build after it was abandoned; building again.")
	lane.requeueBuild(ctx, request, true)
}

// abandonUnwaitedBuild cancels the running build of a signature nobody waits for any
// more, on whichever lane runs it.
//
// Callers must hold waitersMu and have checked that no waiter has the signature.
//
// Takes signature (string) which identifies the build.
func (s *coordinatorService) abandonUnwaitedBuild(ctx context.Context, signature string) {
	for _, lane := range s.lanes.all() {
		if lane.abandonIfRunning(signature) {
			_, l := logger_domain.From(ctx, log)
			l.Trace(ctx, "Cancelled a build every waiting caller left.")
			return
		}
	}
}

// isShuttingDown reports whether the coordinator has begun shutting down.
//
// Returns bool which is true once shutdown has started.
func (s *coordinatorService) isShuttingDown() bool {
	select {
	case <-s.shutdown:
		return true
	default:
		return false
	}
}

// isAbandonedBuild reports whether ctx belongs to a build cancelled because every caller
// waiting for it left. Such a build's result is neither cached nor published.
//
// Returns bool which is true for an abandoned build.
func isAbandonedBuild(ctx context.Context) bool {
	return errors.Is(context.Cause(ctx), errBuildAbandoned)
}

// buildIsCurrent reports whether a build can cache results without overwriting a later
// invalidation or publishing an abandoned build.
//
// Takes buildEpoch (uint64) which is the invalidation epoch the build started in.
//
// Returns bool which is true when the build's results may be stored.
func (s *coordinatorService) buildIsCurrent(ctx context.Context, buildEpoch uint64) bool {
	return s.invalidationEpoch.Load() == buildEpoch && !isAbandonedBuild(ctx)
}
