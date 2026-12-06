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
	"os"
	"path/filepath"

	"piko.sh/piko/internal/logger/logger_domain"
)

// lifecycleRole selects the services available during startup and rebuilds.
type lifecycleRole uint8

const (
	// roleProductionServe serves a prebuilt manifest. It constructs no coordinator,
	// annotator or type inspector, and ignores sources beside the binary.
	roleProductionServe lifecycleRole = iota

	// roleCompiledDev watches sources and rebuilds through the coordinator, with the
	// compiled generator providing the runtime.
	roleCompiledDev

	// roleInterpretedDev watches sources and rebuilds through the coordinator, with the
	// interpreter providing the runtime.
	roleInterpretedDev
)

// buildsFromSources reports whether the role annotates project sources at runtime.
//
// Returns bool which is true for the dev roles.
func (r lifecycleRole) buildsFromSources() bool {
	return r != roleProductionServe
}

// logIgnoredSourcesInServe logs once, at info level, that production serve ignores the
// project sources present beside the binary.
func (c *Container) logIgnoredSourcesInServe() {
	paths := NewLifecyclePathsConfig(&c.serverConfig)
	pagesDir := paths.PagesSourceDir
	if !filepath.IsAbs(pagesDir) {
		pagesDir = filepath.Join(paths.BaseDir, pagesDir)
	}
	info, err := os.Stat(pagesDir)
	if err != nil || !info.IsDir() {
		return
	}
	ctx, l := logger_domain.From(c.GetAppContext(), log)
	l.Info(ctx, "Project sources are present but production serve uses the built manifest and ignores them",
		logger_domain.String("pages_dir", pagesDir))
}
