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
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/coordinator/coordinator_adapters"
	"piko.sh/piko/internal/coordinator/coordinator_domain"
	"piko.sh/safedisk"
)

func TestWithAnnotationCacheLimitsSetsTheStoreBounds(t *testing.T) {
	t.Parallel()

	limits := AnnotationCacheLimits{MaxEntries: 8, MaxTotalBytes: 1 << 20, MaxEntryBytes: 16}
	container := NewContainer(WithAnnotationCacheLimits(limits))
	assert.Equal(t, limits, container.annotationCacheLimits)
	assert.Len(t, container.annotationCacheLimits.storeOptions(), 3)
	assert.Empty(t, AnnotationCacheLimits{MaxEntries: -1}.storeOptions(), "zero and negative fields keep the defaults")

	entry := &coordinator_domain.PersistedAnnotationEntry{Result: &annotator_dto.AnnotationResult{AnnotatedAST: &ast_domain.TemplateAST{}}}
	for name, testCase := range map[string]struct {
		limits AnnotationCacheLimits
		stored bool
	}{
		"the defaults keep a small entry": {limits: AnnotationCacheLimits{}, stored: true},
		"a per-entry bound refuses it":    {limits: limits, stored: false},
	} {
		sandbox, err := safedisk.NewNoOpSandbox(t.TempDir(), safedisk.ModeReadWrite)
		require.NoError(t, err)
		t.Cleanup(func() { _ = sandbox.Close() })
		store, err := coordinator_adapters.NewDiskAnnotationEntryStore(sandbox, "test-build", testCase.limits.storeOptions()...)
		require.NoError(t, err, name)
		assert.Equal(t, testCase.stored, store.Store(t.Context(), "0a", entry) == nil, name)
	}
}

func TestAnnotationCacheLimits_FrameAndCompressionOptions(t *testing.T) {
	t.Parallel()

	limits := AnnotationCacheLimits{MaxStringBytes: 1 << 20, MaxDepth: 512, DisableCompression: true}

	assert.Equal(t, coordinator_adapters.FrameLimits{MaxStringBytes: 1 << 20, MaxDepth: 512}, limits.frameLimits())
	assert.Len(t, limits.storeOptions(), 1, "frame limits are registered at startup, so only compression remains")
	assert.Zero(t, AnnotationCacheLimits{}.frameLimits())
}

func TestEffectiveAnnotationCacheLimits_ReadsTheConfigUnlessSetInCode(t *testing.T) {
	t.Parallel()

	fromConfig := NewContainer()
	fromConfig.serverConfig.Build.AnnotationCacheMaxStringBytes = new(4096)
	fromConfig.serverConfig.Build.AnnotationCacheMaxDepth = new(64)
	fromConfig.serverConfig.Build.AnnotationCacheCompression = new(false)
	assert.Equal(t, AnnotationCacheLimits{MaxStringBytes: 4096, MaxDepth: 64, DisableCompression: true}, fromConfig.effectiveAnnotationCacheLimits())

	fromCode := NewContainer(WithAnnotationCacheLimits(AnnotationCacheLimits{MaxStringBytes: 1, MaxDepth: 2}))
	fromCode.serverConfig.Build.AnnotationCacheMaxStringBytes = new(4096)
	fromCode.serverConfig.Build.AnnotationCacheMaxDepth = new(-5)
	assert.Equal(t, AnnotationCacheLimits{MaxStringBytes: 1, MaxDepth: 2}, fromCode.effectiveAnnotationCacheLimits())

	defaults := NewContainer().effectiveAnnotationCacheLimits()
	assert.False(t, defaults.DisableCompression, "entries are compressed by default")
}
