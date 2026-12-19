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
	"piko.sh/piko/internal/sourceset/sourceset_dto"
)

// LifecyclePathsConfig holds the resolved paths used by the lifecycle service.
type LifecyclePathsConfig struct {
	// BaseDir is the root directory of the website project.
	BaseDir string

	// PagesSourceDir is the directory for page definition files.
	PagesSourceDir string

	// PartialsSourceDir is the directory for partial definition files.
	PartialsSourceDir string

	// ComponentsSourceDir is the directory for component files.
	ComponentsSourceDir string

	// EmailsSourceDir is the directory for email template files.
	EmailsSourceDir string

	// PdfsSourceDir is the directory for PDF template files.
	PdfsSourceDir string

	// E2ESourceDir is the directory holding end-to-end test pages and partials.
	E2ESourceDir string

	// AssetsSourceDir is the directory for asset files.
	AssetsSourceDir string

	// I18nSourceDir is the directory for locale and translation files.
	I18nSourceDir string

	// SchemasSourceDir is the directory for Periwinkle schema files.
	SchemasSourceDir string

	// E2EEnabled includes the end-to-end sources in classification and watching.
	E2EEnabled bool
}

// Layout projects the paths into the source layout the classifier reads.
//
// Takes moduleName (string) which prefixes entry point paths.
//
// Returns sourceset_dto.Layout which names the same directories.
func (p LifecyclePathsConfig) Layout(moduleName string) sourceset_dto.Layout {
	return sourceset_dto.Layout{
		BaseDir:    p.BaseDir,
		ModuleName: moduleName,
		Pages:      p.PagesSourceDir,
		Partials:   p.PartialsSourceDir,
		Emails:     p.EmailsSourceDir,
		Pdfs:       p.PdfsSourceDir,
		Components: p.ComponentsSourceDir,
		Assets:     p.AssetsSourceDir,
		I18n:       p.I18nSourceDir,
		Schemas:    p.SchemasSourceDir,
		E2E:        sourceset_dto.E2ELayout{Dir: p.E2ESourceDir, Enabled: p.E2EEnabled},
	}
}
