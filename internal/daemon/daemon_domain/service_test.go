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
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/goleak"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/coordinator/coordinator_domain"
	"piko.sh/piko/internal/coordinator/coordinator_dto"
	"piko.sh/piko/internal/daemon/daemon_dto"
	"piko.sh/piko/internal/orchestrator/orchestrator_domain"
	"piko.sh/piko/internal/seo/seo_dto"
	"piko.sh/piko/internal/testutil/leakcheck"
)

// carrierObservation is what a final router saw of the per-request carrier.
type carrierObservation struct {
	present         bool
	otelExtracted   bool
	developmentMode bool
}

// observingRouter returns a final router that reports the carrier each request carries.
func observingRouter(t *testing.T) (http.Handler, <-chan carrierObservation) {
	t.Helper()

	seen := make(chan carrierObservation, 1)
	router := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		pctx := daemon_dto.PikoRequestCtxFromContext(r.Context())
		if pctx == nil {
			seen <- carrierObservation{}
		} else {
			seen <- carrierObservation{
				present:         true,
				otelExtracted:   pctx.OtelExtracted,
				developmentMode: pctx.DevelopmentMode,
			}
		}
		w.WriteHeader(http.StatusNoContent)
	})
	return router, seen
}

// idleCoordinator returns a coordinator whose subscription channel stays open and never
// delivers, so a listener on it only exits when its context is cancelled.
func idleCoordinator(unsubscribed *atomic.Int64) *coordinator_domain.MockCoordinatorService {
	notifications := make(chan coordinator_domain.BuildNotification)
	return &coordinator_domain.MockCoordinatorService{
		SubscribeFunc: func(string) (<-chan coordinator_domain.BuildNotification, coordinator_domain.UnsubscribeFunc) {
			return notifications, func() { unsubscribed.Add(1) }
		},
	}
}

func TestInProcessHandler_WrapsCarrier(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name            string
		developmentMode bool
	}{
		{name: "production config", developmentMode: false},
		{name: "development config", developmentMode: true},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			router, seen := observingRouter(t)
			service := mustBuildDaemonService(t, &DaemonServiceDependencies{
				FinalRouter:  router,
				DaemonConfig: DaemonConfig{DevelopmentMode: testCase.developmentMode},
			})
			t.Cleanup(func() { assert.NoError(t, service.Stop(context.Background())) })

			handler := service.InProcessHandler(t.Context())
			require.NotNil(t, handler)

			recorder := httptest.NewRecorder()
			handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/probe", nil))
			wrapped := <-seen

			assert.Equal(t, http.StatusNoContent, recorder.Code)
			assert.True(t, wrapped.present, "the in-process handler must attach the carrier")
			assert.True(t, wrapped.otelExtracted, "OtelExtracted is set only by the tracing wrapper")
			assert.Equal(t, testCase.developmentMode, wrapped.developmentMode,
				"DevelopmentMode must follow the daemon configuration")

			service.GetHandler().ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/probe", nil))
			raw := <-seen

			assert.False(t, raw.present, "GetHandler must stay the raw router, without the carrier")
		})
	}
}

func TestInProcessHandler_ProdDisablesWatchMode(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name            string
		developmentMode bool
		wantWatchMode   bool
	}{
		{name: "production turns watch mode off", developmentMode: false, wantWatchMode: false},
		{name: "development leaves watch mode on", developmentMode: true, wantWatchMode: true},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			watchMode := true
			service := mustBuildDaemonService(t, &DaemonServiceDependencies{
				WatchMode:    &watchMode,
				DaemonConfig: DaemonConfig{DevelopmentMode: testCase.developmentMode},
			})
			t.Cleanup(func() { assert.NoError(t, service.Stop(context.Background())) })

			service.InProcessHandler(t.Context())

			assert.Equal(t, testCase.wantWatchMode, watchMode)
		})
	}

	t.Run("production without a watch-mode flag", func(t *testing.T) {
		t.Parallel()

		service := mustBuildDaemonService(t, &DaemonServiceDependencies{WatchMode: nil})
		t.Cleanup(func() { assert.NoError(t, service.Stop(context.Background())) })

		assert.NotPanics(t, func() { service.InProcessHandler(t.Context()) })
	})
}

func TestInProcessHandler_Idempotent(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name              string
		developmentMode   bool
		wantSubscriptions int64
	}{
		{name: "production", developmentMode: false, wantSubscriptions: 0},
		{name: "development", developmentMode: true, wantSubscriptions: 1},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			var unsubscribed atomic.Int64
			coordinator := idleCoordinator(&unsubscribed)
			watchMode := true
			service := mustBuildDaemonService(t, &DaemonServiceDependencies{
				BuildEvents:  coordinator,
				WatchMode:    &watchMode,
				DaemonConfig: DaemonConfig{DevelopmentMode: testCase.developmentMode},
			})
			t.Cleanup(func() { assert.NoError(t, service.Stop(context.Background())) })

			first := service.InProcessHandler(t.Context())
			watchMode = true
			second := service.InProcessHandler(t.Context())

			assert.Same(t, first, second, "a second call must return the same handler")
			assert.Equal(t, testCase.wantSubscriptions, coordinator.SubscribeCallCount.Load(),
				"a second call must not subscribe again")
			assert.True(t, watchMode, "a second call must not repeat the run-mode side effects")
		})
	}
}

func TestInProcessHandler_AfterStopDoesNotSubscribe(t *testing.T) {
	t.Parallel()

	var unsubscribed atomic.Int64
	coordinator := idleCoordinator(&unsubscribed)
	service := mustBuildDaemonService(t, &DaemonServiceDependencies{
		BuildEvents:  coordinator,
		DaemonConfig: DaemonConfig{DevelopmentMode: true},
	})

	require.NoError(t, service.Stop(t.Context()))
	handler := service.InProcessHandler(t.Context())

	assert.NotNil(t, handler)
	assert.Zero(t, coordinator.SubscribeCallCount.Load(),
		"a stopped daemon must not start a subscription nothing would end")
}

func TestInProcessHandler_KeepsAHandlerWhenPreparationPanics(t *testing.T) {
	t.Parallel()

	coordinator := &coordinator_domain.MockCoordinatorService{
		SubscribeFunc: func(string) (<-chan coordinator_domain.BuildNotification, coordinator_domain.UnsubscribeFunc) {
			panic("subscription failed")
		},
	}
	service := mustBuildDaemonService(t, &DaemonServiceDependencies{
		BuildEvents:  coordinator,
		DaemonConfig: DaemonConfig{DevelopmentMode: true},
	})
	t.Cleanup(func() { assert.NoError(t, service.Stop(context.Background())) })

	assert.Panics(t, func() { service.InProcessHandler(t.Context()) })

	assert.NotNil(t, service.InProcessHandler(t.Context()),
		"a call after a failed preparation must still get a handler")
}

// TestStop_UnsubscribesCoordinator is deliberately not parallel: it asserts that no
// goroutine it started survives Stop, which needs no other test starting goroutines.
func TestStop_UnsubscribesCoordinator(t *testing.T) {
	ignoreExisting := goleak.IgnoreCurrent()

	var unsubscribed atomic.Int64
	coordinator := idleCoordinator(&unsubscribed)
	service := mustBuildDaemonService(t, &DaemonServiceDependencies{
		BuildEvents:  coordinator,
		DaemonConfig: DaemonConfig{DevelopmentMode: true},
	})

	service.InProcessHandler(t.Context())
	require.Equal(t, int64(1), coordinator.SubscribeCallCount.Load())

	require.NoError(t, service.Stop(t.Context()))
	assert.Equal(t, int64(1), unsubscribed.Load(), "Stop must unsubscribe from the coordinator")

	require.NoError(t, service.Stop(t.Context()))
	assert.Equal(t, int64(1), unsubscribed.Load(), "a second Stop must not unsubscribe again")

	assert.NoError(t, leakcheck.FindLeaks(ignoreExisting),
		"the build-notification listener must have exited, although its channel was never closed")
}

func TestStop_WithoutInProcessHandler(t *testing.T) {
	t.Parallel()

	coordinator := &coordinator_domain.MockCoordinatorService{}
	mockServer := &MockServerAdapter{
		ShutdownFunc: func(_ context.Context) error {
			return nil
		},
	}
	service := mustBuildDaemonService(t, &DaemonServiceDependencies{
		BuildEvents:  coordinator,
		Server:       mockServer,
		DaemonConfig: DaemonConfig{DevelopmentMode: true},
	})

	require.NoError(t, service.Stop(t.Context()))

	assert.Zero(t, coordinator.SubscribeCallCount.Load(), "Stop must not subscribe")
	assert.Positive(t, mockServer.ShutdownCallCount.Load(), "Stop must still shut the server down")
	select {
	case <-service.stopChan:
	default:
		assert.Fail(t, "Stop must still close the stop channel")
	}
}

func TestNewService_DefaultsToFallbackSignalNotifier(t *testing.T) {
	t.Parallel()

	dependencies := &DaemonServiceDependencies{}

	service := mustBuildDaemonService(t, dependencies)

	assert.NotNil(t, service.signalNotifier,
		"Expected signalNotifier to be set to fallback when nil provided")
}

func TestNewService_UsesProvidedSignalNotifier(t *testing.T) {
	t.Parallel()

	mockNotifier := NewMockSignalNotifier()

	dependencies := &DaemonServiceDependencies{
		SignalNotifier: mockNotifier,
	}

	service := mustBuildDaemonService(t, dependencies)

	assert.Same(t, mockNotifier, service.signalNotifier,
		"Expected service to use provided signal notifier")
}

func TestNewService_InitialisesStopChannel(t *testing.T) {
	t.Parallel()

	dependencies := &DaemonServiceDependencies{}

	service := mustBuildDaemonService(t, dependencies)

	assert.NotNil(t, service.stopChan, "Expected stopChan to be initialised")
}

func TestStop_ClosesStopChannel(t *testing.T) {
	t.Parallel()

	dependencies := &DaemonServiceDependencies{}

	service := mustBuildDaemonService(t, dependencies)

	err := service.Stop(t.Context())

	assert.NoError(t, err, "Unexpected error")

	select {
	case <-service.stopChan:

	default:
		assert.Fail(t, "Expected stopChan to be closed")
	}
}

func TestStop_IsIdempotent(t *testing.T) {
	t.Parallel()

	dependencies := &DaemonServiceDependencies{}

	service := mustBuildDaemonService(t, dependencies)

	err1 := service.Stop(t.Context())
	err2 := service.Stop(t.Context())
	err3 := service.Stop(t.Context())

	assert.NoError(t, err1, "Expected Stop to be idempotent without errors")
	assert.NoError(t, err2, "Expected Stop to be idempotent without errors")
	assert.NoError(t, err3, "Expected Stop to be idempotent without errors")
}

func TestStop_CallsServerShutdown(t *testing.T) {
	t.Parallel()

	mockServer := &MockServerAdapter{
		ShutdownFunc: func(_ context.Context) error {
			return nil
		},
	}

	dependencies := &DaemonServiceDependencies{
		Server: mockServer,
	}

	service := mustBuildDaemonService(t, dependencies)

	_ = service.Stop(t.Context())

	assert.Positive(t, mockServer.ShutdownCallCount.Load(), "Expected server Shutdown to be called")
}

func TestHandleBuildNotifications_IgnoresNilResult(t *testing.T) {
	t.Parallel()

	mockSEO := &MockSEOService{}

	dependencies := &DaemonServiceDependencies{
		SEOService: mockSEO,
	}

	service := mustBuildDaemonService(t, dependencies)

	notification := coordinator_domain.BuildNotification{
		CausationID: "test",
		Result:      nil,
	}

	service.processNotification(t.Context(), &notification)

	assert.Zero(t, mockSEO.GenerateArtefactsCallCount.Load(),
		"Expected GenerateArtefacts NOT to be called for nil result")
}

func TestProcessSEOArtefacts_Skips_WhenSEOServiceNil(t *testing.T) {
	t.Parallel()

	dependencies := &DaemonServiceDependencies{}

	service := mustBuildDaemonService(t, dependencies)

	result := &annotator_dto.ProjectAnnotationResult{}

	service.processSEOArtefacts(t.Context(), result, coordinator_dto.BuildGeneration{})
}

func TestSubscribeToCoordinator_ReturnsNoOp_WhenCoordinatorNil(t *testing.T) {
	t.Parallel()

	dependencies := &DaemonServiceDependencies{}

	service := mustBuildDaemonService(t, dependencies)

	unsubscribe := service.subscribeToCoordinator(t.Context())

	unsubscribe()
}

func TestSubscribeToCoordinator_SubscribesToCoordinator(t *testing.T) {
	t.Parallel()

	mockCoordinator := &coordinator_domain.MockCoordinatorService{}

	dependencies := &DaemonServiceDependencies{
		BuildEvents: mockCoordinator,
	}

	service := mustBuildDaemonService(t, dependencies)

	ctx := t.Context()

	_ = service.subscribeToCoordinator(ctx)

	assert.Positive(t, mockCoordinator.SubscribeCallCount.Load(),
		"Expected Subscribe to be called on coordinator")
}

func TestProcessNotification_CallsSEO_WhenResultPresent(t *testing.T) {
	t.Parallel()

	done := make(chan struct{})
	mockSEO := &MockSEOService{
		GenerateArtefactsFunc: func(_ context.Context, _ *seo_dto.ProjectView) error {
			close(done)
			return nil
		},
	}

	service := mustBuildDaemonService(t, &DaemonServiceDependencies{SEOService: mockSEO})

	result := &annotator_dto.ProjectAnnotationResult{}

	notification := coordinator_domain.BuildNotification{
		CausationID: "test-123",
		Result:      result,
	}

	service.processNotification(t.Context(), &notification)

	select {
	case <-done:

	case <-time.After(time.Second):
		assert.Fail(t, "processNotification did not call SEO service")
	}
}

func TestProcessNotification_SkipsSEO_ForTargetedBuilds(t *testing.T) {
	t.Parallel()

	mockSEO := &MockSEOService{
		GenerateArtefactsFunc: func(context.Context, *seo_dto.ProjectView) error {
			return nil
		},
	}
	service := mustBuildDaemonService(t, &DaemonServiceDependencies{SEOService: mockSEO})

	service.processNotification(t.Context(), &coordinator_domain.BuildNotification{
		CausationID: "targeted:pages/about.pk",
		Result:      &annotator_dto.ProjectAnnotationResult{},
		Targeted:    true,
	})
	service.seo.stop(errSEOGenerationStopped)

	assert.Zero(t, mockSEO.GenerateArtefactsCallCount.Load(),
		"a targeted result covers only the rebuilt components, so it must not regenerate the sitemap")
}

func TestProcessSEOArtefacts_CallsService_WhenPresent(t *testing.T) {
	t.Parallel()

	done := make(chan struct{})
	mockSEO := &MockSEOService{
		GenerateArtefactsFunc: func(_ context.Context, _ *seo_dto.ProjectView) error {
			close(done)
			return nil
		},
	}

	service := mustBuildDaemonService(t, &DaemonServiceDependencies{SEOService: mockSEO})

	result := &annotator_dto.ProjectAnnotationResult{}

	service.processSEOArtefacts(t.Context(), result, coordinator_dto.BuildGeneration{})

	select {
	case <-done:

	case <-time.After(time.Second):
		assert.Fail(t, "processSEOArtefacts did not call SEO service")
	}
}

func TestProcessSEOArtefacts_HandlesError_WhenServiceFails(t *testing.T) {
	t.Parallel()

	done := make(chan struct{})
	mockSEO := &MockSEOService{
		GenerateArtefactsFunc: func(_ context.Context, _ *seo_dto.ProjectView) error {
			defer close(done)
			return errors.New("seo generation failed")
		},
	}

	service := mustBuildDaemonService(t, &DaemonServiceDependencies{SEOService: mockSEO})

	result := &annotator_dto.ProjectAnnotationResult{}

	service.processSEOArtefacts(t.Context(), result, coordinator_dto.BuildGeneration{})

	select {
	case <-done:

	case <-time.After(time.Second):
		assert.Fail(t, "processSEOArtefacts goroutine did not complete")
	}
}

func TestHandleBuildNotifications_StopsOnContextDone(t *testing.T) {
	t.Parallel()

	dependencies := &DaemonServiceDependencies{}

	service := mustBuildDaemonService(t, dependencies)

	notifications := make(chan coordinator_domain.BuildNotification, 10)

	ctx, cancel := context.WithCancelCause(t.Context())

	var wg sync.WaitGroup
	wg.Go(func() {
		service.handleBuildNotifications(ctx, notifications)
	})

	cancel(fmt.Errorf("test: simulating cancelled context"))

	done := make(chan struct{})
	go func() {
		wg.Wait()
		close(done)
	}()

	select {
	case <-done:

	case <-time.After(time.Second):
		assert.Fail(t, "handleBuildNotifications did not exit on context cancellation")
	}
}

func TestHandleBuildNotifications_StopsOnChannelClose(t *testing.T) {
	t.Parallel()

	dependencies := &DaemonServiceDependencies{}

	service := mustBuildDaemonService(t, dependencies)

	notifications := make(chan coordinator_domain.BuildNotification, 10)

	ctx := t.Context()

	var wg sync.WaitGroup
	wg.Go(func() {
		service.handleBuildNotifications(ctx, notifications)
	})

	close(notifications)

	done := make(chan struct{})
	go func() {
		wg.Wait()
		close(done)
	}()

	select {
	case <-done:

	case <-time.After(time.Second):
		assert.Fail(t, "handleBuildNotifications did not exit on channel close")
	}
}

func TestGetHandler_ReturnsFinalRouter(t *testing.T) {
	t.Parallel()

	expectedRouter := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})

	dependencies := &DaemonServiceDependencies{
		FinalRouter: expectedRouter,
	}

	service := mustBuildDaemonService(t, dependencies)

	handler := service.GetHandler()
	require.NotNil(t, handler, "expected non-nil handler")
}

func TestRunDev_GracefulShutdown(t *testing.T) {
	t.Parallel()

	notifier := NewMockSignalNotifier()

	mockServer := newMockServerAdapter()
	mockServer.ListenAndServeFunc = func(_ string, _ http.Handler) error {
		select {
		case <-mockServer.shutdownCh:
			return http.ErrServerClosed
		case <-time.After(15 * time.Second):
			assert.Fail(t, "ListenAndServeFunc: shutdown channel never closed within 15s")
			return http.ErrServerClosed
		}
	}

	dependencies := &DaemonServiceDependencies{
		DaemonConfig:   testDaemonConfig(),
		Server:         mockServer,
		FinalRouter:    http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(200) }),
		SignalNotifier: notifier,
	}

	service := mustBuildDaemonService(t, dependencies)

	done := make(chan error, 1)
	go func() {
		done <- service.RunDev(t.Context())
	}()

	select {
	case <-notifier.AwaitNotifyContext():
	case <-time.After(10 * time.Second):
		require.Fail(t, "timed out waiting for NotifyContext to be called")
	}

	notifier.Trigger()

	select {
	case err := <-done:
		require.NoError(t, err, "expected nil error on graceful shutdown")
	case <-time.After(15 * time.Second):
		require.Fail(t, "RunDev did not return after signal trigger")
	}
}

func TestRunDev_ServerError(t *testing.T) {
	t.Parallel()

	notifier := NewMockSignalNotifier()
	serverErr := errors.New("bind failed")

	mockServer := &MockServerAdapter{
		ListenAndServeFunc: func(_ string, _ http.Handler) error {
			return serverErr
		},
	}

	dependencies := &DaemonServiceDependencies{
		DaemonConfig:   testDaemonConfig(),
		Server:         mockServer,
		FinalRouter:    http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(200) }),
		SignalNotifier: notifier,
	}

	service := mustBuildDaemonService(t, dependencies)

	done := make(chan error, 1)
	go func() {
		done <- service.RunDev(t.Context())
	}()

	select {
	case err := <-done:
		assert.ErrorIs(t, err, serverErr, "expected server error")
	case <-time.After(5 * time.Second):
		require.Fail(t, "RunDev did not return after server error")
	}
}

func TestRunDev_SubscribesToCoordinator(t *testing.T) {
	t.Parallel()

	notifier := NewMockSignalNotifier()
	mockCoordinator := &coordinator_domain.MockCoordinatorService{}

	mockServer := newMockServerAdapter()
	mockServer.ListenAndServeFunc = func(_ string, _ http.Handler) error {
		select {
		case <-mockServer.shutdownCh:
			return http.ErrServerClosed
		case <-time.After(5 * time.Second):
			return http.ErrServerClosed
		}
	}

	dependencies := &DaemonServiceDependencies{
		DaemonConfig:   testDaemonConfig(),
		Server:         mockServer,
		FinalRouter:    http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(200) }),
		SignalNotifier: notifier,
		BuildEvents:    mockCoordinator,
	}

	service := mustBuildDaemonService(t, dependencies)

	done := make(chan error, 1)
	go func() {
		done <- service.RunDev(t.Context())
	}()

	subscribed := waitForCondition(2*time.Second, func() bool {
		return mockCoordinator.SubscribeCallCount.Load() > 0
	})
	require.True(t, subscribed, "timed out waiting for Subscribe to be called on coordinator")

	notifier.Trigger()

	select {
	case <-done:
	case <-time.After(5 * time.Second):
		require.Fail(t, "RunDev did not return")
	}
}

func TestRunProd_GracefulShutdown(t *testing.T) {
	t.Parallel()

	notifier := NewMockSignalNotifier()

	mockServer := newMockServerAdapter()
	t.Cleanup(func() { _ = mockServer.Shutdown(context.Background()) })
	mockServer.ListenAndServeFunc = func(_ string, _ http.Handler) error {
		select {
		case <-mockServer.shutdownCh:
			return http.ErrServerClosed
		case <-time.After(5 * time.Second):
			return http.ErrServerClosed
		}
	}

	dependencies := &DaemonServiceDependencies{
		DaemonConfig:   testDaemonConfig(),
		Server:         mockServer,
		FinalRouter:    http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(200) }),
		SignalNotifier: notifier,
	}

	service := mustBuildDaemonService(t, dependencies)

	done := make(chan error, 1)
	go func() {
		done <- service.RunProd(t.Context())
	}()

	select {
	case <-notifier.AwaitNotifyContext():
	case <-time.After(10 * time.Second):
		require.Fail(t, "timed out waiting for NotifyContext to be called")
	}

	notifier.Trigger()

	select {
	case err := <-done:
		assert.NoError(t, err, "expected nil error on graceful shutdown")
	case <-time.After(5 * time.Second):
		require.Fail(t, "RunProd did not return after signal trigger")
	}
}

func TestRunProd_ServerError(t *testing.T) {
	t.Parallel()

	notifier := NewMockSignalNotifier()
	serverErr := errors.New("bind failed")

	mockServer := &MockServerAdapter{
		ListenAndServeFunc: func(_ string, _ http.Handler) error {
			return serverErr
		},
	}

	dependencies := &DaemonServiceDependencies{
		DaemonConfig:   testDaemonConfig(),
		Server:         mockServer,
		FinalRouter:    http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(200) }),
		SignalNotifier: notifier,
	}

	service := mustBuildDaemonService(t, dependencies)

	done := make(chan error, 1)
	go func() {
		done <- service.RunProd(t.Context())
	}()

	select {
	case err := <-done:
		assert.ErrorIs(t, err, serverErr, "expected server error")
	case <-time.After(5 * time.Second):
		require.Fail(t, "RunProd did not return after server error")
	}
}

func TestRunProd_DisablesWatchMode(t *testing.T) {
	t.Parallel()

	notifier := NewMockSignalNotifier()

	mockServer := newMockServerAdapter()
	t.Cleanup(func() { _ = mockServer.Shutdown(context.Background()) })

	mockServer.ListenAndServeFunc = func(_ string, _ http.Handler) error {
		<-mockServer.shutdownCh
		return http.ErrServerClosed
	}

	watchMode := true

	dependencies := &DaemonServiceDependencies{
		DaemonConfig:   testDaemonConfig(),
		WatchMode:      &watchMode,
		Server:         mockServer,
		FinalRouter:    http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(200) }),
		SignalNotifier: notifier,
	}

	service := mustBuildDaemonService(t, dependencies)

	done := make(chan error, 1)
	go func() {
		done <- service.RunProd(t.Context())
	}()

	select {
	case <-notifier.AwaitNotifyContext():
	case <-time.After(30 * time.Second):
		require.Fail(t, "timed out waiting for NotifyContext to be called")
	}

	notifier.Trigger()

	select {
	case <-done:
	case <-time.After(30 * time.Second):
		require.Fail(t, "RunProd did not return")
	}

	assert.False(t, watchMode, "expected WatchMode to be disabled in prod mode")
}

func TestLaunchDaemonProcess_ReturnsErrChan(t *testing.T) {
	t.Parallel()

	mockServer := &MockServerAdapter{
		ListenAndServeFunc: func(_ string, _ http.Handler) error {
			return http.ErrServerClosed
		},
	}

	dependencies := &DaemonServiceDependencies{
		DaemonConfig: testDaemonConfig(),
		Server:       mockServer,
		FinalRouter:  http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(200) }),
	}

	service := mustBuildDaemonService(t, dependencies)

	errChan := service.launchDaemonProcess(t.Context())
	require.NotNil(t, errChan, "expected non-nil error channel")

	select {
	case <-errChan:

	case <-time.After(5 * time.Second):
		require.Fail(t, "error channel was not closed")
	}
}

func TestLaunchDaemonProcess_PropagatesServerError(t *testing.T) {
	t.Parallel()

	serverErr := errors.New("server crashed")

	mockServer := &MockServerAdapter{
		ListenAndServeFunc: func(_ string, _ http.Handler) error {
			return serverErr
		},
	}

	dependencies := &DaemonServiceDependencies{
		DaemonConfig: testDaemonConfig(),
		Server:       mockServer,
		FinalRouter:  http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(200) }),
	}

	service := mustBuildDaemonService(t, dependencies)

	errChan := service.launchDaemonProcess(t.Context())

	select {
	case err := <-errChan:
		assert.ErrorIs(t, err, serverErr, "expected server error")
	case <-time.After(5 * time.Second):
		require.Fail(t, "did not receive error from channel")
	}
}

func TestAwaitShutdownDev_ContextCancelled(t *testing.T) {
	t.Parallel()

	dependencies := &DaemonServiceDependencies{}

	service := mustBuildDaemonService(t, dependencies)
	serverErrChan := make(chan error, 1)

	ctx, cancel := context.WithCancelCause(t.Context())

	var wg sync.WaitGroup
	var result error

	wg.Go(func() {
		result = service.awaitShutdownDev(ctx, getNoopSpan(), serverErrChan)
	})

	cancel(fmt.Errorf("test: simulating cancelled context"))
	wg.Wait()

	assert.NoError(t, result, "expected nil error on context cancellation")
}

func TestAwaitShutdownDev_ServerError(t *testing.T) {
	t.Parallel()

	dependencies := &DaemonServiceDependencies{}

	service := mustBuildDaemonService(t, dependencies)

	serverErr := errors.New("server failed")
	serverErrChan := make(chan error, 1)
	serverErrChan <- serverErr

	result := service.awaitShutdownDev(t.Context(), getNoopSpan(), serverErrChan)

	assert.ErrorIs(t, result, serverErr, "expected server error")
}

func TestMockSignalNotifier_WasTriggered(t *testing.T) {
	t.Parallel()

	notifier := NewMockSignalNotifier()

	assert.False(t, notifier.WasTriggered(), "expected WasTriggered=false before trigger")

	notifier.NotifyContext(t.Context())
	notifier.Trigger()

	assert.True(t, notifier.WasTriggered(), "expected WasTriggered=true after trigger")
}

func TestMockSignalNotifier_Reset(t *testing.T) {
	t.Parallel()

	notifier := NewMockSignalNotifier()

	notifier.NotifyContext(t.Context())
	notifier.Trigger()
	notifier.Reset()

	assert.False(t, notifier.WasTriggered(), "expected WasTriggered=false after reset")
}

func TestStop_StopsOrchestratorService(t *testing.T) {
	t.Parallel()

	mockOrchestrator := &orchestrator_domain.MockOrchestratorService{}

	dependencies := &DaemonServiceDependencies{
		OrchestratorService: mockOrchestrator,
	}

	service := mustBuildDaemonService(t, dependencies)

	_ = service.Stop(t.Context())

	assert.Positive(t, mockOrchestrator.StopCallCount.Load(),
		"expected orchestrator Stop() to be called")
}

func TestProcessSEOArtefacts_SkipsOnceSEOGenerationHasStopped(t *testing.T) {
	t.Parallel()

	mockSEO := &MockSEOService{
		GenerateArtefactsFunc: func(_ context.Context, _ *seo_dto.ProjectView) error {
			return nil
		},
	}

	dependencies := &DaemonServiceDependencies{
		DaemonConfig: testDaemonConfig(),
		SEOService:   mockSEO,
	}

	service := mustBuildDaemonService(t, dependencies)

	service.seo.stop(errSEOGenerationStopped)

	service.processSEOArtefacts(t.Context(), &annotator_dto.ProjectAnnotationResult{}, coordinator_dto.BuildGeneration{})
	service.seo.stop(errSEOGenerationStopped)

	assert.Zero(t, mockSEO.GenerateArtefactsCallCount.Load(),
		"nothing is generated once the daemon has stopped SEO generation")
}
