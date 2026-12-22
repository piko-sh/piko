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

package daemon_frontend_test

import (
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/piko/internal/compiler/compiler_domain"
	"piko.sh/piko/internal/daemon/daemon_frontend"
	"piko.sh/piko/internal/generator/generator_domain"
)

var (
	// frameworkURLPattern matches a framework bundle URL, in any of its build spellings
	// (such as ".es.js" or ".min.es.js"), and captures the bundle's name.
	frameworkURLPattern = regexp.MustCompile(`/_piko/dist/ppframework\.([a-z]+)(?:\.(?:safe|min|es|umd))*\.js`)

	// builtInModules lists every built-in frontend module.
	builtInModules = []daemon_frontend.FrontendModule{
		daemon_frontend.ModuleAnalytics,
		daemon_frontend.ModuleModals,
		daemon_frontend.ModuleToasts,
		daemon_frontend.ModuleDev,
		daemon_frontend.ModuleComponents,
	}
)

// emittedURLs records, per bundle name, every framework URL seen and where it came from.
type emittedURLs map[string]map[string][]string

// add records every framework URL in text as emitted by source.
func (e emittedURLs) add(source, text string) {
	for _, match := range frameworkURLPattern.FindAllStringSubmatch(text, -1) {
		url, bundle := match[0], match[1]
		if e[bundle] == nil {
			e[bundle] = make(map[string][]string)
		}
		e[bundle][url] = append(e[bundle][url], source)
	}
}

// sources returns every source that emitted a URL for bundle.
func (e emittedURLs) sources(bundle string) []string {
	var all []string
	for _, from := range e[bundle] {
		all = append(all, from...)
	}
	return all
}

// TestFrameworkBundleURLs_AreOneStringPerBundle asserts that every URL piko emits for a
// framework bundle is the same string. A browser keys ES modules by URL, so two spellings
// of one bundle (".min.es.js" in the module tags, ".es.js" in a compiled component's
// import) load it twice, as two module instances with separate state.
func TestFrameworkBundleURLs_AreOneStringPerBundle(t *testing.T) {
	t.Parallel()

	emitted := emittedURLs{}

	for _, module := range builtInModules {
		emitted.add("ServeURL("+module.String()+")", module.ImportURL())
	}

	entries := make([]daemon_frontend.ModuleEntry, 0, len(builtInModules))
	for _, module := range builtInModules {
		entries = append(entries, daemon_frontend.ModuleEntry{Module: module})
	}
	// With stable framework URLs, as an in-process host uses them, the module tags name each
	// bundle by the same URL a compiled component imports.
	stable := daemon_frontend.NewFrameworkAssets(false, daemon_frontend.Stable)
	preloadHTML, scriptHTML, _ := stable.GenerateModuleHTML(daemon_frontend.CoreRuntimeBuildDevelopment, entries, nil)
	emitted.add("module preload HTML", preloadHTML)
	emitted.add("module script HTML", scriptHTML)

	artefact, err := compiler_domain.NewSFCCompiler("", nil).CompileSFC(t.Context(), "url-probe.pkc",
		[]byte(`<script></script><template name="url-probe"><div>probe</div></template>`))
	require.NoError(t, err, "compiling a probe component")
	for path, content := range artefact.Files {
		emitted.add("compiled component "+path, content)
	}

	emitted.add("CoreServeURL", daemon_frontend.CoreServeURL)
	emitted.add("generator PKComponentsURL", generator_domain.PKComponentsURL())

	require.Subset(t, sourceKinds(emitted.sources("components")), []string{"ServeURL", "module", "compiled", "generator"},
		"the components bundle must be seen in the module tags and a compiled component's import, or this test proves nothing")
	require.Subset(t, sourceKinds(emitted.sources("core")), []string{"CoreServeURL", "compiled"},
		"the core bundle must be seen in a compiled component's import, or this test proves nothing")

	for bundle, urls := range emitted {
		assert.Lenf(t, urls, 1, "bundle %q is emitted under more than one URL: %v", bundle, urls)
		for url := range urls {
			assert.Equalf(t, "/_piko/dist/ppframework."+bundle+".es.js", url, "bundle %q emitted by %v", bundle, urls[url])
		}
	}
}

// sourceKinds returns the first word of each source, deduplicated and sorted.
func sourceKinds(sources []string) []string {
	kinds := make([]string, 0, len(sources))
	for _, source := range sources {
		kind, _, _ := strings.Cut(source, " ")
		kind, _, _ = strings.Cut(kind, "(")
		kinds = append(kinds, kind)
	}
	slices.Sort(kinds)
	return slices.Compact(kinds)
}
