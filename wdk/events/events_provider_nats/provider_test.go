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
	"testing"

	"github.com/ThreeDotsLabs/watermill-nats/v2/pkg/nats"
	nc "github.com/nats-io/nats.go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func applyNATSOptions(t *testing.T, opts []nc.Option) nc.Options {
	t.Helper()

	options := nc.GetDefaultOptions()
	for _, opt := range opts {
		require.NoError(t, opt(&options))
	}
	return options
}

func TestWatermillConnectionsReceiveUserNATSOptions(t *testing.T) {
	t.Parallel()

	config := DefaultConfig()
	config.NATSOptions = []nc.Option{
		nc.UserInfo("events-user", "events-pass"),
		nc.Secure(),
	}
	provider, err := NewNATSProvider(config)
	require.NoError(t, err)

	ctx := context.Background()
	testCases := map[string]struct {
		opts     []nc.Option
		wantName string
	}{
		"publisher":            {opts: provider.publisherConfig(ctx).NatsOptions, wantName: "piko-events-publisher"},
		"subscriber":           {opts: provider.subscriberConfig(ctx).NatsOptions, wantName: "piko-events-subscriber"},
		"broadcast subscriber": {opts: provider.broadcastSubscriberConfig(ctx).NatsOptions, wantName: "piko-events-broadcast-subscriber"},
	}

	for name, tc := range testCases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			options := applyNATSOptions(t, tc.opts)

			assert.Equal(t, tc.wantName, options.Name)
			assert.Equal(t, "events-user", options.User)
			assert.Equal(t, "events-pass", options.Password)
			assert.True(t, options.Secure)
			assert.Equal(t, -1, options.MaxReconnect)
			assert.NotNil(t, options.ReconnectedCB)
			assert.NotNil(t, options.AsyncErrorCB)
		})
	}
}

func TestErrorHandlerToleratesNilSubscription(t *testing.T) {
	t.Parallel()

	provider, err := NewNATSProvider(DefaultConfig())
	require.NoError(t, err)

	options := applyNATSOptions(t, provider.buildNATSOptions(context.Background(), "test"))
	require.NotNil(t, options.AsyncErrorCB)

	assert.NotPanics(t, func() {
		options.AsyncErrorCB(nil, nil, assert.AnError)
	})
}

func TestConnectionHandlersTolerateEveryCallbackShape(t *testing.T) {
	t.Parallel()

	provider, err := NewNATSProvider(DefaultConfig())
	require.NoError(t, err)

	options := applyNATSOptions(t, provider.buildNATSOptions(context.Background(), "test"))
	require.NotNil(t, options.ReconnectedCB)
	require.NotNil(t, options.DisconnectedErrCB)

	assert.NotPanics(t, func() {
		options.ReconnectedCB(&nc.Conn{})
		options.DisconnectedErrCB(&nc.Conn{}, nil)
		options.DisconnectedErrCB(&nc.Conn{}, assert.AnError)
		options.AsyncErrorCB(&nc.Conn{}, &nc.Subscription{Subject: "orders"}, assert.AnError)
	})
}

func TestUserNATSOptionsOverrideProviderDefaults(t *testing.T) {
	t.Parallel()

	config := DefaultConfig()
	config.NATSOptions = []nc.Option{nc.MaxReconnects(5), nc.Name("custom")}
	provider, err := NewNATSProvider(config)
	require.NoError(t, err)

	options := applyNATSOptions(t, provider.buildNATSOptions(context.Background(), "test"))

	assert.Equal(t, 5, options.MaxReconnect)
	assert.Equal(t, "custom", options.Name)
}

func TestWatermillConfigsFollowJetStreamSetting(t *testing.T) {
	t.Parallel()

	ctx := context.Background()

	t.Run("enabled", func(t *testing.T) {
		t.Parallel()

		config := DefaultConfig()
		config.JetStream.DurablePrefix = "durable"
		config.JetStream.TrackMessageID = true
		config.JetStream.AckAsync = true
		provider, err := NewNATSProvider(config)
		require.NoError(t, err)

		publisher := provider.publisherConfig(ctx)
		assert.False(t, publisher.JetStream.Disabled)
		assert.True(t, publisher.JetStream.AutoProvision)
		assert.True(t, publisher.JetStream.TrackMsgID)

		subscriber := provider.subscriberConfig(ctx)
		assert.False(t, subscriber.JetStream.Disabled)
		assert.Equal(t, "durable", subscriber.JetStream.DurablePrefix)
		assert.True(t, subscriber.JetStream.AckAsync)
		assert.Equal(t, "piko", subscriber.QueueGroupPrefix)

		broadcast := provider.broadcastSubscriberConfig(ctx)
		assert.False(t, broadcast.JetStream.Disabled)
		assert.Empty(t, broadcast.JetStream.DurablePrefix, "broadcast subscriptions are never durable")
		assert.Empty(t, broadcast.QueueGroupPrefix)
		assert.Equal(t, 1, broadcast.SubscribersCount)
	})

	t.Run("disabled", func(t *testing.T) {
		t.Parallel()

		config := DefaultConfig()
		config.JetStream.Disabled = true
		provider, err := NewNATSProvider(config)
		require.NoError(t, err)

		assert.Equal(t, nats.JetStreamConfig{Disabled: true}, provider.publisherConfig(ctx).JetStream)
		assert.Equal(t, nats.JetStreamConfig{Disabled: true}, provider.subscriberConfig(ctx).JetStream)
		assert.Equal(t, nats.JetStreamConfig{Disabled: true}, provider.broadcastSubscriberConfig(ctx).JetStream)
	})
}

func TestProviderBeforeStart(t *testing.T) {
	t.Parallel()

	provider, err := NewNATSProvider(DefaultConfig())
	require.NoError(t, err)

	assert.False(t, provider.Running())
	assert.False(t, provider.NodeLocal())
	assert.Nil(t, provider.Router())
	assert.Nil(t, provider.Publisher())
	assert.Nil(t, provider.Subscriber())
	assert.Nil(t, provider.BroadcastSubscriber())
	assert.Nil(t, provider.Connection())
	assert.NoError(t, provider.Close())
}

func TestStartReportsUnreachableServer(t *testing.T) {
	t.Parallel()

	config := DefaultConfig()
	config.URL = "nats://127.0.0.1:1"
	provider, err := NewNATSProvider(config)
	require.NoError(t, err)

	err = provider.Start(t.Context())
	require.ErrorContains(t, err, "connecting to NATS")
	assert.False(t, provider.Running())
	assert.Nil(t, provider.Connection())
	assert.NoError(t, provider.Close())
}
