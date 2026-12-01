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
	"path"
	"path/filepath"
	"strings"

	"piko.sh/piko/internal/sourceset/sourceset_dto"
)

// kindRule maps one entry-point directory to the kind of its files.
type kindRule struct {
	// dir is the directory relative to the project root.
	dir string

	// kind is the kind its files become.
	kind sourceset_dto.SourceKind
}

// kindRules lists configured entry-point directories in discovery order, with end-to-end
// directories last.
//
// Takes layout (sourceset_dto.Layout) which names the directories.
//
// Returns []kindRule which holds the rules.
func kindRules(layout sourceset_dto.Layout) []kindRule {
	candidates := []kindRule{
		{dir: layout.Pages, kind: sourceset_dto.KindPage},
		{dir: layout.Partials, kind: sourceset_dto.KindPartial},
		{dir: layout.Emails, kind: sourceset_dto.KindEmail},
		{dir: layout.Pdfs, kind: sourceset_dto.KindPdf},
		{dir: layout.E2EPages(), kind: sourceset_dto.KindE2EPage},
		{dir: layout.E2EPartials(), kind: sourceset_dto.KindE2EPartial},
	}
	rules := make([]kindRule, 0, len(candidates))
	for _, rule := range candidates {
		if rule.dir = cleanDir(rule.dir, layout.BaseDir); rule.dir != "" {
			rules = append(rules, rule)
		}
	}
	return rules
}

// isPageKind reports whether files of the kind are pages, routable unless they are error
// pages.
//
// Takes kind (sourceset_dto.SourceKind) which is the kind to check.
//
// Returns bool which is true for production and end-to-end pages.
func isPageKind(kind sourceset_dto.SourceKind) bool {
	return kind == sourceset_dto.KindPage || kind == sourceset_dto.KindE2EPage
}

// isE2EKind reports whether files of the kind exist only for end-to-end tests.
//
// Takes kind (sourceset_dto.SourceKind) which is the kind to check.
//
// Returns bool which is true for end-to-end pages and partials.
func isE2EKind(kind sourceset_dto.SourceKind) bool {
	return kind == sourceset_dto.KindE2EPage || kind == sourceset_dto.KindE2EPartial
}

// cleanDir normalises a configured directory to a slash-separated project-relative path.
//
// The project root and paths outside it produce an empty string.
//
// Takes dir (string) which is the directory to normalise.
// Takes baseDir (string) which is the project root.
//
// Returns string which is the normalised directory.
func cleanDir(dir, baseDir string) string {
	if dir == "" {
		return ""
	}
	slashed := strings.ReplaceAll(dir, "\\", "/")
	if path.IsAbs(slashed) || filepath.IsAbs(dir) {
		relative, err := filepath.Rel(baseDir, dir)
		if err != nil {
			return ""
		}
		slashed = filepath.ToSlash(relative)
	}
	cleaned := path.Clean(slashed)
	if cleaned == "." || !filepath.IsLocal(cleaned) {
		return ""
	}
	return cleaned
}

// normaliseRelPath cleans a path given relative to the project root into slash form.
//
// Takes relPath (string) which is the path to normalise.
//
// Returns string which is the clean relative path.
// Returns bool which is false when the path is absolute or leaves the project.
func normaliseRelPath(relPath string) (string, bool) {
	cleaned := path.Clean(strings.ReplaceAll(relPath, "\\", "/"))
	if path.IsAbs(cleaned) || !filepath.IsLocal(cleaned) {
		return "", false
	}
	return cleaned, true
}

// underDir reports whether a slash-separated relative path lies inside dir.
//
// Takes relPath (string) which is the path to check.
// Takes dir (string) which is the normalised directory.
//
// Returns bool which is true when relPath is inside dir.
func underDir(relPath, dir string) bool {
	return dir != "" && len(relPath) > len(dir) && relPath[len(dir)] == '/' && strings.HasPrefix(relPath, dir)
}
