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

	"piko.sh/piko/internal/registry/registry_dto"
)

// profileContext holds the data needed when building file profiles.
type profileContext struct {
	// artefactID is the path or name that identifies the artefact being processed.
	artefactID string

	// extension is the lower-case file extension, including the leading dot.
	extension string

	// moduleName identifies the Go module for TypeScript @/ imports, or is empty without a
	// resolver.
	moduleName string
}

// profileBuilder selects processing profiles for an asset.
//
// Takes profile (profileContext) which identifies the asset and its module.
//
// Returns []registry_dto.NamedProfile which lists the processing profiles for the asset.
type profileBuilder func(profile profileContext) []registry_dto.NamedProfile

var (
	// extensionProfiles maps file extensions to their profile builders.
	extensionProfiles = map[string]profileBuilder{
		".pkc":          buildComponentProfiles,
		".ico":          buildStaticAssetProfiles,
		".png":          buildStaticAssetProfiles,
		".webmanifest":  buildStaticAssetProfiles,
		".svg":          buildSVGProfiles,
		".css":          buildCSSProfiles,
		fileExtensionJS: buildJSProfiles,
		".ts":           buildTypeScriptProfiles,
	}
)

// GetProfilesForFile selects processing profiles by file extension, ignoring case.
//
// TypeScript declaration files produce no JavaScript and receive no profiles.
//
// Takes artefactID (string) which is the path or name of the file.
// Takes moduleName (string) which identifies the Go module for TypeScript @/ imports, or
// is empty without a resolver.
//
// Returns []registry_dto.NamedProfile which lists the asset's profiles, or is nil for
// .d.ts files and unsupported extensions.
func GetProfilesForFile(artefactID string, moduleName string) []registry_dto.NamedProfile {
	if isTypeScriptDeclaration(artefactID) {
		return nil
	}
	extension := strings.ToLower(filepath.Ext(artefactID))
	builder, ok := extensionProfiles[extension]
	if !ok {
		return nil
	}
	return builder(profileContext{artefactID: artefactID, extension: extension, moduleName: moduleName})
}

// getMimeTypeForExtension returns the MIME type for a given file extension.
//
// Takes extension (string) which is the file extension including the leading dot.
//
// Returns string which is the MIME type for the extension.
func getMimeTypeForExtension(extension string) string {
	switch extension {
	case ".png":
		return mimeTypePNG
	case ".webmanifest":
		return mimeTypeWebmanifest
	default:
		return mimeTypeIcon
	}
}

// NormaliseAssetArtefactID maps a TypeScript source ID to its JavaScript output ID.
//
// Extension matching ignores case. Declaration files keep their original IDs.
//
// Takes artefactID (string) which is the computed artefact identifier.
//
// Returns string which is the normalised artefact ID.
func NormaliseAssetArtefactID(artefactID string) string {
	const typeScriptExtension = ".ts"
	if isTypeScriptDeclaration(artefactID) || len(artefactID) < len(typeScriptExtension) {
		return artefactID
	}
	base, suffix := artefactID[:len(artefactID)-len(typeScriptExtension)], artefactID[len(artefactID)-len(typeScriptExtension):]
	if strings.EqualFold(suffix, typeScriptExtension) {
		return base + fileExtensionJS
	}
	return artefactID
}

// isTypeScriptDeclaration reports whether a path names a TypeScript declaration file.
//
// Takes artefactID (string) which is the path to check.
//
// Returns bool which is true for names ending in .d.ts, in any case.
func isTypeScriptDeclaration(artefactID string) bool {
	return strings.HasSuffix(strings.ToLower(artefactID), ".d.ts")
}
