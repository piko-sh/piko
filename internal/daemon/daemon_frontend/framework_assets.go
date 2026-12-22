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
	"encoding/json"
	"io"
	"path"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
)

// FrameworkURLMode selects the URLs used in a full page.
type FrameworkURLMode uint8

// DefaultDistPath is the mount compiled into stable module specifiers.
const DefaultDistPath = "/_piko/dist"

const (
	// ContentAddressed selects immutable URLs and an import map for stable specifiers.
	ContentAddressed FrameworkURLMode = iota
	// Stable selects the stable URLs that clients revalidate.
	Stable
)

// FrameworkAsset identifies the uncompressed bytes of one built-in JavaScript bundle.
type FrameworkAsset struct {
	// Path names the uncompressed file inside Piko's embedded frontend.
	Path string
	// ServedURL is the stable path clients can revalidate.
	ServedURL string
	// ImmutableURL contains a prefix of SHA256 and serves only these bytes.
	ImmutableURL string
	// Variant identifies the bundler output: VariantUnminified, VariantMinified,
	// "minified-umd" or "minified-script".
	Variant string
	// SHA256 is the full lowercase hexadecimal digest of the uncompressed JavaScript.
	SHA256 string
	// Integrity is its SHA-384 digest in the browser's Subresource Integrity syntax.
	Integrity string
}

// bundlePath describes the bytes and cache policy behind a framework filename.
type bundlePath struct {
	path      string
	immutable bool
}

// FrameworkAssets owns a single container's bundle selection, module HTML and SRI state.
type FrameworkAssets struct {
	byURL             map[string]FrameworkAsset
	mode              FrameworkURLMode
	dist              string
	paths             map[string]bundlePath
	selected          []FrameworkAsset
	importMap         string
	assetStore        atomic.Pointer[map[string]*EmbeddedAsset]
	assetStoreWriteMu sync.Mutex

	sriEnabled          atomic.Bool
	sriHashes           sync.Map
	cachedModuleHTML    atomic.Pointer[moduleHTMLSnapshot]
	cachedDevWidgetHTML atomic.Pointer[string]

	// generation increments whenever SRI flags, SRI hashes, module HTML, or dev widget
	// HTML change so renderers can validate cached page shell chunks with a single atomic
	// load.
	generation atomic.Uint64
}

// NewFrameworkAssets resolves every built-in specifier before a page or worker uses it.
func NewFrameworkAssets(minified bool, mode FrameworkURLMode) *FrameworkAssets {
	return NewFrameworkAssetsAt(minified, mode, DefaultDistPath)
}

// NewFrameworkAssetsAt sets the mount for immutable framework URLs.
func NewFrameworkAssetsAt(minified bool, mode FrameworkURLMode, dist string) *FrameworkAssets {
	a := &FrameworkAssets{byURL: make(map[string]FrameworkAsset), paths: make(map[string]bundlePath), mode: mode, dist: dist}

	imports := make(map[string]string)
	for _, asset := range FrameworkVariantsAt(dist) {
		a.paths[path.Base(asset.ImmutableURL)] = bundlePath{path: asset.Path, immutable: true}
		if asset.Variant != VariantUnminified && asset.Variant != VariantMinified {
			continue
		}
		if asset.Variant == VariantMinified && !minified {
			continue
		}
		if previous, ok := a.byURL[asset.ServedURL]; ok && previous.Variant == VariantMinified {
			continue
		}
		a.byURL[asset.ServedURL] = asset
		if mode == ContentAddressed {
			imports[asset.ServedURL] = asset.ImmutableURL
		}
	}
	for _, asset := range a.byURL {
		a.selected = append(a.selected, asset)
		a.paths[path.Base(asset.ServedURL)] = bundlePath{path: asset.Path}
	}
	slices.SortFunc(a.selected, func(a, b FrameworkAsset) int { return strings.Compare(a.ServedURL, b.ServedURL) })
	if len(imports) > 0 {
		data, err := json.Marshal(struct {
			Imports map[string]string `json:"imports"`
		}{imports})
		if err != nil {
			panic(err)
		}
		a.importMap = string(data)
	}
	return a
}

// Selected returns an independent snapshot of the active framework modules.
func (assets *FrameworkAssets) Selected() []FrameworkAsset { return slices.Clone(assets.selected) }

// ImportMap returns the serialized import map, or the empty string in stable mode.
func (assets *FrameworkAssets) ImportMap() string {
	if assets == nil {
		return ""
	}
	return assets.importMap
}

// PageURL returns the resource URL for a module specifier in this container.
func (assets *FrameworkAssets) PageURL(stable string) string {
	if assets != nil && assets.importMap != "" {
		if asset, ok := assets.byURL[stable]; ok {
			return asset.ImmutableURL
		}
	}
	return stable
}

// Resolve returns the embedded path and the cache policy for a requested filename.
func (assets *FrameworkAssets) Resolve(filename string) (string, bool) {
	if bundle, ok := assets.paths[filename]; ok {
		return bundle.path, bundle.immutable
	}
	return assets.ServedAssetPath(path.Join("built", filename)), false
}

// FrameworkVariantsAt returns all embedded JS variants with immutable URLs under dist.
// Stable specifiers are fixed by the compiler and are served at DefaultDistPath.
func FrameworkVariantsAt(dist string) []FrameworkAsset {
	assets := FrameworkVariants()
	if dist == "" || dist == DefaultDistPath {
		return assets
	}
	for i := range assets {
		assets[i].ImmutableURL = path.Join(dist, path.Base(assets[i].ImmutableURL))
	}
	return assets
}

// PageIntegrity returns the configured integrity attribute for a framework specifier.
func (assets *FrameworkAssets) PageIntegrity(stable string) string {
	if assets == nil {
		return ""
	}
	if a, ok := assets.byURL[stable]; ok && (assets.importMap != "" || assets.IsSRIEnabled()) {
		return a.Integrity
	}
	return ""
}

// PageCacheKey identifies the framework bytes, URLs and module tags used by a page.
// The router computes this once, after module registration, for persistent HTML caches.
func (assets *FrameworkAssets) PageCacheKey() string {
	hash := sha256.New()
	for _, asset := range assets.selected {
		_, _ = io.WriteString(hash, asset.SHA256)
	}
	_, _ = io.WriteString(hash, assets.importMap)
	moduleHTML := assets.moduleHTML()
	_, _ = io.WriteString(hash, moduleHTML.preload)
	_, _ = io.WriteString(hash, moduleHTML.script)
	_, _ = io.WriteString(hash, moduleHTML.config)
	if assets.IsSRIEnabled() {
		_, _ = io.WriteString(hash, "sri")
	}
	return hex.EncodeToString(hash.Sum(nil))
}

// StableURLs reports whether pages name framework modules by their stable, unversioned
// URLs, whose bytes the server answers directly.
//
// Returns bool which is true for the Stable URL mode.
func (assets *FrameworkAssets) StableURLs() bool {
	return assets != nil && assets.mode == Stable
}

// DistPath returns the URL path the framework bundles are served under.
//
// Returns string which is the configured dist path, or DefaultDistPath when unset.
func (assets *FrameworkAssets) DistPath() string {
	if assets == nil || assets.dist == "" {
		return DefaultDistPath
	}
	return assets.dist
}

// AssetsGeneration returns a counter that changes whenever SRI flags, SRI hashes, module
// HTML or dev widget HTML change, so renderers can validate cached page shell chunks with
// a single atomic load.
//
// Returns uint64 which is the current generation, or zero for a nil store.
func (assets *FrameworkAssets) AssetsGeneration() uint64 {
	if assets == nil {
		return 0
	}
	return assets.generation.Load()
}

// moduleURLAndIntegrity returns the URL and SRI hash a page uses to load a built-in
// module.
//
// Content-addressed pages load the module's immutable URL, which the import map also
// names, with the integrity of those bytes. Otherwise the module loads from the build's
// versioned URL with the SRI hash of the bytes the build sends there.
//
// Takes build (CoreRuntimeBuild) which is the build the server sends.
// Takes module (FrontendModule) which is the module to load.
//
// Returns url (string) which is the URL to load, or empty for an unknown module.
// Returns sriHash (string) which is the integrity hash, or empty when none applies.
func (assets *FrameworkAssets) moduleURLAndIntegrity(build CoreRuntimeBuild, module FrontendModule) (url, sriHash string) {
	stable := module.ImportURL()
	if stable == "" {
		return "", ""
	}
	if assets != nil && assets.importMap != "" {
		if asset, ok := assets.byURL[stable]; ok {
			return asset.ImmutableURL, asset.Integrity
		}
	}
	if assets.StableURLs() {
		return stable, assets.PageIntegrity(stable)
	}
	return module.ServeURL(build), assets.ModuleSRIHash(build, path.Base(module.AssetPath()))
}

// ModuleSRIHash returns the SRI hash of the bytes a build sends for a framework bundle.
//
// Takes build (CoreRuntimeBuild) which is the build the server sends.
// Takes fileName (string) which is the unminified bundle file name.
//
// Returns string which is the integrity hash, or empty when SRI is disabled.
func (assets *FrameworkAssets) ModuleSRIHash(build CoreRuntimeBuild, fileName string) string {
	return assets.GetSRIHash(builtAssetPrefix + build.ServedFileName(fileName))
}

// CoreModuleSRIHash returns the SRI hash of the framework core a build sends.
//
// Takes build (CoreRuntimeBuild) which is the build the server sends.
//
// Returns string which is the integrity hash, or empty when SRI is disabled.
func (assets *FrameworkAssets) CoreModuleSRIHash(build CoreRuntimeBuild) string {
	return assets.ModuleSRIHash(build, coreModuleFile)
}
