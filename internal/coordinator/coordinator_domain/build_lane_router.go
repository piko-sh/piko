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
	"slices"
	"strings"
	"sync"
	"time"

	"piko.sh/piko/internal/coordinator/coordinator_dto"
	"piko.sh/piko/wdk/goroutine"
)

const (
	// defaultLaneIdleTimeout is how long a module's lane may stay idle before it is retired.
	// The primary lane is never retired.
	defaultLaneIdleTimeout = 2 * time.Minute
)

// buildLaneRouter routes build requests to one lane per module root.
//
// Requests without a resolver, or whose resolver names the coordinator's own module root,
// use the primary lane, so a one-shot build, which serves a single module, keeps a single
// lane. Lanes for other module roots are created on first use and retired once idle.
type buildLaneRouter struct {
	// service owns the lanes and their goroutines.
	service *coordinatorService

	// primary serves the coordinator's own module root. It lives as long as the coordinator.
	primary *buildLane

	// lanes maps the other module roots to their lanes, under mu.
	lanes map[string]*buildLane

	// startSignal wakes startLanes when laneFor has queued a lane in starting.
	startSignal chan struct{}

	// primaryRoot is the coordinator's own module root, empty when it has none.
	primaryRoot string

	// starting holds the lanes laneFor created that startLanes has not started yet, under
	// mu.
	starting []*buildLane

	// idleTimeout is how long a non-primary lane may stay idle before it is retired.
	idleTimeout time.Duration

	// mu guards lanes, starting and closed.
	mu sync.Mutex

	// closed is set when the coordinator shuts down. No lane starts afterwards.
	closed bool
}

// newBuildLaneRouter creates a router whose primary lane serves the coordinator's own
// module root.
//
// Takes service (*coordinatorService) which owns the lanes.
// Takes primaryRoot (string) which is the coordinator's own module root.
//
// Returns *buildLaneRouter which has only the primary lane.
func newBuildLaneRouter(service *coordinatorService, primaryRoot string) *buildLaneRouter {
	return &buildLaneRouter{
		service:     service,
		primary:     newBuildLane(service, primaryRoot),
		lanes:       make(map[string]*buildLane),
		startSignal: make(chan struct{}, 1),
		starting:    nil,
		primaryRoot: primaryRoot,
		idleTimeout: defaultLaneIdleTimeout,
		mu:          sync.Mutex{},
		closed:      false,
	}
}

// startLanes starts queued build lanes under the coordinator's lifetime context.
//
// Shutdown waits for the starter and its lanes. Requests that trigger a lane do not own
// its lifetime.
func (r *buildLaneRouter) startLanes(ctx context.Context) {
	defer goroutine.RecoverPanic(ctx, "coordinator.buildLaneStarter")
	for {
		select {
		case <-r.startSignal:
			for _, lane := range r.takeStarting() {
				r.service.wg.Go(func() { lane.run(ctx, r.idleTimeout) })
			}
		case <-r.service.shutdown:
			return
		}
	}
}

// takeStarting removes and returns the lanes waiting to start.
//
// Returns []*buildLane which lists the lanes in creation order.
//
// Concurrency: The router lock protects the lane list.
func (r *buildLaneRouter) takeStarting() []*buildLane {
	r.mu.Lock()
	defer r.mu.Unlock()
	starting := r.starting
	r.starting = nil
	return starting
}

// laneFor returns the lane serving a request's module root, starting it when it does not
// exist yet.
//
// Takes request (*coordinator_dto.BuildRequest) which is routed, or nil to use the
// primary lane.
//
// Returns *buildLane which serves the request, falling back to the primary lane during
// shutdown.
//
// Concurrency: The router lock protects the lane map. A new lane is handed to startLanes,
// which starts its goroutine.
func (r *buildLaneRouter) laneFor(request *coordinator_dto.BuildRequest) *buildLane {
	moduleRoot := r.moduleRootOf(request)
	if moduleRoot == "" {
		return r.primary
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return r.primary
	}
	if lane, ok := r.lanes[moduleRoot]; ok {
		return lane
	}
	lane := newBuildLane(r.service, moduleRoot)
	r.lanes[moduleRoot] = lane
	r.starting = append(r.starting, lane)
	select {
	case r.startSignal <- struct{}{}:
	default:
	}
	return lane
}

// moduleRootOf returns the module root a request routes by.
//
// Takes request (*coordinator_dto.BuildRequest) which is routed.
//
// Returns string which is empty for the primary lane.
func (r *buildLaneRouter) moduleRootOf(request *coordinator_dto.BuildRequest) string {
	if request == nil || request.Resolver == nil {
		return ""
	}
	moduleRoot := request.Resolver.GetBaseDir()
	if moduleRoot == r.primaryRoot {
		return ""
	}
	return moduleRoot
}

// retire removes an idle lane so later requests for its module root start a new one.
//
// Takes lane (*buildLane) which asks to be retired.
//
// Returns bool which is false when the lane is the primary lane or has work queued, held
// or running.
//
// Concurrency: Takes the router lock, then the lane's queue lock, so no request can be
// queued on a lane after it is retired.
func (r *buildLaneRouter) retire(lane *buildLane) bool {
	if lane == r.primary {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	lane.pendingMu.Lock()
	defer lane.pendingMu.Unlock()
	if !lane.isIdleLocked() {
		return false
	}
	lane.retired = true
	if r.lanes[lane.moduleRoot] == lane {
		delete(r.lanes, lane.moduleRoot)
	}
	return true
}

// forget removes a lane whose loop has stopped, so later requests for its module root
// start a new one.
//
// Takes lane (*buildLane) which has stopped.
//
// Concurrency: Takes the router lock, then the lane's queue lock.
func (r *buildLaneRouter) forget(lane *buildLane) {
	if lane == r.primary {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	lane.pendingMu.Lock()
	lane.retired = true
	lane.pendingMu.Unlock()
	if r.lanes[lane.moduleRoot] == lane {
		delete(r.lanes, lane.moduleRoot)
	}
}

// all lists live lanes in a consistent locking order, starting with the primary lane and
// sorting the others by module root.
//
// Returns []*buildLane which lists the lanes.
//
// Concurrency: The router lock protects the lane list.
func (r *buildLaneRouter) all() []*buildLane {
	r.mu.Lock()
	defer r.mu.Unlock()
	others := make([]*buildLane, 0, len(r.lanes))
	for _, lane := range r.lanes {
		others = append(others, lane)
	}
	slices.SortFunc(others, func(a, b *buildLane) int { return strings.Compare(a.moduleRoot, b.moduleRoot) })
	return append([]*buildLane{r.primary}, others...)
}

// close stops the router from starting lanes, before the coordinator waits for the
// running ones to stop.
//
// Concurrency: The router lock protects the lane list.
func (r *buildLaneRouter) close() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.closed = true
}

// laneCount returns how many lanes are live, the primary lane included.
//
// Returns int which is the count.
//
// Concurrency: The router lock protects the lane list.
func (r *buildLaneRouter) laneCount() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.lanes) + 1
}
