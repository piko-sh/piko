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
	"io/fs"
)

// SourceTreePort reads a project's source tree for discovery.
type SourceTreePort interface {
	// Stat returns information about a path relative to the project root.
	//
	// Takes relPath (string) which is the slash-separated relative path.
	//
	// Returns fs.FileInfo which describes the path.
	// Returns error when the path cannot be read, including fs.ErrNotExist for a missing
	// path.
	Stat(relPath string) (fs.FileInfo, error)

	// WalkDir walks the tree under a relative directory in lexical order, passing each
	// entry's slash-separated path relative to the project root.
	//
	// Takes relPath (string) which is the directory to walk.
	// Takes walkFunction (fs.WalkDirFunc) which is called for every entry.
	//
	// Returns error which is the first error walkFunction returns.
	WalkDir(relPath string, walkFunction fs.WalkDirFunc) error
}
