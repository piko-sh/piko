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
	"bytes"
	"context"
	"runtime"

	"piko.sh/piko/internal/lifecycle/lifecycle_dto"
	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/piko/internal/registry/registry_dto"
)

// runtimeSeedSink stores artefacts during server startup.
//
// Source files follow the normal file-event path. Generated and external content are
// stored directly. Failures are logged and startup continues.
type runtimeSeedSink struct {
	// ls handles file events and provides the registry and filesystem for seeding.
	ls *lifecycleService
}

var (
	_ SeedSink = runtimeSeedSink{}
)

// UpsertContent stores generated content as an artefact.
//
// Takes artefactID (string) which identifies the artefact.
// Takes content ([]byte) which is the artefact content.
// Takes profiles ([]registry_dto.NamedProfile) which are the processing profiles.
//
// Returns error when the registry refuses the artefact.
func (s runtimeSeedSink) UpsertContent(ctx context.Context, artefactID string, content []byte, profiles []registry_dto.NamedProfile) error {
	_, err := s.ls.registryService.UpsertArtefact(ctx, artefactID, artefactID, bytes.NewReader(content), SeedSourceLabel, profiles)
	return err
}

// PrepareExternalRoots accepts external roots without opening a sandbox. Runtime reads
// use the lifecycle filesystem.
//
// Takes ([]string) which lists the external roots the seeder will walk.
func (runtimeSeedSink) PrepareExternalRoots(context.Context, []string) {}

// SeedFile stores one walked file.
//
// Takes file (SeedFile) which describes the file.
func (s runtimeSeedSink) SeedFile(ctx context.Context, file SeedFile) {
	if file.Origin == SeedOriginSource {
		s.ls.handleFileEvent(ctx, lifecycle_dto.FileEvent{Path: file.AbsPath, Type: lifecycle_dto.FileEventTypeCreate}, true)
		return
	}
	s.seedExternalFile(ctx, file)
}

// WalkFailed logs unreadable paths and ignores missing directories.
//
// Takes path (string) which is the path that failed.
// Takes err (error) which is the cause.
func (s runtimeSeedSink) WalkFailed(ctx context.Context, path string, err error) {
	_, l := logger_domain.From(ctx, log)
	if s.ls.fs.IsNotExist(err) {
		l.Trace(ctx, "Skipping a seed path that does not exist", logger_domain.String(fieldPath, path))
		return
	}
	l.Warn(ctx, "Could not walk a seed path", logger_domain.String(fieldPath, path), logger_domain.Error(err))
}

// seedExternalFile opens an external file and upserts it, logging a failure.
//
// Takes file (SeedFile) which describes the external file.
func (s runtimeSeedSink) seedExternalFile(ctx context.Context, file SeedFile) {
	ctx, l := logger_domain.From(ctx, log)
	reader, err := s.ls.fs.Open(file.AbsPath)
	if err != nil {
		l.Error(ctx, "Failed to read external file to seed",
			logger_domain.String(fieldPath, file.AbsPath), logger_domain.Error(err))
		return
	}
	defer func() { _ = reader.Close() }()

	profiles := file.Profiles(ResolverModuleName(s.ls.resolver))
	if _, err := s.ls.registryService.UpsertArtefact(ctx, file.RegistryID(), file.SourcePath, reader, SeedSourceLabel, profiles, file.UpsertOptions()...); err != nil {
		l.Error(ctx, "Failed to seed external artefact",
			logger_domain.String("artefact_id", file.ArtefactID), logger_domain.Error(err))
	}
}

// assetSeeder builds the asset seeder over the lifecycle service's collaborators.
//
// Returns *AssetSeeder which seeds for this service.
func (ls *lifecycleService) assetSeeder() *AssetSeeder {
	return NewAssetSeeder(AssetSeederDependencies{
		Renderer:           ls.renderer,
		Resolver:           ls.resolver,
		CaptchaService:     ls.captchaService,
		FileSystem:         ls.fs,
		WebsiteConfig:      &ls.websiteConfig,
		ExternalComponents: ls.externalComponents,
	})
}

// runtimeSeedPlan selects startup artefacts for the current registry and run mode.
//
// Read-only registries skip the theme and external sources. Production also skips
// external sources. Captcha scripts remain eligible in all modes.
//
// Returns SeedPlan which is the start-up plan.
func (ls *lifecycleService) runtimeSeedPlan() SeedPlan {
	return SeedPlan{
		SourceFilter:    ls.sourceClassifier().IsRelevant,
		BaseDir:         ls.pathsConfig.BaseDir,
		SourceRoots:     ls.getAssetSourceDirs(),
		Workers:         runtime.GOMAXPROCS(0) * concurrencyMultiplier,
		Theme:           !ls.registryBlobsReadOnly,
		Captcha:         true,
		ExternalSources: !ls.registryBlobsReadOnly && !ls.productionMode,
	}
}

// externalComponentDirs resolves external component directories for development
// registration.
//
// Returns map[string]string which maps absolute directories to their module paths.
func (ls *lifecycleService) externalComponentDirs(ctx context.Context) map[string]string {
	if ls.resolver == nil || len(ls.externalComponents) == 0 || ls.productionMode {
		return nil
	}
	return ls.assetSeeder().resolveExternalComponentDirs(ctx)
}
