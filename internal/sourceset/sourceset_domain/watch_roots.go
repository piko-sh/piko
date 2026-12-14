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
	"path/filepath"
	"slices"
)

var (
	// goSourceRoots lists the Go package directories watched for project changes.
	goSourceRoots = []string{"actions", "pkg", "cmd", "internal"}
)

// WatchRoots lists configured source and Go package directories beneath the project base
// directory.
//
// Returns []string which lists distinct, sorted paths joined to BaseDir.
func (c *Classifier) WatchRoots() []string {
	dirs := slices.Concat([]string{
		c.layout.Assets, c.layout.Pages, c.layout.Partials, c.layout.Components, c.layout.I18n,
		c.layout.Emails, c.layout.Pdfs, c.layout.Schemas, c.layout.E2EPages(), c.layout.E2EPartials(),
	}, goSourceRoots)

	roots := make([]string, 0, len(dirs))
	for _, directory := range dirs {
		if directory = cleanDir(directory, c.layout.BaseDir); directory == "" {
			continue
		}
		roots = append(roots, filepath.Join(c.layout.BaseDir, filepath.FromSlash(directory)))
	}
	slices.Sort(roots)
	return slices.Compact(roots)
}

// ModuleWatchDirs lists the module root and vendor directory for nonrecursive watches of
// go.mod, go.sum and vendor/modules.txt.
//
// Returns []string which lists the directories, empty without a base directory.
func (c *Classifier) ModuleWatchDirs() []string {
	if c.layout.BaseDir == "" {
		return nil
	}
	return []string{c.layout.BaseDir, filepath.Join(c.layout.BaseDir, "vendor")}
}
