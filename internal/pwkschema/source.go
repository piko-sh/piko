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
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"strings"
)

const (
	// AssetRefPath is the import path of the shared AssetRef record.
	AssetRefPath = "internal/pwkschema/_shared/asset_ref.pwk"

	// LocationPath is the import path of the shared Location struct.
	LocationPath = "internal/pwkschema/_shared/location.pwk"

	// importPrefix is the repository path to the embedded schema directory.
	importPrefix = "internal/pwkschema/"
)

var (
	// ErrUnknownImport reports an import path that names no embedded shared file.
	ErrUnknownImport = errors.New("unknown shared schema import")

	// shared embeds the schema files available to importers.
	//
	//go:embed _shared/*.pwk
	shared embed.FS
)

// Sources loads shared schemas by their import paths.
//
// Takes importPaths (...string) which name the embedded schemas.
//
// Returns map[string]string which maps each path to its schema text, or nil on error.
// Returns error which wraps ErrUnknownImport for the first invalid or unreadable path.
func Sources(importPaths ...string) (map[string]string, error) {
	texts := make(map[string]string, len(importPaths))
	for _, importPath := range importPaths {
		name, found := strings.CutPrefix(importPath, importPrefix)
		if !found || path.Clean(name) != name || !fs.ValidPath(name) {
			return nil, fmt.Errorf("%w: %q", ErrUnknownImport, importPath)
		}
		content, err := fs.ReadFile(shared, name)
		if err != nil {
			return nil, fmt.Errorf("%w: %q: %w", ErrUnknownImport, importPath, err)
		}
		texts[importPath] = string(content)
	}
	return texts, nil
}
