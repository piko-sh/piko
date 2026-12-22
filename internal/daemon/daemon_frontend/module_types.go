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

package daemon_frontend

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"html"
	"maps"
	"path"
	"slices"
	"strings"

	"piko.sh/json"
)

// FrontendModule represents a built-in Piko frontend module that implements fmt.Stringer.
// These are optional JavaScript bundles that add extra features such as analytics,
// modals, or toasts to the core framework.
type FrontendModule uint8

const (
	// ModuleAnalytics is a frontend module that adds Google Analytics (GA4) support.
	ModuleAnalytics FrontendModule = iota + 1

	// ModuleModals provides helper functions for modal dialogues. Exports: showModal,
	// closeModal, updateModal, and reloadPartial.
	ModuleModals

	// ModuleToasts provides toast notification helpers. Exports: showToast(message, variant,
	// duration).
	ModuleToasts

	// ModuleDev provides dev tools including auto-refresh on rebuild via SSE. Only loaded in
	// dev and dev-i modes.
	ModuleDev

	// ModuleComponents provides the PKC component runtime (PPElement, VDOM, reactivity).
	// Unlike other modules, this is not injected site-wide; it is loaded on demand when a
	// page contains PKC components.
	//
	// Compiled components import its unversioned URL, which re-exports the build's versioned
	// URL. The browser knows an ES module by its URL, so both resolve to one copy with one
	// component registry and state.
	ModuleComponents
)

const (
	// etagHashBytes is the number of leading SHA-256 bytes used to build an ETag.
	etagHashBytes = 8
)

// moduleHTMLSnapshot holds an immutable snapshot of pre-built module HTML fragments.
type moduleHTMLSnapshot struct {
	// preload holds the pre-built HTML for module preload link elements.
	preload string

	// script holds the pre-built HTML for module script elements.
	script string

	// config holds the pre-built HTML for module configuration script elements.
	config string
}

// AnalyticsConfig holds settings for the analytics module. It supports Google Analytics
// (GA4) direct integration and/or Google Tag Manager (GTM) container loading.
type AnalyticsConfig struct {
	// GTMContainerID is a Google Tag Manager container ID (e.g., "GTM-XXXXXXX"). When set,
	// the GTM container script is loaded and SPA navigation events are pushed to the
	// dataLayer for GTM triggers to consume.
	GTMContainerID string `json:"gtmContainerId,omitempty"`

	// TrackingIDs holds GA4 measurement IDs (e.g., "G-XXXXXXXXXX"). Multiple IDs allow
	// sending data to more than one property.
	TrackingIDs []string `json:"trackingIds"`

	// DebugMode enables detailed console logging for debugging.
	DebugMode bool `json:"debugMode,omitempty"`

	// AnonymiseIP hides user IP addresses before sending data to Google Analytics.
	AnonymiseIP bool `json:"anonymiseIp,omitempty"`

	// DisablePageView stops automatic page view tracking when users move between pages. Set
	// to true to track page views yourself.
	DisablePageView bool `json:"disablePageView,omitempty"`
}

// ModalsConfig provides settings for the Modals module. All fields default to false, and
// the frontend applies its own defaults when fields are not set, so only set fields you
// want to change.
type ModalsConfig struct {
	// DisableCloseOnEscape stops modals from closing when the Escape key is pressed. When
	// false (the default), pressing Escape closes the modal.
	DisableCloseOnEscape bool `json:"disableCloseOnEscape,omitempty"`

	// DisableCloseOnBackdrop stops modals from closing when clicking the backdrop. When
	// false (the default), clicking the backdrop closes the modal.
	DisableCloseOnBackdrop bool `json:"disableCloseOnBackdrop,omitempty"`
}

// ToastsConfig provides settings for the Toasts module.
type ToastsConfig struct {
	// Position sets where toasts appear on the screen. Valid values are "top-right",
	// "top-left", "bottom-right", "bottom-left", "top-centre", and "bottom-centre".
	Position string `json:"position,omitempty"`

	// DefaultDuration is the display time in milliseconds; default is 5000.
	DefaultDuration int `json:"defaultDuration,omitempty"`

	// MaxVisible sets the maximum number of toasts shown at once; default is 5.
	MaxVisible int `json:"maxVisible,omitempty"`
}

// ModuleEntry holds a built-in frontend module with its optional settings.
type ModuleEntry struct {
	// Config is the strongly-typed config (AnalyticsConfig, ModalsConfig, etc.) or nil.
	Config any

	// Module is the built-in frontend module type.
	Module FrontendModule
}

// String returns the module name for logging and display.
//
// Returns string which is the name of the module in a readable form.
func (m FrontendModule) String() string {
	switch m {
	case ModuleAnalytics:
		return "analytics"
	case ModuleModals:
		return "modals"
	case ModuleToasts:
		return "toasts"
	case ModuleDev:
		return "dev"
	case ModuleComponents:
		return "components"
	default:
		return "unknown"
	}
}

// AssetPath returns the path to the module's unminified JS file in the embedded asset
// store.
//
// The module is served at the URL named after this file. The build decides whether the
// URL answers with these bytes or with the minified file.
//
// Returns string which is the asset path, or an empty string for unknown modules.
func (m FrontendModule) AssetPath() string {
	switch m {
	case ModuleAnalytics:
		return builtAssetPrefix + analyticsModuleFile
	case ModuleModals:
		return builtAssetPrefix + modalsModuleFile
	case ModuleToasts:
		return builtAssetPrefix + toastsModuleFile
	case ModuleDev:
		return builtAssetPrefix + devModuleFile
	case ModuleComponents:
		return builtAssetPrefix + componentsModuleFile
	default:
		return ""
	}
}

// ServeURL returns the URL at which a build of this module is served to browsers. This is
// used for generating <script> and <link rel="modulepreload"> tags.
//
// The URL carries the build's runtime version, so it can be cached for good and two
// builds never share it.
//
// Takes build (CoreRuntimeBuild) which is the build the server sends.
//
// Content-addressed pages use the same import map target for this specifier and
// for the corresponding preload and module tags.
//
// Returns string which is the URL path, or empty if the module is unknown.
func (m FrontendModule) ServeURL(build CoreRuntimeBuild) string {
	assetPath := m.AssetPath()
	if assetPath == "" {
		return ""
	}
	return build.ModuleURL(path.Base(assetPath))
}

// ImportURL returns the unversioned URL of this module, for code that does not know the
// build the server sends.
//
// The server answers it with a module that re-exports the build's versioned URL, so it
// loads the same single copy as ServeURL.
//
// Returns string which is the URL path, or empty if the module is unknown.
func (m FrontendModule) ImportURL() string {
	assetPath := m.AssetPath()
	if assetPath == "" {
		return ""
	}
	return runtimeDistPath + path.Base(assetPath)
}

// CustomFrontendModule represents a user-provided frontend JavaScript module. The content
// is provided at compile time via go:embed and registered at startup.
type CustomFrontendModule struct {
	// Config holds optional settings passed to the module; nil means no config.
	Config map[string]any

	// Name is the module identifier used in URL paths and asset file names.
	Name string

	// ETag is the computed value used for HTTP caching.
	ETag string

	// Content holds the JavaScript file content as raw bytes.
	Content []byte
}

// NewCustomFrontendModule creates a new custom module with computed ETag.
//
// Takes name (string) which identifies the module.
// Takes content ([]byte) which provides the module content.
// Takes config (map[string]any) which specifies module configuration options.
//
// Returns *CustomFrontendModule which is the initialised module ready for use.
func NewCustomFrontendModule(name string, content []byte, config map[string]any) *CustomFrontendModule {
	return &CustomFrontendModule{
		Name:    name,
		Content: content,
		ETag:    computeETag(content),
		Config:  config,
	}
}

// ServeURL returns the URL at which this custom module is served to browsers.
//
// Returns string which is the fully qualified path to the minified JavaScript file for
// this module.
func (m *CustomFrontendModule) ServeURL() string {
	return fmt.Sprintf("/_piko/dist/ppframework.%s.min.js", m.Name)
}

// AssetPath returns the path used for storing in the asset store.
//
// Returns string which is the full path to the minified JavaScript asset.
func (m *CustomFrontendModule) AssetPath() string {
	return fmt.Sprintf("built/ppframework.%s.min.js", m.Name)
}

// SetModuleHTML sets the cached module HTML for site-wide injection. Call this once
// during startup after all modules are registered.
//
// Takes preloadHTML (string) which contains the preload link elements.
// Takes scriptHTML (string) which contains the script elements.
// Takes configHTML (string) which contains the configuration elements.
func (assets *FrameworkAssets) SetModuleHTML(preloadHTML, scriptHTML, configHTML string) {
	assets.cachedModuleHTML.Store(&moduleHTMLSnapshot{
		preload: preloadHTML,
		script:  scriptHTML,
		config:  configHTML,
	})
	assets.generation.Add(1)
}

// moduleHTML returns the current module HTML snapshot, or an empty one before
// SetModuleHTML.
//
// Returns moduleHTMLSnapshot which holds the cached fragments.
func (assets *FrameworkAssets) moduleHTML() moduleHTMLSnapshot {
	if assets == nil {
		return moduleHTMLSnapshot{}
	}
	if snapshot := assets.cachedModuleHTML.Load(); snapshot != nil {
		return *snapshot
	}
	return moduleHTMLSnapshot{}
}

// ModuleTags returns the cached framework tags, applying the nonce only to tags generated
// by GenerateModuleHTML. Configuration data is preserved byte for byte.
func (assets *FrameworkAssets) ModuleTags(nonce string) (preload, script, config string) {
	snapshot := assets.moduleHTML()
	preload, script, config = snapshot.preload, snapshot.script, snapshot.config
	if nonce != "" {
		attr := ` nonce="` + html.EscapeString(nonce) + `" `
		preload = strings.ReplaceAll(preload, "<link ", "<link"+attr)
		script = strings.ReplaceAll(script, "<script ", "<script"+attr)
		config = strings.Replace(config, "<script ", "<script"+attr, 1)
	}
	return
}

// GetModulePreloadHTML returns the cached preload HTML for frontend modules.
//
// Returns string which contains the HTML link elements for module preloading.
func (assets *FrameworkAssets) GetModulePreloadHTML() string {
	return assets.moduleHTML().preload
}

// GetModuleScriptHTML returns the cached script HTML for frontend modules.
//
// Returns string which contains the pre-built HTML script tags.
func (assets *FrameworkAssets) GetModuleScriptHTML() string {
	return assets.moduleHTML().script
}

// GetModuleConfigHTML returns the cached HTML script for frontend module settings.
//
// Returns string which contains the pre-rendered HTML script configuration.
func (assets *FrameworkAssets) GetModuleConfigHTML() string {
	return assets.moduleHTML().config
}

// SetDevWidgetHTML sets the HTML element for the dev tools overlay widget. Call once at
// startup in dev mode.
//
// Takes html (string) which contains the HTML element for the dev widget.
func (assets *FrameworkAssets) SetDevWidgetHTML(html string) {
	assets.cachedDevWidgetHTML.Store(new(html))
	assets.generation.Add(1)
}

// GetDevWidgetHTML returns the cached dev widget HTML element. Empty in production mode.
//
// Returns string which holds the dev widget HTML, or empty in production.
func (assets *FrameworkAssets) GetDevWidgetHTML() string {
	if assets == nil {
		return ""
	}
	if html := assets.cachedDevWidgetHTML.Load(); html != nil {
		return *html
	}
	return ""
}

// GenerateModuleHTML creates the HTML needed to load frontend modules.
//
// Each built-in module is loaded from the URL of the build the server sends, with the SRI
// hash of the bytes served there.
//
// Takes build (CoreRuntimeBuild) which is the build the server sends.
// Takes moduleEntries ([]ModuleEntry) which contains the built-in modules to include.
// Takes customModules (map[string]*CustomFrontendModule) which provides custom modules to
// include alongside the built-in ones.
//
// Returns preloadHTML (string) which contains link tags for module preloading.
// Returns scriptHTML (string) which contains script tags for module loading.
// Returns configHTML (string) which contains a JSON script tag with module settings, or
// an empty string if no modules have settings.
func (assets *FrameworkAssets) GenerateModuleHTML(
	build CoreRuntimeBuild,
	moduleEntries []ModuleEntry,
	customModules map[string]*CustomFrontendModule,
) (preloadHTML, scriptHTML, configHTML string) {
	var preloadBuffer, scriptBuffer strings.Builder

	allConfigs := make(map[string]any)

	for _, entry := range moduleEntries {
		url, sriHash := assets.moduleURLAndIntegrity(build, entry.Module)
		if url == "" {
			continue
		}
		writeModulePreloadTag(&preloadBuffer, url, sriHash)
		writeModuleScriptTag(&scriptBuffer, url, sriHash)

		if entry.Config != nil {
			allConfigs[entry.Module.String()] = entry.Config
		}
	}

	for _, name := range slices.Sorted(maps.Keys(customModules)) {
		module := customModules[name]
		url := module.ServeURL()
		sriHash := assets.GetSRIHash(module.AssetPath())
		writeModulePreloadTag(&preloadBuffer, url, sriHash)
		writeModuleScriptTag(&scriptBuffer, url, sriHash)

		if module.Config != nil {
			allConfigs[module.Name] = module.Config
		}
	}

	if len(allConfigs) > 0 {
		configJSON, err := json.Marshal(allConfigs)
		if err == nil {
			configHTML = fmt.Sprintf(`<script id="pk-module-config" type="application/json">%s</script>`, string(configJSON))
		}
	}

	return preloadBuffer.String(), scriptBuffer.String(), configHTML
}

// writeModulePreloadTag writes a modulepreload link tag, with optional SRI integrity and
// crossorigin attributes.
//
// Takes buffer (*strings.Builder) which receives the generated HTML.
// Takes url (string) which is the module URL for the href attribute.
// Takes sriHash (string) which is the SRI hash for the integrity attribute, or empty to
// omit integrity.
func writeModulePreloadTag(buffer *strings.Builder, url, sriHash string) {
	url, sriHash = html.EscapeString(url), html.EscapeString(sriHash)
	if sriHash != "" {
		_, _ = fmt.Fprintf(buffer, "<link rel=\"modulepreload\" href=%q integrity=%q crossorigin=\"anonymous\">", url, sriHash)
	} else {
		_, _ = fmt.Fprintf(buffer, "<link rel=\"modulepreload\" href=%q>", url)
	}
}

// writeModuleScriptTag writes a module script tag, with optional SRI integrity and
// crossorigin attributes.
//
// Takes buffer (*strings.Builder) which receives the generated HTML.
// Takes url (string) which is the module URL for the src attribute.
// Takes sriHash (string) which is the SRI hash for the integrity attribute, or empty to
// omit integrity.
func writeModuleScriptTag(buffer *strings.Builder, url, sriHash string) {
	url, sriHash = html.EscapeString(url), html.EscapeString(sriHash)
	if sriHash != "" {
		_, _ = fmt.Fprintf(buffer, "<script type=\"module\" src=%q integrity=%q crossorigin=\"anonymous\"></script>", url, sriHash)
	} else {
		_, _ = fmt.Fprintf(buffer, "<script type=\"module\" src=%q></script>", url)
	}
}

// computeETag creates an ETag from the given content using SHA256.
//
// Takes content ([]byte) which is the data to hash.
//
// Returns string which is the quoted hash prefix in hexadecimal format.
func computeETag(content []byte) string {
	hash := sha256.Sum256(content)
	return fmt.Sprintf("%q", hex.EncodeToString(hash[:etagHashBytes]))
}
