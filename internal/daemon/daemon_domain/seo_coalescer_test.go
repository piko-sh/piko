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
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/coordinator/coordinator_dto"
)

type blockingSEORun struct {
	started chan struct{}
	release chan struct{}
	ran     []int
	running atomic.Int32
	peak    atomic.Int32
	mu      sync.Mutex
}

func newBlockingSEORun() *blockingSEORun {
	return &blockingSEORun{started: make(chan struct{}, 64), release: make(chan struct{})}
}

func (r *blockingSEORun) run(_ context.Context, result *annotator_dto.ProjectAnnotationResult) {
	current := r.running.Add(1)
	defer r.running.Add(-1)
	for {
		peak := r.peak.Load()
		if current <= peak || r.peak.CompareAndSwap(peak, current) {
			break
		}
	}
	r.mu.Lock()
	r.ran = append(r.ran, result.AnnotatedComponentCount)
	r.mu.Unlock()
	r.started <- struct{}{}
	<-r.release
}

func seoBuild(seq uint64) (*annotator_dto.ProjectAnnotationResult, coordinator_dto.BuildGeneration) {
	return &annotator_dto.ProjectAnnotationResult{AnnotatedComponentCount: int(seq)},
		coordinator_dto.BuildGeneration{Seq: seq, Kind: coordinator_dto.RequestFull}
}

func submitBuild(t *testing.T, coalescer *seoCoalescer, seq uint64) {
	t.Helper()
	result, generation := seoBuild(seq)
	coalescer.submit(t.Context(), result, generation)
}

func waitIdle(t *testing.T, coalescer *seoCoalescer) {
	t.Helper()
	require.Eventually(t, func() bool {
		coalescer.mu.Lock()
		defer coalescer.mu.Unlock()
		return !coalescer.running
	}, 5*time.Second, time.Millisecond)
	coalescer.wg.Wait()
}

func TestSEOCoalescer_BurstRunsOneJobAndKeepsOnlyTheLatestWaiting(t *testing.T) {
	t.Parallel()
	recorder := newBlockingSEORun()
	coalescer := newSEOCoalescer(recorder.run)

	submitBuild(t, coalescer, 1)
	<-recorder.started
	for seq := uint64(2); seq <= 10; seq++ {
		submitBuild(t, coalescer, seq)
	}
	close(recorder.release)
	waitIdle(t, coalescer)

	assert.Equal(t, []int{1, 10}, recorder.ran, "one job ran while the burst arrived, then only the newest")
	assert.Equal(t, int32(1), recorder.peak.Load(), "regenerations never overlap")
}

func TestSEOCoalescer_OlderGenerationIsDropped(t *testing.T) {
	t.Parallel()
	recorder := newBlockingSEORun()
	coalescer := newSEOCoalescer(recorder.run)

	submitBuild(t, coalescer, 5)
	<-recorder.started
	submitBuild(t, coalescer, 4)
	submitBuild(t, coalescer, 3)
	close(recorder.release)
	waitIdle(t, coalescer)

	assert.Equal(t, []int{5}, recorder.ran, "a build older than one already accepted never overwrites it")
}

func TestSEOCoalescer_AJobWithoutAGenerationCannotReplaceANumberedOne(t *testing.T) {
	t.Parallel()
	recorder := newBlockingSEORun()
	coalescer := newSEOCoalescer(recorder.run)

	submitBuild(t, coalescer, 1)
	<-recorder.started
	submitBuild(t, coalescer, 7)
	coalescer.submit(t.Context(), &annotator_dto.ProjectAnnotationResult{AnnotatedComponentCount: 99}, coordinator_dto.BuildGeneration{})
	close(recorder.release)
	waitIdle(t, coalescer)

	assert.Equal(t, []int{1, 7}, recorder.ran, "the waiting numbered build keeps its place")
}

func TestSEOCoalescer_StopEndsTheRunningJobAndRefusesMore(t *testing.T) {
	t.Parallel()
	var cause atomic.Value
	started := make(chan struct{})
	coalescer := newSEOCoalescer(func(ctx context.Context, _ *annotator_dto.ProjectAnnotationResult) {
		close(started)
		<-ctx.Done()
		cause.Store(context.Cause(ctx))
	})

	submitBuild(t, coalescer, 1)
	<-started
	submitBuild(t, coalescer, 2)
	coalescer.stop(errSEOGenerationStopped)
	submitBuild(t, coalescer, 3)

	assert.ErrorIs(t, cause.Load().(error), errSEOGenerationStopped, "the running job sees why it was stopped")
	coalescer.mu.Lock()
	defer coalescer.mu.Unlock()
	assert.False(t, coalescer.running, "no worker starts after stop")
	assert.Nil(t, coalescer.pending)
}

func TestSEOCoalescer_SubmitRacingStopIsSafe(t *testing.T) {
	t.Parallel()
	coalescer := newSEOCoalescer(func(context.Context, *annotator_dto.ProjectAnnotationResult) {})

	var group sync.WaitGroup
	for seq := range uint64(50) {
		group.Go(func() { submitBuild(t, coalescer, seq+1) })
	}
	group.Go(func() { coalescer.stop(errSEOGenerationStopped) })
	group.Wait()
	coalescer.stop(errSEOGenerationStopped)

	coalescer.mu.Lock()
	defer coalescer.mu.Unlock()
	assert.False(t, coalescer.running)
}

func TestSEOCoalescer_APanickingJobDoesNotStopTheWorker(t *testing.T) {
	t.Parallel()
	var ran []int
	var ranMu sync.Mutex
	coalescer := newSEOCoalescer(func(_ context.Context, result *annotator_dto.ProjectAnnotationResult) {
		ranMu.Lock()
		ran = append(ran, result.AnnotatedComponentCount)
		ranMu.Unlock()
		if result.AnnotatedComponentCount == 1 {
			panic("sitemap writer exploded")
		}
	})

	submitBuild(t, coalescer, 1)
	waitIdle(t, coalescer)
	submitBuild(t, coalescer, 2)
	waitIdle(t, coalescer)

	ranMu.Lock()
	defer ranMu.Unlock()
	assert.Equal(t, []int{1, 2}, ran)
}

func TestSEOCoalescer_RestartsTheWorkerForALaterJob(t *testing.T) {
	t.Parallel()
	recorder := newBlockingSEORun()
	close(recorder.release)
	coalescer := newSEOCoalescer(recorder.run)

	submitBuild(t, coalescer, 1)
	waitIdle(t, coalescer)
	submitBuild(t, coalescer, 2)
	waitIdle(t, coalescer)

	assert.Equal(t, []int{1, 2}, recorder.ran)
}
