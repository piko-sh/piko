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
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	"piko.sh/piko/internal/component/component_dto"
	"piko.sh/piko/internal/resolver/resolver_domain"
)

func newExternalSeeder(components []component_dto.ComponentDefinition, moduleDirErr error) *AssetSeeder {
	fileSystem := NewMockFileSystem()
	fileSystem.AddFile("/modules/lib/components/card.pkc", []byte("card"))
	fileSystem.AddFile("/modules/lib/components/nested/badge.PKC", []byte("badge"))
	fileSystem.AddFile("/modules/lib/components/readme.md", []byte("ignored"))
	fileSystem.AddFile("/modules/lib/icons/star.svg", []byte("star"))
	fileSystem.AddFile("/modules/lib/icons/solid/moon.ts", []byte("moon"))
	return NewAssetSeeder(AssetSeederDependencies{
		FileSystem: fileSystem,
		Resolver: &resolver_domain.MockResolver{
			FindModuleBoundaryFunc: func(_ context.Context, importPath string) (string, string, error) {
				if !strings.HasPrefix(importPath, "example.org/lib/") {
					return "", "", errors.New("unknown module")
				}
				return "example.org/lib", strings.TrimPrefix(importPath, "example.org/lib/"), nil
			},
			GetModuleDirFunc: func(context.Context, string) (string, error) {
				if moduleDirErr != nil {
					return "", moduleDirErr
				}
				return "/modules/lib", nil
			},
		},
		ExternalComponents: components,
	})
}

var (
	externalSeedComponents = []component_dto.ComponentDefinition{
		{ModulePath: "example.org/lib/components", AssetPaths: []string{"icons", "icons"}},
		{ModulePath: "example.org/lib/components"},
		{ModulePath: "other.org/unknown/components", AssetPaths: []string{"icons"}},
		{ModulePath: ""},
	}
)

func TestSeedExternalSources(t *testing.T) {
	t.Parallel()

	t.Run("seeds component .pkc files and declared asset directories once each", func(t *testing.T) {
		t.Parallel()
		sink := newRecordingSeedSink()
		newExternalSeeder(externalSeedComponents, nil).seedExternalSources(t.Context(), SeedPlan{ExternalSources: true}, sink)

		assert.Equal(t, []string{
			"example.org/lib/components/card.pkc",
			"example.org/lib/components/nested/badge.PKC",
			"example.org/lib/icons/solid/moon.ts",
			"example.org/lib/icons/star.svg",
		}, sink.artefactIDs())
		assert.ElementsMatch(t, []string{"/modules/lib/components", "/modules/lib/icons"}, sink.prepared,
			"the sink learns every external root before any file is seeded")
		for _, file := range sink.files {
			if strings.HasSuffix(strings.ToLower(file.ArtefactID), ".pkc") {
				assert.Equal(t, SeedOriginExternalComponent, file.Origin)
				assert.False(t, file.mergesProfiles())
			} else {
				assert.Equal(t, SeedOriginExternalAsset, file.Origin)
				assert.True(t, file.mergesProfiles())
			}
		}
	})

	t.Run("normalises transpilable asset IDs for the registry", func(t *testing.T) {
		t.Parallel()
		file := SeedFile{ArtefactID: "example.org/lib/icons/solid/moon.ts", Origin: SeedOriginExternalAsset}
		assert.Equal(t, "example.org/lib/icons/solid/moon.js", file.RegistryID())
	})

	t.Run("skipped when the plan omits it", func(t *testing.T) {
		t.Parallel()
		sink := newRecordingSeedSink()
		newExternalSeeder(externalSeedComponents, nil).seedExternalSources(t.Context(), SeedPlan{}, sink)
		assert.Empty(t, sink.files)
	})

	t.Run("skips modules whose directory cannot be resolved", func(t *testing.T) {
		t.Parallel()
		sink := newRecordingSeedSink()
		newExternalSeeder(externalSeedComponents, errors.New("module not downloaded")).
			seedExternalSources(t.Context(), SeedPlan{ExternalSources: true}, sink)
		assert.Empty(t, sink.files)
		assert.Empty(t, sink.prepared)
	})

	t.Run("does nothing without external components", func(t *testing.T) {
		t.Parallel()
		sink := newRecordingSeedSink()
		newExternalSeeder(nil, nil).seedExternalSources(t.Context(), SeedPlan{ExternalSources: true}, sink)
		assert.Empty(t, sink.files)
	})

	t.Run("prepares the external roots in a fixed order", func(t *testing.T) {
		t.Parallel()
		sink := newRecordingSeedSink()
		newExternalSeeder(externalSeedComponents, nil).seedExternalSources(t.Context(), SeedPlan{ExternalSources: true}, sink)
		assert.Equal(t, []string{"/modules/lib/components", "/modules/lib/icons"}, sink.prepared)
	})

	t.Run("ignores asset directories that leave their module", func(t *testing.T) {
		t.Parallel()
		sink := newRecordingSeedSink()
		escaping := []component_dto.ComponentDefinition{
			{ModulePath: "example.org/lib/components", AssetPaths: []string{"../../etc", "/etc", "icons"}},
		}
		newExternalSeeder(escaping, nil).seedExternalSources(t.Context(), SeedPlan{ExternalSources: true}, sink)
		assert.Equal(t, []string{"/modules/lib/components", "/modules/lib/icons"}, sink.prepared,
			"only the declared directory inside the module is walked")
	})

	t.Run("ignores component paths that leave their module", func(t *testing.T) {
		t.Parallel()
		sink := newRecordingSeedSink()
		newExternalSeeder([]component_dto.ComponentDefinition{{ModulePath: "example.org/lib/../../escape"}}, nil).
			seedExternalSources(t.Context(), SeedPlan{ExternalSources: true}, sink)
		assert.Empty(t, sink.prepared)
		assert.Empty(t, sink.files)
	})

	t.Run("stops when cancelled", func(t *testing.T) {
		t.Parallel()
		ctx, cancel := context.WithCancelCause(t.Context())
		cancel(errors.New("server stopping"))
		sink := newRecordingSeedSink()
		newExternalSeeder(externalSeedComponents, nil).seedExternalSources(ctx, SeedPlan{ExternalSources: true}, sink)
		assert.Empty(t, sink.files)
	})
}
