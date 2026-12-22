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

//go:build !js

package render_domain

import "piko.sh/piko/internal/daemon/daemon_frontend"

// getModulePreloadHTML returns the HTML preload link tags for the frontend modules.
//
// Takes assets (*daemon_frontend.FrameworkAssets) which holds the cached module HTML.
//
// Returns string which holds the preload link HTML.
func getModulePreloadHTML(assets *daemon_frontend.FrameworkAssets) string {
	return assets.GetModulePreloadHTML()
}

// getModuleConfigHTML returns the HTML configuration script tag for the frontend modules.
//
// Takes assets (*daemon_frontend.FrameworkAssets) which holds the cached module HTML.
//
// Returns string which holds the config script HTML.
func getModuleConfigHTML(assets *daemon_frontend.FrameworkAssets) string {
	return assets.GetModuleConfigHTML()
}

// getModuleScriptHTML returns the HTML script tags that load the frontend modules.
//
// Takes assets (*daemon_frontend.FrameworkAssets) which holds the cached module HTML.
//
// Returns string which holds the module script HTML.
func getModuleScriptHTML(assets *daemon_frontend.FrameworkAssets) string {
	return assets.GetModuleScriptHTML()
}

// getDevWidgetHTML returns the HTML for the development widget overlay.
//
// Takes assets (*daemon_frontend.FrameworkAssets) which holds the dev widget HTML.
//
// Returns string which holds the dev widget HTML.
func getDevWidgetHTML(assets *daemon_frontend.FrameworkAssets) string {
	return assets.GetDevWidgetHTML()
}

// getCoreJSSRIHash returns the SRI hash for the core framework JS module.
//
// Content-addressed pages load the core from its immutable URL, so the integrity is that
// of the selected bytes; otherwise it is the hash of the bytes the build sends at the
// versioned core URL.
//
// Takes assets (*daemon_frontend.FrameworkAssets) which holds the SRI hashes.
// Takes build (daemon_frontend.CoreRuntimeBuild) which is the build the server sends at
// the core module URL.
//
// Returns string which holds the integrity hash of those bytes, or empty if SRI is
// disabled.
func getCoreJSSRIHash(assets *daemon_frontend.FrameworkAssets, build daemon_frontend.CoreRuntimeBuild) string {
	if assets.ImportMap() != "" || assets.StableURLs() {
		if integrity := assets.PageIntegrity(daemon_frontend.CoreServeURL); integrity != "" {
			return integrity
		}
	}
	return assets.CoreModuleSRIHash(build)
}

// getActionsJSSRIHash returns the SRI hash for the actions.gen.js module. This returns a
// hash stored via SetSRIHash when the actions JS artefact is registered by the build
// pipeline.
//
// Takes assets (*daemon_frontend.FrameworkAssets) which holds the SRI hashes.
//
// Returns string which holds the integrity hash, or empty if SRI is disabled or the hash
// has not been computed.
func getActionsJSSRIHash(assets *daemon_frontend.FrameworkAssets) string {
	return assets.GetSRIHash("pk-js/pk/actions.gen.js")
}

// getThemeCSSSRIHash returns the SRI hash for the theme.css stylesheet. This returns a
// hash stored via SetSRIHash when the theme CSS artefact is registered.
//
// Takes assets (*daemon_frontend.FrameworkAssets) which holds the SRI hashes.
//
// Returns string which holds the integrity hash, or empty if SRI is disabled or the hash
// has not been computed.
func getThemeCSSSRIHash(assets *daemon_frontend.FrameworkAssets) string {
	return assets.GetSRIHash("theme.css")
}

// getCoreJSURL returns the URL the page loads the core framework JS module from.
//
// Content-addressed pages load the core's immutable URL, which the import map also maps
// the stable specifier to; otherwise the page loads the build's versioned URL.
//
// Takes assets (*daemon_frontend.FrameworkAssets) which selects the URL scheme.
// Takes build (daemon_frontend.CoreRuntimeBuild) which is the build the server sends.
//
// Returns string which holds the URL the page loads that build from.
func getCoreJSURL(assets *daemon_frontend.FrameworkAssets, build daemon_frontend.CoreRuntimeBuild) string {
	if assets.ImportMap() != "" {
		return assets.PageURL(daemon_frontend.CoreServeURL)
	}
	if assets.StableURLs() {
		return daemon_frontend.CoreServeURL
	}
	return build.CoreModuleURL()
}

// getComponentsJSURL returns the URL of the PKC components JS module.
//
// Takes assets (*daemon_frontend.FrameworkAssets) which selects the URL scheme.
// Takes build (daemon_frontend.CoreRuntimeBuild) which is the build the server sends.
//
// Returns string which holds the URL the unversioned import of compiled components
// resolves to.
func getComponentsJSURL(assets *daemon_frontend.FrameworkAssets, build daemon_frontend.CoreRuntimeBuild) string {
	if assets.ImportMap() != "" {
		return assets.PageURL(daemon_frontend.ModuleComponents.ImportURL())
	}
	if assets.StableURLs() {
		return daemon_frontend.ModuleComponents.ImportURL()
	}
	return build.ComponentsModuleURL()
}

// getImportMap returns the import map JSON content-addressed pages carry, or empty.
//
// Takes assets (*daemon_frontend.FrameworkAssets) which holds the import map.
//
// Returns string which holds the import map JSON.
func getImportMap(assets *daemon_frontend.FrameworkAssets) string { return assets.ImportMap() }

// getRuntimeRecoveryURL returns the URL of the runtime recovery script.
//
// Returns string which holds the fixed URL of the script.
func getRuntimeRecoveryURL() string { return daemon_frontend.RuntimeRecoveryURL }

// getFrontendAssetsGeneration returns a monotonic counter that increments whenever the
// server's frontend shell assets change.
//
// Takes assets (*daemon_frontend.FrameworkAssets) which holds the generation.
//
// Returns uint64 which is the current frontend assets generation.
func getFrontendAssetsGeneration(assets *daemon_frontend.FrameworkAssets) uint64 {
	return assets.AssetsGeneration()
}
