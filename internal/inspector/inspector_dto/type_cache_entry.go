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

package inspector_dto

// TypeCacheEntry holds a persisted type build and its admission metadata.
//
// A layered entry names its external packages and module encoding keys in the store. An
// entry without either list holds the full closure in TypeData.
type TypeCacheEntry struct {
	// TypeData is the persisted type data.
	TypeData *TypeData

	// ModulePackageKeys maps package paths to encoding keys for a manifest's full module
	// layer or a segment's own packages. Other entries leave it nil.
	ModulePackageKeys map[string]string

	// StoreKey identifies the external type store the entry's external packages come from,
	// or empty for an entry that holds its whole closure.
	StoreKey string

	// ModuleRoot is the module root the entry was built for. Retention keeps a bounded
	// number of entries per module root.
	ModuleRoot string

	// ExternalPackages lists, sorted, the external packages the entry needs from the store,
	// or empty for an entry that holds its whole closure and for a store segment.
	ExternalPackages []string

	// ReplaceDirectories lists loaded local replacement package directories in sorted order
	// when ReplaceDirectoriesRecorded is true.
	ReplaceDirectories []string

	// EncoderVersion is the version of the encoder that produced TypeData. An entry from
	// another encoder version is not admitted.
	EncoderVersion int

	// ReplaceDirectoriesRecorded is true when the writer recorded ReplaceDirectories, so a
	// reader knows which replace-target packages the entry depends on.
	ReplaceDirectoriesRecorded bool
}
