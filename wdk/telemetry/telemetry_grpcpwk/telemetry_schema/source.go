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

package telemetry_schema

import (
	"embed"

	"piko.sh/piko/internal/pwkschema"
)

const (
	// revisionDirectory holds the revisions of the telemetry lineage.
	revisionDirectory = "telemetry"
)

var (
	// revisions holds the telemetry lineage revisions.
	//
	//go:embed telemetry/*.pwk
	revisions embed.FS
)

// Revisions returns the text of each telemetry lineage revision keyed by its file name,
// such as v1_init.pwk, so tools can parse the schema at run time.
//
// Returns map[string]string which maps revision file names to their text.
// Returns error when the embedded revisions cannot be read.
func Revisions() (map[string]string, error) {
	return pwkschema.ReadRevisions(revisions, revisionDirectory)
}
