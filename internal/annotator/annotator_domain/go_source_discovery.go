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

package annotator_domain

import (
	"errors"
	"fmt"
	"path/filepath"

	"piko.sh/piko/internal/sourceset/sourceset_domain"
)

var (
	// errGoSourceTreeUnwired reports a request without a Go source list to a service that
	// was given no way to discover one.
	errGoSourceTreeUnwired = errors.New("no Go source list was supplied and no source tree is wired for discovery")
)

// discoverGoSourcePaths lists the Go files selected by the project's source policy.
//
// Takes openTree (func(baseDirectory string) sourceset_domain.SourceTreePort) which opens
// the project's source tree. Passing nil returns an error.
// Takes baseDirectory (string) which is the project root.
//
// Returns []string which lists paths rooted at baseDirectory in lexical order.
// Returns error when no tree is wired or the project cannot be walked.
func discoverGoSourcePaths(openTree func(baseDirectory string) sourceset_domain.SourceTreePort, baseDirectory string) ([]string, error) {
	if openTree == nil {
		return nil, errGoSourceTreeUnwired
	}
	sources, err := sourceset_domain.CollectProjectSources(openTree(baseDirectory))
	if err != nil {
		return nil, fmt.Errorf("discovering Go sources: %w", err)
	}
	paths := make([]string, len(sources.GoFiles))
	for index, relativePath := range sources.GoFiles {
		paths[index] = filepath.Join(baseDirectory, filepath.FromSlash(relativePath))
	}
	return paths, nil
}
