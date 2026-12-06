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

package lifecycle_adapters

import (
	"context"
	"path/filepath"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
	"piko.sh/piko/internal/lifecycle/lifecycle_domain"
	"piko.sh/piko/internal/lifecycle/lifecycle_dto"
)

type walkOnlySink struct {
	*buildSeedSink
	seeded []lifecycle_domain.SeedFile
	mu     sync.Mutex
}

func (s *walkOnlySink) SeedFile(_ context.Context, file lifecycle_domain.SeedFile) {
	s.files.Add(1)
	s.mu.Lock()
	s.seeded = append(s.seeded, file)
	s.mu.Unlock()
}

func (s *walkOnlySink) events() []lifecycle_dto.FileEvent {
	s.mu.Lock()
	defer s.mu.Unlock()
	events := make([]lifecycle_dto.FileEvent, 0, len(s.seeded))
	for _, file := range s.seeded {
		events = append(events, lifecycle_dto.FileEvent{Path: file.AbsPath, Type: lifecycle_dto.FileEventTypeCreate})
	}
	return events
}

func walkSources(ctx context.Context, bs *buildService) (*walkOnlySink, error) {
	sink := &walkOnlySink{buildSeedSink: &buildSeedSink{bs: bs}}
	plan := bs.seedPlan(ctx)
	plan.Theme, plan.Captcha, plan.ExternalSources = false, false, false
	seeder := lifecycle_domain.NewAssetSeeder(lifecycle_domain.AssetSeederDependencies{Resolver: bs.resolver})
	return sink, seeder.SeedForBuild(ctx, plan, sink)
}

func seedOneSource(t *testing.T, bs *buildService, absPath string) {
	t.Helper()
	relPath, err := filepath.Rel(bs.pathsConfig.BaseDir, absPath)
	require.NoError(t, err)
	relPath = filepath.ToSlash(relPath)
	(&buildSeedSink{bs: bs}).SeedFile(t.Context(), lifecycle_domain.SeedFile{
		AbsPath:    absPath,
		ArtefactID: lifecycle_domain.ResolverModuleName(bs.resolver) + "/" + relPath,
		SourcePath: relPath,
		Origin:     lifecycle_domain.SeedOriginSource,
	})
}

func seedOneExternal(t *testing.T, bs *buildService, absDir, prefix, absPath string, origin lifecycle_domain.SeedOrigin) {
	t.Helper()
	relPath, err := filepath.Rel(absDir, absPath)
	require.NoError(t, err)
	relPath = filepath.ToSlash(relPath)
	sink := &buildSeedSink{bs: bs}
	sink.PrepareExternalRoots(t.Context(), []string{absDir})
	sink.SeedFile(t.Context(), lifecycle_domain.SeedFile{
		AbsPath:    absPath,
		ArtefactID: prefix + "/" + relPath,
		SourcePath: relPath,
		Origin:     origin,
	})
}
