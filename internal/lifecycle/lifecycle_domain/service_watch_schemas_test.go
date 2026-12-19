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
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/coordinator/coordinator_dto"
	"piko.sh/piko/internal/lifecycle/lifecycle_dto"
	"piko.sh/piko/internal/resolver/resolver_domain"
	"piko.sh/piko/internal/schemagen/schemagen_dto"
	"piko.sh/piko/wdk/clock"
)

const (
	schemaTestBaseDirectory = "/project"
	schemaTestFile          = "/project/schemas/order.pwk"
	schemaTestGoFile        = "/project/schemas/order/order.go"
)

type fakeSchemaRegenerator struct {
	err    error
	run    func(ctx context.Context, schemaPath string) (SchemaRegeneration, error)
	paths  []string
	result SchemaRegeneration
	mu     sync.Mutex
}

func (f *fakeSchemaRegenerator) RegenerateSchema(ctx context.Context, schemaPath string) (SchemaRegeneration, error) {
	f.mu.Lock()
	f.paths = append(f.paths, schemaPath)
	run := f.run
	result := f.result
	err := f.err
	f.mu.Unlock()
	if run != nil {
		return run(ctx, schemaPath)
	}
	if err != nil {
		return result, err
	}
	return result, nil
}

func (f *fakeSchemaRegenerator) calls() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.paths...)
}

type recordedDiagnosticOutput struct {
	mu          sync.Mutex
	sources     map[string][]byte
	diagnostics []*ast_domain.Diagnostic
	calls       int
	isError     bool
}

func (r *recordedDiagnosticOutput) OutputDiagnostics(diagnostics []*ast_domain.Diagnostic, sources map[string][]byte, isError bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls++
	r.diagnostics = diagnostics
	r.sources = sources
	r.isError = isError
}

func (r *recordedDiagnosticOutput) snapshot() (int, []*ast_domain.Diagnostic, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.calls, append([]*ast_domain.Diagnostic(nil), r.diagnostics...), r.isError
}

type recordedSchemaNotifier struct {
	mu          sync.Mutex
	scopes      []string
	diagnostics [][]*ast_domain.Diagnostic
}

func (r *recordedSchemaNotifier) NotifySchemaDiagnostics(_ context.Context, scope string, diagnostics []*ast_domain.Diagnostic) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.scopes = append(r.scopes, scope)
	r.diagnostics = append(r.diagnostics, diagnostics)
}

func (r *recordedSchemaNotifier) snapshot() ([]string, [][]*ast_domain.Diagnostic) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.scopes...), append([][]*ast_domain.Diagnostic(nil), r.diagnostics...)
}

type countingCoordinator struct {
	mu         sync.Mutex
	causations []string
	rebuilds   atomic.Int32
	mockTrackingCoordinatorService
}

func (c *countingCoordinator) RequestRebuild(_ context.Context, request coordinator_dto.PreparedRequest) {
	c.mu.Lock()
	c.causations = append(c.causations, fmt.Sprintf("%v", request))
	c.mu.Unlock()
	c.rebuilds.Add(1)
}

func (c *countingCoordinator) recordedCausations() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]string(nil), c.causations...)
}

type schemaWatchFixture struct {
	service      *lifecycleService
	regenerator  *fakeSchemaRegenerator
	output       *recordedDiagnosticOutput
	notifier     *recordedSchemaNotifier
	coordinator  *countingCoordinator
	orchestrator *MockInterpretedOrchestrator
	clock        *clock.MockClock
}

func newSchemaWatchFixture(t *testing.T, interpreted bool, withRegenerator bool) *schemaWatchFixture {
	t.Helper()
	fixture := &schemaWatchFixture{
		regenerator: &fakeSchemaRegenerator{},
		output:      &recordedDiagnosticOutput{},
		notifier:    &recordedSchemaNotifier{},
		coordinator: &countingCoordinator{},
		clock:       clock.NewMockClock(time.Date(2026, time.January, 1, 0, 0, 0, 0, time.UTC)),
	}
	dependencies := newLifecycleTestBuilder().WithBaseDir(schemaTestBaseDirectory).GetDependencies()
	dependencies.PathsConfig.SchemasSourceDir = "schemas"
	dependencies.PathsConfig.PagesSourceDir = "pages"
	dependencies.Clock = fixture.clock
	dependencies.CoordinatorService = fixture.coordinator
	dependencies.DiagnosticOutput = fixture.output
	dependencies.SchemaDiagnosticNotifier = fixture.notifier
	dependencies.Resolver = &resolver_domain.MockResolver{
		GetModuleNameFunc: func() string { return "example.com/app" },
		GetBaseDirFunc:    func() string { return schemaTestBaseDirectory },
	}
	if withRegenerator {
		dependencies.SchemaRegenerator = fixture.regenerator
	}
	if interpreted {
		fixture.orchestrator = &MockInterpretedOrchestrator{IsInitialisedFunc: func() bool { return true }}
		dependencies.InterpretedOrchestrator = fixture.orchestrator
	}
	fixture.service = mustBuildLifecycleService(t, dependencies)
	t.Cleanup(func() {
		require.NoError(t, fixture.service.Stop(context.Background()))
	})
	return fixture
}

func (f *schemaWatchFixture) send(t *testing.T, path string, eventType lifecycle_dto.FileEventType) {
	t.Helper()
	f.service.handleFileEvent(t.Context(), lifecycle_dto.FileEvent{Path: path, Type: eventType}, false)
}

func (f *schemaWatchFixture) waitIdle(t *testing.T) {
	t.Helper()
	require.Eventually(t, func() bool {
		f.service.schemaReloader.mu.Lock()
		defer f.service.schemaReloader.mu.Unlock()
		return !f.service.schemaReloader.running && len(f.service.schemaReloader.pending) == 0
	}, 2*time.Second, time.Millisecond)
}

func changedOrderRegeneration() SchemaRegeneration {
	return SchemaRegeneration{
		Sources: map[string][]byte{schemaTestFile: []byte("schema order")},
		Scope:   "schemas/order",
		Diagnostics: []*ast_domain.Diagnostic{
			ast_domain.NewDiagnosticWithCode(ast_domain.Warning, "breaking change", "", "S005", ast_domain.Location{Line: 3, Column: 1}, schemaTestFile),
		},
		ChangedImportPaths: []string{"example.com/app/schemas/order"},
		GeneratedFiles:     []string{"schemas/order/order.go"},
		HasErrors:          false,
		Skipped:            false,
	}
}

func TestHandleSchemaChange_CompiledModeRegeneratesAndRebuilds(t *testing.T) {
	t.Parallel()
	fixture := newSchemaWatchFixture(t, false, true)
	fixture.regenerator.result = changedOrderRegeneration()

	fixture.send(t, schemaTestFile, lifecycle_dto.FileEventTypeWrite)
	fixture.waitIdle(t)

	assert.Equal(t, []string{schemaTestFile}, fixture.regenerator.calls())
	assert.Equal(t, int32(1), fixture.coordinator.rebuilds.Load())
	causations := fixture.coordinator.recordedCausations()
	require.Len(t, causations, 1)
	assert.Contains(t, causations[0], "schema-change:schemas/order.pwk")
	calls, _, isError := fixture.output.snapshot()
	assert.Equal(t, 1, calls)
	assert.False(t, isError, "a breaking change is only a warning in dev")
	scopes, _ := fixture.notifier.snapshot()
	assert.Equal(t, []string{"schemas/order"}, scopes)
}

func TestHandleSchemaChange_IgnoresTheGeneratedFilesItWrote(t *testing.T) {
	t.Parallel()
	fixture := newSchemaWatchFixture(t, false, true)
	fixture.regenerator.result = changedOrderRegeneration()

	fixture.send(t, schemaTestFile, lifecycle_dto.FileEventTypeWrite)
	fixture.waitIdle(t)

	fixture.send(t, schemaTestGoFile, lifecycle_dto.FileEventTypeCreate)
	fixture.send(t, schemaTestGoFile, lifecycle_dto.FileEventTypeWrite)

	assert.Equal(t, int32(1), fixture.coordinator.rebuilds.Load(), "the generated Go file must not start a second rebuild")

	fixture.clock.Advance(defaultGeneratedEchoWindow)
	fixture.send(t, schemaTestGoFile, lifecycle_dto.FileEventTypeWrite)

	assert.Equal(t, int32(2), fixture.coordinator.rebuilds.Load(), "a later edit of the Go file is a normal user package change")
}

func TestHandleSchemaChange_RemovedSchemaRebuilds(t *testing.T) {
	t.Parallel()
	fixture := newSchemaWatchFixture(t, false, true)
	fixture.regenerator.result = SchemaRegeneration{
		Scope:              "schemas/order",
		ChangedImportPaths: []string{"example.com/app/schemas/order"},
		GeneratedFiles:     []string{"schemas/order/order.go"},
	}

	fixture.send(t, schemaTestFile, lifecycle_dto.FileEventTypeRemove)
	fixture.waitIdle(t)

	assert.Equal(t, []string{schemaTestFile}, fixture.regenerator.calls())
	assert.Equal(t, int32(1), fixture.coordinator.rebuilds.Load())
	calls, _, _ := fixture.output.snapshot()
	assert.Zero(t, calls, "a clean result prints nothing")
	scopes, diagnostics := fixture.notifier.snapshot()
	require.Len(t, scopes, 1, "a clean result still clears the browser")
	assert.Empty(t, diagnostics[0])

	fixture.send(t, schemaTestGoFile, lifecycle_dto.FileEventTypeRemove)
	assert.Equal(t, int32(1), fixture.coordinator.rebuilds.Load(), "the pruned file's removal is not a second change")
}

func TestHandleSchemaChange_ErrorsReportWithoutRebuilding(t *testing.T) {
	t.Parallel()
	fixture := newSchemaWatchFixture(t, false, true)
	fixture.regenerator.result = SchemaRegeneration{
		Scope: "schemas/order",
		Diagnostics: []*ast_domain.Diagnostic{
			ast_domain.NewDiagnosticWithCode(ast_domain.Error, "unknown type", "", "P050", ast_domain.Location{Line: 2, Column: 4}, schemaTestFile),
		},
		HasErrors: true,
	}

	fixture.send(t, schemaTestFile, lifecycle_dto.FileEventTypeWrite)
	fixture.waitIdle(t)

	calls, outDiagnostics, isError := fixture.output.snapshot()
	assert.Equal(t, 1, calls)
	assert.True(t, isError)
	require.Len(t, outDiagnostics, 1)
	assert.Equal(t, "P050", outDiagnostics[0].Code)
	_, notified := fixture.notifier.snapshot()
	require.Len(t, notified, 1)
	assert.Len(t, notified[0], 1)
	assert.Zero(t, fixture.coordinator.rebuilds.Load())
}

func TestHandleSchemaChange_UnchangedPackageDoesNotRebuild(t *testing.T) {
	t.Parallel()
	fixture := newSchemaWatchFixture(t, false, true)
	fixture.regenerator.result = SchemaRegeneration{Scope: "schemas/order"}

	fixture.send(t, schemaTestFile, lifecycle_dto.FileEventTypeWrite)
	fixture.waitIdle(t)

	assert.Len(t, fixture.regenerator.calls(), 1)
	assert.Zero(t, fixture.coordinator.rebuilds.Load())
}

func TestHandleSchemaChange_SkippedPathDoesNothing(t *testing.T) {
	t.Parallel()
	fixture := newSchemaWatchFixture(t, false, true)
	fixture.regenerator.result = SchemaRegeneration{Skipped: true, ChangedImportPaths: []string{"ignored"}}

	fixture.send(t, schemaTestFile, lifecycle_dto.FileEventTypeWrite)
	fixture.waitIdle(t)

	assert.Len(t, fixture.regenerator.calls(), 1)
	calls, _, _ := fixture.output.snapshot()
	assert.Zero(t, calls)
	scopes, _ := fixture.notifier.snapshot()
	assert.Empty(t, scopes)
	assert.Zero(t, fixture.coordinator.rebuilds.Load())
}

func TestHandleSchemaChange_IgnoredDirectoriesNeverReachRegenerator(t *testing.T) {
	t.Parallel()
	fixture := newSchemaWatchFixture(t, false, true)

	for _, ignoredPath := range []string{
		"/project/schemas/_shared/_draft.pwk",
		"/project/schemas/.git/order.pwk",
		"/project/schemas/testdata/order.pwk",
	} {
		fixture.send(t, ignoredPath, lifecycle_dto.FileEventTypeWrite)
	}
	fixture.waitIdle(t)

	assert.Empty(t, fixture.regenerator.calls())
	assert.Zero(t, fixture.coordinator.rebuilds.Load())
}

func TestHandleSchemaChange_SharedFilesReachRegenerator(t *testing.T) {
	t.Parallel()
	fixture := newSchemaWatchFixture(t, false, true)

	fixture.send(t, "/project/schemas/_shared/money.pwk", lifecycle_dto.FileEventTypeWrite)
	fixture.waitIdle(t)

	assert.Equal(t, []string{"/project/schemas/_shared/money.pwk"}, fixture.regenerator.calls())
}

func TestHandleSchemaChange_HardFailurePublishesErrorDiagnosticAndSuppressesPartialEchoes(t *testing.T) {
	t.Parallel()
	fixture := newSchemaWatchFixture(t, false, true)
	fixture.regenerator.result = SchemaRegeneration{
		Scope:          "schemas/order",
		GeneratedFiles: []string{"schemas/order/order.go"},
	}
	fixture.regenerator.err = errors.New("disk full")

	fixture.send(t, schemaTestFile, lifecycle_dto.FileEventTypeWrite)
	fixture.waitIdle(t)

	assert.Len(t, fixture.regenerator.calls(), 1)
	assert.Zero(t, fixture.coordinator.rebuilds.Load())

	calls, outDiagnostics, isError := fixture.output.snapshot()
	assert.Equal(t, 1, calls)
	assert.True(t, isError)
	require.Len(t, outDiagnostics, 1)
	assert.Equal(t, schemagen_dto.CodeGenerateFailed, outDiagnostics[0].Code)
	assert.Contains(t, outDiagnostics[0].Message, "disk full")

	scopes, notified := fixture.notifier.snapshot()
	assert.Equal(t, []string{"schemas/order"}, scopes)
	require.Len(t, notified, 1)
	require.Len(t, notified[0], 1)
	assert.Equal(t, ast_domain.Error, notified[0][0].Severity)
	assert.Contains(t, notified[0][0].Message, "disk full")

	assert.True(t, fixture.service.isGeneratedEcho("schemas/order/order.go"),
		"partially written files must still be suppressed from triggering a rebuild")
}

func TestHandleSchemaChange_NonBlockingAndCancelsSupersededRun(t *testing.T) {
	t.Parallel()
	fixture := newSchemaWatchFixture(t, false, true)

	firstStarted := make(chan struct{})
	firstCancelled := make(chan error, 1)
	var active atomic.Int32
	var maxActive atomic.Int32
	var runCount atomic.Int32

	fixture.regenerator.run = func(ctx context.Context, _ string) (SchemaRegeneration, error) {
		current := active.Add(1)
		defer active.Add(-1)
		for {
			seen := maxActive.Load()
			if current <= seen || maxActive.CompareAndSwap(seen, current) {
				break
			}
		}
		attempt := runCount.Add(1)
		if attempt == 1 {
			close(firstStarted)
			<-ctx.Done()
			firstCancelled <- context.Cause(ctx)
			return SchemaRegeneration{}, ctx.Err()
		}
		return changedOrderRegeneration(), nil
	}

	fixture.send(t, schemaTestFile, lifecycle_dto.FileEventTypeWrite)
	<-firstStarted

	fixture.send(t, schemaTestFile, lifecycle_dto.FileEventTypeWrite)

	select {
	case cause := <-firstCancelled:
		assert.ErrorIs(t, cause, errSchemaRegenerationSuperseded)
	case <-time.After(2 * time.Second):
		t.Fatal("first schema regeneration was not cancelled when superseded")
	}

	fixture.waitIdle(t)

	assert.Equal(t, int32(1), maxActive.Load(), "schema regeneration concurrency must be bounded to 1")
	assert.Equal(t, int32(2), runCount.Load())
	assert.Equal(t, int32(1), fixture.coordinator.rebuilds.Load())
	calls, _, isError := fixture.output.snapshot()
	assert.Equal(t, 1, calls, "cancelled run must not publish an error diagnostic")
	assert.False(t, isError)
}

func TestHandleSchemaChange_WithoutARegeneratorDoesNothing(t *testing.T) {
	t.Parallel()
	fixture := newSchemaWatchFixture(t, false, false)

	fixture.send(t, schemaTestFile, lifecycle_dto.FileEventTypeWrite)

	assert.Empty(t, fixture.regenerator.calls())
	assert.Zero(t, fixture.coordinator.rebuilds.Load())
	assert.False(t, fixture.service.isGeneratedEcho("schemas/order/order.go"))
}

func TestHandleSchemaChange_InitialSeedDoesNotRegenerate(t *testing.T) {
	t.Parallel()
	fixture := newSchemaWatchFixture(t, false, true)
	fixture.regenerator.result = changedOrderRegeneration()

	fixture.service.handleFileEvent(t.Context(), lifecycle_dto.FileEvent{Path: schemaTestFile, Type: lifecycle_dto.FileEventTypeCreate}, true)
	fixture.waitIdle(t)

	assert.Empty(t, fixture.regenerator.calls())
	assert.Zero(t, fixture.coordinator.rebuilds.Load())
}

func TestHandleSchemaChange_SnapshotIsIgnored(t *testing.T) {
	t.Parallel()
	fixture := newSchemaWatchFixture(t, false, true)

	fixture.send(t, "/project/schemas/order/.periwinkle-snapshot.pwk", lifecycle_dto.FileEventTypeWrite)
	fixture.waitIdle(t)

	assert.Empty(t, fixture.regenerator.calls())
	assert.Zero(t, fixture.coordinator.rebuilds.Load())
}

func TestHandleSchemaChange_OptionsFileIsIgnored(t *testing.T) {
	t.Parallel()
	fixture := newSchemaWatchFixture(t, false, true)

	fixture.send(t, "/project/schemas/order/.piko-schema-options", lifecycle_dto.FileEventTypeWrite)
	fixture.waitIdle(t)

	assert.Empty(t, fixture.regenerator.calls())
	assert.Zero(t, fixture.coordinator.rebuilds.Load())
}

func TestRegenerateSchema_StopsWhenTheServiceStops(t *testing.T) {
	t.Parallel()
	fixture := newSchemaWatchFixture(t, false, true)
	started := make(chan struct{})
	fixture.regenerator.run = func(ctx context.Context, _ string) (SchemaRegeneration, error) {
		close(started)
		<-ctx.Done()
		return SchemaRegeneration{}, ctx.Err()
	}

	fixture.send(t, schemaTestFile, lifecycle_dto.FileEventTypeWrite)
	<-started

	require.NoError(t, fixture.service.Stop(t.Context()))
	calls, _, _ := fixture.output.snapshot()
	assert.Zero(t, calls, "shutdown cancellation must not publish an error diagnostic")
}

func TestGeneratedEchoes_RememberAndExpire(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, time.January, 1, 0, 0, 0, 0, time.UTC)
	echoes := newGeneratedEchoes(SchemaReloadLimits{})

	assert.Zero(t, echoes.remember(nil, now))
	assert.False(t, echoes.isEcho("schemas/order/order.go", now))

	assert.Zero(t, echoes.remember([]string{"schemas/order/order.go"}, now))
	assert.True(t, echoes.isEcho("schemas/order/order.go", now))
	assert.True(t, echoes.isEcho("schemas/order/order.go", now.Add(defaultGeneratedEchoWindow-time.Millisecond)), "several events per write are all ignored")
	assert.False(t, echoes.isEcho("schemas/order/other.go", now))
	assert.False(t, echoes.isEcho("schemas/order/order.go", now.Add(defaultGeneratedEchoWindow)))
	assert.False(t, echoes.isEcho("schemas/order/order.go", now), "an expired entry is forgotten")
}

func TestGeneratedEchoes_IsBounded(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, time.January, 1, 0, 0, 0, 0, time.UTC)
	echoes := newGeneratedEchoes(SchemaReloadLimits{})

	paths := make([]string, defaultMaxGeneratedEchoes+3)
	for index := range paths {
		paths[index] = fmt.Sprintf("schemas/p%d/p.go", index)
	}
	assert.Equal(t, 3, echoes.remember(paths, now))
	assert.True(t, echoes.isEcho(paths[0], now))
	assert.False(t, echoes.isEcho(paths[len(paths)-1], now))

	assert.Zero(t, echoes.remember([]string{paths[0]}, now), "a known path is refreshed even when full")

	later := now.Add(defaultGeneratedEchoWindow)
	assert.Zero(t, echoes.remember([]string{"schemas/new/new.go"}, later), "expired entries make room")
	assert.True(t, echoes.isEcho("schemas/new/new.go", later))
}

func TestGeneratedEchoes_HonoursConfiguredLimits(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, time.January, 1, 0, 0, 0, 0, time.UTC)
	echoes := generatedEchoes{window: time.Second, limit: 1}

	assert.Equal(t, 1, echoes.remember([]string{"a.go", "b.go"}, now))
	assert.True(t, echoes.isEcho("a.go", now.Add(time.Second-time.Millisecond)))
	assert.False(t, echoes.isEcho("a.go", now.Add(time.Second)))
}

func TestSchemaReloadRunner_HonoursConfiguredPendingLimit(t *testing.T) {
	t.Parallel()
	runner := schemaReloadRunner{maxPending: 1}

	runner.mu.Lock()
	assert.False(t, runner.upsertPendingLocked("a", fileEvent{}))
	assert.True(t, runner.upsertPendingLocked("b", fileEvent{}), "the oldest change is dropped at the limit")
	runner.mu.Unlock()
}

func TestSchemaReloadRunner_AbortActiveCancelsTheRun(t *testing.T) {
	t.Parallel()
	runner := schemaReloadRunner{}
	runner.pending = []pendingSchemaChange{{packageKey: "schemas/order"}}
	runner.running = true

	_, runCtx, _, ok := runner.takeNext(t.Context(), make(chan struct{}))
	require.True(t, ok)

	runner.abortActive()

	require.Error(t, runCtx.Err())
	assert.ErrorIs(t, context.Cause(runCtx), errSchemaReloadWorkerAborted)
	assert.False(t, runner.running)
}
