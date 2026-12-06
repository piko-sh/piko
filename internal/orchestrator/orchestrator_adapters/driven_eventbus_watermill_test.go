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
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ThreeDotsLabs/watermill/message"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/piko/internal/orchestrator/orchestrator_domain"
)

func TestNewWatermillEventBus(t *testing.T) {
	t.Parallel()

	bus := NewWatermillEventBus(nil, nil, nil)
	require.NotNil(t, bus)

	web, ok := bus.(*watermillEventBus)
	require.True(t, ok)
	assert.NotNil(t, web.subscriptions)
	assert.False(t, web.isClosed)
}

func TestNewWatermillEventBus_WithComponents(t *testing.T) {
	t.Parallel()

	router, err := message.NewRouter(message.RouterConfig{}, nil)
	require.NoError(t, err)

	bus := NewWatermillEventBus(nil, nil, router)
	require.NotNil(t, bus)

	web, ok := bus.(*watermillEventBus)
	require.True(t, ok, "expected *watermillEventBus")
	assert.Equal(t, router, web.Router())
	assert.Nil(t, web.Publisher())
	assert.Nil(t, web.Subscriber())
}

func TestWatermillEventBus_CheckNotClosed_Open(t *testing.T) {
	t.Parallel()

	web := &watermillEventBus{
		subscriptions: make(map[string]*watermillSubscription),
		isClosed:      false,
	}

	_, span, _ := log.Span(t.Context(), "test")
	defer span.End()

	err := web.checkNotClosed(t.Context(), span)
	assert.NoError(t, err)
}

func TestWatermillEventBus_CheckNotClosed_Closed(t *testing.T) {
	t.Parallel()

	web := &watermillEventBus{
		subscriptions: make(map[string]*watermillSubscription),
		isClosed:      true,
	}

	_, span, _ := log.Span(t.Context(), "test")
	defer span.End()

	err := web.checkNotClosed(t.Context(), span)
	require.Error(t, err)
	assert.ErrorIs(t, err, orchestrator_domain.ErrServiceClosed)
}

func TestWatermillEventBus_MarkAsClosed(t *testing.T) {
	t.Parallel()

	web := &watermillEventBus{
		subscriptions: make(map[string]*watermillSubscription),
		isClosed:      false,
	}

	assert.True(t, web.markAsClosed(), "first call should succeed")
	assert.False(t, web.markAsClosed(), "second call should indicate already closed")
	assert.True(t, web.isClosed)
}

func TestWatermillEventBus_CloseAlreadyClosed(t *testing.T) {
	t.Parallel()

	router, err := message.NewRouter(message.RouterConfig{}, nil)
	require.NoError(t, err)

	web := &watermillEventBus{
		subscriptions: make(map[string]*watermillSubscription),
		isClosed:      true,
		router:        router,
	}

	err = web.Close(t.Context())
	assert.NoError(t, err)
}

func TestWatermillEventBus_CreateSubscription(t *testing.T) {
	t.Parallel()

	web := &watermillEventBus{
		subscriptions: make(map[string]*watermillSubscription),
		isClosed:      false,
	}

	eventChannel, ctx := web.createSubscription(t.Context(), "test-topic")
	require.NotNil(t, eventChannel)
	require.NotNil(t, ctx)

	assert.Equal(t, eventBusSubscriptionBufferSize, cap(eventChannel))

	sub, exists := web.subscriptions["test-topic"]
	require.True(t, exists)
	assert.Equal(t, "test-topic", sub.topic)
	assert.NotNil(t, sub.cancelFunc)
	assert.Equal(t, eventChannel, sub.outputChan)
}

func TestWatermillEventBus_Unsubscribe(t *testing.T) {
	t.Parallel()

	web := &watermillEventBus{
		subscriptions: make(map[string]*watermillSubscription),
		isClosed:      false,
	}

	eventChannel, _ := web.createSubscription(t.Context(), "test-topic")
	require.NotNil(t, eventChannel)
	assert.Len(t, web.subscriptions, 1)

	web.unsubscribe(t.Context(), "test-topic")
	assert.Len(t, web.subscriptions, 0)
}

func TestWatermillEventBus_UnsubscribeNonExistent(t *testing.T) {
	t.Parallel()

	web := &watermillEventBus{
		subscriptions: make(map[string]*watermillSubscription),
		isClosed:      false,
	}

	web.unsubscribe(t.Context(), "nonexistent-topic")
	assert.Len(t, web.subscriptions, 0)
}

func TestWatermillEventBus_PublishWhenClosed(t *testing.T) {
	t.Parallel()

	web := &watermillEventBus{
		subscriptions: make(map[string]*watermillSubscription),
		isClosed:      true,
	}

	ctx := t.Context()
	event := orchestrator_domain.Event{
		Type:    orchestrator_domain.EventType("test"),
		Payload: map[string]any{"key": "value"},
	}

	err := web.Publish(ctx, "topic", event)
	require.Error(t, err)
	assert.ErrorIs(t, err, orchestrator_domain.ErrServiceClosed)
}

type recordingPublisher struct {
	published []*message.Message
}

func (p *recordingPublisher) Publish(_ string, messages ...*message.Message) error {
	p.published = append(p.published, messages...)
	return nil
}

func (*recordingPublisher) Close() error { return nil }

func TestWatermillEventBus_Publish_PayloadLimit(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name          string
		value         string
		wantErr       bool
		wantPublished int
	}{
		{name: "payload within the limit is published", value: "small", wantPublished: 1},
		{name: "payload over the limit is refused", value: strings.Repeat("x", 512), wantErr: true},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			publisher := &recordingPublisher{}
			bus := NewWatermillEventBus(publisher, nil, nil, WithMaxEventPayloadBytes(256))

			err := bus.Publish(t.Context(), "topic", orchestrator_domain.Event{
				Type:    orchestrator_domain.EventType("test"),
				Payload: map[string]any{"value": tc.value},
			})
			if tc.wantErr {
				require.ErrorIs(t, err, ErrEventPayloadTooLarge)
			} else {
				require.NoError(t, err)
			}
			assert.Len(t, publisher.published, tc.wantPublished,
				"a message every subscriber would drop unread must never be published")
		})
	}
}

func TestWatermillEventBus_SubscribeWhenClosed(t *testing.T) {
	t.Parallel()

	web := &watermillEventBus{
		subscriptions: make(map[string]*watermillSubscription),
		isClosed:      true,
	}

	ctx := t.Context()
	eventChannel, err := web.Subscribe(ctx, "topic")
	require.Error(t, err)
	assert.Nil(t, eventChannel)
	assert.ErrorIs(t, err, orchestrator_domain.ErrServiceClosed)
}

func TestWatermillEventBus_SubscribeWithHandlerWhenClosed(t *testing.T) {
	t.Parallel()

	web := &watermillEventBus{
		subscriptions: make(map[string]*watermillSubscription),
		isClosed:      true,
	}

	ctx := t.Context()
	err := web.SubscribeWithHandler(ctx, "topic", func(_ context.Context, _ orchestrator_domain.Event) error {
		return nil
	})
	require.Error(t, err)
	assert.ErrorIs(t, err, orchestrator_domain.ErrServiceClosed)
}

func TestWatermillEventBus_CloseAllSubscriptions(t *testing.T) {
	t.Parallel()

	ctx := t.Context()

	web := &watermillEventBus{
		subscriptions: make(map[string]*watermillSubscription),
		isClosed:      false,
	}

	web.createSubscription(ctx, "topic-1")
	web.createSubscription(ctx, "topic-2")
	web.createSubscription(ctx, "topic-3")

	count := web.closeAllSubscriptions(ctx)

	assert.Equal(t, 3, count)
	assert.Nil(t, web.subscriptions)
}

func TestWatermillEventBus_CloseAllSubscriptions_Empty(t *testing.T) {
	t.Parallel()

	web := &watermillEventBus{
		subscriptions: make(map[string]*watermillSubscription),
		isClosed:      false,
	}

	ctx := t.Context()
	count := web.closeAllSubscriptions(ctx)

	assert.Equal(t, 0, count)
}

func TestWatermillEventBus_DefaultMaxPayloadBytes(t *testing.T) {
	t.Parallel()

	bus := NewWatermillEventBus(nil, nil, nil)
	web, ok := bus.(*watermillEventBus)
	require.True(t, ok)
	assert.Equal(t, int64(DefaultMaxEventPayloadBytes), web.effectiveMaxPayloadBytes())
}

func TestWatermillEventBus_WithMaxEventPayloadBytes(t *testing.T) {
	t.Parallel()

	bus := NewWatermillEventBus(nil, nil, nil, WithMaxEventPayloadBytes(1024))
	web, ok := bus.(*watermillEventBus)
	require.True(t, ok)
	assert.Equal(t, int64(1024), web.effectiveMaxPayloadBytes())
}

func TestWatermillEventBus_WithMaxEventPayloadBytes_NonPositiveResets(t *testing.T) {
	t.Parallel()

	bus := NewWatermillEventBus(nil, nil, nil, WithMaxEventPayloadBytes(0))
	web, ok := bus.(*watermillEventBus)
	require.True(t, ok)
	assert.Equal(t, int64(DefaultMaxEventPayloadBytes), web.effectiveMaxPayloadBytes())
}

func TestWatermillEventBus_ProcessMessage_RejectsOversize(t *testing.T) {
	t.Parallel()

	web := &watermillEventBus{
		subscriptions:   make(map[string]*watermillSubscription),
		maxPayloadBytes: 16,
		isClosed:        false,
	}

	wmMessage := message.NewMessage("test-id", make([]byte, 32))
	handlerCalled := false
	handler := func(_ context.Context, _ orchestrator_domain.Event) error {
		handlerCalled = true
		return nil
	}

	web.processMessage(t.Context(), "test-topic", wmMessage, handler)

	assert.False(t, handlerCalled, "handler should not be invoked for oversize payloads")
	select {
	case <-wmMessage.Acked():
	case <-wmMessage.Nacked():
		require.FailNow(t, "oversize payload should be Acked-and-dropped, not Nacked: retrying an oversize payload would just flood the bus")
	default:
		require.FailNow(t, "expected Ack signal")
	}
}

func TestWatermillEventBus_CreateChannelMessageHandler_AcksOversize(t *testing.T) {
	t.Parallel()

	web := &watermillEventBus{
		subscriptions:   make(map[string]*watermillSubscription),
		maxPayloadBytes: 16,
		isClosed:        false,
	}

	outputChan := make(chan orchestrator_domain.Event, 1)
	handler := web.createChannelMessageHandler(t.Context(), "test-topic", outputChan)

	wmMessage := message.NewMessage("test-id", make([]byte, 32))
	err := handler(wmMessage)
	require.NoError(t, err)

	select {
	case <-wmMessage.Acked():
	default:
		require.FailNow(t, "expected oversize message to be Acked to drain the queue")
	}

	select {
	case <-outputChan:
		require.FailNow(t, "oversize message must not reach the subscriber channel")
	default:
	}
}

func TestWatermillMonitor_RecoversFromPanic(t *testing.T) {
	t.Parallel()

	web := &watermillEventBus{}

	ctx, cancel := context.WithCancelCause(t.Context())
	web.monitorContextCancellation(ctx, "test-topic")
	cancel(errors.New("test cancel"))

	done := make(chan struct{})
	go func() {
		web.monitorWaitGroup.Wait()
		close(done)
	}()

	select {
	case <-done:
	case <-time.After(time.Second):
		require.FailNow(t, "monitor goroutine did not return; panic recovery may have leaked a hang")
	}
}

func TestWatermillEventBus_CloseChannelOnce(t *testing.T) {
	t.Parallel()

	web := &watermillEventBus{
		subscriptions: make(map[string]*watermillSubscription),
	}

	web.createSubscription(t.Context(), "topic-1")

	web.unsubscribe(t.Context(), "topic-1")
	web.subscriptions = make(map[string]*watermillSubscription)
	web.subscriptions["topic-1"] = &watermillSubscription{
		outputChan:  make(chan orchestrator_domain.Event),
		cancelFunc:  func(_ error) {},
		closeOutput: &sync.Once{},
		topic:       "topic-1",
	}
	first := web.subscriptions["topic-1"]
	first.closeChannel()
	require.NotPanics(t, func() {
		first.closeChannel()
	}, "second close must be a no-op via sync.Once")
}

func TestPayloadTime_ParsesRFC3339String(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 5, 3, 12, 34, 56, 789_000_000, time.UTC)
	payload := map[string]any{
		"executeAt": now.Format(time.RFC3339Nano),
	}

	got := payloadTime(t.Context(), payload, "executeAt")

	require.True(t, got.Equal(now), "expected parsed RFC3339Nano time to equal original; got %s", got)
}

func TestPayloadTime_ParsesRFC3339SecondsString(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 5, 3, 12, 34, 56, 0, time.UTC)
	payload := map[string]any{
		"executeAt": now.Format(time.RFC3339),
	}

	got := payloadTime(t.Context(), payload, "executeAt")

	require.True(t, got.Equal(now), "expected parsed RFC3339 time to equal original; got %s", got)
}

func TestPayloadTime_AcceptsNativeTimeTime(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 5, 3, 12, 34, 56, 0, time.UTC)
	payload := map[string]any{
		"executeAt": now,
	}

	got := payloadTime(t.Context(), payload, "executeAt")

	require.True(t, got.Equal(now))
}

func TestPayloadTime_UnparseableStringReturnsZero(t *testing.T) {
	t.Parallel()

	payload := map[string]any{
		"executeAt": "not a date",
	}

	got := payloadTime(t.Context(), payload, "executeAt")

	require.True(t, got.IsZero())
}

func TestPayloadTime_MissingKeyReturnsZero(t *testing.T) {
	t.Parallel()

	got := payloadTime(t.Context(), map[string]any{}, "executeAt")

	require.True(t, got.IsZero())
}

func TestWatermillEventBus_DeliverWithBackpressure(t *testing.T) {
	t.Parallel()

	queued := orchestrator_domain.Event{Type: orchestrator_domain.EventType("queued")}
	incoming := orchestrator_domain.Event{Type: orchestrator_domain.EventType("incoming")}

	testCases := []struct {
		name       string
		wantTypes  []orchestrator_domain.EventType
		mode       BackpressureMode
		bufferFull bool
		cancelled  bool
		wantAck    bool
	}{
		{
			name:      "free buffer delivers and acks",
			mode:      BackpressureDropNewest,
			wantTypes: []orchestrator_domain.EventType{"incoming"},
			wantAck:   true,
		},
		{
			name:       "cancelled subscription with a full buffer nacks",
			mode:       BackpressureBlock,
			bufferFull: true,
			cancelled:  true,
			wantTypes:  []orchestrator_domain.EventType{"queued"},
			wantAck:    false,
		},
		{
			name:       "drop newest acknowledges the incoming event when full",
			mode:       BackpressureDropNewest,
			bufferFull: true,
			wantTypes:  []orchestrator_domain.EventType{"queued"},
			wantAck:    true,
		},
		{
			name:       "drop oldest evicts the queued event to deliver the incoming one",
			mode:       BackpressureDropOldest,
			bufferFull: true,
			wantTypes:  []orchestrator_domain.EventType{"incoming"},
			wantAck:    true,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			bus := &watermillEventBus{backpressureMode: tc.mode}
			outputChan := make(chan orchestrator_domain.Event, 1)
			if tc.bufferFull {
				outputChan <- queued
			}

			subCtx, cancel := context.WithCancelCause(t.Context())
			defer cancel(errors.New("test finished"))
			if tc.cancelled {
				cancel(errors.New("subscription closed"))
			}

			wmMessage := message.NewMessage("message-id", nil)
			bus.deliverWithBackpressure(t.Context(), subCtx, outputChan, incoming, wmMessage)

			close(outputChan)
			var gotTypes []orchestrator_domain.EventType
			for event := range outputChan {
				gotTypes = append(gotTypes, event.Type)
			}
			assert.Equal(t, tc.wantTypes, gotTypes)

			select {
			case <-wmMessage.Acked():
				assert.True(t, tc.wantAck, "message should have been nacked")
			case <-wmMessage.Nacked():
				assert.False(t, tc.wantAck, "message should have been acked")
			default:
				require.FailNow(t, "message was neither acked nor nacked")
			}
		})
	}
}
