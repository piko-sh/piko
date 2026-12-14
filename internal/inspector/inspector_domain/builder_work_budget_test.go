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
	"context"
	"errors"
	"fmt"
	"go/types"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/tools/go/packages"
	"piko.sh/piko/internal/inspector/inspector_dto"
	"piko.sh/piko/internal/workbudget"
)

func syntheticEncodingPackages(count int) []*packages.Package {
	loaded := make([]*packages.Package, 0, count)
	for index := range count {
		path := fmt.Sprintf("example.com/project/pkg%02d", index)
		pkg := types.NewPackage(path, fmt.Sprintf("pkg%02d", index))
		structType := types.NewStruct([]*types.Var{
			types.NewField(0, pkg, "Name", types.Typ[types.String], false),
			types.NewField(0, pkg, "Count", types.Typ[types.Int], false),
		}, nil)
		typeName := types.NewTypeName(0, pkg, "Item", nil)
		types.NewNamed(typeName, structType, nil)
		pkg.Scope().Insert(typeName)
		loaded = append(loaded, &packages.Package{Name: pkg.Name(), PkgPath: path, Types: pkg})
	}
	return loaded
}

func TestBudgetedEncodingEqualsUnbudgetedEncoding(t *testing.T) {
	t.Parallel()

	loaded := syntheticEncodingPackages(40)
	expected, err := extractAndEncode(t.Context(), nil, loaded, "example.com/project")
	require.NoError(t, err)
	require.Len(t, expected.Packages, 40)

	budget := workbudget.New(2, 0)
	ctx := workbudget.WithPriority(t.Context(), workbudget.PriorityEditor)
	for range 5 {
		actual, encodeErr := extractAndEncode(ctx, budget, loaded, "example.com/project")
		require.NoError(t, encodeErr)
		assert.Equal(t, expected, actual)
	}
	stats := budget.Stats()
	assert.LessOrEqual(t, stats.PeakInUse, 2)
	assert.Positive(t, stats.EditorAcquired)
	assert.Zero(t, stats.BackgroundAcquired)
}

func TestEncodingBatchesCoverEveryPackageOnce(t *testing.T) {
	t.Parallel()

	for _, count := range []int{1, 7, 40, 1000} {
		allPackages := make(map[string]*packages.Package, count)
		targets := syntheticEncodingPackages(count)
		for _, pkg := range targets {
			allPackages[pkg.PkgPath] = pkg
		}
		pipeline := newEncodingPipeline(workbudget.New(2, 0), allPackages, targets)
		seen := map[string]int{}
		for _, batch := range pipeline.batches() {
			assert.LessOrEqual(t, len(batch), maxEncodeBatchSize)
			for _, pkg := range batch {
				seen[pkg.PkgPath]++
			}
		}
		assert.Len(t, seen, count)
		for path, times := range seen {
			assert.Equal(t, 1, times, path)
		}
	}
}

func TestEncodingStopsWhenCancelled(t *testing.T) {
	t.Parallel()

	cause := errors.New("build abandoned")
	ctx, cancel := context.WithCancelCause(t.Context())
	cancel(cause)
	_, err := extractAndEncode(ctx, workbudget.New(2, 0), syntheticEncodingPackages(10), "")
	require.ErrorIs(t, err, cause)
}

func TestTypeCheckLoadOptionsUseTheBudget(t *testing.T) {
	t.Parallel()

	assert.Nil(t, typeCheckLoadOptions(t.Context(), nil).AcquireTypeCheckSlot)

	budget := workbudget.New(1, 0)
	ctx := workbudget.WithPriority(t.Context(), workbudget.PriorityEditor)
	acquire := typeCheckLoadOptions(ctx, budget).AcquireTypeCheckSlot
	require.NotNil(t, acquire)
	release, err := acquire(t.Context())
	require.NoError(t, err)
	assert.Equal(t, 1, budget.Stats().InUse)
	assert.Equal(t, uint64(1), budget.Stats().EditorAcquired)
	release()
	assert.Equal(t, 0, budget.Stats().InUse)
}

func TestConfigLoadOptionsCarryTheListingCacheSetting(t *testing.T) {
	t.Parallel()

	assert.False(t, configLoadOptions(t.Context(), inspector_dto.Config{}, nil).DisableListingCache)
	assert.True(t, configLoadOptions(t.Context(), inspector_dto.Config{DisableListingCache: true}, nil).DisableListingCache)
}

func TestWithWorkBudgetKeepsSuppliedLoaderAndEncoder(t *testing.T) {
	t.Parallel()

	budget := workbudget.New(1, 0)
	defaulted := NewTypeBuilder(inspector_dto.Config{BaseDir: "/project", ModuleName: "example.com/project"}, WithWorkBudget(budget))
	loader, ok := defaulted.loader.(*defaultLoader)
	require.True(t, ok)
	assert.Same(t, budget, loader.budget)
	encoder, ok := defaulted.encoder.(*defaultEncoder)
	require.True(t, ok)
	assert.Same(t, budget, encoder.budget)

	custom := &defaultEncoder{budget: nil}
	supplied := NewTypeBuilder(inspector_dto.Config{BaseDir: "/project", ModuleName: "example.com/project"}, WithEncoder(custom), WithWorkBudget(budget))
	assert.Same(t, custom, supplied.encoder)
}

func TestConfigLoadOptionsCarryTheExportCacheCompressionSetting(t *testing.T) {
	t.Parallel()

	assert.False(t, configLoadOptions(t.Context(), inspector_dto.Config{}, nil).DisableExportCacheCompression)
	assert.True(t, configLoadOptions(t.Context(), inspector_dto.Config{DisableExportCacheCompression: true}, nil).DisableExportCacheCompression)
}
