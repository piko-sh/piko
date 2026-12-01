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
	"context"
	"fmt"

	"piko.sh/piko/internal/annotator/annotator_dto"
)

// DiscoverForBuild finds entry points for a production build in directory walk order.
//
// Discovery requires a pages directory and fails on unreadable entries or invalid
// error-page names. End-to-end pages and partials follow the configured pages, partials,
// emails and PDFs.
//
// Returns []annotator_dto.EntryPoint which holds the entry points.
// Returns error when discovery fails.
func (d *Discoverer) DiscoverForBuild(ctx context.Context) ([]annotator_dto.EntryPoint, error) {
	return d.discover(ctx, walkPolicy{
		onMissingPages: func(_ context.Context, absDir string) error {
			return fmt.Errorf("pages source directory '%s' does not exist", absDir)
		},
		onWalkError: func(_ context.Context, relPath string, err error) error {
			return fmt.Errorf("walking directory entry %q: %w", relPath, err)
		},
		onStatError: func(_ context.Context, relDir string, err error) error {
			return fmt.Errorf("checking source directory %q: %w", relDir, err)
		},
		onMisnamed: nil,
	})
}
