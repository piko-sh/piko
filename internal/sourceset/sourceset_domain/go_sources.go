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

package sourceset_domain

import (
	"fmt"
	"io/fs"
	"path"
	"strings"
)

const (
	// goModuleFileName is the file that marks a nested module.
	goModuleFileName = "go.mod"
)

// ProjectSources lists a project's Go sources and .pk components, as slash-separated
// paths relative to the project root, in lexical order.
type ProjectSources struct {
	// GoFiles lists the module's non-test Go sources, as `go list ./...` sees them.
	GoFiles []string

	// PKFiles lists every discoverable .pk component.
	PKFiles []string
}

// CollectProjectSources walks the project once and classifies its Go sources and .pk
// components by their policies.
//
// Takes tree (SourceTreePort) which reads the project.
//
// Returns ProjectSources which lists both sets.
// Returns error when the walk fails.
func CollectProjectSources(tree SourceTreePort) (ProjectSources, error) {
	walk := projectSourceWalk{tree: tree, goExcluded: nil, sources: ProjectSources{GoFiles: nil, PKFiles: nil}}
	if err := tree.WalkDir(".", walk.visit); err != nil {
		return ProjectSources{}, fmt.Errorf("walking project sources: %w", err)
	}
	return walk.sources, nil
}

// projectSourceWalk carries one walk's state.
type projectSourceWalk struct {
	// tree reads the project.
	tree SourceTreePort

	// goExcluded lists directories excluded from the Go set but still walked for components,
	// each with a trailing slash.
	goExcluded []string

	// sources collects the classified files.
	sources ProjectSources
}

// visit classifies one walked entry.
//
// Takes relPath (string) which is the entry's slash-separated relative path.
// Takes entry (fs.DirEntry) which describes the entry.
// Takes walkErr (error) which is the walk's error for the entry.
//
// Returns error which is fs.SkipDir to prune a directory, or the walk error.
func (w *projectSourceWalk) visit(relPath string, entry fs.DirEntry, walkErr error) error {
	if walkErr != nil {
		return walkErr
	}
	if entry.IsDir() {
		return w.visitDirectory(relPath, entry.Name())
	}
	name := entry.Name()
	switch {
	case isPKSourceFile(name):
		w.sources.PKFiles = append(w.sources.PKFiles, relPath)
	case isGoSourceFile(name) && !w.excludedFromGo(relPath):
		w.sources.GoFiles = append(w.sources.GoFiles, relPath)
	}
	return nil
}

// visitDirectory prunes a directory both policies skip and records one only the Go set
// excludes.
//
// Takes relPath (string) which is the directory's relative path.
// Takes name (string) which is its base name.
//
// Returns error which is fs.SkipDir when the directory is pruned.
func (w *projectSourceWalk) visitDirectory(relPath, name string) error {
	if relPath == "." {
		return nil
	}
	if skipsPKDiscoveryDirectory(name) && skipsGoSourceDirectory(name) {
		return fs.SkipDir
	}
	if skipsGoSourceDirectory(name) || w.isNestedModule(relPath) {
		w.goExcluded = append(w.goExcluded, relPath+"/")
	}
	return nil
}

// isNestedModule reports whether a directory holds its own go.mod.
//
// Takes relPath (string) which is the directory's relative path.
//
// Returns bool which is true for a nested module.
func (w *projectSourceWalk) isNestedModule(relPath string) bool {
	_, err := w.tree.Stat(path.Join(relPath, goModuleFileName))
	return err == nil
}

// excludedFromGo reports whether a file lies under a directory the Go set excludes.
//
// Takes relPath (string) which is the file's relative path.
//
// Returns bool which is true when the file is outside the Go set.
func (w *projectSourceWalk) excludedFromGo(relPath string) bool {
	for _, prefix := range w.goExcluded {
		if strings.HasPrefix(relPath, prefix) {
			return true
		}
	}
	return false
}
