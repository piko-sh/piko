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

package lifecycle_domain

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/coordinator/coordinator_domain"
	"piko.sh/piko/internal/coordinator/coordinator_dto"
	"piko.sh/piko/internal/resolver/resolver_domain"
)

// blockingLookupCoordinator returns a coordinator whose LastResultOrBuild behaves like a cold
// coordinator's first build: it waits until its context ends. It counts calls in calls
// and sends the context's error on ended, which must have room for one value.
func blockingLookupCoordinator(calls *atomic.Int32, ended chan<- error) *coordinator_domain.MockCoordinatorService {
	return &coordinator_domain.MockCoordinatorService{
		LastResultOrBuildFunc: func(ctx context.Context, _ coordinator_dto.PreparedRequest) (*annotator_dto.ProjectAnnotationResult, error) {
			calls.Add(1)
			<-ctx.Done()
			ended <- ctx.Err()
			return nil, ctx.Err()
		},
	}
}

// startableDeps returns dependencies Start accepts: a project with one page, so Start has
// entry points to look style dependencies up for, and the given coordinator.
func startableDeps(coordinator coordinator_domain.CoordinatorService) *LifecycleServiceDependencies {
	mockFS := NewMockFileSystem()
	mockFS.AddDir("/project/pages")
	mockFS.AddFile("/project/pages/home.pk", []byte("home page"))

	deps := newLifecycleTestBuilder().WithFileSystem(mockFS).GetDependencies()
	deps.CoordinatorService = coordinator
	deps.InitialEntryPoints = []annotator_dto.EntryPoint{{Path: "test-module/pages/home.pk"}}
	deps.Resolver = &resolver_domain.MockResolver{
		GetModuleNameFunc: func() string { return "test-module" },
		GetBaseDirFunc:    func() string { return "/project" },
	}
	deps.PathsConfig.BaseDir = "/project"
	deps.PathsConfig.PagesSourceDir = "pages"
	return deps
}

// TestLifecycleService_StartStyleDependencyLookup pins the style dependency lookup Start
// makes: it must only happen when there is a file watcher to register the stylesheets
// with, and Stop must cancel it rather than wait for the build it is waiting on.
//
// A production server has no watcher. Before this was fixed its Start still looked the
// style dependencies up, which made a coordinator that never builds in production run a
// full project build, and Stop's rebuild drain then waited for that build: Close logged
// "Cleanup function failed" for LifecycleService whenever the build outlasted the
// shutdown budget.
func TestLifecycleService_StartStyleDependencyLookup(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name        string
		watch       bool
		wantLookups int32
	}{
		{name: "without a file watcher no build is requested", watch: false, wantLookups: 0},
		{name: "with a file watcher Stop cancels the pending lookup", watch: true, wantLookups: 1},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			synctest.Test(t, func(t *testing.T) {
				var lookups atomic.Int32
				ended := make(chan error, 1)
				deps := startableDeps(blockingLookupCoordinator(&lookups, ended))
				if tc.watch {
					deps.WatcherAdapter = &MockFileSystemWatcher{}
				}
				service := mustBuildLifecycleService(t, deps)

				require.NoError(t, service.Start(t.Context()))
				synctest.Wait()
				if tc.watch {
					require.Equal(t, int32(1), lookups.Load(), "Start must look the style dependencies up when it watches files")
				}

				stopCtx, cancel := context.WithTimeoutCause(t.Context(), 10*time.Second, errors.New("stop exceeded its test budget"))
				defer cancel()
				began := time.Now()
				require.NoError(t, service.Stop(stopCtx), "Stop must not wait for a build to drain")
				assert.Zero(t, time.Since(began), "Stop must return without waiting on a build or a timer")

				assert.Equal(t, tc.wantLookups, lookups.Load())
				if !tc.watch {
					return
				}
				select {
				case lookupErr := <-ended:
					assert.ErrorIs(t, lookupErr, context.Canceled, "Stop must cancel the lookup rather than wait for it")
				default:
					assert.Fail(t, "the lookup must have ended by the time Stop returns")
				}
			})
		})
	}
}

func TestRunInitialTasks_AfterStopStartsNoGCTimer(t *testing.T) {
	t.Parallel()

	service := newLifecycleTestBuilder().WithMockFileSystem().WithMockWatcher().WithMockClock().BuildInternal(t)

	require.NoError(t, service.Stop(t.Context()))
	_ = service.RunInitialTasks(t.Context())

	service.spawnMu.Lock()
	defer service.spawnMu.Unlock()
	assert.Nil(t, service.gcTimer, "initial tasks that finish after Stop must not leave a GC timer behind")
}

func TestRunInitialTasks_RacingStopIsSafe(t *testing.T) {
	t.Parallel()

	service := newLifecycleTestBuilder().WithMockFileSystem().WithMockWatcher().WithMockClock().BuildInternal(t)

	var wg sync.WaitGroup
	wg.Go(func() { _ = service.RunInitialTasks(t.Context()) })
	assert.NoError(t, service.Stop(t.Context()))
	wg.Wait()
}
