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

package daemon_domain

import (
	"context"
	"errors"
	"sync"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/coordinator/coordinator_dto"
	"piko.sh/piko/wdk/goroutine"
)

// seoJob is one build's SEO regeneration.
type seoJob struct {
	// result is the build to turn into SEO artefacts.
	result *annotator_dto.ProjectAnnotationResult

	// generation is the build's place in start order.
	generation coordinator_dto.BuildGeneration
}

// seoCoalescer regenerates SEO artefacts for one build at a time.
//
// Only the newest pending job survives a burst of updates. Once a numbered generation is
// accepted, older and unnumbered jobs are ignored.
type seoCoalescer struct {
	// run regenerates SEO artefacts for one build.
	run func(ctx context.Context, result *annotator_dto.ProjectAnnotationResult)

	// pending holds the newest waiting job under mu and is nil when the queue is empty.
	pending *seoJob

	// cancelWorker cancels the active worker and is nil while idle. The mutex protects the
	// cancel function.
	cancelWorker context.CancelCauseFunc

	// newest records the latest accepted generation under mu.
	newest coordinator_dto.BuildGeneration

	// wg tracks the worker goroutine.
	wg sync.WaitGroup

	// mu guards pending, cancelWorker, newest, running and stopped.
	mu sync.Mutex

	// running records under mu whether a worker is active.
	running bool

	// stopped records under mu whether the coalescer has stopped accepting jobs.
	stopped bool
}

var (
	// errSEOWorkerIdle is the cause recorded when the SEO worker ends for want of work.
	errSEOWorkerIdle = errors.New("SEO worker has no more jobs")

	// errSEOGenerationStopped is the cause recorded when the daemon stops SEO generation.
	errSEOGenerationStopped = errors.New("SEO generation stopped")
)

// submit queues SEO regeneration, replacing an older pending job.
//
// A worker outlives the submitting caller's cancellation and stops when the coalescer
// stops.
//
// Takes result (*annotator_dto.ProjectAnnotationResult) which supplies annotations for
// SEO regeneration.
// Takes generation (coordinator_dto.BuildGeneration) which is its generation.
//
// Concurrency: Callers can submit jobs concurrently. The coalescer ignores submissions
// after stop.
func (c *seoCoalescer) submit(ctx context.Context, result *annotator_dto.ProjectAnnotationResult, generation coordinator_dto.BuildGeneration) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.stopped || c.isSuperseded(generation) {
		return
	}
	if !generation.IsZero() {
		c.newest = generation
	}
	c.pending = &seoJob{result: result, generation: generation}
	if c.running {
		return
	}
	c.running = true
	workerCtx, cancel := context.WithCancelCause(context.WithoutCancel(ctx))
	c.cancelWorker = cancel
	c.wg.Go(func() { c.work(workerCtx) })
}

// stop discards pending SEO work and refuses new jobs.
//
// Takes cause (error) which is recorded as the running job's cancellation cause.
//
// Concurrency: Shutdown cancels the active worker and waits for it to exit.
func (c *seoCoalescer) stop(cause error) {
	c.mu.Lock()
	c.stopped = true
	c.pending = nil
	cancel := c.cancelWorker
	c.mu.Unlock()
	if cancel != nil {
		cancel(cause)
	}
	c.wg.Wait()
}

// isSuperseded reports whether a job is no newer than one already accepted. Callers must
// hold mu.
//
// Takes generation (coordinator_dto.BuildGeneration) which is the job's generation.
//
// Returns bool which is true when the job must be dropped.
func (c *seoCoalescer) isSuperseded(generation coordinator_dto.BuildGeneration) bool {
	if c.newest.IsZero() {
		return false
	}
	return generation.IsZero() || !generation.NewerThan(c.newest)
}

// work processes pending SEO jobs until none remain or the coalescer stops. A panic in
// one job is logged and later jobs can still run.
func (c *seoCoalescer) work(ctx context.Context) {
	for {
		job := c.take(ctx)
		if job == nil {
			return
		}
		_ = goroutine.SafeCall(ctx, "daemon.seoCoalescer", func() error {
			c.run(ctx, job.result)
			return nil
		})
	}
}

// take removes the waiting job, or marks the worker stopped when there is none or the
// worker's context has ended.
//
// Returns *seoJob which is the job to run, or nil when the worker must stop.
//
// Concurrency: The worker claims the pending job under the same lock used by submitters.
func (c *seoCoalescer) take(ctx context.Context) *seoJob {
	c.mu.Lock()
	defer c.mu.Unlock()

	job := c.pending
	c.pending = nil
	if job == nil || ctx.Err() != nil {
		c.running = false
		if c.cancelWorker != nil {
			c.cancelWorker(errSEOWorkerIdle)
			c.cancelWorker = nil
		}
		return nil
	}
	return job
}

// newSEOCoalescer creates a coalescer.
//
// Takes run (func(ctx context.Context, result *annotator_dto.ProjectAnnotationResult))
// which regenerates SEO artefacts for one build.
//
// Returns *seoCoalescer which accepts jobs.
func newSEOCoalescer(run func(ctx context.Context, result *annotator_dto.ProjectAnnotationResult)) *seoCoalescer {
	return &seoCoalescer{
		run:          run,
		pending:      nil,
		cancelWorker: nil,
		newest:       coordinator_dto.BuildGeneration{},
		wg:           sync.WaitGroup{},
		mu:           sync.Mutex{},
		running:      false,
		stopped:      false,
	}
}
