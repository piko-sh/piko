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

package generator_domain

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/midend/midend_dto"
)

func TestMockSVGCatalogueLoader_ZeroValueIsUsable(t *testing.T) {
	t.Parallel()

	var mock mockSVGCatalogueLoader

	snapshot, digests, err := mock.LoadSnapshot(t.Context(), nil, nil)
	require.NoError(t, err)
	assert.Nil(t, snapshot)
	assert.Nil(t, digests)

	snapshot, digests, err = mock.LoadProjectSnapshot(t.Context(), nil, nil)
	require.NoError(t, err)
	assert.Nil(t, snapshot)
	assert.Nil(t, digests)

	assert.Equal(t, int64(1), mock.LoadSnapshotCallCount.Load())
	assert.Equal(t, int64(1), mock.LoadProjectSnapshotCallCount.Load())
}

func TestMockSVGCatalogueLoader_DelegatesToFunctions(t *testing.T) {
	t.Parallel()

	expectedErr := errors.New("load failed")
	snapshot := &midend_dto.SVGCatalogueSnapshot{}
	mock := &mockSVGCatalogueLoader{
		LoadSnapshotFunc: func(_ context.Context, staticPaths []string, dynamicDirectories []string) (*midend_dto.SVGCatalogueSnapshot, map[string]string, error) {
			assert.Equal(t, []string{"icons/a.svg"}, staticPaths)
			assert.Equal(t, []string{"icons"}, dynamicDirectories)
			return snapshot, map[string]string{"icons/a.svg": "digest"}, nil
		},
		LoadProjectSnapshotFunc: func(context.Context, []string, []string) (*midend_dto.SVGCatalogueSnapshot, map[string]string, error) {
			return nil, nil, expectedErr
		},
	}

	gotSnapshot, digests, err := mock.LoadSnapshot(t.Context(), []string{"icons/a.svg"}, []string{"icons"})
	require.NoError(t, err)
	assert.Same(t, snapshot, gotSnapshot)
	assert.Equal(t, map[string]string{"icons/a.svg": "digest"}, digests)

	_, _, err = mock.LoadProjectSnapshot(t.Context(), nil, nil)
	require.ErrorIs(t, err, expectedErr)
}

type mockSVGCatalogueLoader struct {
	LoadSnapshotFunc             func(ctx context.Context, staticPaths []string, dynamicDirectories []string) (*midend_dto.SVGCatalogueSnapshot, map[string]string, error)
	LoadProjectSnapshotFunc      func(ctx context.Context, staticPaths []string, dynamicDirectories []string) (*midend_dto.SVGCatalogueSnapshot, map[string]string, error)
	LoadSnapshotCallCount        atomic.Int64
	LoadProjectSnapshotCallCount atomic.Int64
}

var (
	_ SVGCatalogueLoaderPort = (*mockSVGCatalogueLoader)(nil)
)

func (m *mockSVGCatalogueLoader) LoadSnapshot(
	ctx context.Context,
	staticPaths []string,
	dynamicDirectories []string,
) (*midend_dto.SVGCatalogueSnapshot, map[string]string, error) {
	m.LoadSnapshotCallCount.Add(1)
	if m.LoadSnapshotFunc != nil {
		return m.LoadSnapshotFunc(ctx, staticPaths, dynamicDirectories)
	}
	return nil, nil, nil
}

func (m *mockSVGCatalogueLoader) LoadProjectSnapshot(
	ctx context.Context,
	staticPaths []string,
	dynamicDirectories []string,
) (*midend_dto.SVGCatalogueSnapshot, map[string]string, error) {
	m.LoadProjectSnapshotCallCount.Add(1)
	if m.LoadProjectSnapshotFunc != nil {
		return m.LoadProjectSnapshotFunc(ctx, staticPaths, dynamicDirectories)
	}
	return nil, nil, nil
}
