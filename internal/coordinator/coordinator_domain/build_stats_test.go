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
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/coordinator/coordinator_dto"
)

type collectedBuildStats struct {
	stats []coordinator_dto.BuildStats
	mu    sync.Mutex
}

func (c *collectedBuildStats) sink(stats coordinator_dto.BuildStats) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.stats = append(c.stats, stats)
}

func (c *collectedBuildStats) last(t *testing.T) coordinator_dto.BuildStats {
	t.Helper()
	c.mu.Lock()
	defer c.mu.Unlock()
	require.NotEmpty(t, c.stats)
	return c.stats[len(c.stats)-1]
}

func TestBuildStats_ReportedPerBuildThroughTheRequest(t *testing.T) {
	h, _, _ := newIndexedHarness(t)
	collected := &collectedBuildStats{}
	request := coordinator_dto.NewFullBuild([]annotator_dto.EntryPoint{{Path: "test-module/pages/index.pk", IsPage: true}}, "").
		WithBuildStatsSink(collected.sink)

	_, err := h.service.GetOrBuildProject(t.Context(), request)
	require.NoError(t, err)
	cold := collected.last(t)

	assert.Equal(t, 1, cold.Tier2Miss)
	assert.Equal(t, 1, cold.Tier1Miss)
	assert.Zero(t, cold.FilesWalked, "the source index answers without a walk")
	assert.Positive(t, cold.FilesRead)
	assert.Positive(t, cold.FilesHashed)

	h.cache.getError = nil
	_, err = h.service.GetOrBuildProject(t.Context(), request)
	require.NoError(t, err)
	warm := collected.last(t)

	assert.Zero(t, warm.FilesRead, "an unchanged build reads nothing")
	assert.Zero(t, warm.FilesHashed)
}

func newTestSnapshot(service *coordinatorService) *sourceSnapshot {
	return newSourceSnapshot(service.fsReader, time.Now())
}

func TestParsePKCalls_OnePerChangedContentPerBuild(t *testing.T) {
	if testing.Short() {
		t.Skip("type-checks a fixture module")
	}
	harness := newEntryReuseHarness(t)
	introspection := newMockIntrospectionCache()
	service := newCoordinatorService(harness.annotator, newMockCache(), introspection, harness.reader, harness.resolver, applyCoordinatorOptions())
	parses := func() uint64 { return harness.annotator.ParseStats().ParsePKCalls }
	tier1Entries := func() int {
		introspection.mu.Lock()
		defer introspection.mu.Unlock()
		return len(introspection.entries)
	}

	harness.build(t, service)
	assert.Equal(t, uint64(3), parses(), "a cold build parses each .pk once")

	steps := []struct {
		name         string
		path         string
		old          string
		replacement  string
		wantParses   uint64
		wantFastPath bool
	}{
		{name: "template edit", wantFastPath: true, wantParses: 1, path: "about.pk", old: "<p>This is the about page.</p>", replacement: "<p>Edited about page.</p>"},
		{name: "body-only script edit", wantFastPath: true, wantParses: 1, path: "about.pk", old: "    return piko.NoResponse{}", replacement: "    _ = props\n    return piko.NoResponse{}"},
		{name: "script interface edit", wantParses: 3, path: filepath.Join("partials", "header.pk"), old: "Title string `prop:\"title\"`", replacement: "Title string `prop:\"title\"`\n    Subtitle string `prop:\"subtitle\"`"},
		{name: "partial template edit", wantFastPath: true, wantParses: 3, path: filepath.Join("partials", "header.pk"), old: "<strong>{{ props.Title }}</strong>", replacement: "<em>{{ props.Title }}</em>"},
	}
	for _, step := range steps {
		before, entriesBefore := parses(), tier1Entries()
		harness.reader.edit(t, filepath.Join(harness.baseDir, step.path), step.old, step.replacement)
		harness.build(t, service)
		assert.Equal(t, step.wantParses, parses()-before, "%s: the changed content is parsed once for keys, graph and fast path, and each released template the build annotates once more", step.name)
		assert.Equal(t, step.wantFastPath, tier1Entries() == entriesBefore, "%s: fast path taken", step.name)
	}
	assert.Zero(t, service.FastPathFallbacks(), "every fast path admitted its edit")

	before := parses()
	harness.build(t, service)
	assert.Equal(t, before, parses(), "an unchanged rebuild parses nothing")

	require.Empty(t, harness.cache.Changed(), "no build wrote to a component shared through the component cache")
}

func TestAnnotationStats_CountEachStageOfAColdBuild(t *testing.T) {
	if testing.Short() {
		t.Skip("type-checks a fixture module")
	}
	harness := newEntryReuseHarness(t)
	service := newCoordinatorService(harness.annotator, newMockCache(), newMockIntrospectionCache(), harness.reader, harness.resolver, applyCoordinatorOptions())

	before := harness.annotator.AnnotationStats()
	harness.build(t, service)
	after := harness.annotator.AnnotationStats()

	assert.Equal(t, uint64(3), after.ParsePKCalls-before.ParsePKCalls)
	assert.Equal(t, uint64(1), after.TypeResolverBuilds-before.TypeResolverBuilds)
	assert.Positive(t, after.ComponentsVirtualised-before.ComponentsVirtualised)
	assert.Positive(t, after.Phase2Entries-before.Phase2Entries)
	assert.Positive(t, after.Phase1ProjectionComputations-before.Phase1ProjectionComputations)

	harness.build(t, service)
	again := harness.annotator.AnnotationStats()
	assert.Equal(t, after.TypeResolverBuilds, again.TypeResolverBuilds, "an unchanged rebuild is served from the cache")
}
