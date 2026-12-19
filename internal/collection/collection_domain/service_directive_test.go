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

package collection_domain

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/piko/internal/collection/collection_dto"
	"piko.sh/safedisk"
)

func TestResolveContentSource(t *testing.T) {
	t.Run("EmptyDirective", func(t *testing.T) {
		registry := newTestProviderRegistry()

		provider := &MockCollectionProvider{
			NameFunc: func() string { return "md" },
		}
		_ = registry.Register(provider)
		sandbox := safedisk.NewMockSandbox("/project", safedisk.ModeReadOnly)
		defer func() { _ = sandbox.Close() }()
		service := mustCastToCollectionService(t, NewCollectionService(
			context.Background(), registry, WithDefaultSandbox(sandbox)))

		directive := &collection_dto.CollectionDirectiveInfo{}
		source, err := service.resolveContentSource(context.Background(), directive)
		require.NoError(t, err)
		assert.False(t, source.IsExternal, "expected IsExternal=false for empty directive")
		assert.Same(t, sandbox, source.Sandbox, "expected default sandbox for local content")
	})

	t.Run("LocalWithBasePath", func(t *testing.T) {
		registry := newTestProviderRegistry()
		sandbox := safedisk.NewMockSandbox("/project", safedisk.ModeReadOnly)
		defer func() { _ = sandbox.Close() }()
		service := mustCastToCollectionService(t, NewCollectionService(
			context.Background(), registry, WithDefaultSandbox(sandbox)))

		directive := &collection_dto.CollectionDirectiveInfo{
			BasePath: "/custom/path",
		}
		source, err := service.resolveContentSource(context.Background(), directive)
		require.NoError(t, err)
		assert.False(t, source.IsExternal)
		assert.Equal(t, "/custom/path", source.BasePath)
	})

	t.Run("NilResolverWithModulePath", func(t *testing.T) {
		registry := newTestProviderRegistry()
		service := mustCastToCollectionService(t, NewCollectionService(context.Background(), registry))

		directive := &collection_dto.CollectionDirectiveInfo{
			ContentModulePath: "piko.sh/piko/docs",
		}
		_, err := service.resolveContentSource(context.Background(), directive)
		require.Error(t, err, "expected error when resolver is nil")
		assert.ErrorContains(t, err, "resolver not configured")
	})

	t.Run("FindModuleBoundaryFails", func(t *testing.T) {
		registry := newTestProviderRegistry()
		resolver := &mockResolverPort{
			FindModuleBoundaryFunc: func(_ context.Context, _ string) (string, string, error) {
				return "", "", errors.New("unknown module")
			},
		}
		service := mustCastToCollectionService(t, NewCollectionService(
			context.Background(), registry, WithResolver(resolver)))

		directive := &collection_dto.CollectionDirectiveInfo{
			ContentModulePath: "piko.sh/piko/docs",
		}
		_, err := service.resolveContentSource(context.Background(), directive)
		require.Error(t, err, "expected error from FindModuleBoundary failure")
		assert.ErrorContains(t, err, "finding module boundary")
	})

	t.Run("GetModuleDirFails", func(t *testing.T) {
		registry := newTestProviderRegistry()
		resolver := &mockResolverPort{
			FindModuleBoundaryFunc: func(_ context.Context, _ string) (string, string, error) {
				return "piko.sh/piko", "docs", nil
			},
			GetModuleDirFunc: func(_ context.Context, _ string) (string, error) {
				return "", errors.New("module not downloaded")
			},
		}
		service := mustCastToCollectionService(t, NewCollectionService(
			context.Background(), registry, WithResolver(resolver)))

		directive := &collection_dto.CollectionDirectiveInfo{
			ContentModulePath: "piko.sh/piko/docs",
		}
		_, err := service.resolveContentSource(context.Background(), directive)
		require.Error(t, err, "expected error from GetModuleDir failure")
		assert.ErrorContains(t, err, "resolving module directory")
	})

	t.Run("ExternalModuleSuccess", func(t *testing.T) {
		tmpDir := t.TempDir()
		registry := newTestProviderRegistry()
		resolver := &mockResolverPort{
			FindModuleBoundaryFunc: func(_ context.Context, _ string) (string, string, error) {
				return "piko.sh/piko", "", nil
			},
			GetModuleDirFunc: func(_ context.Context, _ string) (string, error) {
				return tmpDir, nil
			},
		}
		service := mustCastToCollectionService(t, NewCollectionService(
			context.Background(), registry, WithResolver(resolver)))

		directive := &collection_dto.CollectionDirectiveInfo{
			ContentModulePath: "piko.sh/piko",
		}
		source, err := service.resolveContentSource(context.Background(), directive)
		require.NoError(t, err)
		assert.True(t, source.IsExternal, "expected IsExternal=true for module content")
		assert.NotNil(t, source.Sandbox, "expected non-nil sandbox for external module")
		assert.Equal(t, tmpDir, source.BasePath)

		assert.Len(t, service.externalSandboxes, 1, "expected 1 tracked sandbox")
	})

	t.Run("ExternalModuleSandboxTrackedAndClosed", func(t *testing.T) {
		tmpDir := t.TempDir()
		registry := newTestProviderRegistry()
		resolver := &mockResolverPort{
			FindModuleBoundaryFunc: func(_ context.Context, _ string) (string, string, error) {
				return "piko.sh/piko", "", nil
			},
			GetModuleDirFunc: func(_ context.Context, _ string) (string, error) {
				return tmpDir, nil
			},
		}
		svc := NewCollectionService(context.Background(), registry, WithResolver(resolver))
		service := mustCastToCollectionService(t, svc)

		directive := &collection_dto.CollectionDirectiveInfo{
			ContentModulePath: "piko.sh/piko",
		}
		_, err := service.resolveContentSource(context.Background(), directive)
		require.NoError(t, err)

		require.NoError(t, svc.Close(), "Close failed")
		assert.Empty(t, service.externalSandboxes, "expected empty externalSandboxes after Close")
	})
}

func TestCreateModuleSandbox(t *testing.T) {
	t.Run("ValidPath", func(t *testing.T) {
		tmpDir := t.TempDir()
		sandbox, err := createModuleSandbox("piko.sh/piko", tmpDir)
		require.NoError(t, err)
		require.NotNil(t, sandbox)
		_ = sandbox.Close()
	})

	t.Run("InvalidPath", func(t *testing.T) {
		_, err := createModuleSandbox("piko.sh/piko", "/nonexistent/path/that/does/not/exist")
		require.Error(t, err, "expected error for invalid path")
	})
}

func TestFetchAndPrepareHybridContent(t *testing.T) {
	t.Run("Success", func(t *testing.T) {
		registry := newTestProviderRegistry()
		encoder := &MockEncoder{
			EncodeCollectionFunc: func(_ []collection_dto.ContentItem) ([]byte, error) {
				return []byte("encoded"), nil
			},
		}

		provider := &MockCollectionProvider{
			NameFunc: func() string { return "md" },
			FetchStaticContentFunc: func(_ context.Context, _ string, _ collection_dto.ContentSource) ([]collection_dto.ContentItem, error) {
				return []collection_dto.ContentItem{{ID: "1"}}, nil
			},
			ComputeETagFunc: func(_ context.Context, _ string, _ collection_dto.ContentSource) (string, error) {
				return "etag-1", nil
			},
		}
		_ = registry.Register(provider)
		service := mustCastToCollectionService(t, NewCollectionService(context.Background(), registry, withEncoder(encoder)))

		directive := &collection_dto.CollectionDirectiveInfo{CollectionName: "blog"}
		items, etag, blob, err := service.fetchAndPrepareHybridContent(context.Background(), provider, directive, collection_dto.ContentSource{})
		require.NoError(t, err)
		assert.Len(t, items, 1)
		assert.Equal(t, "etag-1", etag)
		assert.NotEmpty(t, blob)
	})

	t.Run("ETagError", func(t *testing.T) {
		registry := newTestProviderRegistry()
		encoder := &MockEncoder{
			EncodeCollectionFunc: func(_ []collection_dto.ContentItem) ([]byte, error) {
				return []byte("encoded"), nil
			},
		}

		provider := &MockCollectionProvider{
			NameFunc: func() string { return "md" },
			FetchStaticContentFunc: func(_ context.Context, _ string, _ collection_dto.ContentSource) ([]collection_dto.ContentItem, error) {
				return []collection_dto.ContentItem{{ID: "1"}}, nil
			},
			ComputeETagFunc: func(_ context.Context, _ string, _ collection_dto.ContentSource) (string, error) {
				return "", errors.New("etag failed")
			},
		}
		_ = registry.Register(provider)
		service := mustCastToCollectionService(t, NewCollectionService(context.Background(), registry, withEncoder(encoder)))

		directive := &collection_dto.CollectionDirectiveInfo{CollectionName: "blog"}
		_, _, _, err := service.fetchAndPrepareHybridContent(context.Background(), provider, directive, collection_dto.ContentSource{})
		assert.Error(t, err, "expected error from ETag failure")
	})

	t.Run("EncodeError", func(t *testing.T) {
		registry := newTestProviderRegistry()
		encoder := &MockEncoder{
			EncodeCollectionFunc: func(_ []collection_dto.ContentItem) ([]byte, error) {
				return nil, errors.New("encode failed")
			},
		}

		provider := &MockCollectionProvider{
			NameFunc: func() string { return "md" },
			FetchStaticContentFunc: func(_ context.Context, _ string, _ collection_dto.ContentSource) ([]collection_dto.ContentItem, error) {
				return []collection_dto.ContentItem{{ID: "1"}}, nil
			},
			ComputeETagFunc: func(_ context.Context, _ string, _ collection_dto.ContentSource) (string, error) {
				return "etag-1", nil
			},
		}
		_ = registry.Register(provider)
		service := mustCastToCollectionService(t, NewCollectionService(context.Background(), registry, withEncoder(encoder)))

		directive := &collection_dto.CollectionDirectiveInfo{CollectionName: "blog"}
		_, _, _, err := service.fetchAndPrepareHybridContent(context.Background(), provider, directive, collection_dto.ContentSource{})
		assert.Error(t, err, "expected error from encode failure")

	})
}
