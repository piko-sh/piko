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
	"cmp"
	"context"
	"strings"

	"piko.sh/piko/internal/assetpath"
	"piko.sh/piko/internal/config"
	"piko.sh/piko/internal/logger/logger_domain"
)

// applyCanonicalBaseURL fills the website canonical base URL from the SEO sitemap
// hostname when it is not already set, so page-head canonical and hreflang URLs share the
// sitemap origin rather than depending on the live request host (which can be baked stale
// into cached pages).
//
// Takes container (*Container) which provides the website and SEO configuration.
func applyCanonicalBaseURL(container *Container) {
	if container.websiteConfig.CanonicalBaseURL != "" {
		return
	}
	if container.seoConfigOverride != nil && container.seoConfigOverride.Sitemap.Hostname != "" {
		container.websiteConfig.CanonicalBaseURL = container.seoConfigOverride.Sitemap.Hostname
	}
}

// resolveFaviconSources resolves any Src fields on favicon definitions in the website
// config using the resolver for @/ alias expansion, doing nothing if no favicons have Src
// set.
//
// Takes container (*Container) which provides access to the website configuration and the
// resolver needed for alias expansion.
func resolveFaviconSources(container *Container) {
	favicons := container.websiteConfig.Favicons
	if len(favicons) == 0 {
		return
	}

	hasSrc := false
	for i := range favicons {
		if favicons[i].Src != "" {
			hasSrc = true
			break
		}
	}
	if !hasSrc {
		return
	}

	moduleName, ok := runtimeModuleName(container)
	if !ok {
		return
	}
	resolveFaviconSrcPaths(container.GetAppContext(), favicons, moduleName)
}

// runtimeModuleName returns the Go module name used for runtime "@/" alias resolution.
//
// An explicit WithModuleName wins. A container serving from the embedded runtime then
// uses the module name its build recorded, so the result does not depend on any go.mod
// above the working directory. Otherwise the resolver's detected module name is used.
//
// Takes container (*Container) which provides the overrides and the resolver.
//
// Returns string which is the module name, possibly empty.
// Returns bool which is false when the resolver was needed but could not be initialised.
func runtimeModuleName(container *Container) (string, bool) {
	if name := cmp.Or(container.moduleNameOverride, embeddedModuleNameFor(container)); name != "" {
		return name, true
	}

	resolver, err := container.GetResolver()
	if err != nil {
		ctx, l := logger_domain.From(container.GetAppContext(), log)
		l.Warn(ctx, "Could not initialise resolver for favicon Src resolution; Src fields will not be resolved.",
			logger_domain.Error(err))
		return "", false
	}
	return resolver.GetModuleName(), true
}

// embeddedModuleNameFor returns the embedded build's module name when the container is
// serving from the embedded runtime.
//
// Takes container (*Container) which holds the embedded state.
//
// Returns string which is the embedded module name, or "" outside embedded mode.
func embeddedModuleNameFor(container *Container) string {
	if !container.IsEmbeddedMode() {
		return ""
	}
	return container.embeddedModuleName
}

// resolveFaviconSrcPaths resolves Src fields on favicon definitions into Href values
// using the asset pipeline path format, including @/ module alias expansion, and clears
// each Src field after resolution to prevent double-resolution.
//
// Takes favicons ([]config.FaviconDefinition) which contains the favicon definitions to
// process (modified in place via the slice).
// Takes moduleName (string) which is the Go module name for @/ alias resolution.
func resolveFaviconSrcPaths(ctx context.Context, favicons []config.FaviconDefinition, moduleName string) {
	_, l := logger_domain.From(ctx, log)

	for i := range favicons {
		fav := &favicons[i]
		if fav.Src == "" {
			continue
		}

		if strings.HasPrefix(fav.Src, assetpath.ModuleAliasPrefix) && moduleName == "" {
			l.Warn(ctx, "Favicon Src uses @/ alias but module name is empty; path will not resolve correctly.",
				logger_domain.String("src", fav.Src))
		}

		fav.Href = assetpath.Transform(fav.Src, moduleName, assetpath.DefaultServePath)
		fav.Src = ""
	}
}
