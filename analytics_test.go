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

package piko

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/piko/internal/analytics/analytics_dto"
	"piko.sh/piko/internal/bootstrap"
	"piko.sh/piko/internal/daemon/daemon_dto"
	"piko.sh/piko/internal/shutdown"
	"piko.sh/piko/wdk/maths"
)

type testAuth struct {
	userID        string
	authenticated bool
}

func (a *testAuth) IsAuthenticated() bool { return a.authenticated }
func (a *testAuth) UserID() string        { return a.userID }
func (a *testAuth) Get(_ string) any      { return nil }

func TestSetAnalyticsRevenue(t *testing.T) {
	pctx := daemon_dto.AcquirePikoRequestCtx()
	defer daemon_dto.ReleasePikoRequestCtx(pctx)
	ctx := daemon_dto.WithPikoRequestCtx(context.Background(), pctx)

	revenue := maths.NewMoneyFromString("29.99", "GBP")
	SetAnalyticsRevenue(ctx, revenue)

	require.NotNil(t, pctx.AnalyticsRevenue, "AnalyticsRevenue should be set")
	assert.Equal(t, "29.99", pctx.AnalyticsRevenue.MustNumber())

	currencyCode, err := pctx.AnalyticsRevenue.CurrencyCode()
	require.NoError(t, err)
	assert.Equal(t, "GBP", currencyCode)
}

func TestSetAnalyticsRevenue_NilContext(t *testing.T) {

	SetAnalyticsRevenue(context.Background(), maths.NewMoneyFromString("10.00", "GBP"))
}

func TestAddAnalyticsProperty(t *testing.T) {
	pctx := daemon_dto.AcquirePikoRequestCtx()
	defer daemon_dto.ReleasePikoRequestCtx(pctx)
	ctx := daemon_dto.WithPikoRequestCtx(context.Background(), pctx)

	AddAnalyticsProperty(ctx, "variant", "B")
	AddAnalyticsProperty(ctx, "category", "blog")

	require.NotNil(t, pctx.AnalyticsProperties)
	assert.Equal(t, "B", pctx.AnalyticsProperties["variant"])
	assert.Equal(t, "blog", pctx.AnalyticsProperties["category"])
}

func TestAddAnalyticsProperty_LazyMapAllocation(t *testing.T) {
	pctx := daemon_dto.AcquirePikoRequestCtx()
	defer daemon_dto.ReleasePikoRequestCtx(pctx)

	assert.Nil(t, pctx.AnalyticsProperties, "map should be nil before first use")

	ctx := daemon_dto.WithPikoRequestCtx(context.Background(), pctx)
	AddAnalyticsProperty(ctx, "key", "value")

	assert.NotNil(t, pctx.AnalyticsProperties, "map should be allocated on first use")
}

func TestAddAnalyticsProperty_NilContext(t *testing.T) {
	AddAnalyticsProperty(context.Background(), "key", "value")
}

func TestSetAnalyticsEventName(t *testing.T) {
	pctx := daemon_dto.AcquirePikoRequestCtx()
	defer daemon_dto.ReleasePikoRequestCtx(pctx)
	ctx := daemon_dto.WithPikoRequestCtx(context.Background(), pctx)

	SetAnalyticsEventName(ctx, "signup")

	assert.Equal(t, "signup", pctx.AnalyticsEventName)
}

func TestSetAnalyticsEventName_NilContext(t *testing.T) {
	SetAnalyticsEventName(context.Background(), "should-not-panic")
}

func TestEnrichEventFromRequestCtx_FillsEmptyFields(t *testing.T) {
	pctx := &daemon_dto.PikoRequestCtx{
		ClientIP:       "203.0.113.50",
		Locale:         "de",
		MatchedPattern: "/users/{id}",
		Hostname:       "example.com",
		CachedAuth: &testAuth{
			authenticated: true,
			userID:        "user-42",
		},
	}

	event := &analytics_dto.Event{}
	enrichEventFromRequestCtx(event, pctx)

	assert.Equal(t, "203.0.113.50", event.ClientIP)
	assert.Equal(t, "de", event.Locale)
	assert.Equal(t, "/users/{id}", event.MatchedPattern)
	assert.Equal(t, "example.com", event.Hostname)
	assert.Equal(t, "user-42", event.UserID)
}

func TestEnrichEventFromRequestCtx_DoesNotOverwriteExistingFields(t *testing.T) {
	pctx := &daemon_dto.PikoRequestCtx{
		ClientIP:       "203.0.113.50",
		Locale:         "de",
		MatchedPattern: "/users/{id}",
		Hostname:       "example.com",
		CachedAuth: &testAuth{
			authenticated: true,
			userID:        "pctx-user",
		},
	}

	event := &analytics_dto.Event{
		ClientIP:       "10.0.0.1",
		Locale:         "en",
		MatchedPattern: "/custom",
		Hostname:       "other.com",
		UserID:         "existing-user",
	}
	enrichEventFromRequestCtx(event, pctx)

	assert.Equal(t, "10.0.0.1", event.ClientIP, "should not overwrite ClientIP")
	assert.Equal(t, "en", event.Locale, "should not overwrite Locale")
	assert.Equal(t, "/custom", event.MatchedPattern, "should not overwrite MatchedPattern")
	assert.Equal(t, "other.com", event.Hostname, "should not overwrite Hostname")
	assert.Equal(t, "existing-user", event.UserID, "should not overwrite UserID")
}

func TestEnrichEventFromRequestCtx_UnauthenticatedSkipsUserID(t *testing.T) {
	pctx := &daemon_dto.PikoRequestCtx{
		ClientIP: "10.0.0.1",
		CachedAuth: &testAuth{
			authenticated: false,
			userID:        "should-not-appear",
		},
	}

	event := &analytics_dto.Event{}
	enrichEventFromRequestCtx(event, pctx)

	assert.Empty(t, event.UserID, "unauthenticated auth should not set UserID")
}

func TestEnrichEventFromRequestCtx_NilAuth(t *testing.T) {
	pctx := &daemon_dto.PikoRequestCtx{
		ClientIP: "10.0.0.1",
	}

	event := &analytics_dto.Event{}
	enrichEventFromRequestCtx(event, pctx)

	assert.Empty(t, event.UserID)
	assert.Equal(t, "10.0.0.1", event.ClientIP)
}

type recordingAnalyticsCollector struct {
	mu     sync.Mutex
	events []analytics_dto.Event
}

func (*recordingAnalyticsCollector) Start(context.Context) {}

func (c *recordingAnalyticsCollector) Collect(_ context.Context, event *analytics_dto.Event) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.events = append(c.events, analytics_dto.Event{EventName: event.EventName, ClientIP: event.ClientIP, Locale: event.Locale})
	return nil
}

func (*recordingAnalyticsCollector) Flush(context.Context) error { return nil }

func (*recordingAnalyticsCollector) Close(context.Context) error { return nil }

func (*recordingAnalyticsCollector) Name() string { return "recording" }

func (c *recordingAnalyticsCollector) collected() []analytics_dto.Event {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]analytics_dto.Event(nil), c.events...)
}

func TestTrackAnalyticsEvent_IsANoOpWithoutAService(t *testing.T) {
	assert.Nil(t, bootstrap.GetGlobalAnalyticsService())

	assert.NotPanics(t, func() {
		TrackAnalyticsEvent(t.Context(), nil)
		TrackAnalyticsEvent(t.Context(), &AnalyticsEvent{EventName: "ignored"})
	})
}

func TestTrackAnalyticsEvent_SendsEnrichedEventsToCollectors(t *testing.T) {
	shutdown.Reset()
	t.Cleanup(shutdown.Reset)

	collector := &recordingAnalyticsCollector{}
	container := bootstrap.NewContainer(WithBackendAnalytics(collector))
	require.NotNil(t, container.GetAnalyticsService())

	pctx := daemon_dto.AcquirePikoRequestCtx()
	t.Cleanup(func() { daemon_dto.ReleasePikoRequestCtx(pctx) })
	pctx.ClientIP = "198.51.100.7"
	pctx.Locale = "cy"
	ctx := daemon_dto.WithPikoRequestCtx(t.Context(), pctx)

	TrackAnalyticsEvent(ctx, &AnalyticsEvent{EventName: "signup"})
	shutdown.Cleanup(t.Context(), 5*time.Second)

	assert.Equal(t, []analytics_dto.Event{{EventName: "signup", ClientIP: "198.51.100.7", Locale: "cy"}}, collector.collected())
	assert.Nil(t, bootstrap.GetGlobalAnalyticsService())
}

func TestAnalyticsNames_AreClampedToTheNameLimit(t *testing.T) {
	longName := strings.Repeat("n", 1000)

	testCases := []struct {
		name  string
		set   func(ctx context.Context, name string)
		value func(pctx *daemon_dto.PikoRequestCtx) string
	}{
		{name: "SetAnalyticsEventName", set: SetAnalyticsEventName, value: func(p *daemon_dto.PikoRequestCtx) string { return p.AnalyticsEventName }},
		{name: "SetAnalyticsActionName", set: SetAnalyticsActionName, value: func(p *daemon_dto.PikoRequestCtx) string { return p.AnalyticsActionName }},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			pctx := daemon_dto.AcquirePikoRequestCtx()
			defer daemon_dto.ReleasePikoRequestCtx(pctx)
			ctx := daemon_dto.WithPikoRequestCtx(t.Context(), pctx)

			testCase.set(ctx, "checkout")
			assert.Equal(t, "checkout", testCase.value(pctx))

			testCase.set(ctx, longName)
			clamped := testCase.value(pctx)
			assert.NotEmpty(t, clamped)
			assert.Less(t, len(clamped), len(longName))
			assert.True(t, strings.HasPrefix(longName, clamped))

			assert.NotPanics(t, func() { testCase.set(t.Context(), "outside a request") })
		})
	}
}

func TestAddAnalyticsProperty_DropsPropertiesBeyondTheLimit(t *testing.T) {
	pctx := daemon_dto.AcquirePikoRequestCtx()
	defer daemon_dto.ReleasePikoRequestCtx(pctx)
	ctx := daemon_dto.WithPikoRequestCtx(context.Background(), pctx)

	for index := range maxAnalyticsProperties + 1 {
		AddAnalyticsProperty(ctx, fmt.Sprintf("key-%d", index), "value")
	}

	assert.Len(t, pctx.AnalyticsProperties, maxAnalyticsProperties)
	assert.NotContains(t, pctx.AnalyticsProperties, fmt.Sprintf("key-%d", maxAnalyticsProperties))
}

// recordingCollector is an analytics collector that hands each event's client IP and
// event name to received.
type recordingCollector struct {
	// received carries the client IP and event name of each collected event.
	received chan [2]string
}

func (*recordingCollector) Start(_ context.Context) {}

func (c *recordingCollector) Collect(_ context.Context, event *analytics_dto.Event) error {
	c.received <- [2]string{event.ClientIP, event.EventName}
	return nil
}

func (*recordingCollector) Flush(_ context.Context) error { return nil }

func (*recordingCollector) Close(_ context.Context) error { return nil }

func (*recordingCollector) Name() string { return "recording" }

func TestSetAnalyticsActionName(t *testing.T) {
	pctx := daemon_dto.AcquirePikoRequestCtx()
	defer daemon_dto.ReleasePikoRequestCtx(pctx)
	ctx := daemon_dto.WithPikoRequestCtx(t.Context(), pctx)

	SetAnalyticsActionName(ctx, "contact.submit")
	assert.Equal(t, "contact.submit", pctx.AnalyticsActionName)

	SetAnalyticsActionName(t.Context(), "ignored")
}

func TestAnalyticsNamesAreClamped(t *testing.T) {
	pctx := daemon_dto.AcquirePikoRequestCtx()
	defer daemon_dto.ReleasePikoRequestCtx(pctx)
	ctx := daemon_dto.WithPikoRequestCtx(t.Context(), pctx)
	longName := strings.Repeat("n", 4096)

	SetAnalyticsEventName(ctx, longName)
	SetAnalyticsActionName(ctx, longName)

	assert.Less(t, len(pctx.AnalyticsEventName), len(longName), "a long event name is shortened")
	assert.Less(t, len(pctx.AnalyticsActionName), len(longName), "a long action name is shortened")
}

func TestAddAnalyticsPropertyDropsPropertiesPastTheLimit(t *testing.T) {
	pctx := daemon_dto.AcquirePikoRequestCtx()
	defer daemon_dto.ReleasePikoRequestCtx(pctx)
	ctx := daemon_dto.WithPikoRequestCtx(t.Context(), pctx)

	for index := range maxAnalyticsProperties + 1 {
		AddAnalyticsProperty(ctx, fmt.Sprintf("key-%d", index), "value")
	}

	assert.Len(t, pctx.AnalyticsProperties, maxAnalyticsProperties)
	assert.NotContains(t, pctx.AnalyticsProperties, fmt.Sprintf("key-%d", maxAnalyticsProperties))
}

// TestTrackAnalyticsEvent is not parallel: it starts the process-wide analytics service
// and shutdown manager.
func TestTrackAnalyticsEvent(t *testing.T) {
	shutdown.Reset()
	t.Cleanup(func() {
		shutdown.Cleanup(context.Background(), stopTimeout)
		shutdown.Reset()
	})

	TrackAnalyticsEvent(t.Context(), nil)
	TrackAnalyticsEvent(t.Context(), &analytics_dto.Event{EventName: "before-start"})

	collector := &recordingCollector{received: make(chan [2]string, 1)}
	container := bootstrap.NewContainer(WithBackendAnalytics(collector))
	require.NotNil(t, container.GetAnalyticsService())

	pctx := daemon_dto.AcquirePikoRequestCtx()
	defer daemon_dto.ReleasePikoRequestCtx(pctx)
	pctx.ClientIP = "198.51.100.7"
	ctx := daemon_dto.WithPikoRequestCtx(t.Context(), pctx)

	TrackAnalyticsEvent(ctx, &analytics_dto.Event{EventName: "signup"})

	select {
	case received := <-collector.received:
		assert.Equal(t, [2]string{"198.51.100.7", "signup"}, received, "the event is enriched from the request")
	case <-time.After(10 * time.Second):
		require.Fail(t, "the collector never received the event")
	}
}
