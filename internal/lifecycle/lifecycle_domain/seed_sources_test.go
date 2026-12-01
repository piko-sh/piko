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
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"

	"piko.sh/piko/internal/resolver/resolver_domain"
)

func newSourceSeeder() *AssetSeeder {
	fileSystem := NewMockFileSystem()
	fileSystem.AddFile("/project/lib/logo.svg", []byte("logo"))
	fileSystem.AddFile("/project/lib/icons/star.svg", []byte("star"))
	fileSystem.AddFile("/project/lib/icons/.star.svg.swp", []byte("swap"))
	fileSystem.AddFile("/project/components/card.pkc", []byte("card"))
	fileSystem.AddFile("/project/components/notes.txt", []byte("notes"))
	return NewAssetSeeder(AssetSeederDependencies{
		FileSystem: fileSystem,
		Resolver:   &resolver_domain.MockResolver{GetModuleNameFunc: func() string { return "example.org/site" }},
	})
}

func TestSeedSources(t *testing.T) {
	t.Parallel()

	t.Run("seeds every non-temporary file under the roots with module IDs", func(t *testing.T) {
		t.Parallel()
		sink := newRecordingSeedSink()
		newSourceSeeder().seedSources(t.Context(), SeedPlan{
			BaseDir:     "/project",
			SourceRoots: []string{"/project/lib", "/project/components"},
			Workers:     2,
		}, sink)

		assert.Equal(t, []string{
			"example.org/site/components/card.pkc",
			"example.org/site/components/notes.txt",
			"example.org/site/lib/icons/star.svg",
			"example.org/site/lib/logo.svg",
		}, sink.artefactIDs())
		for _, file := range sink.files {
			assert.Equal(t, SeedOriginSource, file.Origin)
			assert.Equal(t, strings.TrimPrefix(file.ArtefactID, "example.org/site/"), file.SourcePath)
		}
	})

	t.Run("applies the plan's filter to project-relative paths", func(t *testing.T) {
		t.Parallel()
		sink := newRecordingSeedSink()
		newSourceSeeder().seedSources(t.Context(), SeedPlan{
			BaseDir:      "/project",
			SourceRoots:  []string{"/project/components"},
			SourceFilter: func(relPath string) bool { return strings.HasSuffix(relPath, ".pkc") },
		}, sink)

		assert.Equal(t, []string{"example.org/site/components/card.pkc"}, sink.artefactIDs())
	})

	t.Run("reports a missing root to the sink and carries on", func(t *testing.T) {
		t.Parallel()
		sink := newRecordingSeedSink()
		newSourceSeeder().seedSources(t.Context(), SeedPlan{
			BaseDir:     "/project",
			SourceRoots: []string{"/project/absent", "/project/lib"},
		}, sink)

		assert.Equal(t, []string{"/project/absent"}, sink.walkErrors)
		assert.Len(t, sink.files, 2)
	})

	t.Run("respects the worker bound", func(t *testing.T) {
		t.Parallel()
		synctest.Test(t, func(t *testing.T) {
			sink := newRecordingSeedSink()
			sink.seedDelay = time.Second
			newSourceSeeder().seedSources(t.Context(), SeedPlan{
				BaseDir:     "/project",
				SourceRoots: []string{"/project/lib", "/project/components"},
				Workers:     1,
			}, sink)

			assert.Len(t, sink.files, 4)
			assert.Equal(t, int32(1), sink.maxInFlight.Load(), "each seed holds its worker for a virtual second, so overlap would show")
		})
	})

	t.Run("stops without deadlock when cancelled", func(t *testing.T) {
		t.Parallel()
		ctx, cancel := context.WithCancelCause(t.Context())
		cancel(errors.New("server stopping"))
		sink := newRecordingSeedSink()
		newSourceSeeder().seedSources(ctx, SeedPlan{
			BaseDir:     "/project",
			SourceRoots: []string{"/project/lib"},
		}, sink)

		assert.Empty(t, sink.files)
	})
}
