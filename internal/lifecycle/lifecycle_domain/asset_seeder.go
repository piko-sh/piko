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
	"errors"
	"fmt"
	"sync"

	"piko.sh/piko/internal/captcha/captcha_domain"
	"piko.sh/piko/internal/component/component_dto"
	"piko.sh/piko/internal/config"
	"piko.sh/piko/internal/render/render_domain"
	"piko.sh/piko/internal/resolver/resolver_domain"
	"piko.sh/piko/wdk/goroutine"
)

// AssetSeederDependencies holds what the AssetSeeder reads to decide what to seed.
type AssetSeederDependencies struct {
	// Renderer builds theme.css when configured.
	Renderer render_domain.RenderService

	// Resolver supplies the module name and resolves external directories. Without it,
	// seeding skips external sources and uses an empty module name for project sources.
	Resolver resolver_domain.ResolverPort

	// CaptchaService supplies client-side captcha scripts when configured.
	CaptchaService captcha_domain.CaptchaServicePort

	// FileSystem walks source and external directories, defaulting to the operating system
	// when nil.
	FileSystem FileSystem

	// WebsiteConfig provides the theme settings theme.css is built from.
	WebsiteConfig *config.WebsiteConfig

	// ExternalComponents lists the component definitions whose modules are seeded.
	ExternalComponents []component_dto.ComponentDefinition
}

// AssetSeeder sends theme CSS, captcha scripts and local and external source files to a
// SeedSink.
//
// The sink determines how each artefact is stored and how failures are handled.
type AssetSeeder struct {
	// dependencies holds what the seeder reads.
	dependencies AssetSeederDependencies
}

// NewAssetSeeder creates an asset seeder.
//
// Takes dependencies (AssetSeederDependencies) which provides what the seeder reads.
//
// Returns *AssetSeeder which is ready to seed.
func NewAssetSeeder(dependencies AssetSeederDependencies) *AssetSeeder {
	if dependencies.FileSystem == nil {
		dependencies.FileSystem = newOSFileSystem()
	}
	return &AssetSeeder{dependencies: dependencies}
}

// SeedForBuild seeds the theme, captcha scripts, project sources and external sources in
// order.
//
// Takes plan (SeedPlan) which names the steps.
// Takes sink (SeedSink) which stores the results.
//
// Returns error when the theme or a captcha script cannot be seeded, or the context ends.
func (s *AssetSeeder) SeedForBuild(ctx context.Context, plan SeedPlan, sink SeedSink) error {
	if err := s.seedTheme(ctx, plan, sink); err != nil {
		return err
	}
	if err := s.seedCaptcha(ctx, plan, sink); err != nil {
		return err
	}
	s.seedSources(ctx, plan, sink)
	s.seedExternalSources(ctx, plan, sink)
	return contextError(ctx)
}

// seedForRuntime seeds the theme and captcha scripts concurrently with file discovery.
//
// The file walk processes local sources before external ones. Panics from a provider or
// walk become errors.
//
// Takes plan (SeedPlan) which names the steps.
// Takes sink (SeedSink) which stores the results.
//
// Returns error which joins every step's failure and the context's end.
func (s *AssetSeeder) seedForRuntime(ctx context.Context, plan SeedPlan, sink SeedSink) error {
	var wg sync.WaitGroup
	var themeErr, captchaErr, walkErr error
	wg.Go(func() {
		themeErr = goroutine.SafeCall(ctx, "lifecycle.AssetSeeder.seedTheme", func() error {
			return s.seedTheme(ctx, plan, sink)
		})
	})
	wg.Go(func() {
		captchaErr = goroutine.SafeCall(ctx, "lifecycle.AssetSeeder.seedCaptcha", func() error {
			return s.seedCaptcha(ctx, plan, sink)
		})
	})
	wg.Go(func() {
		walkErr = goroutine.SafeCall(ctx, "lifecycle.AssetSeeder.seedFiles", func() error {
			s.seedSources(ctx, plan, sink)
			s.seedExternalSources(ctx, plan, sink)
			return nil
		})
	})
	wg.Wait()
	return errors.Join(themeErr, captchaErr, walkErr, contextError(ctx))
}

// moduleName returns the project module name, or "" without a resolver.
//
// Returns string which is the module name.
func (s *AssetSeeder) moduleName() string {
	return ResolverModuleName(s.dependencies.Resolver)
}

// contextError wraps the context's error when it has ended.
//
// Returns error which is nil while the context is live.
func contextError(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("seeding assets: %w", err)
	}
	return nil
}
