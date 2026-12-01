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
	"maps"
	"path/filepath"
	"slices"
	"strings"

	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/piko/internal/resolver/resolver_domain"
)

// ContentVersionPort identifies collection content shared by the introspection and
// annotation caches.
type ContentVersionPort interface {
	// ContentVersion hashes the project's content directory and external directories used by
	// its collections.
	//
	// Takes baseDir (string) which is the project root.
	// Takes contentRoots ([]string) which are the sorted directories of the module content
	// sources the project's collections use.
	//
	// Returns string which is the digest.
	// Returns error when the content cannot be read.
	ContentVersion(ctx context.Context, baseDir string, contentRoots []string) (string, error)
}

// WithContentVersion includes the project's collection content digest in both cache keys.
//
// Takes port (ContentVersionPort) which digests the content.
//
// Returns CoordinatorOption which configures the digest.
func WithContentVersion(port ContentVersionPort) CoordinatorOption {
	return func(o *coordinatorOptions) {
		o.contentVersion = port
	}
}

// buildInputsKeyOf combines the type universe key and the collection content digest for
// both build caches.
//
// Takes snapshot (*sourceSnapshot) which records both for the request.
// Takes resolver (resolver_domain.ResolverPort) which provides the project root.
//
// Returns string which is the combined key field.
// Returns error when either cannot be computed.
func (s *coordinatorService) buildInputsKeyOf(ctx context.Context, snapshot *sourceSnapshot, resolver resolver_domain.ResolverPort) (string, error) {
	universe, err := s.universeKeyOf(ctx, snapshot, resolver)
	if err != nil {
		return "", err
	}
	content, err := s.contentVersionOf(ctx, snapshot, resolver)
	if err != nil {
		return "", err
	}
	if content == "" {
		return universe, nil
	}
	return universe + "\x00content:" + content, nil
}

// contentVersionOf returns the collection content digest recorded for the request's
// snapshot.
//
// Takes snapshot (*sourceSnapshot) which records the digest.
// Takes resolver (resolver_domain.ResolverPort) which provides the project root.
//
// Returns string which is the digest, or empty without a content port.
// Returns error when the content cannot be read.
//
// Concurrency: Concurrent calls may compute the digest. The snapshot keeps the first
// result recorded.
func (s *coordinatorService) contentVersionOf(ctx context.Context, snapshot *sourceSnapshot, resolver resolver_domain.ResolverPort) (string, error) {
	if s.contentVersion == nil || resolver == nil {
		return "", nil
	}
	snapshot.mu.Lock()
	recorded := snapshot.contentVersion
	snapshot.mu.Unlock()
	if recorded != nil {
		return *recorded, nil
	}
	contentRoots, unresolved, err := s.contentModuleRootsOf(ctx, snapshot, resolver)
	if err != nil {
		return "", err
	}
	version, err := s.contentVersion.ContentVersion(ctx, resolver.GetBaseDir(), contentRoots)
	if err != nil {
		return "", fmt.Errorf("digesting collection content: %w", err)
	}
	if len(unresolved) > 0 {
		version += "\x00unresolved:" + strings.Join(unresolved, ",")
	}
	snapshot.mu.Lock()
	defer snapshot.mu.Unlock()
	if snapshot.contentVersion == nil {
		snapshot.contentVersion = &version
	}
	return *snapshot.contentVersion, nil
}

// contentModuleRootsOf returns the directories the project's collections source content
// from in other modules (p-collection-source), read from the memoised facts of every
// project component.
//
// Takes snapshot (*sourceSnapshot) which holds the project's sources.
// Takes resolver (resolver_domain.ResolverPort) which locates the modules.
//
// Returns contentRoots ([]string) which are the sorted content directories.
// Returns unresolved ([]string) which are the sorted module paths that could not be
// located. The build reports them, and they still key the digest.
// Returns err (error) when the project cannot be walked or the context ends.
func (s *coordinatorService) contentModuleRootsOf(
	ctx context.Context,
	snapshot *sourceSnapshot,
	resolver resolver_domain.ResolverPort,
) (contentRoots []string, unresolved []string, err error) {
	sources, err := s.projectSourcesOf(ctx, snapshot, resolver)
	if err != nil {
		return nil, nil, err
	}
	ctx, l := logger_domain.From(ctx, log)
	modulePaths := make(map[string]struct{})
	for _, path := range sources.pkFiles {
		if ctx.Err() != nil {
			return nil, nil, fmt.Errorf("collecting collection content sources: %w", context.Cause(ctx))
		}
		facts, factsErr := s.scriptFactsOf(ctx, snapshot, resolver, path)
		if factsErr != nil {
			l.Trace(ctx, "Component facts unavailable; it cannot source collection content",
				logger_domain.String("path", path), logger_domain.Error(factsErr))
			continue
		}
		if facts.contentModulePath != "" {
			modulePaths[facts.contentModulePath] = struct{}{}
		}
	}
	for _, modulePath := range slices.Sorted(maps.Keys(modulePaths)) {
		root, rootErr := contentModuleRoot(ctx, resolver, modulePath)
		if rootErr != nil {
			l.Trace(ctx, "Collection content module not located; keying it by its path",
				logger_domain.String("module_path", modulePath), logger_domain.Error(rootErr))
			unresolved = append(unresolved, modulePath)
			continue
		}
		contentRoots = append(contentRoots, root)
	}
	slices.Sort(contentRoots)
	return slices.Compact(contentRoots), unresolved, nil
}

// contentModuleRoot locates the directory a module content source reads, the same way the
// collection service resolves it.
//
// Takes resolver (resolver_domain.ResolverPort) which locates the module.
// Takes modulePath (string) which is the import path named by p-collection-source.
//
// Returns string which is the content directory.
// Returns error when the module cannot be located.
func contentModuleRoot(ctx context.Context, resolver resolver_domain.ResolverPort, modulePath string) (string, error) {
	moduleBase, subpath, err := resolver.FindModuleBoundary(ctx, modulePath)
	if err != nil {
		return "", fmt.Errorf("finding module boundary for %q: %w", modulePath, err)
	}
	moduleDir, err := resolver.GetModuleDir(ctx, moduleBase)
	if err != nil {
		return "", fmt.Errorf("resolving module directory for %q: %w", moduleBase, err)
	}
	return filepath.Join(moduleDir, subpath), nil
}
