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

import "context"

// defaultAssets is the process-default framework asset store. A server keeps its own
// store; code and tests that use the package-level functions below, or hand a nil store
// to a component, share this one.
var defaultAssets = &FrameworkAssets{}

// Default returns the process-default framework asset store.
//
// Returns *FrameworkAssets which is shared by every caller of the package-level
// functions.
func Default() *FrameworkAssets { return defaultAssets }

// OrDefault returns assets, or the process-default store when assets is nil.
//
// Takes assets (*FrameworkAssets) which is a server's store, or nil.
//
// Returns *FrameworkAssets which is never nil.
func OrDefault(assets *FrameworkAssets) *FrameworkAssets {
	if assets == nil {
		return defaultAssets
	}
	return assets
}

// SetSRIEnabled sets SRI on the process-default store.
func SetSRIEnabled(enabled bool) { defaultAssets.SetSRIEnabled(enabled) }

// IsSRIEnabled reports SRI on the process-default store.
func IsSRIEnabled() bool { return defaultAssets.IsSRIEnabled() }

// SetSRIHash records a hash on the process-default store.
func SetSRIHash(assetPath, hash string) { defaultAssets.SetSRIHash(assetPath, hash) }

// GetSRIHash reads a hash from the process-default store.
func GetSRIHash(assetPath string) string { return defaultAssets.GetSRIHash(assetPath) }

// FilterSRIHash filters a hash through the process-default store's SRI setting.
func FilterSRIHash(hash string) string { return defaultAssets.FilterSRIHash(hash) }

// ResetSRIState clears SRI on the process-default store.
func ResetSRIState() { defaultAssets.ResetSRIState() }

// AssetsGeneration returns the process-default store's generation.
func AssetsGeneration() uint64 { return defaultAssets.AssetsGeneration() }

// SetModuleHTML caches module HTML on the process-default store.
func SetModuleHTML(preload, script, config string) {
	defaultAssets.SetModuleHTML(preload, script, config)
}

// GetModulePreloadHTML returns the process-default store's preload HTML.
func GetModulePreloadHTML() string { return defaultAssets.GetModulePreloadHTML() }

// GetModuleScriptHTML returns the process-default store's script HTML.
func GetModuleScriptHTML() string { return defaultAssets.GetModuleScriptHTML() }

// GetModuleConfigHTML returns the process-default store's config HTML.
func GetModuleConfigHTML() string { return defaultAssets.GetModuleConfigHTML() }

// SetDevWidgetHTML sets the dev widget HTML on the process-default store.
func SetDevWidgetHTML(html string) { defaultAssets.SetDevWidgetHTML(html) }

// GetDevWidgetHTML returns the process-default store's dev widget HTML.
func GetDevWidgetHTML() string { return defaultAssets.GetDevWidgetHTML() }

// InitAssetStore loads the embedded bundles into the process-default store.
func InitAssetStore(ctx context.Context) error { return defaultAssets.InitAssetStore(ctx) }

// GetAsset reads an asset from the process-default store.
func GetAsset(ctx context.Context, assetPath string) (*EmbeddedAsset, bool) {
	return defaultAssets.GetAsset(ctx, assetPath)
}

// DetermineBestAssetPath picks an encoded asset path in the process-default store.
func DetermineBestAssetPath(ctx context.Context, basePath, acceptEncoding string) string {
	return defaultAssets.DetermineBestAssetPath(ctx, basePath, acceptEncoding)
}

// RegisterCustomModule adds a custom module to the process-default store.
func RegisterCustomModule(ctx context.Context, name string, content []byte, etag string) error {
	return defaultAssets.RegisterCustomModule(ctx, name, content, etag)
}

// GenerateModuleHTML builds module HTML with the process-default store.
func GenerateModuleHTML(build CoreRuntimeBuild, entries []ModuleEntry, custom map[string]*CustomFrontendModule) (preload, script, config string) {
	return defaultAssets.GenerateModuleHTML(build, entries, custom)
}
