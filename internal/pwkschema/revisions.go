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

package pwkschema

import (
	"fmt"
	"io/fs"
	"path"
)

// ReadRevisions reads every revision file in one embedded lineage directory.
//
// Takes files (fs.FS) which holds the embedded revisions.
// Takes directory (string) which names the lineage directory.
//
// Returns map[string]string which maps each file name to its text.
// Returns error when the directory or any entry cannot be read.
func ReadRevisions(files fs.FS, directory string) (map[string]string, error) {
	entries, err := fs.ReadDir(files, directory)
	if err != nil {
		return nil, fmt.Errorf("reading the %s revisions: %w", directory, err)
	}
	texts := make(map[string]string, len(entries))
	for _, entry := range entries {
		content, err := fs.ReadFile(files, path.Join(directory, entry.Name()))
		if err != nil {
			return nil, fmt.Errorf("reading the %s revision %s: %w", directory, entry.Name(), err)
		}
		texts[entry.Name()] = string(content)
	}
	return texts, nil
}
