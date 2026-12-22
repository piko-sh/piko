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
	"context"
	"errors"
	"fmt"
	"math"
	"sync"
	"sync/atomic"
	"time"

	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/piko/internal/orchestrator/orchestrator_domain"
	"piko.sh/piko/wdk/goroutine"
)

const (
	// maintenanceInterval is how often the sweep purges old tasks and expired leases.
	maintenanceInterval = 10 * time.Minute

	// terminalRetention is how long completed and failed tasks are kept.
	terminalRetention = 24 * time.Hour

	// maintenanceBatch caps the tasks purged in one store call and the leases removed in
	// one pass.
	maintenanceBatch = 1000

	// maxPurgeBatches caps the purge batches one maintenance pass runs, bounding the pass
	// while still clearing a backlog the size of the default store capacity.
	maxPurgeBatches = 100
)

var (
	// errMaintenanceTimeout is the cancellation cause recorded when a maintenance pass runs
	// out of time.
	errMaintenanceTimeout = errors.New("store maintenance pass exceeded its timeout")
)

// startupSweepState tracks the startup sweep and the new tasks it must skip.
type startupSweepState struct {
	// remembered holds the IDs of new tasks due in the second of Start that were
	// dispatched while the startup sweep runs. That sweep skips them: they are already
	// published, and because stored times are kept to the second, one dispatched just
	// after Start can look due by then.
	remembered idSet

	// boundary is the first stored time after the second of Start, in Unix nanoseconds.
	// New tasks due before it are remembered while the startup sweep runs.
	boundary atomic.Int64

	// running is true from Start until the startup sweep finishes.
	running atomic.Bool

	// overflowed is set when more tasks were due in the second of Start than remembered
	// may hold.
	overflowed atomic.Bool
}

// idSet is a set of task IDs that is safe for concurrent use.
//
// A Go map with string keys does not allocate when an ID is added once the map has grown,
// and deleting an ID keeps its buckets, so tracking a dispatch costs no allocation in the
// steady state. A sync.Map would box every key.
type idSet struct {
	// ids holds the members; guarded by mu. It is nil until the first add.
	ids map[string]struct{}

	// mu guards ids.
	mu sync.Mutex
}

// add puts an ID in the set.
//
// Takes id (string) which identifies the task.
func (s *idSet) add(id string) {
	s.mu.Lock()
	if s.ids == nil {
		s.ids = make(map[string]struct{})
	}
	s.ids[id] = struct{}{}
	s.mu.Unlock()
}

// addWithin puts an ID in the set unless the set already holds limit members.
//
// Takes id (string) which identifies the task.
// Takes limit (int) which is the most members the set may hold.
//
// Returns bool which is false when the set was full and the ID was not added.
func (s *idSet) addWithin(id string, limit int) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.ids) >= limit {
		return false
	}
	if s.ids == nil {
		s.ids = make(map[string]struct{})
	}
	s.ids[id] = struct{}{}
	return true
}

// remove takes an ID out of the set.
//
// Takes id (string) which identifies the task.
func (s *idSet) remove(id string) {
	s.mu.Lock()
	delete(s.ids, id)
	s.mu.Unlock()
}

// contains reports whether an ID is in the set.
//
// Takes id (string) which identifies the task.
//
// Returns bool which is true when the ID is a member.
func (s *idSet) contains(id string) bool {
	s.mu.Lock()
	_, ok := s.ids[id]
	s.mu.Unlock()
	return ok
}

// release empties the set and frees its memory.
func (s *idSet) release() {
	s.mu.Lock()
	s.ids = nil
	s.mu.Unlock()
}

// RegisterRecurring seeds a recurring task chain when no run is active and restores
// missing runs on subsequent sweeps.
//
// Takes task (orchestrator_domain.RecurringTask) which describes the chain.
//
// Returns error when the first seeding fails for a reason other than a run already being
// scheduled.
//
// Safe for concurrent use; guarded by recurringMu.
func (d *watermillTaskDispatcher) RegisterRecurring(ctx context.Context, task orchestrator_domain.RecurringTask) error {
	d.recurringMu.Lock()
	if d.recurring == nil {
		d.recurring = make(map[string]orchestrator_domain.RecurringTask)
	}
	d.recurring[task.Key] = task
	d.recurringMu.Unlock()
	_, err := d.seedRecurring(ctx, task)
	return err
}

// seedRecurring schedules a recurring task's next run unless one is already active.
//
// Takes task (orchestrator_domain.RecurringTask) which describes the chain.
//
// Returns bool which is true when a run was seeded, meaning the chain had none.
// Returns error when seeding fails.
func (d *watermillTaskDispatcher) seedRecurring(ctx context.Context, task orchestrator_domain.RecurringTask) (bool, error) {
	run := orchestrator_domain.NewTask(task.Executor, task.Payload)
	run.DeduplicationKey = task.Key
	run.Config.Priority = task.Priority
	run.Background = task.Background
	err := d.DispatchDelayed(ctx, run, d.Clock.Now().Add(task.Delay))
	switch {
	case err == nil:
		return true, nil
	case errors.Is(err, orchestrator_domain.ErrDuplicateTask):
		return false, nil
	default:
		return false, fmt.Errorf("seeding recurring task %q: %w", task.Key, err)
	}
}

// keepRecurringAlive seeds every registered recurring chain that has no active run.
//
// Safe for concurrent use; the chains are read under recurringMu.
func (d *watermillTaskDispatcher) keepRecurringAlive(ctx context.Context) {
	ctx, l := logger_domain.From(ctx, log)
	d.recurringMu.Lock()
	chains := make([]orchestrator_domain.RecurringTask, 0, len(d.recurring))
	for _, task := range d.recurring {
		chains = append(chains, task)
	}
	d.recurringMu.Unlock()

	for _, task := range chains {
		seeded, err := d.seedRecurring(ctx, task)
		switch {
		case err != nil:
			l.Warn(ctx, "Failed to check a recurring task chain", logger_domain.String(payloadKeyDeduplicationKey, task.Key), logger_domain.Error(err))
		case seeded:
			orchestrator_domain.RecurringRestartCount.Add(ctx, 1)
			l.Warn(ctx, "Recurring task chain had no scheduled run; seeded it again",
				logger_domain.String(payloadKeyDeduplicationKey, task.Key))
		}
	}
}

// maintainStore removes lapsed node leases and purges completed and failed tasks past
// their retention, at most once per maintenanceInterval.
//
// The pass has its own time budget, separate from the sweep's, so a large backlog cannot
// starve the sweep. The purge repeats while batches come back full, until the budget or
// maxPurgeBatches runs out, so a backlog clears in one pass; a short-lived process, which
// only runs the pass at start, would otherwise remove one batch per run.
func (d *watermillTaskDispatcher) maintainStore(ctx context.Context) {
	if d.TaskStore == nil {
		return
	}
	now := d.Clock.Now()
	last := d.lastMaintenance.Load()
	if last != 0 && now.Sub(time.Unix(0, last)) < maintenanceInterval {
		return
	}
	if !d.lastMaintenance.CompareAndSwap(last, now.UnixNano()) {
		return
	}
	timeout := d.Config.EffectiveMaintenancePassTimeout()
	ctx, cancel := context.WithTimeoutCause(ctx, timeout, errMaintenanceTimeout)
	defer cancel()
	ctx, l := logger_domain.From(ctx, log)

	d.removeExpiredNodes(ctx, now)

	purged, err := d.purgeTerminal(ctx, now.Add(-terminalRetention), now.Add(timeout))
	switch {
	case errors.Is(err, orchestrator_domain.ErrStoreUnsupported):
	case err != nil:
		l.Warn(ctx, "Purging old tasks stopped early; the next pass carries on",
			logger_domain.Int(attributeKeyCount, purged), logger_domain.Error(err))
	case purged > 0:
		l.Internal(ctx, "Purged completed and failed tasks past their retention", logger_domain.Int(attributeKeyCount, purged))
	}
}

// removeExpiredNodes deregisters node leases that lapsed before now, at most
// maintenanceBatch per pass.
//
// Takes now (time.Time) which is when the maintenance pass started.
func (d *watermillTaskDispatcher) removeExpiredNodes(ctx context.Context, now time.Time) {
	ctx, l := logger_domain.From(ctx, log)
	expired, err := d.TaskStore.ListExpiredNodes(ctx, now, maintenanceBatch)
	if err != nil {
		if !errors.Is(err, orchestrator_domain.ErrStoreUnsupported) {
			l.Warn(ctx, "Failed to list expired node leases", logger_domain.Error(err))
		}
		return
	}
	for _, instance := range expired {
		if ctx.Err() != nil {
			l.Warn(ctx, "Stopped removing expired node leases", logger_domain.Error(context.Cause(ctx)))
			return
		}
		if err := d.TaskStore.DeregisterNode(ctx, instance); err != nil {
			l.Warn(ctx, "Failed to remove an expired node lease", logger_domain.String("instance", instance), logger_domain.Error(err))
		}
	}
}

// purgeTerminal deletes completed and failed tasks last written before a cutoff, one
// batch per store call so other writes interleave, until a batch comes back short, the
// context ends, the budget runs out, or maxPurgeBatches have run.
//
// A store may bound how many tasks one call looks at and return a short batch before it
// reaches the cutoff. The next pass then carries on from where the store stopped.
//
// Takes before (time.Time) which is the cutoff.
// Takes budgetEnd (time.Time) which is when, by the dispatcher clock, no further batch
// may start.
//
// Returns int which is the number of tasks deleted.
// Returns error when the context ends, the budget runs out, or a batch fails; the tasks
// deleted before then are still counted.
func (d *watermillTaskDispatcher) purgeTerminal(ctx context.Context, before, budgetEnd time.Time) (int, error) {
	total := 0
	for range maxPurgeBatches {
		if ctx.Err() != nil {
			return total, fmt.Errorf("purging old tasks stopped after deleting %d: %w", total, context.Cause(ctx))
		}
		if !d.Clock.Now().Before(budgetEnd) {
			return total, fmt.Errorf("purging old tasks stopped after deleting %d: %w", total, errMaintenanceTimeout)
		}
		purged, err := d.TaskStore.PurgeTerminal(ctx, before, maintenanceBatch)
		total += purged
		if err != nil {
			return total, fmt.Errorf("purging old tasks stopped after deleting %d: %w", total, err)
		}
		if purged < maintenanceBatch {
			break
		}
	}
	return total, nil
}

// runSweepLoop republishes due tasks at startup and on each sweep interval.
//
// Startup skips references already held by this dispatcher and new tasks it dispatched
// since Start. Later sweeps require two idle intervals, except for local tasks written
// before this process started. Every sweep skips new tasks this dispatcher is still
// dispatching.
//
// Takes heldAtStart (map[string]struct{}) which holds the IDs of the references held at
// start.
// Takes startedAt (time.Time) which is when Start ran. The startup sweep covers only tasks
// due by then, so tasks dispatched after Start are never published twice, even when this
// goroutine starts late.
func (d *watermillTaskDispatcher) runSweepLoop(heldAtStart map[string]struct{}, startedAt time.Time) {
	defer goroutine.RecoverPanic(d.runCtx, "orchestrator.watermillTaskDispatcher.runSweepLoop")

	d.runStartupSweep(heldAtStart, startedAt)

	interval := d.Config.EffectiveSweepInterval()
	if interval < 0 {
		return
	}
	var deadBefore time.Time
	if d.localTransport {
		deadBefore = startedAt.Truncate(time.Second)
	}
	ticker := d.Clock.NewTicker(interval)
	defer ticker.Stop()

	for {
		select {
		case <-ticker.C():
			d.sweepOnce(orchestrator_domain.SweepRequest{
				Through:          time.Time{},
				LastActiveBefore: d.Clock.Now().Add(-2*interval - storedTimePrecision),
				DeadBefore:       deadBefore,
				Redispatch:       nil,
				Exclude:          d.isDispatching,
				After:            orchestrator_domain.SweepCursor{},
				Budget:           0,
			})
		case <-d.runCtx.Done():
			return
		}
	}
}

// runStartupSweep republishes the tasks left due when Start ran, a page at a time while
// the pool has room.
//
// The end of the sweep is deferred, so a panic in a pass still clears the startup state
// before the panic is recovered.
//
// Takes heldAtStart (map[string]struct{}) which holds the IDs of the references held at
// start.
// Takes startedAt (time.Time) which is when Start ran.
func (d *watermillTaskDispatcher) runStartupSweep(heldAtStart map[string]struct{}, startedAt time.Time) {
	defer d.finishStartupSweep()

	pass := d.sweepOnce(d.startupSweepRequest(heldAtStart, startedAt, orchestrator_domain.SweepCursor{}))
	for pass.filled() && d.waitForRoom() {
		pass = d.sweepOnce(d.startupSweepRequest(nil, startedAt, pass.next))
	}
}

// beginStartupSweep marks the startup sweep as running and returns when Start ran.
//
// Until the start time is known every new dispatch is remembered, so none slips past the
// sweep.
//
// Returns time.Time which is when Start ran.
func (d *watermillTaskDispatcher) beginStartupSweep() time.Time {
	d.startupSweep.boundary.Store(math.MaxInt64)
	d.startupSweep.running.Store(true)
	startedAt := d.Clock.Now()
	d.startupSweep.boundary.Store(startupSweepBoundaryOf(startedAt).UnixNano())
	return startedAt
}

// finishStartupSweep marks the startup sweep as over and forgets the tasks dispatched
// while it ran.
//
// It runs on every exit from the startup sweep, including a panic, so the set of
// remembered tasks never outlives the sweep.
func (d *watermillTaskDispatcher) finishStartupSweep() {
	d.startupSweep.running.Store(false)
	d.startupSweep.remembered.release()
	d.startupSwept.Store(true)
	if d.startupSweep.overflowed.Load() {
		ctx, l := logger_domain.From(d.runCtx, log)
		l.Warn(ctx, "More new tasks were due at start than the startup sweep could remember; some may have been published twice",
			logger_domain.Int("limit", d.Config.EffectiveMaxStartupSweepTracked()))
	}
}

// trackNewDispatch marks a new task as being dispatched, so sweeps leave it alone.
//
// While the startup sweep runs, a task due before the end of the stored second of Start is
// also remembered until the sweep ends, because the sweep reads every task due by Start
// and stored times cannot tell such a task apart from one written before Start. Tasks due
// later are never read by the startup sweep and are not remembered. At most
// DispatcherConfig.MaxStartupSweepTracked tasks are remembered; beyond that the startup
// sweep may publish a task twice, which is safe because claims are fenced by attempt.
//
// Takes task (*orchestrator_domain.Task) which is the task being dispatched.
//
// Returns bool which is true when the task was marked and untrackDispatch must be called
// once the dispatch returns.
func (d *watermillTaskDispatcher) trackNewDispatch(task *orchestrator_domain.Task) bool {
	if task.Persisted() {
		return false
	}
	d.dispatching.add(task.ID)
	if d.startupSweep.running.Load() && task.ExecuteAt.UnixNano() < d.startupSweep.boundary.Load() {
		if !d.startupSweep.remembered.addWithin(task.ID, d.Config.EffectiveMaxStartupSweepTracked()) {
			d.startupSweep.overflowed.Store(true)
		}
		if !d.startupSweep.running.Load() {
			d.startupSweep.remembered.remove(task.ID)
		}
	}
	return true
}

// untrackDispatch clears the mark set by trackNewDispatch once the dispatch returns.
//
// Takes id (string) which identifies the task.
func (d *watermillTaskDispatcher) untrackDispatch(id string) {
	d.dispatching.remove(id)
}

// isDispatching reports whether a new task is being stored and published by this
// dispatcher right now, so a sweep must leave it alone.
//
// Takes id (string) which identifies the task.
//
// Returns bool which is true while the task's dispatch is in progress.
func (d *watermillTaskDispatcher) isDispatching(id string) bool {
	return d.dispatching.contains(id)
}

// skipInStartupSweep reports whether the startup sweep must leave a task alone because
// this dispatcher is dispatching it now or dispatched it since Start.
//
// Takes id (string) which identifies the task.
//
// Returns bool which is true when the startup sweep must skip the task.
func (d *watermillTaskDispatcher) skipInStartupSweep(id string) bool {
	return d.isDispatching(id) || d.startupSweep.remembered.contains(id)
}

// startupSweepRequest builds one pass of the startup sweep.
//
// Takes heldAtStart (map[string]struct{}) which holds the IDs of references held at start;
// nil after the first pass.
// Takes startedAt (time.Time) which is when Start ran; only tasks due by then are swept.
// Takes after (orchestrator_domain.SweepCursor) which is where the previous pass stopped.
//
// Returns orchestrator_domain.SweepRequest which skips held tasks and tasks dispatched
// since Start.
func (d *watermillTaskDispatcher) startupSweepRequest(
	heldAtStart map[string]struct{},
	startedAt time.Time,
	after orchestrator_domain.SweepCursor,
) orchestrator_domain.SweepRequest {
	return orchestrator_domain.SweepRequest{
		Through:          startedAt,
		LastActiveBefore: time.Time{},
		DeadBefore:       time.Time{},
		Redispatch:       nil,
		Exclude: func(id string) bool {
			_, held := heldAtStart[id]
			return held || d.skipInStartupSweep(id)
		},
		After:  after,
		Budget: 0,
	}
}

// sweepPass reports one sweep pass.
type sweepPass struct {
	// next is where the pass stopped reading.
	next orchestrator_domain.SweepCursor

	// swept is how many tasks the pass published.
	swept int

	// budget is the most the pass could publish; 0 when it did not run.
	budget int
}

// filled reports whether the pass stopped because it reached its budget, so more tasks
// may be waiting.
//
// Returns bool which is true when the pass published as many tasks as it could.
func (p sweepPass) filled() bool {
	return p.budget > 0 && p.swept >= p.budget
}

// sweepOnce runs a lost-message sweep, then store maintenance with its own budget.
//
// Takes request (orchestrator_domain.SweepRequest) which selects the tasks; the sweep
// sets how they are published and how many.
//
// Returns sweepPass which reports what the sweep published and where it stopped.
func (d *watermillTaskDispatcher) sweepOnce(request orchestrator_domain.SweepRequest) sweepPass {
	pass := d.republishLost(request)
	d.maintainStore(d.runCtx)
	return pass
}

// republishLost runs a lost-message sweep unless held tasks are being published.
//
// Takes request (orchestrator_domain.SweepRequest) which selects the tasks; republishLost
// sets how they are published and how many.
//
// Returns sweepPass which reports what the pass published and where it stopped.
func (d *watermillTaskDispatcher) republishLost(request orchestrator_domain.SweepRequest) sweepPass {
	ctx, cancel := context.WithTimeoutCause(d.runCtx, sweepPassTimeout, errSweepTimeout)
	defer cancel()
	ctx, l := logger_domain.From(ctx, log)

	if settled := d.RetryPendingSettles(ctx); settled > 0 {
		l.Internal(ctx, "Wrote settled tasks whose earlier write failed", logger_domain.Int(attributeKeyCount, settled))
	}
	d.keepRecurringAlive(ctx)
	if d.heldCount() > 0 || d.localOverflow.size() > 0 {
		return sweepPass{next: request.After, swept: 0, budget: 0}
	}

	budget := sweepBudget
	switch {
	case d.localTransport:
		budget = min(budget, d.pool.Free()+d.Config.EffectiveOverflowLimit())
	case d.capacity != nil:
		budget = min(budget, d.capacity.FreeCapacity())
	}
	request.Budget = budget
	request.Redispatch = func(ctx context.Context, task *orchestrator_domain.Task) error {
		return d.dispatch(ctx, task, nil, publishImmediately)
	}
	result, err := d.SweepPending(ctx, request)
	if err != nil && ctx.Err() == nil {
		l.Warn(ctx, "Lost-message sweep failed", logger_domain.Error(err))
	}
	if result.Swept > 0 {
		l.Internal(ctx, "Re-dispatched due tasks whose messages may have been lost", logger_domain.Int(attributeKeyCount, result.Swept))
	}
	return sweepPass{next: result.Next, swept: result.Swept, budget: budget}
}

// waitForRoom waits until nothing is waiting to be published, so another sweep pass can
// run.
//
// Returns bool which is false when the dispatcher stopped first.
func (d *watermillTaskDispatcher) waitForRoom() bool {
	ticker := time.NewTicker(sweepRoomPollInterval)
	defer ticker.Stop()
	for d.heldCount() > 0 || d.localOverflow.size() > 0 {
		select {
		case <-ticker.C:
		case <-d.runCtx.Done():
			return false
		}
	}
	return d.runCtx.Err() == nil
}

// runRecoveryLoop checks for stale tasks at regular intervals.
func (d *watermillTaskDispatcher) runRecoveryLoop() {
	defer goroutine.RecoverPanic(d.runCtx, "orchestrator.runRecoveryLoop")

	ticker := d.Clock.NewTicker(d.Config.RecoveryInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ticker.C():
			d.runRecoverySweep()
		case <-d.runCtx.Done():
			return
		}
	}
}

// runRecoverySweep recovers stale tasks and schedules recovered retries for immediate
// dispatch.
//
// Failures are logged and retried on the next tick.
func (d *watermillTaskDispatcher) runRecoverySweep() {
	ctx, l := logger_domain.From(d.runCtx, log)
	retry, err := d.RecoverStaleTasks(ctx)
	if err != nil {
		l.Warn(ctx, "stale task recovery failed", logger_domain.Error(err))
		return
	}
	d.redispatchRecovered(ctx, retry)
}

// recoverOrphansAtStart recovers the tasks an earlier process left processing, before
// this dispatcher starts running tasks, and dispatches them again.
func (d *watermillTaskDispatcher) recoverOrphansAtStart(ctx context.Context) {
	ctx, l := logger_domain.From(ctx, log)
	retry, err := d.RecoverOrphansAtStart(ctx)
	if err != nil {
		l.Warn(ctx, "Recovering tasks left processing by an earlier run failed", logger_domain.Error(err))
		return
	}
	d.redispatchRecovered(ctx, retry)
}

// redispatchRecovered hands tasks recovery moved back to RETRYING to the delayed
// publisher, which dispatches them straight away and keeps retrying a dispatch that fails
// transiently.
//
// Takes retry ([]*orchestrator_domain.Task) which holds the recovered tasks.
func (d *watermillTaskDispatcher) redispatchRecovered(ctx context.Context, retry []*orchestrator_domain.Task) {
	ctx, l := logger_domain.From(ctx, log)
	scheduled := 0
	now := d.Clock.Now()
	for _, task := range retry {
		if ctx.Err() != nil {
			break
		}
		task.ExecuteAt = now
		task.ScheduledExecuteAt = now
		if scheduleErr := d.DelayedPublisher.Schedule(ctx, task); scheduleErr != nil {
			l.Warn(ctx, "Failed to schedule recovered task for dispatch",
				logger_domain.String(attributeKeyTaskID, task.ID),
				logger_domain.Error(scheduleErr))
			continue
		}
		scheduled++
	}

	if scheduled > 0 {
		l.Internal(ctx, "Scheduled recovered tasks for dispatch", logger_domain.Int(attributeKeyCount, scheduled))
	}
}

// startupSweepBoundaryOf returns the first stored time after the second in which Start ran.
//
// A task due at or after it is not read by the startup sweep, whatever precision the
// store keeps times to.
//
// Takes startedAt (time.Time) which is when Start ran.
//
// Returns time.Time which is the start of the next stored second.
func startupSweepBoundaryOf(startedAt time.Time) time.Time {
	return startedAt.Truncate(storedTimePrecision).Add(storedTimePrecision)
}
