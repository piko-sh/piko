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
	"fmt"
	"sync"
	"time"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/coordinator/coordinator_dto"
	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/piko/wdk/clock"
)

const (
	// DefaultIdleReleasePeriod is how long the server waits after its last analysis before
	// it hands freed memory back to the operating system.
	DefaultIdleReleasePeriod = 30 * time.Second
)

// IdleMemoryReleaser returns unused memory to the operating system once per idle period
// after analysis.
type IdleMemoryReleaser struct {
	// clock supplies the time and the idle timer.
	clock clock.Clock

	// lastActivity is when an analysis last started or ended, under mu.
	lastActivity time.Time

	// lastRelease is when memory was last returned to the operating system, under mu.
	lastRelease time.Time

	// release returns freed memory to the operating system.
	release func()

	// wake signals activity changes without blocking and coalesces pending signals.
	wake chan struct{}

	// releaseNow queues one release request outside the idle schedule.
	releaseNow chan struct{}

	// afterRelease runs after each release, in order.
	afterRelease []func()

	// onIdle runs hooks in order before each idle release.
	onIdle []func(ctx context.Context)

	// idlePeriod is how long no analysis must run before a release.
	idlePeriod time.Duration

	// activity counts analysis starts and ends, under mu.
	activity uint64

	// releasedActivity records the activity count at the last idle release under mu.
	releasedActivity uint64

	// releases counts idle releases under mu.
	releases uint64

	// inFlight counts the analyses running, under mu.
	inFlight int

	// mu guards lastActivity, lastRelease, activity, releasedActivity, releases and
	// inFlight.
	mu sync.Mutex
}

// IdleMemoryReleaserConfig sets the release schedule and hooks.
type IdleMemoryReleaserConfig struct {
	// Clock supplies timers and defaults to the real clock when nil.
	Clock clock.Clock

	// Release returns unused memory to the operating system and must be set.
	Release func()

	// OnIdle runs before each idle release, in order.
	OnIdle []func(ctx context.Context)

	// AfterRelease runs after each release, idle or requested, in order.
	AfterRelease []func()

	// IdlePeriod sets the wait after analysis and disables all releases when nonpositive.
	IdlePeriod time.Duration
}

// NewIdleMemoryReleaser creates an idle memory releaser.
//
// Takes config (IdleMemoryReleaserConfig) which sets the period, clock and hooks.
//
// Returns *IdleMemoryReleaser which releases once Run is called.
// Returns error when Release is nil, wrapping errMemoryRuntimeUnwired.
func NewIdleMemoryReleaser(config IdleMemoryReleaserConfig) (*IdleMemoryReleaser, error) {
	if config.Release == nil {
		return nil, fmt.Errorf("%w: the idle releaser needs Release", errMemoryRuntimeUnwired)
	}
	idleClock := config.Clock
	if idleClock == nil {
		idleClock = clock.RealClock()
	}
	return &IdleMemoryReleaser{
		clock:            idleClock,
		lastActivity:     time.Time{},
		lastRelease:      time.Time{},
		release:          config.Release,
		wake:             make(chan struct{}, 1),
		releaseNow:       make(chan struct{}, 1),
		afterRelease:     config.AfterRelease,
		onIdle:           config.OnIdle,
		idlePeriod:       config.IdlePeriod,
		activity:         0,
		releasedActivity: 0,
		releases:         0,
		inFlight:         0,
		mu:               sync.Mutex{},
	}, nil
}

// BeginAnalysis records an active analysis even when other analyses start or finish
// concurrently.
//
// Returns func() which records the end of that analysis only on the first call.
func (r *IdleMemoryReleaser) BeginAnalysis() func() {
	r.recordActivity(1)
	return sync.OnceFunc(func() { r.recordActivity(-1) })
}

// RequestRelease queues a memory release without blocking.
//
// Pending requests coalesce. The releaser skips a request if the last release was less
// than one idle period ago. Requested releases skip the idle hooks and preserve the idle
// schedule.
func (r *IdleMemoryReleaser) RequestRelease() {
	select {
	case r.releaseNow <- struct{}{}:
	default:
	}
}

// Run handles idle and requested releases on the calling goroutine until cancellation. A
// nonpositive idle period disables both and returns immediately.
func (r *IdleMemoryReleaser) Run(ctx context.Context) {
	if r.idlePeriod <= 0 {
		return
	}
	for {
		wait, armed := r.nextWait()
		if !armed {
			select {
			case <-ctx.Done():
				return
			case <-r.wake:
			case <-r.releaseNow:
				r.releaseRequested()
			}
			continue
		}
		if wait <= 0 {
			r.releaseIfIdle(ctx)
			continue
		}
		timer := r.clock.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C():
		case <-r.releaseNow:
			timer.Stop()
			r.releaseRequested()
		}
	}
}

// releaseCount returns how many idle releases have been made.
//
// Returns uint64 which is the release count.
//
// Concurrency: Safe for concurrent use.
func (r *IdleMemoryReleaser) releaseCount() uint64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.releases
}

// recordActivity records an analysis starting (delta 1) or ending (delta -1) and wakes
// the run loop.
//
// Takes delta (int) which changes the in-flight count.
//
// Concurrency: Updates the activity counters under mu before signalling the run loop.
func (r *IdleMemoryReleaser) recordActivity(delta int) {
	r.mu.Lock()
	r.inFlight = max(r.inFlight+delta, 0)
	r.activity++
	r.lastActivity = r.clock.Now()
	r.mu.Unlock()
	select {
	case r.wake <- struct{}{}:
	default:
	}
}

// nextWait reports how long the idle timer should wait.
//
// Returns time.Duration which is the time left in the idle period.
// Returns bool which is false while an analysis is running or no activity needs a
// release.
//
// Concurrency: Reads the activity counters and timestamp under mu.
func (r *IdleMemoryReleaser) nextWait() (time.Duration, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.inFlight > 0 || r.activity == r.releasedActivity {
		return 0, false
	}
	return r.lastActivity.Add(r.idlePeriod).Sub(r.clock.Now()), true
}

// releaseIfIdle releases memory if the idle period elapsed without an active analysis.
//
// Concurrency: Claims the idle period under mu and runs release hooks after unlocking.
func (r *IdleMemoryReleaser) releaseIfIdle(ctx context.Context) {
	r.mu.Lock()
	due := r.inFlight == 0 && r.activity != r.releasedActivity &&
		!r.clock.Now().Before(r.lastActivity.Add(r.idlePeriod))
	if due {
		r.releasedActivity = r.activity
		r.releases++
		r.lastRelease = r.clock.Now()
	}
	r.mu.Unlock()
	if !due {
		return
	}
	ctx, l := logger_domain.From(ctx, log)
	for _, hook := range r.onIdle {
		hook(ctx)
	}
	r.release()
	r.runAfterRelease()
	l.Debug(ctx, "Returned idle memory to the operating system")
}

// releaseRequested releases memory and runs the after-release hooks unless memory was
// released less than one idle period ago.
//
// Concurrency: Claims the release under mu and runs the hooks after unlocking.
func (r *IdleMemoryReleaser) releaseRequested() {
	r.mu.Lock()
	now := r.clock.Now()
	due := r.lastRelease.IsZero() || !now.Before(r.lastRelease.Add(r.idlePeriod))
	if due {
		r.lastRelease = now
	}
	r.mu.Unlock()
	if !due {
		return
	}
	r.release()
	r.runAfterRelease()
}

// runAfterRelease runs the after-release hooks in order.
func (r *IdleMemoryReleaser) runAfterRelease() {
	for _, hook := range r.afterRelease {
		hook()
	}
}

// activityTrackingBuilder tracks active editor analyses for memory management.
type activityTrackingBuilder struct {
	// builder performs the editor analysis.
	builder ProjectBuilder

	// activity tracks when each analysis starts and ends.
	activity *IdleMemoryReleaser
}

// trackAnalysisActivity records each analysis's start and end with the idle memory
// releaser.
//
// Takes builder (ProjectBuilder) which performs the analyses.
// Takes activity (*IdleMemoryReleaser) which tracks active analyses.
//
// Returns ProjectBuilder which forwards requests to builder, or builder itself when
// either argument is nil.
func trackAnalysisActivity(builder ProjectBuilder, activity *IdleMemoryReleaser) ProjectBuilder {
	if activity == nil || builder == nil {
		return builder
	}
	return &activityTrackingBuilder{builder: builder, activity: activity}
}

// BuildEditorAnalysis serves the analysis through the wrapped builder, reporting its
// start and end.
//
// Takes request (coordinator_dto.PreparedRequest) which is an editor request.
//
// Returns *annotator_dto.EditorAnalysis which is the wrapped builder's analysis.
// Returns error which is the wrapped builder's error.
func (b *activityTrackingBuilder) BuildEditorAnalysis(
	ctx context.Context,
	request coordinator_dto.PreparedRequest,
) (*annotator_dto.EditorAnalysis, error) {
	end := b.activity.BeginAnalysis()
	defer end()
	return b.builder.BuildEditorAnalysis(ctx, request)
}

// MemoryHooks connects a language server to the process's memory management.
type MemoryHooks struct {
	// Activity tracks analysis starts and completions when set.
	Activity *IdleMemoryReleaser

	// Budget adjusts the shared memory limit using each connection's workspace size when
	// set.
	Budget *MemoryLimiter
}
