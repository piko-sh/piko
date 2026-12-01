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

package bootstrap

import (
	"context"
	"fmt"

	"piko.sh/piko/internal/coordinator/coordinator_adapters"
	"piko.sh/piko/internal/inspector/inspector_domain"
	"piko.sh/piko/internal/lifecycle/lifecycle_adapters"
	"piko.sh/piko/internal/sourceset/sourceset_adapters"
	"piko.sh/piko/internal/sourceset/sourceset_domain"
	"piko.sh/safedisk"
)

// UseSourceIndex enables a shared source index for the coordinator.
//
// Call before requesting the coordinator. The owner declares the paths it watches and
// reports changes. The coordinator checks uncovered files by modification time and size.
//
// Returns *sourceset_domain.SourceIndex which is created on first call.
func (c *Container) UseSourceIndex() *sourceset_domain.SourceIndex {
	c.sourceIndexOnce.Do(func() {
		c.sourceIndex = sourceset_domain.NewSourceIndex(c.sourceIndexTree)
		c.sourceIndexReady.Store(c.sourceIndex)
		if c.coordinatorFileHashCacheOverride == nil {
			c.coordinatorFileHashCacheOverride = coordinator_adapters.NewMemoryFileHashCache()
		}
	})
	return c.sourceIndex
}

// sourceIndexTree opens a project root's source tree through a read-only sandbox.
//
// Takes baseDir (string) which is the project root.
//
// Returns sourceset_domain.SourceTreePort which reads the root.
func (c *Container) sourceIndexTree(baseDir string) sourceset_domain.SourceTreePort {
	return sourceset_adapters.NewDiskTree(baseDir, func() (safedisk.Sandbox, error) {
		return c.openProjectSandbox(baseDir)
	})
}

// openProjectSandbox opens a read-only sandbox at a project root through the container's
// sandbox factory.
//
// Takes baseDir (string) which is the project root.
//
// Returns safedisk.Sandbox which reads the project.
// Returns error when the sandbox factory is unavailable or cannot open the project.
func (c *Container) openProjectSandbox(baseDir string) (safedisk.Sandbox, error) {
	factory, err := c.GetSandboxFactory()
	if err != nil {
		return nil, fmt.Errorf("getting sandbox factory for project content: %w", err)
	}
	return factory.Create("project content", baseDir, safedisk.ModeReadOnly)
}

// containerReplaceTargetVersions reads replace-target change versions from the
// container's source index once the process has one.
type containerReplaceTargetVersions struct {
	// container holds the source index.
	container *Container
}

// RootsVersion returns the replace targets' change version from the source index.
//
// Takes roots ([]string) which are the replace targets.
//
// Returns uint64 which is the version.
// Returns bool which is false without a source index or full coverage.
func (v containerReplaceTargetVersions) RootsVersion(roots []string) (uint64, bool) {
	index := v.container.sourceIndexReady.Load()
	if index == nil {
		return 0, false
	}
	return index.RootsVersion(roots)
}

// Version returns the source index's change version.
//
// Returns uint64 which is the version, or zero without a source index.
func (v containerReplaceTargetVersions) Version() uint64 {
	index := v.container.sourceIndexReady.Load()
	if index == nil {
		return 0
	}
	return index.Version()
}

// ChangesSince returns the files the source index reported changed after a version.
//
// Takes base (uint64) which is the version the consumer's state reflects.
//
// Returns []string which lists each changed file once.
// Returns uint64 which is the version the answer extends to.
// Returns bool which is false without a source index or when the changes are not known.
func (v containerReplaceTargetVersions) ChangesSince(base uint64) ([]string, uint64, bool) {
	index := v.container.sourceIndexReady.Load()
	if index == nil {
		return nil, 0, false
	}
	return index.ChangesSince(base)
}

// WatchReplaceDirectories asks the installed replace directory watcher, if any, to watch
// the directories.
//
// Takes directories ([]string) which are the replace targets' roots and closure
// directories.
func (v containerReplaceTargetVersions) WatchReplaceDirectories(ctx context.Context, directories []string) {
	box := v.container.replaceDirectoryWatcher.Load()
	if box == nil {
		return
	}
	box.watcher.WatchReplaceDirectories(ctx, directories)
}

// replaceDirectoryWatcherBox holds the installed replace directory watcher.
type replaceDirectoryWatcherBox struct {
	// watcher watches replace-target directories on request.
	watcher inspector_domain.ReplaceDirectoryWatcherPort
}

// UseReplaceDirectoryWatcher installs the watcher for local module replacements.
//
// Takes watcher (inspector_domain.ReplaceDirectoryWatcherPort) which watches directories
// and reports their changes to the source index.
func (c *Container) UseReplaceDirectoryWatcher(watcher inspector_domain.ReplaceDirectoryWatcherPort) {
	c.replaceDirectoryWatcher.Store(&replaceDirectoryWatcherBox{watcher: watcher})
}

// devReplaceClosureWatch installs a development watcher for local replacements when a
// source index is active.
//
// Returns *lifecycle_adapters.ReplaceClosureWatch which is nil without a source index.
func (c *Container) devReplaceClosureWatch() *lifecycle_adapters.ReplaceClosureWatch {
	if c.sourceIndexReady.Load() == nil {
		return nil
	}
	closure := lifecycle_adapters.NewReplaceClosureWatch(lifecycle_adapters.MaxWatchedReplaceDirectories)
	c.UseReplaceDirectoryWatcher(closure)
	return closure
}
