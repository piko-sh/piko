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
	"piko.sh/piko/internal/annotator/annotator_domain"
	"piko.sh/piko/internal/generator/generator_domain"
	"piko.sh/piko/internal/lifecycle/lifecycle_domain"
	"piko.sh/piko/internal/sourceset/sourceset_dto"
)

// newLayout maps the server's configured directories to project source paths.
//
// Takes sc (*ServerConfig) which provides the configured directories.
// Takes moduleName (string) which prefixes entry-point paths, or is empty when the caller
// does not build those paths.
//
// Returns sourceset_dto.Layout which names the project's source directories with defaults
// applied.
func newLayout(sc *ServerConfig, moduleName string) sourceset_dto.Layout {
	layout := sourceset_dto.DefaultLayout(deref(sc.Paths.BaseDir, "."), moduleName)
	layout.Pages = deref(sc.Paths.PagesSourceDir, layout.Pages)
	layout.Partials = deref(sc.Paths.PartialsSourceDir, layout.Partials)
	layout.Emails = deref(sc.Paths.EmailsSourceDir, layout.Emails)
	layout.Pdfs = deref(sc.Paths.PdfsSourceDir, layout.Pdfs)
	layout.Components = deref(sc.Paths.ComponentsSourceDir, layout.Components)
	layout.Assets = deref(sc.Paths.AssetsSourceDir, layout.Assets)
	layout.I18n = deref(sc.Paths.I18nSourceDir, layout.I18n)
	layout.Schemas = deref(sc.Paths.SchemasSourceDir, layout.Schemas)
	layout.E2E.Dir = deref(sc.Paths.E2ESourceDir, layout.E2E.Dir)
	layout.E2E.Enabled = deref(sc.Build.E2EMode, false)
	return layout
}

// NewLifecyclePathsConfig projects the source layout into the lifecycle service's paths
// configuration.
//
// Takes sc (*ServerConfig) which provides the configured directories.
//
// Returns lifecycle_domain.LifecyclePathsConfig which holds the resolved directories.
func NewLifecyclePathsConfig(sc *ServerConfig) lifecycle_domain.LifecyclePathsConfig {
	layout := newLayout(sc, "")
	return lifecycle_domain.LifecyclePathsConfig{
		BaseDir:             layout.BaseDir,
		PagesSourceDir:      layout.Pages,
		PartialsSourceDir:   layout.Partials,
		ComponentsSourceDir: layout.Components,
		EmailsSourceDir:     layout.Emails,
		PdfsSourceDir:       layout.Pdfs,
		AssetsSourceDir:     layout.Assets,
		I18nSourceDir:       layout.I18n,
		SchemasSourceDir:    layout.Schemas,
		E2ESourceDir:        layout.E2E.Dir,
		E2EEnabled:          layout.E2E.Enabled,
	}
}

// NewAnnotatorPathsConfig projects the source layout, plus the serve paths, into the
// annotator's paths configuration.
//
// Takes sc (*ServerConfig) which provides the configured directories and serve paths.
//
// Returns annotator_domain.AnnotatorPathsConfig which holds the resolved paths.
func NewAnnotatorPathsConfig(sc *ServerConfig) annotator_domain.AnnotatorPathsConfig {
	layout := newLayout(sc, "")
	return annotator_domain.AnnotatorPathsConfig{
		PagesSourceDir:    layout.Pages,
		EmailsSourceDir:   layout.Emails,
		PdfsSourceDir:     layout.Pdfs,
		PartialsSourceDir: layout.Partials,
		E2ESourceDir:      layout.E2E.Dir,
		AssetsSourceDir:   layout.Assets,
		PartialServePath:  deref(sc.Paths.PartialServePath, "/_piko/partials"),
		ArtefactServePath: deref(sc.Paths.ArtefactServePath, "/_piko/assets"),
	}
}

// NewGeneratorPathsConfig projects the source layout, plus the base serve path, into the
// generator's paths configuration.
//
// Takes sc (*ServerConfig) which provides the configured directories and serve path.
//
// Returns generator_domain.GeneratorPathsConfig which holds the resolved paths.
func NewGeneratorPathsConfig(sc *ServerConfig) generator_domain.GeneratorPathsConfig {
	layout := newLayout(sc, "")
	return generator_domain.GeneratorPathsConfig{
		BaseDir:        layout.BaseDir,
		PagesSourceDir: layout.Pages,
		E2ESourceDir:   layout.E2E.Dir,
		BaseServePath:  deref(sc.Paths.BaseServePath, "/"),
	}
}
