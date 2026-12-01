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

package assetprofile_domain

import (
	"path/filepath"
	"strings"

	"piko.sh/piko/internal/capabilities/capabilities_dto"
	"piko.sh/piko/internal/registry/registry_dto"
)

// buildComponentProfiles creates profiles for .pkc component files.
//
// Takes profile (profileContext) which provides the artefact ID and file extension.
//
// Returns []registry_dto.NamedProfile which contains a profile for the compiled
// JavaScript and the minify/compress chain profiles.
func buildComponentProfiles(profile profileContext) []registry_dto.NamedProfile {
	base := filepath.Base(profile.artefactID)
	componentName := base[:len(base)-len(profile.extension)]

	profiles := make([]registry_dto.NamedProfile, 0, profileSliceCapacity)
	profiles = append(profiles, MakeProfile(profileCompiledJS, registry_dto.PriorityNeed, capabilities_dto.CapabilityCompileComponent.String(), profileSource,
		map[string]string{
			tagKeyType:             "component-js",
			"role":                 "entrypoint",
			tagKeyStorageBackendID: blobStoreID,
			tagKeyMIMEType:         mimeTypeJS,
			"tagName":              componentName,
			tagKeyFileExtension:    fileExtensionJS,
		},
		map[string]string{"tagName": componentName, "sourcePath": profile.artefactID},
	))

	return append(profiles, buildMinifyCompressChain(
		capabilities_dto.CapabilityMinifyJS.String(),
		profileCompiledJS,
		minifiedTypeJS,
		mimeTypeJS,
		extensionMinJS,
	)...)
}

// buildStaticAssetProfiles creates profiles for static assets that only need compression.
//
// Takes profile (profileContext) which provides the file extension and other context for
// building the profile.
//
// Returns []registry_dto.NamedProfile which contains the compression profiles for the
// static asset.
func buildStaticAssetProfiles(profile profileContext) []registry_dto.NamedProfile {
	return buildCompressChain(profileSource, "asset", getMimeTypeForExtension(profile.extension), profile.extension)
}

// buildSVGProfiles creates profiles for SVG files.
//
// Returns []registry_dto.NamedProfile which holds the minify and compress chain settings
// for SVG files.
func buildSVGProfiles(_ profileContext) []registry_dto.NamedProfile {
	return buildMinifyCompressChain(
		capabilities_dto.CapabilityMinifySVG.String(),
		profileSource,
		"minified-svg",
		mimeTypeSVG,
		".min.svg",
	)
}

// buildCSSProfiles creates profiles for CSS files.
//
// Returns []registry_dto.NamedProfile which contains the minify and compress chain for
// CSS processing.
func buildCSSProfiles(_ profileContext) []registry_dto.NamedProfile {
	return buildMinifyCompressChain(
		capabilities_dto.CapabilityMinifyCSS.String(),
		profileSource,
		"minified-css",
		mimeTypeCSS,
		".min.css",
	)
}

// isPreMinified reports whether a file name indicates the asset has already been
// minified, such as "foo.min.js" or "bar.min.es.js".
//
// Takes name (string) which is the artefact ID or file path to check.
//
// Returns bool which is true if the file name contains a ".min" segment before the final
// ".js" extension.
func isPreMinified(name string) bool {
	withoutJS, isJS := strings.CutSuffix(filepath.Base(name), fileExtensionJS)
	if !isJS {
		return false
	}
	return strings.HasSuffix(withoutJS, ".min") ||
		strings.Contains(withoutJS, ".min.")
}

// buildJSProfiles creates processing profiles for JavaScript files.
//
// Takes profile (profileContext) which provides the artefact context for profile
// creation.
//
// Returns []registry_dto.NamedProfile which contains the minify and compress chain
// profiles for JavaScript processing.
func buildJSProfiles(profile profileContext) []registry_dto.NamedProfile {
	if isPreMinified(profile.artefactID) {
		return buildCompressChain(profileSource, minifiedTypeJS, mimeTypeJS, extensionMinJS)
	}

	if strings.HasPrefix(profile.artefactID, "pk-js/") {
		profiles := make([]registry_dto.NamedProfile, 0, profileSliceCapacity)
		profiles = append(profiles, MakeProfile("readable", registry_dto.PriorityWant,
			capabilities_dto.CapabilityCopyJS.String(), profileSource,
			map[string]string{
				tagKeyType:             "readable-pk-js",
				tagKeyStorageBackendID: blobStoreID,
				tagKeyMIMEType:         mimeTypeJS,
				tagKeyFileExtension:    fileExtensionJS,
			},
			nil,
		))

		return append(profiles, buildMinifyCompressChainWithPriority(
			capabilities_dto.CapabilityMinifyJS.String(),
			profileSource,
			"minified-pk-js",
			mimeTypeJS,
			extensionMinJS,
			registry_dto.PriorityNeed,
			"compressed-pk-js",
		)...)
	}

	return buildMinifyCompressChain(
		capabilities_dto.CapabilityMinifyJS.String(),
		profileSource,
		minifiedTypeJS,
		mimeTypeJS,
		extensionMinJS,
	)
}

// buildTypeScriptProfiles creates profiles for TypeScript files that need transpilation
// to JavaScript, followed by minification and compression.
//
// Takes profile (profileContext) which provides the artefact ID and file extension.
//
// Returns []registry_dto.NamedProfile which contains the transpilation profile followed
// by the minify/compress chain.
func buildTypeScriptProfiles(profile profileContext) []registry_dto.NamedProfile {
	profiles := make([]registry_dto.NamedProfile, 0, profileSliceCapacity)
	profiles = append(profiles, MakeProfile(profileTranspiledJS, registry_dto.PriorityNeed,
		capabilities_dto.CapabilityTranspileTypeScript.String(), profileSource,
		map[string]string{
			tagKeyType:             "transpiled-js",
			tagKeyStorageBackendID: blobStoreID,
			tagKeyMIMEType:         mimeTypeJS,
			tagKeyFileExtension:    fileExtensionJS,
		},
		map[string]string{"sourcePath": profile.artefactID, "moduleName": profile.moduleName},
	))

	return append(profiles, buildMinifyCompressChain(
		capabilities_dto.CapabilityMinifyJS.String(),
		profileTranspiledJS,
		minifiedTypeJS,
		mimeTypeJS,
		extensionMinJS,
	)...)
}
