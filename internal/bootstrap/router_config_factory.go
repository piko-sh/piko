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
	"context"

	"piko.sh/piko/internal/daemon/daemon_domain"
	"piko.sh/piko/internal/gsclient"
	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/piko/internal/security/security_dto"
)

// newRouterConfig configures the application's routes, HTTP cache and optional dev
// handlers.
//
// Takes dev (devRouterHandlers) which supplies the available development handlers.
// Takes disableHTTPCache (bool) which turns off HTTP caching headers.
//
// Returns *daemon_domain.RouterConfig which holds the assembled settings.
func (c *Container) newRouterConfig(ctx context.Context, dev devRouterHandlers, disableHTTPCache bool) *daemon_domain.RouterConfig {
	ctx, l := logger_domain.From(ctx, log)

	if configured := c.serverConfig.Security.RateLimit.IPv6PrefixBits; configured != nil {
		if err := security_dto.ValidateIPv6PrefixBits(*configured); err != nil {
			l.Warn(ctx, "Ignoring the configured IPv6 rate limit prefix and using the default",
				logger_domain.Error(err),
				logger_domain.Int("default_bits", security_dto.DefaultIPv6RateLimitPrefixBits))
		}
	}

	securityHeaders := c.serverConfig.Security.Headers
	if corpOverride := c.GetCrossOriginResourcePolicy(); corpOverride != "" {
		securityHeaders.CrossOriginResourcePolicy = &corpOverride
		l.Internal(ctx, "Applying CORP override from option",
			logger_domain.String("policy", corpOverride))
	}
	shValues := NewSecurityHeadersValues(&securityHeaders)

	routerConfig := NewRouterConfig(&c.serverConfig, shValues, c.GetReportingConfig())
	routerConfig.DisableHTTPCache = disableHTTPCache
	routerConfig.CoreRuntimeBuild = c.coreRuntimeBuild
	routerConfig.FrameworkAssets = c.FrameworkAssets()
	routerConfig.SitemapCacheMaxAgeSeconds = sitemapCacheMaxAge(c.seoConfigOverride)
	routerConfig.RobotsTxtBlock = robotsTxtBlock(ctx, c.seoConfigOverride)
	routerConfig.DevEventsBroadcaster = dev.eventsBroadcaster
	routerConfig.DevAPIHandler = dev.apiHandler
	routerConfig.DevPreviewHandler = dev.previewHandler
	if store := c.GoScriptStore(ctx); store != nil {
		handler := gsclient.NewHandler(store)
		routerConfig.GoScriptProducts = handler
		if c.isDevelopmentRunMode() {
			routerConfig.GoScriptCatalogue = handler.CatalogueHandler()
		}
	}
	return routerConfig
}
