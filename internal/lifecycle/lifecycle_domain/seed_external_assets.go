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
)

// externalAssetKey identifies one declared asset directory of one external module.
type externalAssetKey struct {
	// moduleBase is the Go module path of the external component.
	moduleBase string

	// assetPath is the asset directory relative to the module root.
	assetPath string
}

// resolveExternalAssetDirs resolves the unique declared asset directories of the external
// components to absolute directories.
//
// Returns map[string]string which maps absolute directories to their artefact ID
// prefixes, for example "piko.sh/piko/lib/icons".
func (s *AssetSeeder) resolveExternalAssetDirs(ctx context.Context) map[string]string {
	ctx, l := logger_domain.From(ctx, log)

	result := make(map[string]string)
	for _, key := range s.collectExternalAssetKeys(ctx) {
		if !filepath.IsLocal(key.assetPath) {
			l.Warn(ctx, "Ignoring an external asset directory that leaves its module",
				logger_domain.String("module_base", key.moduleBase), logger_domain.String("asset_path", key.assetPath))
			continue
		}
		moduleDir, err := s.dependencies.Resolver.GetModuleDir(ctx, key.moduleBase)
		if err != nil {
			l.Warn(ctx, "Failed to resolve module directory for external asset",
				logger_domain.String("module_base", key.moduleBase), logger_domain.Error(err))
			continue
		}
		absDir := s.dependencies.FileSystem.Join(moduleDir, key.assetPath)
		result[absDir] = key.moduleBase + "/" + filepath.ToSlash(key.assetPath)
		l.Internal(ctx, "Resolved external asset directory",
			logger_domain.String("module_base", key.moduleBase),
			logger_domain.String("asset_path", key.assetPath),
			logger_domain.String("resolved_dir", absDir))
	}
	return result
}

// collectExternalAssetKeys lists each external module's declared asset directories once.
//
// Returns []externalAssetKey which holds the unique module and directory pairs.
func (s *AssetSeeder) collectExternalAssetKeys(ctx context.Context) []externalAssetKey {
	seen := make(map[externalAssetKey]struct{})
	var keys []externalAssetKey
	for _, definition := range s.dependencies.ExternalComponents {
		if definition.ModulePath == "" || len(definition.AssetPaths) == 0 {
			continue
		}
		moduleBase, _, err := s.dependencies.Resolver.FindModuleBoundary(ctx, definition.ModulePath)
		if err != nil {
			continue
		}
		for _, assetPath := range definition.AssetPaths {
			key := externalAssetKey{moduleBase: moduleBase, assetPath: assetPath}
			if _, ok := seen[key]; ok {
				continue
			}
			seen[key] = struct{}{}
			keys = append(keys, key)
		}
	}
	return keys
}

// externalAssetMapper describes every file of an external asset directory, with artefact
// IDs prefixed by the directory's artefact prefix.
//
// Takes absDir (string) which is the walked directory.
// Takes artefactPrefix (string) which prefixes the artefact IDs.
//
// Returns seedFileMapper which maps walked files.
func (s *AssetSeeder) externalAssetMapper(ctx context.Context, absDir, artefactPrefix string) seedFileMapper {
	return func(absPath string, _ fs.DirEntry) (SeedFile, bool) {
		return s.externalSeedFile(ctx, absDir, artefactPrefix, absPath, SeedOriginExternalAsset)
	}
}
