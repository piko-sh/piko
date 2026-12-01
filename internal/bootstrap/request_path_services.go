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
	"net/http"

	"piko.sh/piko/internal/analytics/analytics_domain"
	"piko.sh/piko/internal/cache/cache_domain"
	"piko.sh/piko/internal/capabilities"
	"piko.sh/piko/internal/captcha/captcha_domain"
	"piko.sh/piko/internal/daemon/daemon_domain"
	"piko.sh/piko/internal/daemon/daemon_dto"
	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/piko/internal/registry/registry_domain"
	"piko.sh/piko/internal/registry/registry_dto"
	"piko.sh/piko/internal/security/security_domain"
	"piko.sh/piko/internal/spamdetect/spamdetect_domain"
)

// requestPathServices holds the services used to serve HTTP requests.
type requestPathServices struct {
	// registry serves artefacts.
	registry registry_domain.RegistryService

	// capability runs asset transformations.
	capability capabilities.Service

	// variantGenerator builds image variants on demand and is nil when registry blobs are
	// read-only.
	variantGenerator daemon_domain.OnDemandVariantGenerator

	// csrf creates and checks CSRF tokens.
	csrf security_domain.CSRFTokenService

	// captcha verifies tokens and is nil when the captcha service is unavailable.
	captcha captcha_domain.CaptchaServicePort

	// spamDetect scores form content and is nil when spam detection is unavailable.
	spamDetect spamdetect_domain.SpamDetectServicePort

	// rateLimit limits request rates.
	rateLimit security_domain.RateLimitService

	// presignUpload serves presigned uploads and is nil without storage or a signing secret.
	presignUpload http.Handler

	// presignDownload serves presigned downloads and is nil without storage or a signing
	// secret.
	presignDownload http.Handler

	// publicDownload serves public downloads and is nil when storage is unavailable.
	publicDownload http.Handler

	// artefactCache stores artefact metadata and is nil when cache setup fails.
	artefactCache cache_domain.Cache[string, *registry_dto.ArtefactMeta]

	// actionResponseCache caches action responses.
	actionResponseCache cache_domain.Cache[string, []byte]

	// analytics records request analytics and is nil when disabled.
	analytics *analytics_domain.Service

	// authProvider authenticates requests and is nil when unset.
	authProvider daemon_dto.AuthProvider

	// authGuardConfig configures route protection and is nil when unset.
	authGuardConfig *daemon_dto.AuthGuardConfig

	// stopSubscriptions cancels the artefact cache's invalidation subscription.
	stopSubscriptions context.CancelCauseFunc

	// instanceRelease identifies this build's release.
	instanceRelease string
}

var (
	// errRequestPathServicesClosed signals that closing the services ended their
	// subscriptions.
	errRequestPathServicesClosed = errors.New("request-path services closed")

	// errRequestPathServicesUnresolved reports a router built before its request-path
	// services were resolved.
	errRequestPathServicesUnresolved = errors.New("request-path services have not been resolved")
)

// Close ends the services' event subscriptions and closes the caches they created. The
// routers built on the services share these caches and never close them.
//
// Returns error which joins the cache close failures.
func (s *requestPathServices) Close(ctx context.Context) error {
	if s.stopSubscriptions != nil {
		s.stopSubscriptions(errRequestPathServicesClosed)
	}
	var closeErrs []error
	if s.artefactCache != nil {
		if err := s.artefactCache.Close(ctx); err != nil {
			closeErrs = append(closeErrs, fmt.Errorf("closing the artefact metadata cache: %w", err))
		}
	}
	if s.actionResponseCache != nil {
		if err := s.actionResponseCache.Close(ctx); err != nil {
			closeErrs = append(closeErrs, fmt.Errorf("closing the action response cache: %w", err))
		}
	}
	return errors.Join(closeErrs...)
}

// resolveRequestPathServices retrieves the services needed to serve HTTP requests.
//
// Registry, capability, CSRF and rate-limit failures prevent startup. Captcha and spam
// detection failures produce warnings.
//
// Returns *requestPathServices which holds the services.
// Returns error when a required service cannot be resolved.
func (c *Container) resolveRequestPathServices(ctx context.Context) (*requestPathServices, error) {
	ctx, l := logger_domain.From(ctx, log)

	registry, err := c.GetRegistryService()
	if err != nil {
		return nil, fmt.Errorf("getting registry service for the request path: %w", err)
	}
	capability, err := c.GetCapabilityService()
	if err != nil {
		return nil, fmt.Errorf("getting capability service for the request path: %w", err)
	}
	csrf, err := c.GetCSRFService()
	if err != nil {
		return nil, fmt.Errorf("getting CSRF service for the request path: %w", err)
	}
	rateLimit, err := c.GetRateLimitService()
	if err != nil {
		return nil, fmt.Errorf("getting rate limit service for the request path: %w", err)
	}
	captcha, captchaErr := c.GetCaptchaService()
	if captchaErr != nil {
		l.Warn(ctx, "Captcha service unavailable; captcha-protected actions will be rejected with 403",
			logger_domain.Error(captchaErr))
	}
	spamDetect, spamDetectErr := c.GetSpamDetectService()
	if spamDetectErr != nil {
		l.Warn(ctx, "Spam detection service unavailable; spam-protected actions will skip detection",
			logger_domain.Error(spamDetectErr))
	}

	presignUpload, presignDownload, publicDownload := newPresignHandlers(ctx, c, rateLimit)
	instanceRelease, _ := buildReleaseIdentity(c.releaseIDOverride)
	subscriptionCtx, stopSubscriptions := context.WithCancelCause(c.GetAppContext())

	return &requestPathServices{
		registry:            registry,
		capability:          capability,
		variantGenerator:    c.newVariantGenerator(ctx, registry, capability),
		csrf:                csrf,
		captcha:             captcha,
		spamDetect:          spamDetect,
		rateLimit:           rateLimit,
		presignUpload:       presignUpload,
		presignDownload:     presignDownload,
		publicDownload:      publicDownload,
		artefactCache:       c.newArtefactMetadataCache(ctx, subscriptionCtx),
		actionResponseCache: newActionResponseCache(ctx, c),
		analytics:           c.GetAnalyticsService(),
		authProvider:        c.authProvider,
		authGuardConfig:     c.authGuardConfig,
		stopSubscriptions:   stopSubscriptions,
		instanceRelease:     instanceRelease,
	}, nil
}

// newVariantGenerator creates an on-demand image generator when registry blobs are
// writable.
//
// Takes registry (registry_domain.RegistryService) which stores variants.
// Takes capability (capabilities.Service) which renders them.
//
// Returns daemon_domain.OnDemandVariantGenerator which builds variants, or nil.
func (c *Container) newVariantGenerator(
	ctx context.Context,
	registry registry_domain.RegistryService,
	capability capabilities.Service,
) daemon_domain.OnDemandVariantGenerator {
	_, l := logger_domain.From(ctx, log)
	if c.registryBlobsReadOnly() {
		l.Internal(ctx, "Registry blobs are read-only (embedded, no writable storage); on-demand variant generation disabled, unbaked variants fall back to the source asset")
		return nil
	}
	l.Internal(ctx, "On-demand variant generator initialised successfully")
	return daemon_domain.NewOnDemandVariantGenerator(registry, capability, daemon_domain.DefaultOnDemandGeneratorConfig())
}

// newArtefactMetadataCache creates a cache that invalidates entries on registry events.
//
// Its subscription follows the application's lifetime and ends when the service closes.
//
// Returns cache_domain.Cache[string, *registry_dto.ArtefactMeta] which is the cache, or
// nil when no cache service is available.
func (c *Container) newArtefactMetadataCache(ctx context.Context, subscriptionCtx context.Context) cache_domain.Cache[string, *registry_dto.ArtefactMeta] {
	ctx, l := logger_domain.From(ctx, log)

	cacheService, err := c.GetCacheService()
	if err != nil {
		l.Warn(ctx, "Failed to get cache service, artefact metadata caching disabled", logger_domain.Error(err))
		c.subscribeArtefactInvalidation(subscriptionCtx, nil)
		return nil
	}

	artefactMetaCache, err := cache_domain.NewCacheBuilder[string, *registry_dto.ArtefactMeta](cacheService).
		FactoryBlueprint("artefact-metadata").
		Namespace("artefact-metadata").
		MaximumEntries(defaultArtefactMetadataCacheMaxEntries).
		WriteExpiration(defaultArtefactMetadataCacheTTL).
		Build(ctx)
	if err != nil {
		l.Warn(ctx, "Failed to create artefact metadata cache, metadata caching disabled", logger_domain.Error(err))
		c.subscribeArtefactInvalidation(subscriptionCtx, nil)
		return nil
	}

	c.subscribeArtefactInvalidation(subscriptionCtx, artefactMetaCache)
	return artefactMetaCache
}
