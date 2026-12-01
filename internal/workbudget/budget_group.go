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

package workbudget

import (
	"context"
	"errors"
	"fmt"
	"runtime/debug"
	"sync"

	"piko.sh/piko/internal/logger/logger_domain"
)

var (
	// errTaskPanicked identifies a recovered group task panic.
	errTaskPanicked = errors.New("workbudget: task panicked")
)

// Group runs tasks within a worker budget.
//
// The first recorded error cancels the group. A task panic is logged and reported by Wait
// if it is the first failure.
//
// Concurrency: Start the first task before Wait and never add tasks after Wait returns.
type Group struct {
	// cancel cancels the group's context with the first error as its cause.
	cancel context.CancelCauseFunc

	// budget supplies worker slots or is nil when the group limits its own tasks.
	budget *Budget

	// local bounds the group to GOMAXPROCS tasks when no budget is supplied.
	local chan struct{}

	// err is the first error recorded.
	err error

	// wg tracks running tasks.
	wg sync.WaitGroup

	// errMu guards err.
	errMu sync.Mutex
}

// NewGroup creates a group that acquires slots at the context's priority.
//
// A nil budget limits each group to GOMAXPROCS tasks.
//
// Returns *Group which schedules the tasks.
// Returns context.Context which each Go call must receive. The group cancels it on
// failure or when Wait returns.
func (b *Budget) NewGroup(ctx context.Context) (*Group, context.Context) {
	groupCtx, cancel := context.WithCancelCause(ctx)
	var local chan struct{}
	if b == nil {
		local = make(chan struct{}, DefaultCapacity())
	}
	return &Group{
		cancel: cancel,
		budget: b,
		local:  local,
		err:    nil,
		wg:     sync.WaitGroup{},
		errMu:  sync.Mutex{},
	}, groupCtx
}

// Go starts a task when a slot is available.
//
// Pass the context returned by NewGroup. If acquisition is cancelled, the task is skipped
// and the cancellation cause is recorded.
//
// Takes task (func(ctx context.Context) error) which receives a context that is cancelled
// with the group and carries the task's held slot. Nested pools must use it.
func (g *Group) Go(ctx context.Context, task func(ctx context.Context) error) {
	if ctx.Err() != nil {
		g.fail(context.Cause(ctx))
		return
	}
	lease, taskCtx, err := g.acquire(ctx)
	if err != nil {
		g.fail(err)
		return
	}
	g.wg.Go(func() {
		defer lease.giveBack()
		if taskErr := runTask(taskCtx, task); taskErr != nil {
			g.fail(taskErr)
		}
	})
}

// Wait blocks until every started task has returned, then cancels the group's context.
//
// Returns error which is the first task error, recovered panic or cancellation cause, or
// nil when every task succeeded.
//
// Concurrency: Start the first task before calling Wait. Do not add tasks after Wait
// returns.
func (g *Group) Wait() error {
	g.wg.Wait()
	g.cancel(context.Canceled)
	g.errMu.Lock()
	defer g.errMu.Unlock()
	return g.err
}

// acquire takes the slot for one task.
//
// Returns *slotLease which holds the slot until it is given back.
// Returns context.Context which is the task's context, marked as holding the slot.
// Returns error when the group's context ends first.
func (g *Group) acquire(ctx context.Context) (*slotLease, context.Context, error) {
	release, err := g.acquireRelease(ctx)
	if err != nil {
		return nil, nil, err
	}
	lease := newSlotLease(release, func() (func(), error) { return g.acquireRelease(ctx) })
	if g.budget == nil {
		return lease, ctx, nil
	}
	slot := newHeldSlot(g.budget)
	slot.lease = lease
	return lease, context.WithValue(ctx, heldSlotKey{}, slot), nil
}

// acquireRelease takes one slot under the group's context, for a task's start or for a
// task taking its slot again after handing it back.
//
// Returns func() which releases the slot.
// Returns error when the group's context ends first.
func (g *Group) acquireRelease(ctx context.Context) (func(), error) {
	if g.budget == nil {
		select {
		case g.local <- struct{}{}:
			return func() { <-g.local }, nil
		case <-ctx.Done():
			return nil, context.Cause(ctx)
		}
	}
	return g.budget.acquireLease(ctx)
}

// fail records the first error and cancels the group.
//
// Takes err (error) which is the failure to record.
//
// Concurrency: Only the first failure is recorded across concurrent tasks.
func (g *Group) fail(err error) {
	g.errMu.Lock()
	first := g.err == nil
	if first {
		g.err = err
	}
	g.errMu.Unlock()
	if first {
		g.cancel(err)
	}
}

// runTask runs a task and converts a panic to an error.
//
// A recovered panic's stack is logged but omitted from the returned error.
//
// Takes task (func(ctx context.Context) error) which is the task to run.
//
// Returns err (error) which is the task's error, or one wrapping errTaskPanicked.
func runTask(ctx context.Context, task func(ctx context.Context) error) (err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			_, l := logger_domain.From(ctx, log)
			l.Warn(ctx, "Recovered from a panic in a work budget task",
				logger_domain.String("recovered", fmt.Sprint(recovered)),
				logger_domain.String("stack", string(debug.Stack())),
			)
			err = fmt.Errorf("%w: %v", errTaskPanicked, recovered)
		}
	}()
	return task(ctx)
}
