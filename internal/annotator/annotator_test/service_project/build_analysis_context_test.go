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

package service_project_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/piko/internal/annotator/annotator_domain"
)

func TestBuildAnalysisContext_ScopesEachBlockAndCollectsEachSchemaOnce(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping annotator service project integration tests in short mode")
	}
	project := newSrcsetProject(t)
	var stats []annotator_domain.BuildAnalysisStats

	result := project.annotate(t, annotator_domain.WithBuildAnalysisStatsSink(func(reported annotator_domain.BuildAnalysisStats) {
		stats = append(stats, reported)
	}))

	require.Len(t, stats, 1)
	assert.Len(t, result.ComponentResults, 3)
	assert.Equal(t, 3, stats[0].ScopedStyleBlocks)
	assert.Equal(t, 1, stats[0].PropSchemas)
	for _, page := range []string{"main.pk", "other.pk"} {
		pageResult := result.ComponentResults[project.hashedName(t, result, page)]
		assert.Contains(t, pageResult.StyleBlock, ".hero", page)
	}
}
