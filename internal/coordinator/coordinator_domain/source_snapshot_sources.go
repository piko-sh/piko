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

package coordinator_domain

import (
	"context"
	"fmt"
	"io/fs"
	"path/filepath"

	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/piko/internal/resolver/resolver_domain"
	"piko.sh/piko/internal/sourceset/sourceset_domain"
	"piko.sh/safedisk"
)

// projectSourcePaths is a build's discovered Go sources and components, as absolute paths
// in lexical order.
type projectSourcePaths struct {
	// goFiles lists the module's non-test Go sources.
	goFiles []string

	// pkFiles lists every discoverable component.
	pkFiles []string
}

// projectSourcesOf returns the build's Go sources and components, walking the project at
// most once per snapshot.
//
// Takes snapshot (*sourceSnapshot) which carries the result for the request.
// Takes resolver (resolver_domain.ResolverPort) which provides the project root.
//
// Returns projectSourcePaths which lists both sets.
// Returns error when the walk fails.
func (s *coordinatorService) projectSourcesOf(ctx context.Context, snapshot *sourceSnapshot, resolver resolver_domain.ResolverPort) (projectSourcePaths, error) {
	if sources, ok := snapshot.projectSources(); ok {
		return sources, nil
	}
	baseDir := ""
	if resolver != nil {
		baseDir = resolver.GetBaseDir()
	}
	if baseDir == "" {
		return snapshot.recordProjectSources(projectSourcePaths{goFiles: nil, pkFiles: nil}), nil
	}
	if s.sourceIndex != nil {
		indexed, err := s.sourceIndex.Sources(baseDir)
		if err != nil {
			return projectSourcePaths{}, fmt.Errorf("reading indexed project sources: %w", err)
		}
		return snapshot.recordProjectSources(projectSourcePaths{
			goFiles: absoluteSourcePaths(baseDir, indexed.GoFiles),
			pkFiles: absoluteSourcePaths(baseDir, indexed.PKFiles),
		}), nil
	}

	sandbox, needsClose, err := s.getOrCreateSandbox(baseDir)
	if err != nil {
		return projectSourcePaths{}, fmt.Errorf("obtaining sandbox for source discovery: %w", err)
	}
	if needsClose {
		defer func() {
			if closeErr := sandbox.Close(); closeErr != nil {
				_, l := logger_domain.From(ctx, log)
				l.Warn(ctx, "Failed to close sandbox", logger_domain.Error(closeErr), logger_domain.String("dir", baseDir))
			}
		}()
	}
	if info, statErr := sandbox.Stat("."); statErr != nil || !info.IsDir() {
		return snapshot.recordProjectSources(projectSourcePaths{goFiles: nil, pkFiles: nil}), nil
	}

	snapshot.stats.walks.Add(1)
	discovered, err := sourceset_domain.CollectProjectSources(sandboxSourceTree{sandbox: sandbox})
	if err != nil {
		return projectSourcePaths{}, fmt.Errorf("discovering project sources: %w", err)
	}
	return snapshot.recordProjectSources(projectSourcePaths{
		goFiles: absoluteSourcePaths(baseDir, discovered.GoFiles),
		pkFiles: absoluteSourcePaths(baseDir, discovered.PKFiles),
	}), nil
}

// absoluteSourcePaths joins relative source paths to the project root.
//
// Takes baseDir (string) which is the project root.
// Takes relPaths ([]string) which are slash-separated relative paths.
//
// Returns []string which holds the absolute paths in the same order.
func absoluteSourcePaths(baseDir string, relPaths []string) []string {
	paths := make([]string, len(relPaths))
	for index, relPath := range relPaths {
		paths[index] = filepath.Join(baseDir, filepath.FromSlash(relPath))
	}
	return paths
}

// sandboxSourceTree reads a project's source tree through a read-only sandbox.
type sandboxSourceTree struct {
	// sandbox is rooted at the project.
	sandbox safedisk.Sandbox
}

// Stat returns information about a path relative to the project root.
//
// Takes relPath (string) which is the relative path.
//
// Returns fs.FileInfo which describes the path.
// Returns error when the path cannot be read.
func (t sandboxSourceTree) Stat(relPath string) (fs.FileInfo, error) {
	return t.sandbox.Stat(relPath)
}

// WalkDir walks a directory relative to the project root.
//
// Takes relPath (string) which is the directory to walk.
// Takes walkFunction (fs.WalkDirFunc) which receives each entry.
//
// Returns error which is the first error walkFunction returns.
func (t sandboxSourceTree) WalkDir(relPath string, walkFunction fs.WalkDirFunc) error {
	return t.sandbox.WalkDir(relPath, func(entryPath string, entry fs.DirEntry, walkErr error) error {
		return walkFunction(filepath.ToSlash(entryPath), entry, walkErr)
	})
}

// projectSources returns the discovered sources recorded on the snapshot.
//
// Returns projectSourcePaths which is the recorded result.
// Returns bool which is false when none was recorded.
//
// Concurrency: The snapshot lock protects access during concurrent builds.
func (s *sourceSnapshot) projectSources() (projectSourcePaths, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.sources == nil {
		return projectSourcePaths{}, false
	}
	return *s.sources, true
}

// recordProjectSources records the discovered sources unless already recorded.
//
// Takes sources (projectSourcePaths) which is the discovery result.
//
// Returns projectSourcePaths which is the result the snapshot carries.
//
// Concurrency: The snapshot lock protects access during concurrent builds.
func (s *sourceSnapshot) recordProjectSources(sources projectSourcePaths) projectSourcePaths {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.sources == nil {
		s.sources = &sources
	}
	return *s.sources
}
