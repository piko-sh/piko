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
	"fmt"
	"maps"
	"math"
	"sync"
	"sync/atomic"
	"time"

	"github.com/ThreeDotsLabs/watermill"
	"github.com/ThreeDotsLabs/watermill/message"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"
	"piko.sh/json"
	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/piko/internal/orchestrator/orchestrator_domain"
	"piko.sh/piko/wdk/goroutine"
)

const (
	// logKeyTopic is the logging field key for the event bus topic name.
	logKeyTopic = "topic"

	// handlerErrorRetryDelay is how long a subscriber waits after a handler error before it
	// lets the message be redelivered.
	handlerErrorRetryDelay = 100 * time.Millisecond

	// logKeyMessageID is the log key for the unique ID of a Watermill message.
	logKeyMessageID = "messageID"

	// logKeyPayloadSize is the log field key for message payload size in bytes.
	logKeyPayloadSize = "payloadSize"

	// logKeyDurationMs is the logging key for operation duration in milliseconds.
	logKeyDurationMs = "duration_ms"

	// eventBusSubscriptionBufferSize is the buffer size for event bus subscription channels.
	eventBusSubscriptionBufferSize = 128

	// DefaultMaxEventPayloadBytes caps the watermill message payload size at 1 MiB before
	// unmarshal. Oversized payloads are rejected without allocating reflective decode
	// storage.
	DefaultMaxEventPayloadBytes = 1 << 20
)

// BackpressureMode controls how the channel-mode subscriber reacts when the
// per-subscription buffer fills up.
type BackpressureMode int

const (
	// BackpressureDropNewest discards the incoming message when the subscription buffer is
	// full.
	//
	// The message is acknowledged because deliberate dropping must not cause redelivery.
	BackpressureDropNewest BackpressureMode = iota

	// BackpressureDropOldest evicts one buffered event to make room for the incoming
	// message.
	//
	// The dropped event is counted towards WatermillEventBusDroppedEvents. Useful when
	// freshness matters more than completeness.
	BackpressureDropOldest

	// BackpressureBlock waits for buffer capacity to free up before delivering the message,
	// applying back-pressure to the broker. The goroutine still respects subscription
	// cancellation.
	BackpressureBlock
)

var (
	// ErrEventPayloadTooLarge is returned when a watermill message exceeds the configured
	// payload size cap. Callers can use errors.Is to detect this condition without parsing
	// the message.
	ErrEventPayloadTooLarge = errors.New("watermill event payload exceeds configured size limit")
)

// watermillEventBus adapts Watermill's Publisher and Subscriber interfaces to implement
// the EventBus interface.
//
// This adapter enables the orchestrator to use any Watermill-compatible pub/sub
// implementation (GoChannel, Redis, NATS, Kafka, etc.) whilst maintaining the existing
// EventBus contract.
//
// It supports two subscription modes: 1. Subscribe() - Channel-based, fire-and-forget
// (messages Acked immediately) 2. SubscribeWithHandler() - Handler-based with manual
// Ack/Nack control
type watermillEventBus struct {
	// publisher sends messages to topics.
	publisher message.Publisher

	// subscriber receives messages from topics.
	subscriber message.Subscriber

	// broadcastSubscriber receives every message on a topic in every process; nil means
	// subscriber already does, as an in-process bus's does.
	broadcastSubscriber message.Subscriber

	// router manages message routing and subscription handling.
	router *message.Router

	// subscriptions maps topic names to active subscription records for cleanup.
	subscriptions map[string]*watermillSubscription

	// rawIDPrefix is a random per-bus prefix for raw message IDs.
	rawIDPrefix string

	// monitorWaitGroup tracks background context-cancellation monitor goroutines so Close
	// can wait for them to finish.
	monitorWaitGroup sync.WaitGroup

	// processorWaitGroup tracks background message-processor goroutines spawned by
	// SubscribeWithHandler so Close can wait for them to finish.
	processorWaitGroup sync.WaitGroup

	// subscriptionsMutex guards access to the subscriptions map.
	subscriptionsMutex sync.RWMutex

	// maxPayloadBytes caps the watermill message payload size accepted by receive handlers.
	// A non-positive value falls back to DefaultMaxEventPayloadBytes.
	maxPayloadBytes int64

	// backpressureMode selects the policy applied when the per-subscription buffer is full.
	// Defaults to BackpressureDropNewest.
	backpressureMode BackpressureMode

	// isClosed indicates whether the event bus has been closed.
	isClosed bool

	// distributed is true when the bus carries messages between processes.
	distributed bool

	// rawIDSequence numbers the raw messages this bus publishes.
	rawIDSequence atomic.Uint64

	// closeMutex guards access to isClosed during shutdown checks.
	closeMutex sync.RWMutex
}

// WatermillEventBusOption configures optional behaviour for watermillEventBus instances.
// Options are applied in order and may overwrite earlier settings.
type WatermillEventBusOption func(*watermillEventBus)

// WithBroadcastSubscriber sets the subscriber that delivers every message on a topic to
// every process, for SubscribeBroadcastWithHandler. A distributed bus whose subscriber
// shares a topic's messages between competing consumers must set one, or notifications
// every replica needs, such as cache invalidation, reach only one of them.
//
// Takes subscriber (message.Subscriber) which delivers every message to every
// subscription.
//
// Returns WatermillEventBusOption which applies the setting.
func WithBroadcastSubscriber(subscriber message.Subscriber) WatermillEventBusOption {
	return func(bus *watermillEventBus) {
		bus.broadcastSubscriber = subscriber
	}
}

// WithMaxEventPayloadBytes overrides the per-message payload cap enforced before
// unmarshalling watermill messages. Non-positive values reset the cap to
// DefaultMaxEventPayloadBytes.
//
// Takes maxBytes (int64) which is the maximum payload size in bytes.
//
// Returns WatermillEventBusOption which applies the cap to the bus when passed to
// NewWatermillEventBus.
func WithMaxEventPayloadBytes(maxBytes int64) WatermillEventBusOption {
	return func(b *watermillEventBus) {
		if maxBytes <= 0 {
			b.maxPayloadBytes = DefaultMaxEventPayloadBytes
			return
		}
		b.maxPayloadBytes = maxBytes
	}
}

// WithDistributedTransport marks the bus as carrying messages between processes, as a
// NATS provider does. A bus is node-local unless marked.
//
// Returns WatermillEventBusOption which configures the bus.
func WithDistributedTransport() WatermillEventBusOption {
	return func(b *watermillEventBus) {
		b.distributed = true
	}
}

// WithBackpressureMode selects the policy applied when a channel-mode subscription buffer
// is full. Unrecognised values fall back to BackpressureDropNewest.
//
// Takes mode (BackpressureMode) which is the policy to apply.
//
// Returns WatermillEventBusOption which applies the mode to the bus when passed to
// NewWatermillEventBus.
func WithBackpressureMode(mode BackpressureMode) WatermillEventBusOption {
	return func(b *watermillEventBus) {
		switch mode {
		case BackpressureDropNewest, BackpressureDropOldest, BackpressureBlock:
			b.backpressureMode = mode
		default:
			b.backpressureMode = BackpressureDropNewest
		}
	}
}

// watermillSubscription holds an active subscription to a Watermill topic.
type watermillSubscription struct {
	// outputChan sends events to subscribers; closed when unsubscribing.
	outputChan chan orchestrator_domain.Event

	// cancelFunc cancels the subscription's context to stop message processing.
	cancelFunc context.CancelCauseFunc

	// closeOutput ensures outputChan is only closed once across the concurrent unsubscribe
	// and Close-all paths.
	closeOutput *sync.Once

	// topic is the Watermill subscription topic name.
	topic string
}

// closeChannel closes outputChan exactly once across all callers. Safe for concurrent
// use; subsequent calls become no-ops.
func (s *watermillSubscription) closeChannel() {
	s.closeOutput.Do(func() {
		close(s.outputChan)
	})
}

// Publish converts an orchestrator Event to a Watermill Message and publishes it.
//
// The context's trace information is propagated via message metadata to enable
// distributed tracing across the pub/sub boundary. Messages larger than the payload cap
// are refused here rather than published, because every subscriber would drop them
// unread. A task sent that way would be counted as dispatched but never run.
//
// Takes topic (string) which specifies the destination topic for the message.
// Takes event (orchestrator_domain.Event) which contains the event data to publish.
//
// Returns error when the bus is closed, message creation fails, the payload exceeds the
// cap (ErrEventPayloadTooLarge), or publishing to Watermill fails.
func (b *watermillEventBus) Publish(ctx context.Context, topic string, event orchestrator_domain.Event) error {
	ctx, l := logger_domain.From(ctx, log)
	ctx, span, l := l.Span(ctx, "WatermillEventBus.Publish",
		logger_domain.String(logKeyTopic, topic),
		logger_domain.String("eventType", string(event.Type)),
		logger_domain.Int(logKeyPayloadSize, len(event.Payload)),
	)
	defer span.End()

	startTime := time.Now()

	if err := b.checkNotClosed(ctx, span); err != nil {
		WatermillEventBusPublishErrorCount.Add(ctx, 1)
		return fmt.Errorf("checking event bus state before publish: %w", err)
	}

	wmMessage, err := b.createMessage(ctx, span, event)
	if err != nil {
		WatermillEventBusPublishErrorCount.Add(ctx, 1)
		return fmt.Errorf("creating message for topic %q: %w", topic, err)
	}

	if maxPayloadBytes := b.effectiveMaxPayloadBytes(); int64(len(wmMessage.Payload)) > maxPayloadBytes {
		WatermillEventBusPublishErrorCount.Add(ctx, 1)
		return fmt.Errorf("publishing to topic %q: payload size %d exceeds limit %d: %w",
			topic, len(wmMessage.Payload), maxPayloadBytes, ErrEventPayloadTooLarge)
	}

	l.Trace(ctx, "Publishing message to Watermill",
		logger_domain.String(logKeyMessageID, wmMessage.UUID),
		logger_domain.Int(logKeyPayloadSize, len(wmMessage.Payload)))

	if err := b.publisher.Publish(topic, wmMessage); err != nil {
		WatermillEventBusPublishErrorCount.Add(ctx, 1)
		if isTemporaryPublishError(err) {
			l.Trace(ctx, "Bus is full; the publisher holds the message and retries",
				logger_domain.String(logKeyMessageID, wmMessage.UUID),
				logger_domain.Error(err))
		} else {
			l.ReportError(ctx, span, err, "Failed to publish message")
		}
		return fmt.Errorf("publishing to watermill: %w", err)
	}

	duration := time.Since(startTime)
	WatermillEventBusPublishDuration.Record(ctx, float64(duration.Milliseconds()))
	WatermillEventBusPublishedEvents.Add(ctx, 1)

	l.Trace(ctx, "Event published successfully",
		logger_domain.Int64(logKeyDurationMs, duration.Milliseconds()),
		logger_domain.String(logKeyMessageID, wmMessage.UUID))

	return nil
}

// Subscribe creates a subscription to the given topic and returns a channel of
// orchestrator events.
//
// The subscription supports wildcard patterns (e.g., "artefact.*") by converting them to
// the appropriate Watermill subscription pattern.
//
// The returned channel will be closed when:
//   - The provided context is cancelled
//   - The EventBus is closed
//   - An error occurs in the subscription
//
// Takes topic (string) which specifies the topic name or wildcard pattern.
//
// Returns <-chan orchestrator_domain.Event which yields events as they are published to
// the topic.
// Returns error when the event bus is closed.
func (b *watermillEventBus) Subscribe(ctx context.Context, topic string) (<-chan orchestrator_domain.Event, error) {
	ctx, l := logger_domain.From(ctx, log)
	ctx, span, l := l.Span(ctx, "WatermillEventBus.Subscribe",
		logger_domain.String(logKeyTopic, topic),
	)
	defer span.End()

	startTime := time.Now()

	if err := b.checkNotClosed(ctx, span); err != nil {
		WatermillEventBusSubscribeErrorCount.Add(ctx, 1)
		return nil, fmt.Errorf("checking event bus state before subscribe: %w", err)
	}

	outputChan, subCtx := b.createSubscription(ctx, topic)

	l.Internal(ctx, "Creating Watermill subscription handler")
	handlerName := fmt.Sprintf("eventbus_%s_%s", topic, watermill.NewShortUUID())

	b.router.AddConsumerHandler(
		handlerName,
		topic,
		b.subscriber,
		b.createChannelMessageHandler(subCtx, topic, outputChan),
	)

	b.monitorContextCancellation(ctx, topic)

	duration := time.Since(startTime)
	WatermillEventBusSubscribeDuration.Record(ctx, float64(duration.Milliseconds()))
	WatermillEventBusSubscriberCount.Add(ctx, 1)

	l.Internal(ctx, "Subscription created",
		logger_domain.Int64(logKeyDurationMs, duration.Milliseconds()),
		logger_domain.Int("bufferSize", eventBusSubscriptionBufferSize))

	return outputChan, nil
}

// SubscribeWithHandler subscribes to a topic using direct subscription with proper
// Ack/Nack semantics for at-least-once delivery.
//
// Unlike the router-based Subscribe, creates its own message processing goroutine,
// allowing subscriptions to be established after the router has started running.
// Essential for dynamic subscriptions during application lifecycle.
//
// Takes topic (string) which specifies the topic name to subscribe to.
// Takes handler (EventHandler) which processes each received message.
//
// Returns error when the event bus is closed or subscription fails.
//
// The handler function is called for each message. If the handler returns nil, the
// message is Acked. If the handler returns an error, the message is Nacked and will be
// redelivered depending on the underlying pub/sub implementation.
//
// Suitable for critical message processing where message loss is unacceptable, such as
// processing artefact events that trigger orchestrator tasks.
//
// The handler MUST be idempotent as messages may be delivered multiple times.
func (b *watermillEventBus) SubscribeWithHandler(ctx context.Context, topic string, handler orchestrator_domain.EventHandler) error {
	return b.subscribeWithHandler(ctx, topic, handler, b.subscriber)
}

// SubscribeBroadcastWithHandler subscribes like SubscribeWithHandler, but every process
// that subscribes receives every message on the topic, rather than sharing them as
// competing consumers. Use it for notifications every replica must act on.
//
// Takes topic (string) which specifies the topic name to subscribe to.
// Takes handler (EventHandler) which processes each received message.
//
// Returns error when the event bus is closed or subscription fails.
func (b *watermillEventBus) SubscribeBroadcastWithHandler(ctx context.Context, topic string, handler orchestrator_domain.EventHandler) error {
	subscriber := b.broadcastSubscriber
	if subscriber == nil {
		subscriber = b.subscriber
	}
	return b.subscribeWithHandler(ctx, topic, handler, subscriber)
}

// NodeLocal reports whether the bus delivers messages only within this process.
//
// Returns bool which is false when the bus was marked with WithDistributedTransport.
func (b *watermillEventBus) NodeLocal() bool {
	return !b.distributed
}

// CapacitySignal returns a channel that receives a value whenever the publisher releases
// capacity.
//
// Returns <-chan struct{} which signals released capacity, or nil when the publisher does
// not bound the messages it holds.
func (b *watermillEventBus) CapacitySignal() <-chan struct{} {
	if bounded, ok := b.publisher.(orchestrator_domain.PublishCapacity); ok {
		return bounded.CapacitySignal()
	}
	return nil
}

// FreeCapacity reports how many more messages the publisher can accept now.
//
// Returns int which is the number of free message slots, or math.MaxInt when the
// publisher does not bound the messages it holds.
func (b *watermillEventBus) FreeCapacity() int {
	if bounded, ok := b.publisher.(orchestrator_domain.PublishCapacity); ok {
		return bounded.FreeCapacity()
	}
	return math.MaxInt
}

// Router returns the underlying Watermill router for advanced use cases. Users can add
// their own handlers to this router.
//
// Returns *message.Router which provides access to the internal message router.
func (b *watermillEventBus) Router() *message.Router {
	return b.router
}

// Publisher returns the underlying Watermill publisher.
//
// Returns message.Publisher which provides access to the raw publisher.
func (b *watermillEventBus) Publisher() message.Publisher {
	return b.publisher
}

// Subscriber returns the underlying Watermill subscriber.
//
// Returns message.Subscriber which provides access to the message consumer.
func (b *watermillEventBus) Subscriber() message.Subscriber {
	return b.subscriber
}

// Close shuts down the EventBus, closing all active subscriptions and stopping the
// Watermill router.
//
// Returns error when shutdown fails, or nil if already closed.
func (b *watermillEventBus) Close(ctx context.Context) error {
	ctx, cl := logger_domain.From(context.WithoutCancel(ctx), log)
	ctx, span, l := cl.Span(ctx, "WatermillEventBus.Close")
	defer span.End()

	startTime := time.Now()

	if !b.markAsClosed() {
		l.Internal(ctx, "Event bus already closed")
		return nil
	}

	l.Internal(ctx, "Closing Watermill event bus")

	subscriptionCount := b.closeAllSubscriptions(ctx)
	closeErr := b.closeWatermillComponents(ctx, span)

	b.monitorWaitGroup.Wait()
	b.processorWaitGroup.Wait()

	duration := time.Since(startTime)
	WatermillEventBusCloseDuration.Record(ctx, float64(duration.Milliseconds()))

	l.Internal(ctx, "Watermill event bus closed",
		logger_domain.Int64(logKeyDurationMs, duration.Milliseconds()),
		logger_domain.Int("closedSubscriptions", subscriptionCount))

	return closeErr
}

// subscribeWithHandler subscribes a handler to a topic through the given subscriber.
//
// Takes topic (string) which specifies the topic name to subscribe to.
// Takes handler (EventHandler) which processes each received message.
// Takes subscriber (message.Subscriber) which receives the topic's messages.
//
// Returns error when the event bus is closed or subscription fails.
func (b *watermillEventBus) subscribeWithHandler(
	ctx context.Context,
	topic string,
	handler orchestrator_domain.EventHandler,
	subscriber message.Subscriber,
) error {
	ctx, l := logger_domain.From(ctx, log)
	ctx, span, l := l.Span(ctx, "WatermillEventBus.SubscribeWithHandler",
		logger_domain.String(logKeyTopic, topic),
	)
	defer span.End()

	startTime := time.Now()

	if err := b.checkNotClosed(ctx, span); err != nil {
		WatermillEventBusSubscribeErrorCount.Add(ctx, 1)
		return fmt.Errorf("checking event bus state before handler subscribe: %w", err)
	}

	l.Internal(ctx, "Creating direct subscription to topic")

	messages, err := subscriber.Subscribe(ctx, topic)
	if err != nil {
		l.ReportError(ctx, span, err, "Failed to subscribe to topic")
		WatermillEventBusSubscribeErrorCount.Add(ctx, 1)
		return fmt.Errorf("subscribing to topic %q: %w", topic, err)
	}

	l.Internal(ctx, "Direct subscription established",
		logger_domain.String(logKeyTopic, topic))

	b.startMessageProcessor(ctx, topic, messages, handler)

	duration := time.Since(startTime)
	WatermillEventBusSubscribeDuration.Record(ctx, float64(duration.Milliseconds()))
	WatermillEventBusSubscriberCount.Add(ctx, 1)

	l.Internal(ctx, "Handler subscription created",
		logger_domain.Int64(logKeyDurationMs, duration.Milliseconds()))

	return nil
}

// isTemporaryPublishError reports whether a publish failure permits retrying the message.
//
// Takes err (error) which is the publish failure.
//
// Returns bool which is true when the error reports itself as temporary.
func isTemporaryPublishError(err error) bool {
	var temporary interface{ Temporary() bool }
	return errors.As(err, &temporary) && temporary.Temporary()
}

// effectiveMaxPayloadBytes returns the configured cap, defaulting to
// DefaultMaxEventPayloadBytes when no positive override has been supplied.
//
// Returns int64 which is the active payload byte cap (DefaultMaxEventPayloadBytes when no
// positive override has been applied).
func (b *watermillEventBus) effectiveMaxPayloadBytes() int64 {
	if b.maxPayloadBytes <= 0 {
		return DefaultMaxEventPayloadBytes
	}
	return b.maxPayloadBytes
}

// checkNotClosed verifies the event bus is not closed.
//
// Takes span (trace.Span) which receives error reports when closed.
//
// Returns error when the event bus has been closed.
//
// Safe for concurrent use; uses a read lock to check the closed state.
func (b *watermillEventBus) checkNotClosed(ctx context.Context, span trace.Span) error {
	ctx, l := logger_domain.From(ctx, log)
	b.closeMutex.RLock()
	defer b.closeMutex.RUnlock()

	if b.isClosed {
		l.Warn(ctx, "Attempted to operate on closed event bus")
		l.ReportError(ctx, span, orchestrator_domain.ErrServiceClosed, "Attempted to operate on closed event bus")
		return orchestrator_domain.ErrServiceClosed
	}
	return nil
}

// createMessage creates a Watermill message from an orchestrator event.
//
// Takes span (trace.Span) which provides trace context for error reporting.
// Takes event (orchestrator_domain.Event) which is the event to convert.
//
// Returns *message.Message which contains the serialised event with trace metadata.
// Returns error when the event cannot be marshalled to JSON.
func (*watermillEventBus) createMessage(
	ctx context.Context,
	span trace.Span,
	event orchestrator_domain.Event,
) (*message.Message, error) {
	ctx, l := logger_domain.From(ctx, log)
	payload, err := json.Marshal(event)
	if err != nil {
		l.ReportError(ctx, span, err, "Failed to marshal event")
		return nil, fmt.Errorf("marshalling event: %w", err)
	}

	wmMessage := message.NewMessage(watermill.NewUUID(), payload)

	carrier := propagation.MapCarrier{}
	otel.GetTextMapPropagator().Inject(ctx, carrier)
	for k, v := range carrier {
		wmMessage.Metadata.Set(k, v)
	}

	wmMessage.Metadata.Set("event_type", string(event.Type))
	wmMessage.Metadata.Set("published_at", time.Now().Format(time.RFC3339Nano))

	return wmMessage, nil
}

// createSubscription creates a new subscription with output channel and registers it.
//
// The subscription's cancellable context is derived from ctx.
//
// Takes topic (string) which specifies the event topic to subscribe to.
//
// Returns chan orchestrator_domain.Event which yields events for the topic.
// Returns context.Context which is cancelled when the subscription ends.
//
// Safe for concurrent use. Uses mutex to protect subscription registration.
func (b *watermillEventBus) createSubscription(ctx context.Context, topic string) (chan orchestrator_domain.Event, context.Context) {
	outputChan := make(chan orchestrator_domain.Event, eventBusSubscriptionBufferSize)
	subCtx, cancel := context.WithCancelCause(ctx)

	sub := &watermillSubscription{
		outputChan:  outputChan,
		cancelFunc:  cancel,
		closeOutput: &sync.Once{},
		topic:       topic,
	}

	b.subscriptionsMutex.Lock()
	b.subscriptions[topic] = sub
	b.subscriptionsMutex.Unlock()

	return outputChan, subCtx
}

// createChannelMessageHandler creates a message handler that sends events to a channel.
//
// Takes topic (string) which names the subscription topic for logging.
// Takes outputChan (chan orchestrator_domain.Event) which receives decoded events from
// messages.
//
// Returns func(*message.Message) error which handles incoming messages by decoding them
// into events and sending them to the output channel.
func (b *watermillEventBus) createChannelMessageHandler(
	subCtx context.Context,
	topic string,
	outputChan chan orchestrator_domain.Event,
) func(*message.Message) error {
	maxPayloadBytes := b.effectiveMaxPayloadBytes()
	return func(wmMessage *message.Message) error {
		carrier := propagation.MapCarrier{}
		maps.Copy(carrier, wmMessage.Metadata)
		msgCtx := otel.GetTextMapPropagator().Extract(subCtx, carrier)

		msgCtx, ml := logger_domain.From(msgCtx, log)
		msgCtx, msgSpan, msgLog := ml.Span(msgCtx, "WatermillEventBus.MessageHandler",
			logger_domain.String(logKeyTopic, topic),
			logger_domain.String(logKeyMessageID, wmMessage.UUID),
		)
		defer msgSpan.End()

		if int64(len(wmMessage.Payload)) > maxPayloadBytes {
			oversizeErr := fmt.Errorf("payload size %d exceeds limit %d: %w",
				len(wmMessage.Payload), maxPayloadBytes, ErrEventPayloadTooLarge)
			msgLog.ReportError(msgCtx, msgSpan, oversizeErr, "Rejecting oversize watermill payload")
			WatermillEventBusMessageUnmarshalErrorCount.Add(msgCtx, 1)
			wmMessage.Ack()
			return nil
		}

		var event orchestrator_domain.Event
		if err := json.Unmarshal(wmMessage.Payload, &event); err != nil {
			msgLog.ReportError(msgCtx, msgSpan, err, "Failed to unmarshal event from message")
			WatermillEventBusMessageUnmarshalErrorCount.Add(msgCtx, 1)
			wmMessage.Ack()
			return nil
		}

		msgLog.Trace(msgCtx, "Received event from Watermill",
			logger_domain.String("eventType", string(event.Type)),
			logger_domain.Int(logKeyPayloadSize, len(event.Payload)))

		b.deliverWithBackpressure(msgCtx, subCtx, outputChan, event, wmMessage)

		return nil
	}
}

// deliverWithBackpressure sends event to outputChan honouring the configured
// BackpressureMode when the buffer is full.
//
// Takes msgCtx (context.Context) which carries metric and logging scope for this
// delivery.
// Takes subCtx (context.Context) which signals subscription cancellation.
// Takes outputChan (chan orchestrator_domain.Event) which buffers events for the
// subscription.
// Takes event (orchestrator_domain.Event) which is the decoded event to deliver.
// Takes wmMessage (*message.Message) which receives Ack or Nack based on the outcome.
func (b *watermillEventBus) deliverWithBackpressure(
	msgCtx context.Context,
	subCtx context.Context,
	outputChan chan orchestrator_domain.Event,
	event orchestrator_domain.Event,
	wmMessage *message.Message,
) {
	msgCtx, msgLog := logger_domain.From(msgCtx, log)
	select {
	case outputChan <- event:
		WatermillEventBusReceivedEvents.Add(msgCtx, 1)
		wmMessage.Ack()
		return
	case <-subCtx.Done():
		msgLog.Trace(msgCtx, "Subscription cancelled, not sending event")
		wmMessage.Nack()
		return
	default:
	}

	switch b.backpressureMode {
	case BackpressureDropOldest:
		select {
		case dropped := <-outputChan:
			msgLog.Warn(msgCtx, "Output channel full, dropping oldest event",
				logger_domain.String("droppedEventType", string(dropped.Type)))
			WatermillEventBusDroppedEvents.Add(msgCtx, 1)
		default:
		}
		select {
		case outputChan <- event:
			WatermillEventBusReceivedEvents.Add(msgCtx, 1)
			wmMessage.Ack()
		case <-subCtx.Done():
			msgLog.Trace(msgCtx, "Subscription cancelled, not sending event")
			wmMessage.Nack()
		}
	case BackpressureBlock:
		select {
		case outputChan <- event:
			WatermillEventBusReceivedEvents.Add(msgCtx, 1)
			wmMessage.Ack()
		case <-subCtx.Done():
			msgLog.Trace(msgCtx, "Subscription cancelled, not sending event")
			wmMessage.Nack()
		}
	case BackpressureDropNewest:
		fallthrough
	default:
		msgLog.Warn(msgCtx, "Output channel full, dropping event")
		WatermillEventBusDroppedEvents.Add(msgCtx, 1)
		wmMessage.Ack()
	}
}

// monitorContextCancellation starts a background task to clean up the subscription on
// context cancellation.
//
// ctx is the subscription context it monitors.
//
// Takes topic (string) which identifies the subscription to clean up when the context is
// done.
//
// The spawned goroutine is tracked via the bus's monitorWaitGroup so Close can wait for
// it to complete, and is wrapped in goroutine.RecoverPanic to prevent panics from
// crashing the process.
func (b *watermillEventBus) monitorContextCancellation(ctx context.Context, topic string) {
	b.monitorWaitGroup.Go(func() {
		defer goroutine.RecoverPanic(ctx, "orchestrator.watermillEventBus.monitorContextCancellation")

		<-ctx.Done()

		_, bl := logger_domain.From(context.WithoutCancel(ctx), log)
		spanCtx, bgSpan, bgLog := bl.Span(context.WithoutCancel(ctx), "WatermillEventBus.ContextCancellation",
			logger_domain.String(logKeyTopic, topic),
			logger_domain.String("cancelReason", context.Cause(ctx).Error()),
		)
		defer bgSpan.End()

		bgLog.Trace(spanCtx, "Context done, cleaning up subscription",
			logger_domain.String("cancelReason", context.Cause(ctx).Error()))

		b.unsubscribe(ctx, topic)
	})
}

// startMessageProcessor starts a background task that processes messages from the channel
// until it is closed or the context is cancelled.
//
// A processor goroutine is spawned via processorWaitGroup.Go and runs until the channel
// is closed or ctx is cancelled.
//
// Takes topic (string) which identifies the subscription topic for logging.
// Takes messages (<-chan *message.Message) which provides the Watermill messages to
// process.
// Takes handler (orchestrator_domain.EventHandler) which processes each decoded event.
func (b *watermillEventBus) startMessageProcessor(
	ctx context.Context,
	topic string,
	messages <-chan *message.Message,
	handler orchestrator_domain.EventHandler,
) {
	ctx, l := logger_domain.From(ctx, log)
	ready := make(chan struct{})
	b.processorWaitGroup.Go(func() {
		defer goroutine.RecoverPanic(ctx, "orchestrator.messageProcessor")
		processorLog := l.With(
			logger_domain.String(logKeyTopic, topic),
			logger_domain.String("component", "SubscribeWithHandler.processor"),
		)
		processorLog.Internal(ctx, "Message processor started")
		close(ready)

		for {
			select {
			case <-ctx.Done():
				processorLog.Trace(ctx, "Context cancelled, stopping message processor")
				return
			case wmMessage, ok := <-messages:
				if !ok {
					processorLog.Trace(ctx, "Message channel closed, stopping processor")
					return
				}
				if ctx.Err() != nil {
					wmMessage.Nack()
					return
				}
				b.processMessage(ctx, topic, wmMessage, handler)
			}
		}
	})
	<-ready
}

// processMessage handles a single message from a subscription, calling the handler and
// managing Ack/Nack based on the result.
//
// Takes topic (string) which identifies the subscription topic.
// Takes wmMessage (*message.Message) which contains the message payload and metadata.
// Takes handler (orchestrator_domain.EventHandler) which processes the event.
func (b *watermillEventBus) processMessage(
	ctx context.Context,
	topic string,
	wmMessage *message.Message,
	handler orchestrator_domain.EventHandler,
) {
	carrier := propagation.MapCarrier{}
	maps.Copy(carrier, wmMessage.Metadata)
	msgCtx := otel.GetTextMapPropagator().Extract(ctx, carrier)

	msgCtx, msgL := logger_domain.From(msgCtx, log)
	msgCtx, msgSpan, msgLog := msgL.Span(msgCtx, "WatermillEventBus.ProcessMessage",
		logger_domain.String(logKeyTopic, topic),
		logger_domain.String(logKeyMessageID, wmMessage.UUID),
	)
	defer msgSpan.End()

	msgLog.Trace(msgCtx, "Processing message",
		logger_domain.String(logKeyMessageID, wmMessage.UUID))

	maxPayloadBytes := b.effectiveMaxPayloadBytes()
	if int64(len(wmMessage.Payload)) > maxPayloadBytes {
		oversizeErr := fmt.Errorf("payload size %d exceeds limit %d: %w",
			len(wmMessage.Payload), maxPayloadBytes, ErrEventPayloadTooLarge)
		msgLog.ReportError(msgCtx, msgSpan, oversizeErr, "Rejecting oversize watermill payload")
		WatermillEventBusMessageUnmarshalErrorCount.Add(msgCtx, 1)
		wmMessage.Ack()
		return
	}

	var event orchestrator_domain.Event
	if err := json.Unmarshal(wmMessage.Payload, &event); err != nil {
		msgLog.ReportError(msgCtx, msgSpan, err, "Failed to unmarshal event from message")
		WatermillEventBusMessageUnmarshalErrorCount.Add(msgCtx, 1)
		wmMessage.Ack()
		return
	}

	msgLog.Trace(msgCtx, "Calling event handler",
		logger_domain.String("eventType", string(event.Type)),
		logger_domain.Int(logKeyPayloadSize, len(event.Payload)))

	handlerStartTime := time.Now()

	if err := handler(msgCtx, event); err != nil {
		msgLog.ReportError(msgCtx, msgSpan, err, "Handler returned error, message Nacked")
		WatermillEventBusDroppedEvents.Add(msgCtx, 1)

		timer := time.NewTimer(handlerErrorRetryDelay)
		select {
		case <-timer.C:
		case <-ctx.Done():
		}
		timer.Stop()
		wmMessage.Nack()
		return
	}

	handlerDuration := time.Since(handlerStartTime)
	msgLog.Trace(msgCtx, "Handler completed successfully",
		logger_domain.Int64(logKeyDurationMs, handlerDuration.Milliseconds()))

	WatermillEventBusReceivedEvents.Add(msgCtx, 1)
	wmMessage.Ack()
}

// markAsClosed atomically marks the bus as closed.
//
// Returns bool which is true if this call closed the bus, or false if it was already
// closed.
//
// Safe for concurrent use.
func (b *watermillEventBus) markAsClosed() bool {
	b.closeMutex.Lock()
	defer b.closeMutex.Unlock()

	if b.isClosed {
		return false
	}
	b.isClosed = true
	return true
}

// closeAllSubscriptions closes all active subscriptions and returns the count.
//
// Returns int which is the number of subscriptions that were closed.
//
// Safe for concurrent use. Holds the subscription mutex while closing.
func (b *watermillEventBus) closeAllSubscriptions(ctx context.Context) int {
	ctx, l := logger_domain.From(ctx, log)
	b.subscriptionsMutex.Lock()
	subscriptionCount := len(b.subscriptions)
	for topic, sub := range b.subscriptions {
		l.Trace(ctx, "Closing subscription", logger_domain.String(logKeyTopic, topic))
		sub.cancelFunc(errors.New("event bus closing all subscriptions"))
		sub.closeChannel()
	}
	b.subscriptions = nil
	b.subscriptionsMutex.Unlock()

	if subscriptionCount > 0 {
		WatermillEventBusSubscriberCount.Add(ctx, -int64(subscriptionCount))
	}
	return subscriptionCount
}

// closeWatermillComponents closes the router, publisher, subscriber and any broadcast
// subscriber.
//
// Takes span (trace.Span) which records errors during component closure.
//
// Returns error which aggregates router, publisher, and subscriber close errors via
// errors.Join.
// Returns nil when every component closes cleanly.
func (b *watermillEventBus) closeWatermillComponents(ctx context.Context, span trace.Span) error {
	ctx, l := logger_domain.From(ctx, log)
	var aggregated error
	if err := b.router.Close(); err != nil {
		l.ReportError(ctx, span, err, "Error closing Watermill router")
		WatermillEventBusCloseErrorCount.Add(ctx, 1)
		aggregated = errors.Join(aggregated, fmt.Errorf("closing Watermill router: %w", err))
	}

	if err := b.publisher.Close(); err != nil {
		l.ReportError(ctx, span, err, "Error closing Watermill publisher")
		WatermillEventBusCloseErrorCount.Add(ctx, 1)
		aggregated = errors.Join(aggregated, fmt.Errorf("closing Watermill publisher: %w", err))
	}

	if err := b.subscriber.Close(); err != nil {
		l.ReportError(ctx, span, err, "Error closing Watermill subscriber")
		WatermillEventBusCloseErrorCount.Add(ctx, 1)
		aggregated = errors.Join(aggregated, fmt.Errorf("closing Watermill subscriber: %w", err))
	}

	if b.broadcastSubscriber != nil {
		if err := b.broadcastSubscriber.Close(); err != nil {
			l.ReportError(ctx, span, err, "Error closing Watermill broadcast subscriber")
			WatermillEventBusCloseErrorCount.Add(ctx, 1)
			aggregated = errors.Join(aggregated, fmt.Errorf("closing Watermill broadcast subscriber: %w", err))
		}
	}
	return aggregated
}

// unsubscribe removes a subscription and cleans up its resources.
//
// Takes topic (string) which identifies the subscription to remove.
//
// Safe for concurrent use; protects subscriptions with a mutex.
func (b *watermillEventBus) unsubscribe(ctx context.Context, topic string) {
	ctx, ul := logger_domain.From(context.WithoutCancel(ctx), log)
	ctx, span, l := ul.Span(ctx, "WatermillEventBus.unsubscribe",
		logger_domain.String(logKeyTopic, topic),
	)
	defer span.End()

	b.subscriptionsMutex.Lock()
	defer b.subscriptionsMutex.Unlock()

	sub, exists := b.subscriptions[topic]
	if !exists {
		l.Trace(ctx, "Subscription not found")
		return
	}

	l.Internal(ctx, "Unsubscribing from topic")

	sub.cancelFunc(errors.New("event bus subscription unsubscribed"))
	sub.closeChannel()
	delete(b.subscriptions, topic)

	WatermillEventBusSubscriberCount.Add(ctx, -1)

	l.Internal(ctx, "Unsubscribed from topic",
		logger_domain.Int("remainingSubscriptions", len(b.subscriptions)))
}

// NewWatermillEventBus creates a new EventBus adapter using the provided Watermill
// Publisher and Subscriber.
//
// The router manages subscription lifecycle and message routing. It will be started
// automatically when the first subscription is created.
//
// Takes publisher (message.Publisher) which handles sending messages.
// Takes subscriber (message.Subscriber) which handles receiving messages.
// Takes router (*message.Router) which manages subscription lifecycle.
// Takes opts (...WatermillEventBusOption) which configure optional behaviour such as the
// maximum accepted payload size.
//
// Returns orchestrator_domain.EventBus which is the configured event bus ready for use.
func NewWatermillEventBus(
	publisher message.Publisher,
	subscriber message.Subscriber,
	router *message.Router,
	opts ...WatermillEventBusOption,
) orchestrator_domain.EventBus {
	bus := &watermillEventBus{
		publisher:           publisher,
		subscriber:          subscriber,
		broadcastSubscriber: nil,
		router:              router,
		subscriptions:       make(map[string]*watermillSubscription),
		monitorWaitGroup:    sync.WaitGroup{},
		processorWaitGroup:  sync.WaitGroup{},
		subscriptionsMutex:  sync.RWMutex{},
		maxPayloadBytes:     DefaultMaxEventPayloadBytes,
		backpressureMode:    BackpressureDropNewest,
		isClosed:            false,
		distributed:         false,
		closeMutex:          sync.RWMutex{},
		rawIDPrefix:         newRawIDPrefix(),
		rawIDSequence:       atomic.Uint64{},
	}
	for _, opt := range opts {
		opt(bus)
	}
	return bus
}
