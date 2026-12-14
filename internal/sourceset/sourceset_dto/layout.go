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

package sourceset_dto

import (
	"path"
)

// Layout identifies the project's source directories.
//
// Paths are relative to BaseDir. An empty directory disables the corresponding source
// kind.
type Layout struct {
	// BaseDir is the project root.
	BaseDir string

	// ModuleName is the Go module name that prefixes every entry point path.
	ModuleName string

	// Pages is the directory of routable pages and error pages.
	Pages string

	// Partials is the directory of partials.
	Partials string

	// Emails is the directory of email templates.
	Emails string

	// Pdfs is the directory of PDF templates.
	Pdfs string

	// Components is the directory of client components (.pkc).
	Components string

	// Assets is the directory of static assets.
	Assets string

	// I18n is the directory of locale files.
	I18n string

	// Schemas is the directory of Periwinkle schema files.
	Schemas string

	// E2E describes the end-to-end test sources, used only when enabled.
	E2E E2ELayout
}

// E2ELayout describes the end-to-end test source directory.
type E2ELayout struct {
	// Dir is the directory, relative to BaseDir, holding pages/ and partials/ for tests.
	Dir string

	// Enabled includes the end-to-end sources in discovery and watching.
	Enabled bool
}

// E2EPages returns the end-to-end pages directory, or "" when end-to-end sources are
// disabled.
//
// Returns string which is the directory relative to BaseDir.
func (l Layout) E2EPages() string {
	if !l.E2E.Enabled || l.E2E.Dir == "" {
		return ""
	}
	return path.Join(l.E2E.Dir, "pages")
}

// E2EPartials returns the end-to-end partials directory, or "" when end-to-end sources
// are disabled.
//
// Returns string which is the directory relative to BaseDir.
func (l Layout) E2EPartials() string {
	if !l.E2E.Enabled || l.E2E.Dir == "" {
		return ""
	}
	return path.Join(l.E2E.Dir, "partials")
}

// DefaultLayout returns the conventional project source directories with end-to-end
// sources disabled.
//
// Takes baseDir (string) which is the project root.
// Takes moduleName (string) which prefixes entry point paths.
//
// Returns Layout which names the default directories.
func DefaultLayout(baseDir, moduleName string) Layout {
	return Layout{
		BaseDir:    baseDir,
		ModuleName: moduleName,
		Pages:      "pages",
		Partials:   "partials",
		Emails:     "emails",
		Pdfs:       "pdfs",
		Components: "components",
		Assets:     "lib",
		I18n:       "locales",
		Schemas:    "schemas",
		E2E:        E2ELayout{Dir: "e2e", Enabled: false},
	}
}
