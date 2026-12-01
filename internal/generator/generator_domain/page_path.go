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

package generator_domain

import (
	"path/filepath"
	"strings"
)

// componentPagePath returns the project-relative component path without the .pk suffix.
//
// Takes sourcePath (string) which is the component's source file path.
// Takes baseDir (string) which is the project root.
//
// Returns string which is the relative path without ".pk".
func componentPagePath(sourcePath, baseDir string) string {
	absSource, absErr := filepath.Abs(sourcePath)
	absBase, baseErr := filepath.Abs(baseDir)
	if absErr == nil && baseErr == nil {
		relativePath, err := filepath.Rel(absBase, absSource)
		if err == nil && filepath.IsLocal(relativePath) {
			return strings.TrimSuffix(filepath.ToSlash(relativePath), ".pk")
		}
	}
	relativePath, err := filepath.Rel(baseDir, sourcePath)
	if err != nil || !filepath.IsLocal(relativePath) {
		relativePath = filepath.Base(sourcePath)
	}
	return strings.TrimSuffix(filepath.ToSlash(relativePath), ".pk")
}
