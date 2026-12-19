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

package coordinator_schema

import (
	_ "embed"

	"piko.sh/piko/internal/pwkschema"
)

var (
	// source holds the text of annotation_entry.pwk.
	//
	//go:embed annotation_entry.pwk
	source string
)

// Source returns the text of annotation_entry.pwk, so tools can parse the schema at run
// time.
//
// Returns string which holds the schema text.
func Source() string {
	return source
}

// Imports returns the text of the shared schema files that annotation_entry.pwk imports,
// keyed by import path, so tools can resolve its imports at run time.
//
// Returns map[string]string which maps each import path to its text.
// Returns error when an embedded shared file cannot be read.
func Imports() (map[string]string, error) {
	return pwkschema.Sources(pwkschema.AssetRefPath, pwkschema.LocationPath)
}
