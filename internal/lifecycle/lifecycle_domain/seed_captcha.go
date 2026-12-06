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

package lifecycle_domain

import (
	"context"
	"fmt"

	"piko.sh/piko/internal/assetprofile/assetprofile_domain"
	"piko.sh/piko/internal/logger/logger_domain"
)

// seedCaptcha stores the init script of every enabled client-side captcha provider.
//
// Server-side token providers and providers without an init script are skipped, as is a
// provider that cannot be resolved or whose script cannot be produced.
//
// Takes plan (SeedPlan) which selects whether to seed captcha scripts.
// Takes sink (SeedSink) which stores the artefacts.
//
// Returns error when an init script cannot be stored.
func (s *AssetSeeder) seedCaptcha(ctx context.Context, plan SeedPlan, sink SeedSink) error {
	if !plan.Captcha || s.dependencies.CaptchaService == nil || !s.dependencies.CaptchaService.IsEnabled() {
		return nil
	}
	ctx, span, l := log.Span(ctx, "AssetSeeder.seedCaptcha")
	defer span.End()

	providers := s.dependencies.CaptchaService.ListProviders(ctx)
	l.Internal(ctx, "Seeding captcha init scripts", logger_domain.Int("provider_count", len(providers)))
	for _, providerInfo := range providers {
		if err := s.seedCaptchaProvider(ctx, providerInfo.Name, sink); err != nil {
			span.RecordError(err)
			return err
		}
	}
	return nil
}

// seedCaptchaProvider stores one provider's init script.
//
// Takes providerName (string) which identifies the provider.
// Takes sink (SeedSink) which stores the artefact.
//
// Returns error when the script cannot be stored.
func (s *AssetSeeder) seedCaptchaProvider(ctx context.Context, providerName string, sink SeedSink) error {
	ctx, l := logger_domain.From(ctx, log)

	provider, err := s.dependencies.CaptchaService.GetProviderByName(ctx, providerName)
	if err != nil {
		l.Warn(ctx, "Failed to resolve captcha provider for init script seeding",
			logger_domain.String("provider", providerName),
			logger_domain.Error(err))
		return nil
	}

	requirements := provider.RenderRequirements()
	if requirements == nil || requirements.InitScript == nil || requirements.ServerSideToken {
		return nil
	}

	scriptContent, err := requirements.InitScript()
	if err != nil {
		l.Warn(ctx, "Failed to get captcha init script content",
			logger_domain.String("provider", providerName),
			logger_domain.Error(err))
		return nil
	}

	artefactID := fmt.Sprintf("captcha/init-%s.js", providerName)
	profiles := assetprofile_domain.GetProfilesForFile(artefactID, s.moduleName())
	if err := sink.UpsertContent(ctx, artefactID, []byte(scriptContent), profiles); err != nil {
		return fmt.Errorf("seeding captcha init script %q: %w", artefactID, err)
	}

	l.Internal(ctx, "Seeded captcha init script",
		logger_domain.String("artefact_id", artefactID),
		logger_domain.Int("size_bytes", len(scriptContent)))
	return nil
}
