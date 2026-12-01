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

package annotator_dto

// AssetCheckState is what an annotation found when it checked that a static asset file
// exists.
type AssetCheckState uint8

const (
	// AssetPresent means the asset file was read.
	AssetPresent AssetCheckState = iota

	// AssetMissing means the asset file does not exist.
	AssetMissing

	// AssetUnreadable means the asset file could not be read for another reason, such as a
	// permission or transient I/O error.
	AssetUnreadable
)

// AssetCheck records one static asset file whose existence an annotation checked and what
// it found, so a cached result can be verified against the file system later.
type AssetCheck struct {
	// Path is the resolved file path the annotation checked.
	Path string `json:"path"`

	// State is what the check found.
	State AssetCheckState `json:"state"`
}
