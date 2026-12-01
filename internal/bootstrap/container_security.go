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

// This file contains security service related container methods.

import (
	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/piko/internal/security/security_domain"
)

// GetRateLimitService returns the rate limit service, initialised using the centralised
// rate limiter.
//
// Returns security_domain.RateLimitService which provides rate limiting.
// Returns error when the service could not be initialised.
func (c *Container) GetRateLimitService() (security_domain.RateLimitService, error) {
	c.rateLimitServiceOnce.Do(func() {
		c.createRateLimitService()
	})
	return c.rateLimitService, c.rateLimitServiceErr
}

// createRateLimitService sets up the rate limit service using the centralised rate
// limiter.
func (c *Container) createRateLimitService() {
	ctx, l := logger_domain.From(c.GetAppContext(), log)

	limiter, err := c.GetRateLimiter()
	if err != nil {
		l.Warn(ctx, "Failed to create rate limiter for security service",
			logger_domain.Error(err))
		c.rateLimitServiceErr = err
		return
	}

	c.rateLimitService = security_domain.NewRateLimitService(limiter)
	l.Internal(ctx, "Rate limit service created using centralised rate limiter")
}
