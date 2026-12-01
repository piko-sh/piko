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

// seedTheme builds theme.css from the website configuration and stores it.
//
// Takes plan (SeedPlan) which selects whether to seed the theme.
// Takes sink (SeedSink) which stores the artefact.
//
// Returns error when the CSS cannot be built or stored.
func (s *AssetSeeder) seedTheme(ctx context.Context, plan SeedPlan, sink SeedSink) error {
	if !plan.Theme {
		return nil
	}
	ctx, span, l := log.Span(ctx, "AssetSeeder.seedTheme")
	defer span.End()

	if s.dependencies.Renderer == nil {
		l.Internal(ctx, "No renderer available, skipping theme artefact seeding")
		return nil
	}

	cssBytes, err := s.dependencies.Renderer.BuildThemeCSS(ctx, s.dependencies.WebsiteConfig)
	if err != nil {
		span.RecordError(err)
		return fmt.Errorf("failed to build theme CSS: %w", err)
	}

	profiles := assetprofile_domain.GetProfilesForFile(themeArtefactPath, s.moduleName())
	if err := sink.UpsertContent(ctx, themeArtefactPath, cssBytes, profiles); err != nil {
		span.RecordError(err)
		return fmt.Errorf("failed to upsert theme artefact: %w", err)
	}

	l.Internal(ctx, "Seeded theme.css artefact", logger_domain.Int("size_bytes", len(cssBytes)))
	return nil
}
