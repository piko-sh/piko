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

package sourceset_domain

import (
	"strings"
)

// skipsPKDiscoveryDirectory reports whether a directory is hidden or named vendor, dist
// or node_modules.
//
// Takes name (string) which is the directory's base name.
//
// Returns bool which is true when the directory is skipped.
func skipsPKDiscoveryDirectory(name string) bool {
	if len(name) > 1 && strings.HasPrefix(name, ".") {
		return true
	}
	switch name {
	case "vendor", "dist", "node_modules":
		return true
	}
	return false
}

// isPKSourceFile reports whether a file name is a .pk component, in any letter case.
//
// Takes name (string) which is the file's base name.
//
// Returns bool which is true for .pk files.
func isPKSourceFile(name string) bool {
	return len(name) > len(".pk") && strings.EqualFold(name[len(name)-len(".pk"):], ".pk")
}
