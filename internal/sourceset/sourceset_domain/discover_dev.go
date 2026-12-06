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
	"slices"
	"strings"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/logger/logger_domain"
)

// DiscoverForDevServer finds development entry points in path order.
//
// Missing pages directories and unreadable entries are logged and skipped. Invalid
// error-page names fail discovery.
//
// Returns []annotator_dto.EntryPoint which lists the discovered entry points in path
// order.
// Returns error when an error-page name is invalid, the walk fails or exceeds its limit,
// or discovery is cancelled.
func (d *Discoverer) DiscoverForDevServer(ctx context.Context) ([]annotator_dto.EntryPoint, error) {
	return d.discoverSorted(ctx, devServerPolicy())
}

// DiscoverForEditor finds editor entry points in path order.
//
// Discovery logs and skips missing pages directories, unreadable entries and invalid
// error-page names.
//
// Returns []annotator_dto.EntryPoint which lists the discovered entry points in path
// order.
// Returns error when the walk fails or exceeds its limit, or discovery is cancelled.
func (d *Discoverer) DiscoverForEditor(ctx context.Context) ([]annotator_dto.EntryPoint, error) {
	policy := devServerPolicy()
	policy.onMisnamed = func(ctx context.Context, relPath string, err error) error {
		_, l := logger_domain.From(ctx, log)
		l.Warn(ctx, "Skipping a source file whose name is not a valid entry point",
			logger_domain.String("path", relPath), logger_domain.Error(err))
		return nil
	}
	return d.discoverSorted(ctx, policy)
}

// discoverSorted discovers under a policy and sorts the entry points by path.
//
// Takes policy (walkPolicy) which decides how failures are treated.
//
// Returns []annotator_dto.EntryPoint which holds the sorted entry points.
// Returns error when discovery fails under the policy.
func (d *Discoverer) discoverSorted(ctx context.Context, policy walkPolicy) ([]annotator_dto.EntryPoint, error) {
	entryPoints, err := d.discover(ctx, policy)
	if err != nil {
		return nil, err
	}
	slices.SortFunc(entryPoints, func(a, b annotator_dto.EntryPoint) int {
		return strings.Compare(a.Path, b.Path)
	})
	return entryPoints, nil
}

// devServerPolicy logs and skips missing pages directories, directory lookup failures and
// unreadable entries.
//
// Returns walkPolicy which is the dev-server policy.
func devServerPolicy() walkPolicy {
	return walkPolicy{
		onMissingPages: func(ctx context.Context, absDir string) error {
			_, l := logger_domain.From(ctx, log)
			l.Warn(ctx, "Pages source directory does not exist; starting without pages",
				logger_domain.String("dir", absDir))
			return nil
		},
		onWalkError: func(ctx context.Context, relPath string, err error) error {
			_, l := logger_domain.From(ctx, log)
			l.Warn(ctx, "Error during initial directory walk",
				logger_domain.Error(err), logger_domain.String("path", relPath))
			return nil
		},
		onStatError: func(ctx context.Context, relDir string, err error) error {
			_, l := logger_domain.From(ctx, log)
			l.Warn(ctx, "Could not check a source directory; skipping it",
				logger_domain.String("dir", relDir), logger_domain.Error(err))
			return nil
		},
		onMisnamed: nil,
	}
}
