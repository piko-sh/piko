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
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGetRateLimitService_UsesCentralisedLimiter(t *testing.T) {
	c := newShutdownScopedContainer(t)

	service, err := c.GetRateLimitService()

	require.NoError(t, err)
	require.NotNil(t, service)
	second, err := c.GetRateLimitService()
	require.NoError(t, err)
	assert.Same(t, service, second)
}

func TestGetRateLimitService_PropagatesLimiterFailure(t *testing.T) {
	c := newShutdownScopedContainer(t)
	limiterErr := errors.New("limiter unavailable")
	c.rateLimiterOnce.Do(func() {})
	c.rateLimiterErr = limiterErr

	service, err := c.GetRateLimitService()

	require.ErrorIs(t, err, limiterErr)
	assert.Nil(t, service)
}
