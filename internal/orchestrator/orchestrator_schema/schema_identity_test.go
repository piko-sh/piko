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

package orchestrator_schema

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"piko.sh/piko/internal/orchestrator/orchestrator_schema/task_config_pwk"
	"piko.sh/piko/internal/orchestrator/orchestrator_schema/task_data_pwk"
)

const (
	pinnedTaskConfigV1CompatibilityID uint64 = 0x69a9ad80641aecae
	pinnedTaskDataV1CompatibilityID   uint64 = 0xbeb06bdd762e89f0
)

func TestTaskConfigV1CompatibilityIDIsPinned(t *testing.T) {
	t.Parallel()

	assert.Equal(t, pinnedTaskConfigV1CompatibilityID, task_config_pwk.ExpectedTaskConfigV1SchemaCompatibilityID,
		"task_config/v1_init.pwk changed incompatibly; add a new lineage revision instead")
}

func TestTaskDataV1CompatibilityIDIsPinned(t *testing.T) {
	t.Parallel()

	assert.Equal(t, pinnedTaskDataV1CompatibilityID, task_data_pwk.ExpectedTaskDataV1SchemaCompatibilityID,
		"task_data/v1_init.pwk changed incompatibly; add a new lineage revision instead")
	assert.Equal(t, pinnedTaskDataV1CompatibilityID, task_data_pwk.ExpectedEventV1SchemaCompatibilityID,
		"the event root shares the task_data revision identity")
}
