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
)

type versionedTestProvider struct {
	*MockCollectionProvider
	contentVersion func(ctx context.Context, collectionName string, source collection_dto.ContentSource) (string, error)
}

func (p *versionedTestProvider) ContentVersion(ctx context.Context, collectionName string, source collection_dto.ContentSource) (string, error) {
	return p.contentVersion(ctx, collectionName, source)
}

func newVersionedTestService(t *testing.T, contentVersion func(context.Context, string, collection_dto.ContentSource) (string, error)) CollectionService {
	t.Helper()

	registry := newTestProviderRegistry()
	provider := &versionedTestProvider{
		MockCollectionProvider: &MockCollectionProvider{
			NameFunc: func() string { return "versioned" },
			TypeFunc: func() ProviderType { return ProviderTypeStatic },
		},
		contentVersion: contentVersion,
	}
	require.NoError(t, registry.Register(provider))
	return NewCollectionService(t.Context(), registry)
}

func TestContentVersion_NilDirective(t *testing.T) {
	service := newVersionedTestService(t, func(context.Context, string, collection_dto.ContentSource) (string, error) {
		return "digest", nil
	})

	version, ok, err := service.ContentVersion(t.Context(), nil)

	require.ErrorIs(t, err, collection_dto.ErrNilDirective)
	assert.False(t, ok)
	assert.Empty(t, version)
}

func TestContentVersion_ReturnsTheProviderDigest(t *testing.T) {
	service := newVersionedTestService(t, func(_ context.Context, collectionName string, _ collection_dto.ContentSource) (string, error) {
		return "digest-" + collectionName, nil
	})

	version, ok, err := service.ContentVersion(t.Context(), &collection_dto.CollectionDirectiveInfo{
		ProviderName:   "versioned",
		CollectionName: "blog",
	})

	require.NoError(t, err)
	assert.True(t, ok)
	assert.Equal(t, "digest-blog", version)
}

func TestContentVersion_WrapsTheProviderErrorWithTheCollectionName(t *testing.T) {
	providerErr := errors.New("content unreadable")
	service := newVersionedTestService(t, func(context.Context, string, collection_dto.ContentSource) (string, error) {
		return "", providerErr
	})

	_, ok, err := service.ContentVersion(t.Context(), &collection_dto.CollectionDirectiveInfo{
		ProviderName:   "versioned",
		CollectionName: "blog",
	})

	require.ErrorIs(t, err, providerErr)
	assert.Contains(t, err.Error(), `"blog"`)
	assert.False(t, ok)
}
