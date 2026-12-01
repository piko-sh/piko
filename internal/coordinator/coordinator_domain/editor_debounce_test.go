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
	"io/fs"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/coordinator/coordinator_dto"
	"piko.sh/piko/internal/cssinliner"
	"piko.sh/piko/internal/resolver/resolver_domain"
	"piko.sh/piko/wdk/clock"
	"piko.sh/safedisk"
)

var (
	errSupersededByEdit = errors.New("analysis superseded by newer document version")
)

type causeReturningFSReader struct{}

func (causeReturningFSReader) ReadFile(ctx context.Context, _ string) ([]byte, error) {
	if cause := context.Cause(ctx); cause != nil {
		return nil, cause
	}
	return []byte("<template></template>"), nil
}

func (causeReturningFSReader) StatFile(ctx context.Context, filePath string) (fs.FileInfo, error) {
	if cause := context.Cause(ctx); cause != nil {
		return nil, cause
	}
	return cssinliner.NewMemoryFileInfo(filePath, []byte("<template></template>")), nil
}

func TestDebounceFor_EditorAnalysesUseTheEditorDebounce(t *testing.T) {
	t.Parallel()

	service := newCoordinatorService(&mockAnnotator{}, newMockCache(), newMockIntrospectionCache(), nil, nil,
		applyCoordinatorOptions(WithDebounceDuration(750*time.Millisecond), WithEditorDebounceDuration(40*time.Millisecond)))
	entries := []annotator_dto.EntryPoint{{Path: "m/pages/index.pk", IsPage: true}}

	assert.Equal(t, 40*time.Millisecond, service.debounceFor(coordinator_dto.NewEditorAnalysis(entries, nil, "open").BuildRequest()))
	assert.Equal(t, 40*time.Millisecond, service.debounceFor(coordinator_dto.NewEditorTargetedAnalysis(entries, entries, nil, "edit").BuildRequest()))
	assert.Equal(t, 750*time.Millisecond, service.debounceFor(coordinator_dto.NewFullBuild(entries, "build").BuildRequest()))
	assert.Equal(t, 750*time.Millisecond, service.debounceFor(nil))
}

func TestWithEditorDebounceDuration_AcceptsZeroAndIgnoresNegative(t *testing.T) {
	t.Parallel()

	assert.Equal(t, defaultEditorDebounceDuration, applyCoordinatorOptions().editorDebounceDuration)
	assert.Zero(t, applyCoordinatorOptions(WithEditorDebounceDuration(0)).editorDebounceDuration)
	assert.Equal(t, defaultEditorDebounceDuration, applyCoordinatorOptions(WithEditorDebounceDuration(-time.Second)).editorDebounceDuration)
}

func TestWakeBuildLoop_AnEditorAnalysisInTheWindowWaitsOnlyTheEditorDebounce(t *testing.T) {
	t.Parallel()

	mockClock := clock.NewMockClock(time.Unix(1_000, 0))
	service := newCoordinatorService(&mockAnnotator{}, newMockCache(), newMockIntrospectionCache(), nil, nil,
		applyCoordinatorOptions(withClock(mockClock), WithDebounceDuration(750*time.Millisecond), WithEditorDebounceDuration(100*time.Millisecond)))
	lane := newBuildLane(service, "")
	entries := []annotator_dto.EntryPoint{{Path: "m/pages/index.pk", IsPage: true}}
	editor := coordinator_dto.NewEditorTargetedAnalysis(entries, entries, nil, "edit").BuildRequest()

	lane.wakeBuildLoop(t.Context(), service.debounceFor(editor))
	require.Len(t, lane.rebuildSignal, 1, "the first editor analysis starts at once")
	<-lane.rebuildSignal

	mockClock.Advance(30 * time.Millisecond)
	lane.wakeBuildLoop(t.Context(), service.debounceFor(editor))
	assert.Empty(t, lane.rebuildSignal, "an analysis inside the window waits")

	mockClock.Advance(100 * time.Millisecond)
	assert.Len(t, lane.rebuildSignal, 1, "the trailing editor analysis starts after the editor debounce, not the build debounce")
	lane.stopDebounce()
}

func TestCalculateHashForBuild_ReportsACancelledCallerAsCancelled(t *testing.T) {
	t.Parallel()

	sandbox := safedisk.NewMockSandbox("/project", safedisk.ModeReadOnly)
	sandbox.AddFile("pages/index.pk", []byte("<template></template>"))
	service := newCoordinatorService(
		&mockAnnotator{},
		newMockCache(),
		newMockIntrospectionCache(),
		causeReturningFSReader{},
		&resolver_domain.MockResolver{
			GetBaseDirFunc:    func() string { return "/project" },
			GetModuleNameFunc: func() string { return "test-module" },
			ResolvePKPathFunc: func(_ context.Context, importPath string, _ string) (string, error) {
				if after, ok := strings.CutPrefix(importPath, "test-module/"); ok {
					return filepath.Join("/project", after), nil
				}
				return importPath, nil
			},
			ConvertEntryPointPathToManifestKeyFunc: func(path string) string { return path },
		},
		applyCoordinatorOptions(WithBaseDirSandbox(sandbox)),
	)
	ctx, cancel := context.WithCancelCause(t.Context())
	cancel(errSupersededByEdit)
	entryPoints := []annotator_dto.EntryPoint{{Path: "test-module/pages/index.pk", IsPage: true}}

	_, err := service.calculateHashForBuild(ctx, noopSpan(), requestWithEntryPoints(&coordinator_dto.BuildRequest{}, entryPoints))

	require.Error(t, err)
	assert.ErrorIs(t, err, context.Canceled, "a superseded caller is told it was cancelled, not that the build failed")
}
