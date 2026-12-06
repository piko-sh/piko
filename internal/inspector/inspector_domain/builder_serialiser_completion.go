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

package inspector_domain

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"slices"

	"golang.org/x/tools/go/packages"
	"piko.sh/piko/internal/inspector/inspector_dto"
	"piko.sh/piko/internal/quickpackages"
	"piko.sh/piko/internal/workbudget"
)

const (
	// completionBatchPackages bounds how many partial packages one private type universe
	// completes before they are encoded and dropped, which bounds the transient memory of
	// encoding packages the roots do not import.
	completionBatchPackages = 64
)

// encodeCompleting encodes every target in full, completing partial packages from export
// data in bounded batches. Each batch uses a private type universe and leaves the
// original load untouched.
//
// Takes budget (*workbudget.Budget) which supplies type-check and encoding slots, or nil
// to keep a GOMAXPROCS limit.
// Takes allPackages (map[string]*packages.Package) which holds every discovered package.
// Takes targets ([]*packages.Package) which lists the packages to encode.
//
// Returns map[string]*inspector_dto.Package which maps each encoded path to its encoding.
// Returns error when completing or encoding fails.
func encodeCompleting(
	ctx context.Context,
	budget *workbudget.Budget,
	allPackages map[string]*packages.Package,
	targets []*packages.Package,
) (map[string]*inspector_dto.Package, error) {
	ready, partial := splitPartialTargets(targets)
	encoded, err := runEncodingPipeline(ctx, budget, allPackages, ready)
	if err != nil {
		return nil, err
	}
	for batch := range slices.Chunk(partial, completionBatchPackages) {
		batchEncoded, err := encodeCompletedBatch(ctx, budget, allPackages, batch)
		if err != nil {
			return nil, err
		}
		maps.Copy(encoded, batchEncoded)
	}
	return encoded, nil
}

// splitPartialTargets separates the partial targets from those ready to encode.
//
// Takes targets ([]*packages.Package) which lists the packages to encode.
//
// Returns ready ([]*packages.Package) which holds the targets in their given order.
// Returns partial ([]*packages.Package) which holds the partial targets sorted by import
// path.
func splitPartialTargets(targets []*packages.Package) (ready []*packages.Package, partial []*packages.Package) {
	ready = make([]*packages.Package, 0, len(targets))
	for _, pkg := range targets {
		if quickpackages.IsPartial(pkg) {
			partial = append(partial, pkg)
			continue
		}
		ready = append(ready, pkg)
	}
	slices.SortFunc(partial, func(left, right *packages.Package) int {
		return cmp.Compare(left.PkgPath, right.PkgPath)
	})
	return ready, partial
}

// encodeCompletedBatch completes and encodes partial packages using a private type
// universe. Lookups use that universe's file positions and preserve the discovered
// package set.
//
// Takes budget (*workbudget.Budget) which supplies type-check and encoding slots.
// Takes allPackages (map[string]*packages.Package) which holds every discovered package.
// Takes batch ([]*packages.Package) which holds the partial packages.
//
// Returns map[string]*inspector_dto.Package which maps each encoded path to its encoding.
// Returns error when completing or encoding fails.
func encodeCompletedBatch(
	ctx context.Context,
	budget *workbudget.Budget,
	allPackages map[string]*packages.Package,
	batch []*packages.Package,
) (map[string]*inspector_dto.Package, error) {
	completed, _, err := quickpackages.CompletePackages(ctx, quickpackages.CompleteRequest{
		Packages: batch,
		Load:     typeCheckLoadOptions(ctx, budget),
	})
	if err != nil {
		return nil, fmt.Errorf("completing packages the roots do not import: %w", err)
	}
	batchPackages := maps.Clone(allPackages)
	for path := range batchPackages {
		if private, ok := completed[path]; ok {
			batchPackages[path] = private
		}
	}
	targets := make([]*packages.Package, 0, len(batch))
	for _, pkg := range batch {
		targets = append(targets, completed[pkg.PkgPath])
	}
	return runEncodingPipeline(ctx, budget, batchPackages, targets)
}

// runEncodingPipeline encodes targets that are ready to encode.
//
// Takes budget (*workbudget.Budget) which supplies encoding slots.
// Takes allPackages (map[string]*packages.Package) which holds the packages for
// cross-package lookups.
// Takes targets ([]*packages.Package) which lists the packages to encode.
//
// Returns map[string]*inspector_dto.Package which maps each encoded path to its encoding.
// Returns error when the encoding pipeline fails to run.
func runEncodingPipeline(
	ctx context.Context,
	budget *workbudget.Budget,
	allPackages map[string]*packages.Package,
	targets []*packages.Package,
) (map[string]*inspector_dto.Package, error) {
	if len(targets) == 0 {
		return map[string]*inspector_dto.Package{}, nil
	}
	pipeline := newEncodingPipeline(budget, allPackages, targets)
	if err := pipeline.run(ctx); err != nil {
		return nil, fmt.Errorf("running encoding pipeline: %w", err)
	}
	return pipeline.collectPackages(), nil
}
