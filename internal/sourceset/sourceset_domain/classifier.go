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
	"path"
	"strings"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/pathutil"
	"piko.sh/piko/internal/sourceset/sourceset_dto"
)

// Classifier identifies template entry points and relevant source changes from the
// project layout.
type Classifier struct {
	// assetsDir is the clean assets directory, or "" when there is none.
	assetsDir string

	// componentsDir is the clean components directory, or "" when there is none.
	componentsDir string

	// i18nDir is the clean locale directory, or "" when there is none.
	i18nDir string

	// schemasDir is the clean schemas directory, or "" when there is none.
	schemasDir string

	// layout names the project's source directories.
	layout sourceset_dto.Layout

	// rules maps the layout's entry-point directories to kinds, in walk order.
	rules []kindRule
}

// NewClassifier builds classification rules from the project layout.
//
// Absolute directories inside the project become relative paths. Directories outside the
// project are ignored.
//
// Takes layout (sourceset_dto.Layout) which names the project's source directories.
//
// Returns *Classifier which classifies files of that layout.
func NewClassifier(layout sourceset_dto.Layout) *Classifier {
	return &Classifier{
		layout:        layout,
		rules:         kindRules(layout),
		assetsDir:     cleanDir(layout.Assets, layout.BaseDir),
		componentsDir: cleanDir(layout.Components, layout.BaseDir),
		i18nDir:       cleanDir(layout.I18n, layout.BaseDir),
		schemasDir:    cleanDir(layout.Schemas, layout.BaseDir),
	}
}

// Classify identifies the entry point for a project-relative template path.
//
// Template extensions match regardless of case. Temporary files and paths outside
// configured entry-point directories are ignored. Names starting with "!" must follow the
// error page convention.
//
// Takes relPath (string) which is the file's path relative to the project root.
//
// Returns annotator_dto.EntryPoint which describes the entry point.
// Returns sourceset_dto.SourceKind which is the file's kind.
// Returns bool which is false when the file is not an entry point.
// Returns error when a "!" name is not a valid error page.
func (c *Classifier) Classify(relPath string) (annotator_dto.EntryPoint, sourceset_dto.SourceKind, bool, error) {
	relPath, ok := normaliseRelPath(relPath)
	if !ok {
		return annotator_dto.EntryPoint{}, sourceset_dto.KindUnknown, false, nil
	}
	name := path.Base(relPath)
	if !pathutil.HasSuffixFold(name, ".pk") || IsTemporaryFile(name) {
		return annotator_dto.EntryPoint{}, sourceset_dto.KindUnknown, false, nil
	}

	kind := c.kindOf(relPath)
	if kind == sourceset_dto.KindUnknown {
		return annotator_dto.EntryPoint{}, sourceset_dto.KindUnknown, false, nil
	}

	parsed := parseErrorPage(name)
	if !parsed.IsErrorPage && strings.HasPrefix(name, "!") {
		return annotator_dto.EntryPoint{}, kind, false, fmt.Errorf(
			"invalid error page filename %q: files starting with '!' must follow the error page convention. "+
				"Valid formats: !NNN.pk (e.g., !404.pk), !NNN-NNN.pk (e.g., !400-499.pk), or !error.pk (catch-all). "+
				"Only error pages may start with '!'",
			name,
		)
	}

	return c.entryPoint(relPath, kind, parsed), kind, true, nil
}

// kindOf returns the kind of the entry-point directory a path lies in.
//
// Takes relPath (string) which is the normalised relative path.
//
// Returns sourceset_dto.SourceKind which is the kind, or KindUnknown.
func (c *Classifier) kindOf(relPath string) sourceset_dto.SourceKind {
	for _, rule := range c.rules {
		if underDir(relPath, rule.dir) {
			return rule.kind
		}
	}
	return sourceset_dto.KindUnknown
}

// entryPoint builds the entry point of a classified file.
//
// Takes relPath (string) which is the normalised relative path.
// Takes kind (sourceset_dto.SourceKind) which is the file's kind.
// Takes parsed (errorPage) which describes the error page its name names, if any.
//
// Returns annotator_dto.EntryPoint which describes the entry point.
func (c *Classifier) entryPoint(relPath string, kind sourceset_dto.SourceKind, parsed errorPage) annotator_dto.EntryPoint {
	page := isPageKind(kind)
	return annotator_dto.EntryPoint{
		Path:               path.Join(c.layout.ModuleName, relPath),
		IsPage:             page && !parsed.IsErrorPage,
		IsPublic:           page,
		IsEmail:            kind == sourceset_dto.KindEmail,
		IsPdf:              kind == sourceset_dto.KindPdf,
		IsE2EOnly:          isE2EKind(kind),
		IsErrorPage:        parsed.IsErrorPage,
		ErrorStatusCode:    parsed.StatusCode,
		ErrorStatusCodeMin: parsed.RangeMin,
		ErrorStatusCodeMax: parsed.RangeMax,
		IsCatchAllError:    parsed.IsCatchAll,
		VirtualPageSource:  nil,
	}
}
