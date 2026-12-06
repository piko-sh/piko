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

package coordinator_domain

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/coordinator/coordinator_dto"
	"piko.sh/safedisk"
)

type fakeContentVersion struct {
	version      atomic.Value
	contentRoots atomic.Value
	calls        atomic.Int64
}

func (f *fakeContentVersion) ContentVersion(_ context.Context, _ string, contentRoots []string) (string, error) {
	f.calls.Add(1)
	f.contentRoots.Store(contentRoots)
	version, ok := f.version.Load().(string)
	if !ok {
		return "", nil
	}
	return version, nil
}

func TestContentVersion_ChangesBothCacheKeys(t *testing.T) {
	h := newTestHarness(t)
	defer h.service.Shutdown(t.Context())
	content := &fakeContentVersion{}
	content.version.Store("one")
	h.service.contentVersion = content
	request := coordinator_dto.NewFullBuild([]annotator_dto.EntryPoint{{Path: "test-module/pages/index.pk", IsPage: true}}, "").BuildRequest()

	before, err := h.service.prepareSources(t.Context(), request)
	require.NoError(t, err)
	beforeTier1, err := h.service.calculateIntrospectionHash(t.Context(), request, before.snapshot)
	require.NoError(t, err)
	assert.Equal(t, int64(1), content.calls.Load(), "the digest is computed once per snapshot")

	content.version.Store("two")
	after, err := h.service.prepareSources(t.Context(), request)
	require.NoError(t, err)
	afterTier1, err := h.service.calculateIntrospectionHash(t.Context(), request, after.snapshot)
	require.NoError(t, err)

	assert.NotEqual(t, before.inputHash, after.inputHash, "a content edit misses Tier 2")
	assert.NotEqual(t, beforeTier1, afterTier1, "a content edit misses Tier 1, where collections are expanded")
}

const (
	externalContentComponent = `<template p-collection="docs" p-collection-source="content"><div></div></template>
<script type="application/x-go">
package main
import "github.com/example/docs/content"
</script>`
)

func newExternalContentHarness(t *testing.T) (*testHarness, *fakeContentVersion) {
	t.Helper()
	h := newTestHarness(t)
	t.Cleanup(func() { h.service.Shutdown(context.Background()) })
	baseDir := t.TempDir()
	componentPath := filepath.Join(baseDir, "pages", "docs.pk")
	require.NoError(t, os.MkdirAll(filepath.Dir(componentPath), 0o750))
	require.NoError(t, os.WriteFile(componentPath, []byte(externalContentComponent), 0o600))
	h.fsReader.setFile(componentPath, []byte(externalContentComponent))
	h.resolver.GetBaseDirFunc = func() string { return baseDir }
	sandbox, err := safedisk.NewNoOpSandbox(baseDir, safedisk.ModeReadOnly)
	require.NoError(t, err)
	h.service.baseDirSandbox = sandbox
	h.service.baseDirSandboxPath = baseDir
	content := &fakeContentVersion{}
	content.version.Store("one")
	h.service.contentVersion = content
	return h, content
}

func TestContentVersion_CoversCollectionsSourcedFromAModule(t *testing.T) {
	h, content := newExternalContentHarness(t)
	h.resolver.FindModuleBoundaryFunc = func(context.Context, string) (string, string, error) {
		return "github.com/example/docs", "content", nil
	}
	h.resolver.GetModuleDirFunc = func(context.Context, string) (string, error) {
		return "/modules/docs", nil
	}

	before, err := h.service.contentVersionOf(t.Context(), newSourceSnapshot(h.fsReader, h.service.clock.Now()), h.resolver)
	require.NoError(t, err)
	assert.Equal(t, []string{"/modules/docs/content"}, content.contentRoots.Load())

	content.version.Store("two")
	after, err := h.service.contentVersionOf(t.Context(), newSourceSnapshot(h.fsReader, h.service.clock.Now()), h.resolver)
	require.NoError(t, err)
	assert.NotEqual(t, before, after, "an edit to module-sourced collection content misses the cache")
}

func TestContentVersion_KeysAnUnresolvableContentModule(t *testing.T) {
	h, content := newExternalContentHarness(t)
	h.resolver.FindModuleBoundaryFunc = func(context.Context, string) (string, string, error) {
		return "", "", errors.New("module not found")
	}
	version, err := h.service.contentVersionOf(t.Context(), newSourceSnapshot(h.fsReader, h.service.clock.Now()), h.resolver)
	require.NoError(t, err)
	assert.Contains(t, version, "github.com/example/docs/content")
	assert.Empty(t, content.contentRoots.Load())
}
