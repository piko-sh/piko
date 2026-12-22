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

package bootstrap

import (
	"testing"

	"github.com/ThreeDotsLabs/watermill/message"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/events/events_domain"
	"piko.sh/piko/internal/orchestrator/orchestrator_domain"
)

type distributedEventsProvider struct {
	events_domain.Provider
	subscriber message.Subscriber
}

func (*distributedEventsProvider) NodeLocal() bool { return false }

func (*distributedEventsProvider) Publisher() message.Publisher { return nil }

func (*distributedEventsProvider) Subscriber() message.Subscriber { return nil }

func (*distributedEventsProvider) Router() *message.Router { return nil }

func (p *distributedEventsProvider) BroadcastSubscriber() message.Subscriber { return p.subscriber }

type stubMessageSubscriber struct{ message.Subscriber }

func TestGetEventsProvider_CreatesGoChannelProviderByDefault(t *testing.T) {
	c := newShutdownScopedContainer(t)

	provider, err := c.GetEventsProvider()

	require.NoError(t, err)
	require.NotNil(t, provider)
	assert.True(t, provider.Running())
	locality, ok := provider.(orchestrator_domain.NodeLocality)
	require.True(t, ok)
	assert.True(t, locality.NodeLocal())
}

func TestGetEventsProvider_BuildRefusesDistributedProvider(t *testing.T) {
	c := newShutdownScopedContainer(t)
	c.isBuildTime = true
	distributed := &distributedEventsProvider{}
	c.SetEventsProvider(distributed)

	provider, err := c.GetEventsProvider()

	require.NoError(t, err)
	assert.NotSame(t, distributed, provider)
}

func TestBuildRefusesProvider(t *testing.T) {
	testCases := []struct {
		provider    events_domain.Provider
		name        string
		isBuildTime bool
		want        bool
	}{
		{name: "not a build", provider: &distributedEventsProvider{}},
		{name: "build with a provider without locality", provider: &stubEventsProvider{}, isBuildTime: true},
		{name: "build with a distributed provider", provider: &distributedEventsProvider{}, isBuildTime: true, want: true},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			c := newShutdownScopedContainer(t)
			c.isBuildTime = tc.isBuildTime

			assert.Equal(t, tc.want, c.buildRefusesProvider(tc.provider))
		})
	}
}

func TestGetEventBus_WiresDistributedProvider(t *testing.T) {
	testCases := []struct {
		subscriber message.Subscriber
		name       string
	}{
		{name: "with a broadcast subscriber", subscriber: &stubMessageSubscriber{}},
		{name: "without a broadcast subscriber"},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			c := newShutdownScopedContainer(t)
			c.SetEventsProvider(&distributedEventsProvider{subscriber: tc.subscriber})

			bus, err := c.GetEventBus()

			require.NoError(t, err)
			assert.NotNil(t, bus)
		})
	}
}

func TestGetEventBus_UsesDefaultProvider(t *testing.T) {
	c := newShutdownScopedContainer(t)

	bus, err := c.GetEventBus()

	require.NoError(t, err)
	require.NotNil(t, bus)
	second, err := c.GetEventBus()
	require.NoError(t, err)
	assert.Same(t, bus, second)
}
