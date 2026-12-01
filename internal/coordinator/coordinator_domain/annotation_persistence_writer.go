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
	"time"

	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/piko/wdk/goroutine"
)

const (
	// annotationPersistQueueCapacity bounds the builds whose entries wait to be written. A
	// build that finds the queue full does not persist its entries.
	annotationPersistQueueCapacity = 4
)

// annotationPersistWriter writes the entries a build annotated to the store off the
// build's critical path.
//
// Once started it owns one goroutine that drains a bounded queue of batches, one batch
// per build. A batch that finds the queue full is dropped, since the store is only a
// cache. Before it is started, as in tests that construct the coordinator directly, each
// batch is written on the caller. Safe for concurrent use.
type annotationPersistWriter struct {
	// persistence writes each batch.
	persistence *AnnotationPersistence

	// queue holds the batches waiting to be written, under mu once started.
	queue chan map[string]*entryResult

	// drained is closed once the goroutine has written every queued batch and stopped.
	drained chan struct{}

	// cancel cancels the goroutine's writes once close gives up waiting, or nil until
	// started.
	cancel context.CancelCauseFunc

	// mu guards started, closed and sends on queue.
	mu sync.Mutex

	// started is set once the goroutine runs.
	started bool

	// closed is set once the queue is closed.
	closed bool
}

// newAnnotationPersistWriter creates a writer that is not started.
//
// Takes persistence (*AnnotationPersistence) which writes the batches.
//
// Returns *annotationPersistWriter which writes on the caller until started.
func newAnnotationPersistWriter(persistence *AnnotationPersistence) *annotationPersistWriter {
	return &annotationPersistWriter{
		persistence: persistence,
		queue:       make(chan map[string]*entryResult, annotationPersistQueueCapacity),
		drained:     make(chan struct{}),
		cancel:      nil,
		mu:          sync.Mutex{},
		started:     false,
		closed:      false,
	}
}

// start runs the writer's goroutine when the persistence writes a store. The goroutine
// outlives the caller's cancellation, stops once close has drained the queue, and has its
// writes cancelled when close gives up waiting.
//
// Concurrency: The writer runs in one goroutine. Closing the writer waits for that
// goroutine until the deadline.
func (w *annotationPersistWriter) start(ctx context.Context) {
	if !w.persistence.Persists() {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.started || w.closed {
		return
	}
	w.started = true
	runCtx, cancel := context.WithCancelCause(context.WithoutCancel(ctx))
	w.cancel = cancel
	go w.run(runCtx, cancel)
}

// run writes queued batches until the queue is closed and empty.
//
// Runs on the writer's goroutine and closes drained on return.
//
// Takes cancel (context.CancelCauseFunc) which releases ctx once the writer stops.
func (w *annotationPersistWriter) run(ctx context.Context, cancel context.CancelCauseFunc) {
	defer close(w.drained)
	defer cancel(errPersistWriterStopped)
	defer goroutine.RecoverPanic(ctx, "coordinator.annotationPersistWriter")
	for batch := range w.queue {
		w.persistence.persistAll(ctx, batch)
	}
}

// enqueue hands a build's entries to the writer.
//
// Takes entries (map[string]*entryResult) which maps durable keys to entries that are
// read, never written.
//
// Concurrency: Never blocks on the store once started. Before start it writes on the
// caller.
func (w *annotationPersistWriter) enqueue(ctx context.Context, entries map[string]*entryResult) {
	ctx, l := logger_domain.From(ctx, log)
	if !w.persistence.Persists() || len(entries) == 0 {
		return
	}
	w.mu.Lock()
	if !w.started {
		w.mu.Unlock()
		w.persistence.persistAll(ctx, entries)
		return
	}
	queued := false
	if !w.closed {
		select {
		case w.queue <- entries:
			queued = true
		default:
		}
	}
	w.mu.Unlock()
	if queued {
		return
	}
	if w.persistence.dropped.Add(1) == 1 {
		l.Warn(ctx, "Annotation entries were not persisted because the writer is busy or closed; later drops are logged at trace level",
			logger_domain.Int("entries", len(entries)))
		return
	}
	l.Trace(ctx, "Annotation entries were not persisted; the writer is busy or closed", logger_domain.Int("entries", len(entries)))
}

// close stops accepting batches and waits, until deadline fires, for the queued ones to
// be written. When the deadline comes first it cancels the remaining writes, so the
// goroutine stops soon after instead of outliving shutdown.
//
// Takes deadline (<-chan time.Time) which fires when the wait must end.
//
// Returns bool which is false when the queue was not drained in time.
//
// Concurrency: Safe to call more than once.
func (w *annotationPersistWriter) close(deadline <-chan time.Time) bool {
	w.mu.Lock()
	started := w.started
	if !w.closed {
		w.closed = true
		close(w.queue)
	}
	w.mu.Unlock()
	if !started {
		return true
	}
	select {
	case <-w.drained:
		return true
	case <-deadline:
		w.cancel(errPersistDeadline)
		return false
	}
}
