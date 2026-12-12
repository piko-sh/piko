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
	"errors"
	"fmt"
	"time"

	"piko.sh/piko/internal/logger/logger_domain"
)

const (
	// serviceNameCache identifies the cache service.
	serviceNameCache = "CacheService"

	// serviceNameCrypto identifies the crypto service.
	serviceNameCrypto = "CryptoService"

	// serviceNameCaptcha identifies the CAPTCHA service.
	serviceNameCaptcha = "CaptchaService"

	// serviceNameEmail identifies the email service.
	serviceNameEmail = "EmailService"

	// serviceNameEventBus identifies the event bus.
	serviceNameEventBus = "EventBus"

	// serviceNameEventsProvider identifies the events provider.
	serviceNameEventsProvider = "EventsProvider"

	// serviceNameLLM identifies the LLM service.
	serviceNameLLM = "LLMService"

	// serviceNameCapability identifies the capability service.
	serviceNameCapability = "CapabilityService"

	// serviceNameOrchestrator identifies the orchestrator.
	serviceNameOrchestrator = "OrchestratorService"

	// serviceNameRegistry identifies the registry service.
	serviceNameRegistry = "RegistryService"

	// serviceNameRenderRegistry identifies the render registry.
	serviceNameRenderRegistry = "RenderRegistry"

	// serviceNamePMLTransformer identifies the PML transformer.
	serviceNamePMLTransformer = "PMLTransformer"

	// serviceNameImage identifies the image service.
	serviceNameImage = "ImageService"

	// serviceNameVideo identifies the video service.
	serviceNameVideo = "VideoService"

	// serviceNameSEO identifies the SEO service.
	serviceNameSEO = "SEOService"

	// serviceNameStorage identifies the storage service.
	serviceNameStorage = "StorageService"

	// serviceNameSearch identifies the search service.
	serviceNameSearch = "SearchService"

	// serviceNameI18n identifies the localisation service.
	serviceNameI18n = "I18nService"

	// rejectedServiceCloseTimeout bounds how long closing a rejected service may take.
	rejectedServiceCloseTimeout = 10 * time.Second
)

var (
	// errLateServiceOverride is logged when a service is supplied after the container
	// already resolved that service.
	errLateServiceOverride = errors.New("service supplied after the container resolved it")

	// errRejectedServiceCloseTimeout is the cause when closing a rejected service takes too
	// long.
	errRejectedServiceCloseTimeout = errors.New("closing a rejected service timed out")
)

// markServiceResolved prevents further overrides before a getter chooses a service.
//
// Takes serviceName (string) which names the service.
//
// Concurrency: Records the service under the same lock that protects override writes.
func (c *Container) markServiceResolved(serviceName string) {
	c.resolvedServicesMu.Lock()
	defer c.resolvedServicesMu.Unlock()
	if c.resolvedServices == nil {
		c.resolvedServices = make(map[string]struct{})
	}
	c.resolvedServices[serviceName] = struct{}{}
}

// applyServiceOverride stores a supplied service before the first resolution.
//
// The resolution check and store run under the same lock. The store callback must only
// assign fields. A late override is logged and the supplied service is shut down when it
// provides a shutdown method.
//
// Takes serviceName (string) which names the service being supplied.
// Takes service (any) which is the supplied service, closed when it is rejected.
// Takes store (func()) which stores the service in the container.
//
// Returns bool which reports whether the container stored the service.
func (c *Container) applyServiceOverride(serviceName string, service any, store func()) bool {
	if c.storeUnlessResolved(serviceName, store) {
		return true
	}
	c.closeRejectedService(serviceName, service)
	return false
}

// storeUnlessResolved runs store unless the named service is already resolved.
//
// Takes serviceName (string) which names the service being supplied.
// Takes store (func()) which stores the service in the container.
//
// Returns bool which reports whether store ran.
//
// Concurrency: Runs store under the lock that protects service resolution.
func (c *Container) storeUnlessResolved(serviceName string, store func()) bool {
	c.resolvedServicesMu.Lock()
	defer c.resolvedServicesMu.Unlock()
	if _, resolved := c.resolvedServices[serviceName]; resolved {
		return false
	}
	store()
	return true
}

// closeRejectedService closes a supplied service that was rejected because it arrived
// late, and logs the rejection together with any close failure.
//
// Takes serviceName (string) which names the rejected service.
// Takes service (any) which is the rejected service.
func (c *Container) closeRejectedService(serviceName string, service any) {
	ctx, l := logger_domain.From(c.GetAppContext(), log)
	err := fmt.Errorf("%w: %s", errLateServiceOverride, serviceName)
	if closeService, _ := serviceCloseFunc(service); closeService != nil {
		closeCtx, cancel := context.WithTimeoutCause(ctx, rejectedServiceCloseTimeout, errRejectedServiceCloseTimeout)
		if closeErr := closeService(closeCtx); closeErr != nil {
			err = errors.Join(err, fmt.Errorf("closing the rejected service: %w", closeErr))
		}
		cancel()
	}
	l.Error(ctx, "Service supplied after the container had already built it, so the supplied service is ignored "+
		"and closed; supply it before the service is first used",
		logger_domain.String("service", serviceName), logger_domain.Error(err))
}
