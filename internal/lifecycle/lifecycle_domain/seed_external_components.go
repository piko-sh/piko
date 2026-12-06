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
	"maps"
	"path/filepath"
	"slices"
	"strings"

	"piko.sh/piko/internal/logger/logger_domain"
)

// seedExternalSources seeds external component files and external asset directories when
// the plan asks for them and a resolver is available.
//
// Takes plan (SeedPlan) which selects whether to seed external files.
// Takes sink (SeedSink) which stores the files.
func (s *AssetSeeder) seedExternalSources(ctx context.Context, plan SeedPlan, sink SeedSink) {
	if !plan.ExternalSources || s.dependencies.Resolver == nil || len(s.dependencies.ExternalComponents) == 0 {
		return
	}
	componentDirs := s.resolveExternalComponentDirs(ctx)
	assetDirs := s.resolveExternalAssetDirs(ctx)
	if len(componentDirs) == 0 && len(assetDirs) == 0 {
		return
	}

	componentRoots := slices.Sorted(maps.Keys(componentDirs))
	assetRoots := slices.Sorted(maps.Keys(assetDirs))
	sink.PrepareExternalRoots(ctx, slices.Concat(componentRoots, assetRoots))

	for _, absDir := range componentRoots {
		if ctx.Err() != nil {
			return
		}
		s.walkAndSeed(ctx, absDir, plan, sink, s.externalComponentMapper(ctx, absDir, componentDirs[absDir]))
	}
	for _, absDir := range assetRoots {
		if ctx.Err() != nil {
			return
		}
		s.walkAndSeed(ctx, absDir, plan, sink, s.externalAssetMapper(ctx, absDir, assetDirs[absDir]))
	}
}

// resolveExternalComponentDirs resolves each unique external component module path to its
// absolute directory.
//
// Returns map[string]string which maps absolute directories to their module paths.
func (s *AssetSeeder) resolveExternalComponentDirs(ctx context.Context) map[string]string {
	ctx, l := logger_domain.From(ctx, log)

	seen := make(map[string]struct{}, len(s.dependencies.ExternalComponents))
	result := make(map[string]string)
	for _, definition := range s.dependencies.ExternalComponents {
		modulePath := definition.ModulePath
		if modulePath == "" {
			continue
		}
		if _, ok := seen[modulePath]; ok {
			continue
		}
		seen[modulePath] = struct{}{}

		moduleBase, subpath, err := s.dependencies.Resolver.FindModuleBoundary(ctx, modulePath)
		if err != nil {
			l.Warn(ctx, "Failed to find module boundary for external component",
				logger_domain.String("module_path", modulePath), logger_domain.Error(err))
			continue
		}
		if subpath != "" && !filepath.IsLocal(subpath) {
			l.Warn(ctx, "Ignoring an external component path that leaves its module",
				logger_domain.String("module_path", modulePath), logger_domain.String("subpath", subpath))
			continue
		}
		moduleDir, err := s.dependencies.Resolver.GetModuleDir(ctx, moduleBase)
		if err != nil {
			l.Warn(ctx, "Failed to resolve module directory for external component",
				logger_domain.String("module_base", moduleBase), logger_domain.Error(err))
			continue
		}
		absDir := s.dependencies.FileSystem.Join(moduleDir, subpath)
		result[absDir] = modulePath
		l.Internal(ctx, "Resolved external component directory",
			logger_domain.String("module_path", modulePath), logger_domain.String("resolved_dir", absDir))
	}
	return result
}

// externalComponentMapper describes the .pkc files of an external component directory,
// with artefact IDs prefixed by the module path.
//
// Takes absDir (string) which is the walked directory.
// Takes modulePath (string) which prefixes the artefact IDs.
//
// Returns seedFileMapper which maps walked files.
func (s *AssetSeeder) externalComponentMapper(ctx context.Context, absDir, modulePath string) seedFileMapper {
	return func(absPath string, entry fs.DirEntry) (SeedFile, bool) {
		if !strings.EqualFold(filepath.Ext(entry.Name()), ".pkc") {
			return SeedFile{}, false
		}
		return s.externalSeedFile(ctx, absDir, modulePath, absPath, SeedOriginExternalComponent)
	}
}

// externalSeedFile describes a file under an external directory.
//
// Takes absDir (string) which is the walked directory.
// Takes prefix (string) which prefixes the artefact ID.
// Takes absPath (string) which identifies the external file to seed.
// Takes origin (SeedOrigin) which says which kind of external file it is.
//
// Returns SeedFile which describes the file.
// Returns bool which is false when its relative path cannot be computed.
func (s *AssetSeeder) externalSeedFile(ctx context.Context, absDir, prefix, absPath string, origin SeedOrigin) (SeedFile, bool) {
	relPath, err := s.dependencies.FileSystem.Rel(absDir, absPath)
	if err != nil {
		_, l := logger_domain.From(ctx, log)
		l.Warn(ctx, "Could not determine the relative path of an external file to seed",
			logger_domain.String(fieldPath, absPath), logger_domain.Error(err))
		return SeedFile{}, false
	}
	relPath = filepath.ToSlash(relPath)
	return SeedFile{
		AbsPath:    absPath,
		ArtefactID: prefix + "/" + relPath,
		SourcePath: relPath,
		Origin:     origin,
	}, true
}
