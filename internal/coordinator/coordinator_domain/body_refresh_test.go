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
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/coordinator/coordinator_dto"
)

func (h *entryReuseHarness) buildWithStats(t *testing.T, service *coordinatorService) (*annotator_dto.ProjectAnnotationResult, int, coordinator_dto.BuildStats) {
	t.Helper()
	var annotated atomic.Int64
	collected := &collectedBuildStats{}
	request := coordinator_dto.NewFullBuild(h.entries, "body-refresh-test").
		WithAnnotatedComponentSink(annotator_dto.AnnotatedComponentSink{
			Deliver: func(*annotator_dto.AnnotatedComponentEvent) { annotated.Add(1) },
		}).
		WithBuildStatsSink(collected.sink).
		BuildRequest()
	prepared, err := service.prepareSources(t.Context(), request)
	require.NoError(t, err)
	result, err := service.executeBuild(t.Context(), prepared.inputHash, request, prepared.loadContents, prepared.snapshot)
	require.NoError(t, err)
	require.NotNil(t, result)
	return result, int(annotated.Load()), collected.last(t)
}

func TestBodyRefresh_BodyEditHitsTier1AndMatchesAColdBuild(t *testing.T) {
	if testing.Short() {
		t.Skip("type-checks a fixture module")
	}
	harness := newEntryReuseHarness(t)
	service := harness.newCoordinator()

	_, cold, coldStats := harness.buildWithStats(t, service)
	require.Equal(t, 3, cold)
	require.Equal(t, 1, coldStats.Tier1Miss)

	harness.reader.edit(t, filepath.Join(harness.baseDir, "main.pk"), `Username: "Alice"`, `Username: "Bob"`)
	composed, edited, stats := harness.buildWithStats(t, service)

	assert.Equal(t, 1, stats.Tier1Hit, "a body-only script edit keeps the introspection")
	assert.Zero(t, stats.Tier1Miss)
	assert.Equal(t, 1, edited, "only the edited page is re-annotated")
	assertEquivalentToColdBuild(t, harness, composed)

	harness.reader.edit(t, filepath.Join(harness.baseDir, "main.pk"), "    Username string\n", "    Username string\n    Visits   int\n")
	rebuilt, _, interfaceStats := harness.buildWithStats(t, service)

	assert.Equal(t, 1, interfaceStats.Tier1Miss, "an interface edit rebuilds the introspection")
	assertEquivalentToColdBuild(t, harness, rebuilt)
}
