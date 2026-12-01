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
	"testing"

	"github.com/stretchr/testify/assert"

	"piko.sh/piko/internal/coordinator/coordinator_dto"
)

func TestMarkReadyFor_IgnoresABuildOvertakenByInvalidate(t *testing.T) {
	t.Parallel()

	service := newTargetedTestService(&mockAnnotator{})
	request := coordinator_dto.NewFullBuild(preparedTestEntries(), "c").BuildRequest()
	result := styleResult(map[string][]string{"/project/pages/a.pk": {"/project/theme.css"}})
	staleCtx := withBuildEpoch(t.Context(), service.invalidationEpoch.Load())
	service.invalidationEpoch.Add(1)

	service.markReadyFor(staleCtx, result, request)

	assert.Empty(t, service.StyleImporters("/project/theme.css"), "a stale build must not record its stylesheet imports")
	_, ready := service.GetLastSuccessfulBuild()
	assert.False(t, ready, "nor mark itself ready")
}
