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
	"io/fs"
	"path/filepath"

	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/piko/internal/sourceset/sourceset_domain"
)

// seedSources seeds the files under the plan's source roots, with artefact IDs made of
// the module name and the path relative to the project root.
//
// Takes plan (SeedPlan) which lists the roots and the file filter.
// Takes sink (SeedSink) which stores the files.
func (s *AssetSeeder) seedSources(ctx context.Context, plan SeedPlan, sink SeedSink) {
	if len(plan.SourceRoots) == 0 {
		return
	}
	ctx, span, l := log.Span(ctx, "AssetSeeder.seedSources")
	defer span.End()

	moduleName := s.moduleName()
	for _, root := range plan.SourceRoots {
		if ctx.Err() != nil {
			return
		}
		s.walkAndSeed(ctx, root, plan, sink, s.sourceFileMapper(ctx, plan, moduleName))
	}
	l.Internal(ctx, "Source asset seeding complete", logger_domain.Int("root_count", len(plan.SourceRoots)))
}

// sourceFileMapper describes a source file, skipping editor temporary files and files the
// plan's filter rejects.
//
// Takes plan (SeedPlan) which provides the project root and the filter.
// Takes moduleName (string) which prefixes the artefact IDs.
//
// Returns seedFileMapper which maps walked source files.
func (s *AssetSeeder) sourceFileMapper(ctx context.Context, plan SeedPlan, moduleName string) seedFileMapper {
	return func(absPath string, entry fs.DirEntry) (SeedFile, bool) {
		if sourceset_domain.IsTemporaryFile(entry.Name()) {
			return SeedFile{}, false
		}
		relPath, err := s.dependencies.FileSystem.Rel(plan.BaseDir, absPath)
		if err != nil {
			_, l := logger_domain.From(ctx, log)
			l.Warn(ctx, "Could not determine the relative path of a source file to seed",
				logger_domain.String(fieldPath, absPath), logger_domain.Error(err))
			return SeedFile{}, false
		}
		relPath = filepath.ToSlash(relPath)
		if plan.SourceFilter != nil && !plan.SourceFilter(relPath) {
			return SeedFile{}, false
		}
		return SeedFile{
			AbsPath:    absPath,
			ArtefactID: moduleName + "/" + relPath,
			SourcePath: relPath,
			Origin:     SeedOriginSource,
		}, true
	}
}
