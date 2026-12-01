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

package inspector_domain

import (
	"fmt"
	"hash"
)

const (
	// vendorManifestPath is the vendor manifest's path relative to the module root.
	vendorManifestPath = "vendor/modules.txt"
)

// hashVendorManifest hashes the length and contents of vendor/modules.txt in every build
// mode.
//
// Takes hasher (hash.Hash) which receives the manifest.
// Takes manifest ([]byte) which is the manifest, nil when absent.
//
// Returns error when hashing fails.
func hashVendorManifest(hasher hash.Hash, manifest []byte) error {
	if _, err := fmt.Fprintf(hasher, "vendor\x1f%d\x1f", len(manifest)); err != nil {
		return fmt.Errorf("writing vendor manifest length: %w", err)
	}
	if _, err := hasher.Write(manifest); err != nil {
		return fmt.Errorf("writing vendor manifest: %w", err)
	}
	return nil
}
