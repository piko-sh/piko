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

// skipsGoSourceDirectory reports whether Go source discovery skips a directory.
//
// Piko skips names beginning with a dot or underscore, testdata, vendor, dist and
// node_modules. The caller checks nested module roots separately.
//
// Takes name (string) which is the directory's base name.
//
// Returns bool which is true when the directory holds no Go sources of the module.
func skipsGoSourceDirectory(name string) bool {
	if strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_") {
		return true
	}
	switch name {
	case "testdata", "vendor", "dist", "node_modules":
		return true
	}
	return false
}

// isGoSourceFile reports whether a file name is a non-test Go source.
//
// Takes name (string) which is the file's base name.
//
// Returns bool which is true for .go files that are not _test.go files.
func isGoSourceFile(name string) bool {
	return strings.HasSuffix(name, ".go") && !strings.HasSuffix(name, "_test.go")
}
