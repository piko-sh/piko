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

package events_provider_nats

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/ThreeDotsLabs/watermill"
	"github.com/ThreeDotsLabs/watermill-nats/v2/pkg/nats"
	"github.com/ThreeDotsLabs/watermill/message"
	nc "github.com/nats-io/nats.go"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	"piko.sh/piko/wdk/events"
	"piko.sh/piko/wdk/goroutine"
	"piko.sh/piko/wdk/logger"
)

var (
	_ events.Provider = (*NATSProvider)(nil)
)

const (
	// defaultTimeoutSeconds is the default timeout in seconds for various NATS operations.
	defaultTimeoutSeconds = 30

	// defaultNATSOptionCount is the number of connection options the provider always sets
	// before any caller-supplied ones.
	defaultNATSOptionCount = 6
)

// Config contains configuration options for the NATS JetStream provider.
type Config struct {
	// URL is the NATS server connection address. Default: "nats://localhost:4222".
	URL string

	// ClusterID identifies this client in logs and monitoring. Default: "piko-events".
	ClusterID string

	// QueueGroupPrefix is prepended to topic names to form queue group names, enabling
	// competing consumer patterns where multiple subscribers share work on the same topic.
	// Default: "piko".
	QueueGroupPrefix string

	// NATSOptions appends client options after the defaults for every connection,
	// including the Watermill publisher and subscribers.
	NATSOptions []nc.Option

	// JetStream holds settings for NATS JetStream messaging.
	JetStream JetStreamConfig

	// SubscribersCount is the number of concurrent subscribers per topic, where higher
	// values increase throughput but use more resources (default: 1).
	SubscribersCount int

	// AckWaitTimeout is how long to wait for message acknowledgement before redelivery.
	// Default is 30 seconds.
	AckWaitTimeout time.Duration

	// CloseTimeout is how long to wait for a clean shutdown. Default is 30 seconds.
	CloseTimeout time.Duration

	// RouterConfig holds settings for the Watermill message router.
	RouterConfig events.RouterConfig
}

// JetStreamConfig contains JetStream-specific configuration options.
type JetStreamConfig struct {
	// DurablePrefix is prepended to subscription names to create durable subscriptions that
	// survive client disconnections and server restarts (default: "piko").
	DurablePrefix string

	// SubscribeOptions holds extra options passed to JetStream when subscribing.
	SubscribeOptions []nc.SubOpt

	// PublishOptions specifies extra settings for JetStream publish operations.
	PublishOptions []nc.PubOpt

	// Disabled disables JetStream and uses core NATS instead, which provides at-most-once
	// delivery without persistence; default is false.
	Disabled bool

	// AutoProvision automatically creates streams if they do not exist, which is useful for
	// development but should be disabled in production where streams are pre-created with
	// specific configurations (default: true).
	AutoProvision bool

	// TrackMessageID enables message ID tracking for exactly-once delivery. This has a
	// performance cost but prevents duplicates; default is false.
	TrackMessageID bool

	// AckAsync enables asynchronous acknowledgement. When true, Ack() returns immediately
	// without waiting for server confirmation, improving performance at the cost of delivery
	// guarantees; default is false.
	AckAsync bool
}

// NATSProvider implements the events.Provider interface using NATS JetStream for message
// passing with storage.
type NATSProvider struct {
	// publisher handles sending messages to NATS topics.
	publisher message.Publisher

	// subscriber handles message consumption from NATS using Watermill.
	subscriber message.Subscriber

	// broadcastSubscriber receives every topic message without a queue group or durable
	// consumer.
	broadcastSubscriber message.Subscriber

	// logger provides logging for the router, publisher, and subscriber.
	logger watermill.LoggerAdapter

	// ctx controls the lifetime of the router goroutine.
	ctx context.Context

	// conn holds the NATS connection for publishing and subscribing.
	conn *nc.Conn

	// router is the Watermill message router that manages NATS subscriptions.
	router *message.Router

	// cancel stops the router goroutine when Close is called.
	cancel context.CancelCauseFunc

	// config holds the NATS connection settings such as URL and cluster ID.
	config Config

	// runningMutex guards access to the running field so status reads stay fast.
	runningMutex sync.RWMutex

	// startMutex serialises Start and Close so their multi-step setup and teardown never
	// interleave.
	startMutex sync.Mutex

	// running indicates whether the NATS provider is currently active.
	running bool
}

// NewNATSProvider creates a new NATS JetStream provider with the given configuration.
// Call Start to set up the connection and router before use.
//
// Takes config (Config) which specifies the NATS connection and JetStream settings.
//
// Returns *NATSProvider which is the configured provider ready for starting.
// Returns error when the configuration is not valid.
func NewNATSProvider(config Config) (*NATSProvider, error) {
	wmLogger := events.NewWatermillLoggerAdapter(log)

	provider := NATSProvider{}
	provider.config = config
	provider.logger = wmLogger
	return &provider, nil
}

// Start initialises the NATS connection, creates publisher/subscriber, and starts the
// Watermill router.
//
// Returns error when connection, pub/sub initialisation, or router setup fails.
//
// Safe for concurrent use. Returns nil immediately if already running. Spawns a
// background goroutine for the router that runs until Stop is called.
func (p *NATSProvider) Start(ctx context.Context) error {
	ctx, l := logger.From(ctx, log)

	startTime := time.Now()

	p.startMutex.Lock()
	defer p.startMutex.Unlock()

	p.runningMutex.RLock()
	alreadyRunning := p.running
	p.runningMutex.RUnlock()
	if alreadyRunning {
		l.Internal(ctx, "NATS provider already running")
		return nil
	}

	p.logStarting(ctx)
	providerConnectionAttempts.Add(ctx, 1)

	if err := p.connect(ctx); err != nil {
		return fmt.Errorf("connecting to NATS: %w", err)
	}

	if err := p.initialisePubSub(ctx); err != nil {
		return fmt.Errorf("initialising NATS pub/sub: %w", err)
	}

	if err := p.initialiseRouter(ctx); err != nil {
		return fmt.Errorf("initialising NATS router: %w", err)
	}

	p.ctx, p.cancel = context.WithCancelCause(ctx)
	p.startRouterGoroutine(ctx)
	<-p.router.Running()

	p.runningMutex.Lock()
	p.running = true
	p.runningMutex.Unlock()

	p.recordStartMetrics(ctx, startTime)
	return nil
}

// Router returns the Watermill Router for adding handlers.
//
// Returns *message.Router which manages message routing and handler execution.
func (p *NATSProvider) Router() *message.Router {
	return p.router
}

// Publisher returns the Watermill Publisher for publishing messages.
//
// Returns message.Publisher which handles message publishing operations.
func (p *NATSProvider) Publisher() message.Publisher {
	return p.publisher
}

// NodeLocal reports whether messages stay within this process.
//
// Returns bool which is false because NATS delivers messages across processes.
func (*NATSProvider) NodeLocal() bool {
	return false
}

// Subscriber returns the Watermill Subscriber for subscribing to topics.
//
// Returns message.Subscriber which handles message consumption from NATS.
func (p *NATSProvider) Subscriber() message.Subscriber {
	return p.subscriber
}

// BroadcastSubscriber returns a subscriber that delivers every topic message to every
// subscription across processes.
//
// Subscriptions are not durable, so messages published while a process is down are not
// replayed.
//
// Returns message.Subscriber which delivers every message to every subscription.
func (p *NATSProvider) BroadcastSubscriber() message.Subscriber {
	return p.broadcastSubscriber
}

// Running reports whether the router has been started and is active.
//
// Returns bool which indicates whether the router is currently active.
//
// Safe for concurrent use.
func (p *NATSProvider) Running() bool {
	p.runningMutex.RLock()
	defer p.runningMutex.RUnlock()
	return p.running
}

// Connection returns the underlying NATS connection. This can be used for advanced
// operations or health checks.
//
// Returns *nc.Conn which is the active NATS connection.
func (p *NATSProvider) Connection() *nc.Conn {
	return p.conn
}

// Close shuts down the provider and releases all resources.
//
// Returns error when the shutdown fails, though the current version always returns nil.
//
// Safe for concurrent use. Logs errors for individual component failures but does not
// return them.
func (p *NATSProvider) Close() error {
	ctx := context.Background()
	_, l := logger.From(ctx, log)
	startTime := time.Now()

	p.startMutex.Lock()
	defer p.startMutex.Unlock()

	p.runningMutex.Lock()
	if !p.running {
		p.runningMutex.Unlock()
		l.Internal(ctx, "NATS provider already closed")
		return nil
	}
	p.running = false
	p.runningMutex.Unlock()

	l.Internal(ctx, "Closing NATS provider")

	if p.cancel != nil {
		p.cancel(errors.New("NATS event provider closed"))
	}

	p.closeComponents(ctx)

	duration := time.Since(startTime)
	providerCloseDuration.Record(ctx, float64(duration.Milliseconds()))
	providerCloseCount.Add(ctx, 1)

	l.Internal(ctx, "NATS provider closed",
		logger.Int64("durationMs", duration.Milliseconds()))

	return nil
}

// closeComponents closes the router, subscribers, publisher and connection in turn,
// logging and counting each failure without stopping the shutdown.
func (p *NATSProvider) closeComponents(ctx context.Context) {
	_, l := logger.From(ctx, log)

	if p.router != nil {
		if err := p.router.Close(); err != nil {
			l.Error(ctx, "Error closing Watermill router", logger.Error(err))
			providerCloseErrorCount.Add(ctx, 1)
		}
	}

	if p.subscriber != nil {
		if err := p.subscriber.Close(); err != nil {
			l.Error(ctx, "Error closing NATS subscriber", logger.Error(err))
			providerCloseErrorCount.Add(ctx, 1)
		}
	}

	if p.broadcastSubscriber != nil {
		if err := p.broadcastSubscriber.Close(); err != nil {
			l.Error(ctx, "Error closing NATS broadcast subscriber", logger.Error(err))
			providerCloseErrorCount.Add(ctx, 1)
		}
	}

	if p.publisher != nil {
		if err := p.publisher.Close(); err != nil {
			l.Error(ctx, "Error closing NATS publisher", logger.Error(err))
			providerCloseErrorCount.Add(ctx, 1)
		}
	}

	if p.conn != nil {
		p.conn.Close()
	}
}

// logStarting logs that the provider is starting with its settings.
func (p *NATSProvider) logStarting(ctx context.Context) {
	_, l := logger.From(ctx, log)
	l.Internal(ctx, "Starting NATS provider",
		logger.String("url", p.config.URL),
		logger.String("clusterID", p.config.ClusterID),
		logger.Bool("jetStreamEnabled", !p.config.JetStream.Disabled))
}

// connect establishes a connection to the NATS server.
//
// Returns error when the connection fails.
func (p *NATSProvider) connect(ctx context.Context) error {
	ctx, l := logger.From(ctx, log)

	natsOpts := p.buildNATSOptions(ctx, p.config.ClusterID)

	conn, err := nc.Connect(p.config.URL, natsOpts...)
	if err != nil {
		l.Error(ctx, "Failed to connect to NATS", logger.Error(err))
		providerStartErrorCount.Add(ctx, 1)
		providerConnectionErrors.Add(ctx, 1)
		return fmt.Errorf("connecting to NATS at %s: %w", p.config.URL, err)
	}
	p.conn = conn

	l.Internal(ctx, "Connected to NATS",
		logger.String("connectedURL", conn.ConnectedUrlRedacted()),
		logger.String("serverID", conn.ConnectedServerId()))
	return nil
}

// initialisePubSub creates the publisher and subscriber for the NATS connection.
//
// Returns error when the publisher or subscriber cannot be created.
func (p *NATSProvider) initialisePubSub(ctx context.Context) error {
	ctx, l := logger.From(ctx, log)

	publisher, err := p.createPublisher(ctx)
	if err != nil {
		p.conn.Close()
		l.Error(ctx, "Failed to create NATS publisher", logger.Error(err))
		providerStartErrorCount.Add(ctx, 1)
		return fmt.Errorf("creating NATS publisher: %w", err)
	}
	p.publisher = publisher

	subscriber, err := p.createSubscriber(ctx)
	if err != nil {
		_ = p.publisher.Close()
		p.conn.Close()
		l.Error(ctx, "Failed to create NATS subscriber", logger.Error(err))
		providerStartErrorCount.Add(ctx, 1)
		return fmt.Errorf("creating NATS subscriber: %w", err)
	}
	p.subscriber = subscriber

	broadcastSubscriber, err := p.createBroadcastSubscriber(ctx)
	if err != nil {
		_ = p.subscriber.Close()
		_ = p.publisher.Close()
		p.conn.Close()
		l.Error(ctx, "Failed to create NATS broadcast subscriber", logger.Error(err))
		providerStartErrorCount.Add(ctx, 1)
		return fmt.Errorf("creating NATS broadcast subscriber: %w", err)
	}
	p.broadcastSubscriber = broadcastSubscriber

	return nil
}

// initialiseRouter creates and sets up the Watermill router.
//
// Returns error when router creation fails.
func (p *NATSProvider) initialiseRouter(ctx context.Context) error {
	_, l := logger.From(ctx, log)

	routerConfig := message.RouterConfig{
		CloseTimeout: time.Duration(p.config.RouterConfig.CloseTimeout) * time.Second,
	}

	router, err := message.NewRouter(routerConfig, p.logger)
	if err != nil {
		_ = p.broadcastSubscriber.Close()
		_ = p.subscriber.Close()
		_ = p.publisher.Close()
		p.conn.Close()
		l.Error(ctx, "Failed to create Watermill router", logger.Error(err))
		providerStartErrorCount.Add(ctx, 1)
		return fmt.Errorf("creating watermill router: %w", err)
	}
	p.router = router
	return nil
}

// startRouterGoroutine starts the router in a background goroutine.
//
// The goroutine runs until the router stops or returns an error. It updates the running
// state when the router stops.
//
// Safe for concurrent use. Uses a mutex to update the running state.
func (p *NATSProvider) startRouterGoroutine(ctx context.Context) {
	_, l := logger.From(ctx, log)
	go func() {
		defer goroutine.RecoverPanic(p.ctx, "events.natsRouter")

		l.Internal(ctx, "Watermill router starting")
		if err := p.router.Run(p.ctx); err != nil {
			if p.ctx.Err() == nil {
				l.Error(ctx, "Watermill router exited with error", logger.Error(err))
			}
		}
		l.Internal(ctx, "Watermill router stopped")

		p.runningMutex.Lock()
		p.running = false
		p.runningMutex.Unlock()
	}()
}

// recordStartMetrics records metrics for provider startup.
//
// Takes startTime (time.Time) which marks when the startup began.
func (p *NATSProvider) recordStartMetrics(ctx context.Context, startTime time.Time) {
	ctx, l := logger.From(ctx, log)

	duration := time.Since(startTime)
	providerStartDuration.Record(ctx, float64(duration.Milliseconds()))
	providerStartCount.Add(ctx, 1)

	l.Internal(ctx, "NATS provider started",
		logger.Int64("durationMs", duration.Milliseconds()),
		logger.String("connectedURL", p.conn.ConnectedUrlRedacted()))
}

// buildNATSOptions configures a NATS connection and labels its logs and metrics with
// the connection name.
//
// Takes name (string) which identifies the client to the server.
//
// Returns []nc.Option which contains the default connection settings and event handlers
// followed by the configured NATSOptions.
func (p *NATSProvider) buildNATSOptions(ctx context.Context, name string) []nc.Option {
	ctx, l := logger.From(ctx, log)

	connectionField := logger.String("connection", name)
	connectionAttributes := metric.WithAttributeSet(attribute.NewSet(attribute.String("connection", name)))

	opts := make([]nc.Option, 0, defaultNATSOptionCount+len(p.config.NATSOptions))
	opts = append(opts,
		nc.Name(name),
		nc.ReconnectWait(2*time.Second),
		nc.MaxReconnects(-1),
		nc.ReconnectHandler(func(conn *nc.Conn) {
			l.Internal(ctx, "Reconnected to NATS",
				connectionField,
				logger.String("url", conn.ConnectedUrlRedacted()))
			providerReconnections.Add(ctx, 1, connectionAttributes)
		}),
		nc.DisconnectErrHandler(func(_ *nc.Conn, err error) {
			if err == nil {
				return
			}
			l.Warn(ctx, "Disconnected from NATS",
				connectionField,
				logger.Error(err))
			providerConnectionErrors.Add(ctx, 1, connectionAttributes)
		}),
		nc.ErrorHandler(func(_ *nc.Conn, sub *nc.Subscription, err error) {
			subject := ""
			if sub != nil {
				subject = sub.Subject
			}
			l.Error(ctx, "NATS error",
				connectionField,
				logger.Error(err),
				logger.String("subject", subject))
			providerConnectionErrors.Add(ctx, 1, connectionAttributes)
		}),
	)

	opts = append(opts, p.config.NATSOptions...)

	return opts
}

// createPublisher creates a NATS publisher using the provider settings.
//
// Returns message.Publisher which is the configured publisher ready for use.
// Returns error when the publisher cannot be created.
func (p *NATSProvider) createPublisher(ctx context.Context) (message.Publisher, error) {
	return nats.NewPublisher(p.publisherConfig(ctx), p.logger)
}

// publisherConfig builds the Watermill publisher configuration.
//
// Returns nats.PublisherConfig which carries the shared connection options.
func (p *NATSProvider) publisherConfig(ctx context.Context) nats.PublisherConfig {
	marshaler := &nats.NATSMarshaler{}

	pubConfig := nats.PublisherConfig{
		URL:         p.config.URL,
		Marshaler:   marshaler,
		NatsOptions: p.buildNATSOptions(ctx, p.config.ClusterID+"-publisher"),
	}

	if !p.config.JetStream.Disabled {
		pubConfig.JetStream = nats.JetStreamConfig{
			Disabled:       false,
			AutoProvision:  p.config.JetStream.AutoProvision,
			TrackMsgID:     p.config.JetStream.TrackMessageID,
			PublishOptions: p.config.JetStream.PublishOptions,
		}
	} else {
		pubConfig.JetStream = nats.JetStreamConfig{
			Disabled: true,
		}
	}

	return pubConfig
}

// createSubscriber creates a NATS subscriber based on the provider settings.
//
// Returns message.Subscriber which handles incoming messages from NATS.
// Returns error when the subscriber cannot be created.
func (p *NATSProvider) createSubscriber(ctx context.Context) (message.Subscriber, error) {
	return nats.NewSubscriber(p.subscriberConfig(ctx), p.logger)
}

// subscriberConfig builds the Watermill queue-group subscriber configuration.
//
// Returns nats.SubscriberConfig which carries the shared connection options.
func (p *NATSProvider) subscriberConfig(ctx context.Context) nats.SubscriberConfig {
	unmarshaler := &nats.NATSMarshaler{}

	subConfig := nats.SubscriberConfig{
		URL:              p.config.URL,
		QueueGroupPrefix: p.config.QueueGroupPrefix,
		SubscribersCount: p.config.SubscribersCount,
		CloseTimeout:     p.config.CloseTimeout,
		AckWaitTimeout:   p.config.AckWaitTimeout,
		Unmarshaler:      unmarshaler,
		NatsOptions:      p.buildNATSOptions(ctx, p.config.ClusterID+"-subscriber"),
	}

	if !p.config.JetStream.Disabled {
		subConfig.JetStream = nats.JetStreamConfig{
			Disabled:         false,
			AutoProvision:    p.config.JetStream.AutoProvision,
			DurablePrefix:    p.config.JetStream.DurablePrefix,
			AckAsync:         p.config.JetStream.AckAsync,
			SubscribeOptions: p.config.JetStream.SubscribeOptions,
		}
	} else {
		subConfig.JetStream = nats.JetStreamConfig{
			Disabled: true,
		}
	}

	return subConfig
}

// createBroadcastSubscriber creates a NATS subscriber that joins no queue group and keeps
// no durable consumer, so every subscription receives every message on its topic.
//
// Returns message.Subscriber which delivers every message to every subscription.
// Returns error when the subscriber cannot be created.
func (p *NATSProvider) createBroadcastSubscriber(ctx context.Context) (message.Subscriber, error) {
	return nats.NewSubscriber(p.broadcastSubscriberConfig(ctx), p.logger)
}

// broadcastSubscriberConfig builds the Watermill broadcast subscriber configuration.
//
// Returns nats.SubscriberConfig which carries the shared connection options.
func (p *NATSProvider) broadcastSubscriberConfig(ctx context.Context) nats.SubscriberConfig {
	subConfig := nats.SubscriberConfig{
		URL:              p.config.URL,
		QueueGroupPrefix: "",
		SubscribersCount: 1,
		CloseTimeout:     p.config.CloseTimeout,
		AckWaitTimeout:   p.config.AckWaitTimeout,
		Unmarshaler:      &nats.NATSMarshaler{},
		NatsOptions:      p.buildNATSOptions(ctx, p.config.ClusterID+"-broadcast-subscriber"),
		JetStream:        nats.JetStreamConfig{Disabled: true},
	}
	if !p.config.JetStream.Disabled {
		subConfig.JetStream = nats.JetStreamConfig{
			Disabled:      false,
			AutoProvision: p.config.JetStream.AutoProvision,
			AckAsync:      p.config.JetStream.AckAsync,
		}
	}
	return subConfig
}

// DefaultConfig returns settings suited for production use with reliable message
// delivery. JetStream is enabled with auto-provisioning for simple deployment.
//
// Returns Config which contains the default settings ready for use.
func DefaultConfig() Config {
	return Config{
		URL:              nc.DefaultURL,
		ClusterID:        "piko-events",
		QueueGroupPrefix: "piko",
		SubscribersCount: 1,
		AckWaitTimeout:   defaultTimeoutSeconds * time.Second,
		CloseTimeout:     defaultTimeoutSeconds * time.Second,
		JetStream: JetStreamConfig{
			Disabled:         false,
			AutoProvision:    true,
			TrackMessageID:   false,
			AckAsync:         false,
			DurablePrefix:    "piko",
			SubscribeOptions: nil,
			PublishOptions:   nil,
		},
		RouterConfig: events.RouterConfig{
			CloseTimeout: defaultTimeoutSeconds,
		},
		NATSOptions: nil,
	}
}
