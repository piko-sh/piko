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
	"sync"
	"sync/atomic"
	"time"

	"piko.sh/piko/internal/coordinator/coordinator_dto"
	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/piko/wdk/clock"
	"piko.sh/piko/wdk/goroutine"
)

// laneAdmission is the outcome of offering a request to a lane.
type laneAdmission uint8

const (
	// admissionQueued means the request entered the lane's queue.
	admissionQueued laneAdmission = iota

	// admissionCovered means the lane's running build serves the request, or the request is
	// held until the running build's input hash is known.
	admissionCovered

	// admissionRetired means the lane was retired. The caller must route again.
	admissionRetired
)

// buildLane queues and runs builds for one module root.
//
// Builds run in FIFO order. A newer request with the same signature can replace a queued
// request. Other module roots can build concurrently under the shared work budget.
type buildLane struct {
	// service owns the waiters, caches, generations and invalidation state shared by the
	// lanes.
	service *coordinatorService

	// debounceTimer schedules the lane's next wake, or nil when none is waiting.
	debounceTimer clock.Timer

	// lastTriggerTime records when the lane was last woken, or zero before the first wake.
	lastTriggerTime time.Time

	// pendingBuilds holds the most recent queued build request per target signature.
	pendingBuilds map[string]*coordinator_dto.BuildRequest

	// pendingPrepared stores the prepared sources for each queued request under pendingMu.
	// Replacing a request drops its snapshot.
	pendingPrepared map[*coordinator_dto.BuildRequest]*preparedSources

	// pendingUnattended holds, under pendingMu, the queued signatures some request without a
	// waiting caller asked for. Their builds are never abandoned.
	pendingUnattended map[string]struct{}

	// inFlight identifies the running build and is nil while the lane is idle.
	inFlight atomic.Pointer[inFlightBuild]

	// rebuildSignal wakes the lane's loop when one or more builds are queued.
	rebuildSignal chan struct{}

	// moduleRoot is the module root the lane serves. The primary lane's may be empty.
	moduleRoot string

	// heldForRunning holds requests that may match the running build once its input hash is
	// known, under pendingMu.
	heldForRunning []heldRequest

	// pendingOrder lists queued build signatures in their original arrival order.
	pendingOrder []string

	// buildMu serialises invalidation with the lane's loop until each build's waiters are
	// notified.
	buildMu sync.Mutex

	// debounceMutex guards the debounce timer and the last trigger time.
	debounceMutex sync.Mutex

	// pendingMu guards the queue, the held requests and the retired flag.
	pendingMu sync.Mutex

	// retired is set, under pendingMu, once the lane stops accepting requests.
	retired bool
}

// newBuildLane creates an empty lane for a module root.
//
// Takes service (*coordinatorService) which owns the shared build state.
// Takes moduleRoot (string) which is the module root the lane serves.
//
// Returns *buildLane which is idle until its loop runs.
func newBuildLane(service *coordinatorService, moduleRoot string) *buildLane {
	return &buildLane{
		service:           service,
		debounceTimer:     nil,
		lastTriggerTime:   time.Time{},
		pendingBuilds:     make(map[string]*coordinator_dto.BuildRequest),
		pendingPrepared:   make(map[*coordinator_dto.BuildRequest]*preparedSources),
		pendingUnattended: make(map[string]struct{}),
		inFlight:          atomic.Pointer[inFlightBuild]{},
		rebuildSignal:     make(chan struct{}, 1),
		moduleRoot:        moduleRoot,
		heldForRunning:    nil,
		pendingOrder:      nil,
		buildMu:           sync.Mutex{},
		debounceMutex:     sync.Mutex{},
		pendingMu:         sync.Mutex{},
		retired:           false,
	}
}

// run is the lane's loop and the sole initiator of its builds.
//
// It drains the queue on every wake until shutdown. A lane with a positive idle timeout
// retires itself once it has stayed idle for that long.
//
// Takes idleTimeout (time.Duration) which is how long an idle lane lives. Zero keeps it
// for the coordinator's lifetime.
func (lane *buildLane) run(ctx context.Context, idleTimeout time.Duration) {
	loopCtx := context.WithoutCancel(ctx)
	defer lane.service.lanes.forget(lane)
	defer goroutine.RecoverPanic(loopCtx, "coordinator.buildLane")

	loopCtx = context.WithValue(loopCtx, buildLaneKey{}, lane == lane.service.lanes.primary)
	loopCtx, bl := logger_domain.From(loopCtx, log)

	for {
		idle, stopIdle := lane.idleTimer(idleTimeout)
		select {
		case <-lane.rebuildSignal:
			stopIdle()
			lane.drainPendingBuilds(loopCtx)
		case <-lane.service.shutdown:
			stopIdle()
			bl.Internal(loopCtx, "Coordinator build lane shutting down.", logger_domain.String("module_root", lane.moduleRoot))
			return
		case <-idle:
			if lane.service.lanes.retire(lane) {
				lane.stopDebounce()
				bl.Internal(loopCtx, "Retired an idle coordinator build lane.", logger_domain.String("module_root", lane.moduleRoot))
				return
			}
		}
	}
}

// idleTimer starts the lane's idle timer.
//
// Takes idleTimeout (time.Duration) which is the idle lifetime, or zero for none.
//
// Returns <-chan time.Time which fires once the lane has been idle for idleTimeout, or is
// nil (never fires) when idleTimeout is zero.
// Returns func() which stops the timer.
func (lane *buildLane) idleTimer(idleTimeout time.Duration) (<-chan time.Time, func()) {
	if idleTimeout <= 0 {
		return nil, func() {}
	}
	timer := lane.service.clock.NewTimer(idleTimeout)
	return timer.C(), func() { timer.Stop() }
}

// isIdleLocked reports whether the lane has nothing queued, held or running.
//
// Callers must hold pendingMu.
//
// Returns bool which is true when the lane may be retired.
func (lane *buildLane) isIdleLocked() bool {
	return len(lane.pendingBuilds) == 0 && len(lane.heldForRunning) == 0 && lane.inFlight.Load() == nil
}

// stopDebounce stops the lane's pending debounced wake, if any.
//
// Concurrency: The debounce lock protects the timer.
func (lane *buildLane) stopDebounce() {
	lane.debounceMutex.Lock()
	defer lane.debounceMutex.Unlock()
	if lane.debounceTimer != nil {
		lane.debounceTimer.Stop()
	}
}

// drainQueue discards the lane's queued requests and pending wake, failing their waiters
// with ErrBuildInvalidated.
//
// Concurrency: acquires pendingMu while clearing the queue, then drains the wake signal.
func (lane *buildLane) drainQueue(ctx context.Context) {
	lane.pendingMu.Lock()
	discarded := make([]string, 0, len(lane.pendingBuilds))
	for signature := range lane.pendingBuilds {
		discarded = append(discarded, signature)
	}
	clear(lane.pendingBuilds)
	clear(lane.pendingPrepared)
	clear(lane.pendingUnattended)
	lane.pendingOrder = nil
	lane.pendingMu.Unlock()

	for _, signature := range discarded {
		lane.service.notifyWaiters(ctx, signature, nil, coordinator_dto.BuildGeneration{}, ErrBuildInvalidated)
	}
	for {
		select {
		case <-lane.rebuildSignal:
		default:
			return
		}
	}
}

// wakeBuildLoop signals the lane's loop straight away when the debounce cooldown has
// elapsed, and otherwise schedules a trailing-edge signal.
//
// Takes debounce (time.Duration) which is the cooldown and trailing wait for this wake.
//
// Concurrency: Concurrent rebuild requests to the lane share its debounce timer.
func (lane *buildLane) wakeBuildLoop(ctx context.Context, debounce time.Duration) {
	ctx, l := logger_domain.From(ctx, log)
	lane.debounceMutex.Lock()
	defer lane.debounceMutex.Unlock()

	service := lane.service
	now := service.clock.Now()
	if lane.lastTriggerTime.IsZero() || now.Sub(lane.lastTriggerTime) > debounce {
		l.Trace(ctx, "Debounce cooldown elapsed (or first trigger). Triggering immediate build.")
		lane.lastTriggerTime = now
		lane.signalRebuild(ctx)
		return
	}

	if lane.debounceTimer != nil {
		lane.debounceTimer.Stop()
	}

	l.Trace(ctx, "Within debounce window. Scheduling trailing-edge rebuild.")
	lane.debounceTimer = service.clock.AfterFunc(debounce, func() {
		l.Trace(ctx, "Trailing-edge debounce timer fired.")
		lane.debounceMutex.Lock()
		defer lane.debounceMutex.Unlock()
		lane.lastTriggerTime = service.clock.Now()
		lane.signalRebuild(ctx)
	})
}

// signalRebuild wakes the lane without blocking. A pending wake covers new requests
// because the lane drains its whole queue.
func (lane *buildLane) signalRebuild(ctx context.Context) {
	_, tl := logger_domain.From(ctx, log)
	select {
	case lane.rebuildSignal <- struct{}{}:
		tl.Trace(ctx, "Build loop signalled.")
	default:
		tl.Trace(ctx, "Build loop already signalled; wake coalesced.")
	}
}
