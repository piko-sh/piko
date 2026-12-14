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

package orchestrator_domain

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/periwinkle/wire"

	"piko.sh/piko/internal/orchestrator/orchestrator_schema/task_data_pwk"
)

func TestUnconfiguredEventsEnforceTheirPreset(t *testing.T) {
	resetFrameLimits()
	t.Cleanup(resetFrameLimits)

	unsealed, err := task_data_pwk.EncodeEvent(nil, &task_data_pwk.Event{Type: "x"}, wire.WithEncodeLimits(wire.VerifyLimits{}))
	require.NoError(t, err)
	_, err = task_data_pwk.OpenEventLatest(unsealed, new(wire.DefaultVerifyLimits()))
	require.NoError(t, err, "the standard limits accept an event without a checksum")

	var event Event
	require.ErrorIs(t, event.Unmarshal(unsealed), ErrInvalidEvent, "an unconfigured package still requires a checksum")
	assert.Equal(t, TaskDataCodec{}.FrameDepth(), taskDataDefault.Limits().MaxDepth)
	assert.Equal(t, uint64(DefaultMaxTaskConfigBytes), taskConfigDefault.Limits().MaxBytes)
}

func TestConfigureFrameLimitsAppliesTheTaskDataLimits(t *testing.T) {
	t.Cleanup(resetFrameLimits)

	ConfigureFrameLimits(TaskDataCodec{MaxDataBytes: 1 << 30, MaxConfigBytes: 8192, MaxDataDepth: 8})

	assert.Equal(t, uint64(1<<30), taskDataDefault.Limits().MaxBytes)
	assert.Equal(t, uint32(9), taskDataDefault.Limits().MaxDepth)
	assert.Equal(t, uint64(8192), taskConfigDefault.Limits().MaxBytes)
	assert.True(t, eventDefault.Limits().RequireChecksum, "events keep their own limits")
}

func resetFrameLimits() {
	taskDataDefault.Reset()
	taskConfigDefault.Reset()
	eventDefault.Reset()
}
