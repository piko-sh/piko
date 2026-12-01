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

package lifecycle_domain

import (
	"piko.sh/piko/internal/assetprofile/assetprofile_domain"
	"piko.sh/piko/internal/registry/registry_domain"
	"piko.sh/piko/internal/registry/registry_dto"
)

const (
	// SeedSourceLabel is the registry origin label every seeded artefact is stored with.
	SeedSourceLabel = "local_disk_cache"
)

// SeedOrigin says where a seeded file came from, which decides its artefact ID rules.
type SeedOrigin uint8

const (
	// SeedOriginSource is a file under one of the project's source roots.
	SeedOriginSource SeedOrigin = iota

	// SeedOriginExternalComponent is a .pkc file of an external component module.
	SeedOriginExternalComponent

	// SeedOriginExternalAsset is a file in an external module's declared asset directory.
	SeedOriginExternalAsset
)

// SeedFile is one file a seeding walk found, ready for a SeedSink to store.
type SeedFile struct {
	// AbsPath is the file's absolute path.
	AbsPath string

	// ArtefactID is the registry artefact ID before normalisation, which also selects the
	// file's processing profiles.
	ArtefactID string

	// SourcePath is the slash-separated path relative to the walked root, used as the
	// registry storage key.
	SourcePath string

	// Origin says where the file came from.
	Origin SeedOrigin
}

// Profiles returns the processing profiles the file needs.
//
// Takes moduleName (string) which is the project module name used to rewrite @/ aliases
// in transpiled TypeScript.
//
// Returns []registry_dto.NamedProfile which holds the profiles, nil when the extension
// needs none.
func (f SeedFile) Profiles(moduleName string) []registry_dto.NamedProfile {
	return assetprofile_domain.GetProfilesForFile(f.ArtefactID, moduleName)
}

// RegistryID returns the artefact ID the registry stores the file under, with
// transpilable extensions mapped to the extension browsers request.
//
// Returns string which is the normalised artefact ID.
func (f SeedFile) RegistryID() string {
	return assetprofile_domain.NormaliseAssetArtefactID(f.ArtefactID)
}

// UpsertOptions selects the registry profile update policy for the file's origin.
//
// Returns []registry_domain.UpsertOption which is empty when none apply.
func (f SeedFile) UpsertOptions() []registry_domain.UpsertOption {
	if f.mergesProfiles() {
		return []registry_domain.UpsertOption{registry_domain.WithProfileMerge()}
	}
	return nil
}

// mergesProfiles reports whether seeding preserves existing profiles.
//
// External component files replace profiles. Other origins merge them.
//
// Returns bool which is true when the upsert merges profiles.
func (f SeedFile) mergesProfiles() bool {
	return f.Origin != SeedOriginExternalComponent
}
