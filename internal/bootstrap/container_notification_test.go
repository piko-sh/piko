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

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/notification/notification_adapters/driver_providers"
	"piko.sh/piko/internal/notification/notification_dto"
)

func TestCreateNotificationService_DefaultsToTheStdoutProvider(t *testing.T) {
	runGlobalShutdownOnCleanup(t)
	c := NewContainer()

	service, err := c.createNotificationService()

	require.NoError(t, err)
	assert.True(t, service.HasProvider(notification_dto.NotificationNameStdout))
	assert.True(t, c.hasNotificationDispatcher, "the dispatcher batches sends")
}

func TestCreateNotificationService_RegistersProvidersInOrder(t *testing.T) {
	runGlobalShutdownOnCleanup(t)
	c := NewContainer()
	c.AddNotificationProvider("alerts", driver_providers.NewStdoutProvider())
	c.AddNotificationProvider("audit", driver_providers.NewStdoutProvider())
	c.SetNotificationDefaultProvider("audit")

	service, err := c.createNotificationService()

	require.NoError(t, err)
	assert.ElementsMatch(t, []string{"alerts", "audit"}, service.GetProviders())
	assert.False(t, service.HasProvider(notification_dto.NotificationNameStdout),
		"registered providers replace the stdout default")
}

func TestCreateNotificationService_RejectsAnUnknownDefaultProvider(t *testing.T) {
	runGlobalShutdownOnCleanup(t)
	c := NewContainer()
	c.AddNotificationProvider("alerts", driver_providers.NewStdoutProvider())
	c.SetNotificationDefaultProvider("missing")

	_, err := c.createNotificationService()

	require.Error(t, err)
	assert.Contains(t, err.Error(), "setting default notification provider")
}

func TestCreateNotificationService_DefaultsToStdoutProvider(t *testing.T) {
	c := newShutdownScopedContainer(t)

	service, err := c.createNotificationService()

	require.NoError(t, err)
	require.NotNil(t, service)
	assert.True(t, c.hasNotificationDispatcher)
	assert.NotNil(t, c.GetNotificationDispatcher())
}

func TestCreateNotificationService_UsesRegisteredProviders(t *testing.T) {
	c := newShutdownScopedContainer(t)
	c.AddNotificationProvider("console", driver_providers.NewStdoutProvider())
	c.SetNotificationDefaultProvider("console")

	service, err := c.createNotificationService()

	require.NoError(t, err)
	require.NotNil(t, service)
	assert.Equal(t, "console", c.notificationDefaultProvider)
}

func TestGetNotificationService_ReturnsTheCachedResultOnEveryCall(t *testing.T) {
	c := newShutdownScopedContainer(t)

	first, firstErr := c.GetNotificationService()
	second, secondErr := c.GetNotificationService()

	assert.Equal(t, firstErr, secondErr)
	assert.Equal(t, first, second)
}
