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
package bootstrap

import (
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/collection/collection_domain"
	"piko.sh/piko/internal/markdown/markdown_testparser"
)

func TestResolveHybridCacheLimits(t *testing.T) {
	t.Parallel()

	defaults := NewContainer()
	assert.Equal(t, defaultHybridCacheMaxBytes, defaults.resolveHybridCacheMaxBytes())
	assert.Equal(t, defaultHybridCacheWriteExpiration, defaults.resolveHybridCacheWriteExpiration())

	overridden := NewContainer()
	overridden.hybridCacheMaxBytesOverride = 4096
	overridden.hybridCacheWriteExpirationOverride = 5 * time.Minute
	assert.Equal(t, uint64(4096), overridden.resolveHybridCacheMaxBytes())
	assert.Equal(t, 5*time.Minute, overridden.resolveHybridCacheWriteExpiration())
}

func TestHybridCacheValueWeigher(t *testing.T) {
	t.Parallel()

	value := collection_domain.HybridCacheValue{
		CurrentBlob:  []byte("abcd"),
		SnapshotBlob: []byte("ef"),
		CurrentETag:  "g",
		SnapshotETag: "hi",
	}

	assert.Equal(t, uint32(len("key")+4+2+1+2), hybridCacheValueWeigher("key", value))
}

func TestGetCollectionService(t *testing.T) {
	testCases := []struct {
		name    string
		options []Option
	}{
		{name: "without a markdown parser"},
		{name: "with a markdown parser", options: []Option{WithMarkdownParser(markdown_testparser.NewParser())}},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			directory := writeBuildTestProject(t, map[string]string{"content/post.md": "# Post\n"})
			container, _ := newBuildTestContainer(t, directory, testCase.options...)

			service, err := container.GetCollectionService()

			require.NoError(t, err)
			require.NotNil(t, service)
			again, err := container.GetCollectionService()
			require.NoError(t, err)
			assert.Same(t, service, again)
		})
	}
}

func TestGetCollectionService_WithoutACacheService(t *testing.T) {
	directory := writeBuildTestProject(t, nil)
	container, _ := newBuildTestContainer(t, directory)
	container.cacheOnce.Do(func() {})
	container.cacheErr = errors.New("cache unavailable")

	service, err := container.GetCollectionService()

	require.NoError(t, err)
	assert.NotNil(t, service)
}
