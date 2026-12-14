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
	"time"

	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/orchestrator/orchestrator_schema/task_config_pwk"
	"piko.sh/piko/internal/orchestrator/orchestrator_schema/task_data_pwk"
	"piko.sh/piko/internal/pwkframe"
	"piko.sh/piko/internal/pwkframe/pwkframetest"
)

func FuzzTaskDataCodecDecodeData(f *testing.F) {
	codec := TaskDataCodec{}
	withData, err := codec.EncodeData(map[string]any{
		"width":  int64(640),
		"ratio":  0.5,
		"tags":   []any{"a", "b"},
		"nested": map[string]any{"ok": true},
	})
	require.NoError(f, err)
	withoutData, err := codec.EncodeData(nil)
	require.NoError(f, err)
	pwkframetest.AddFuzzSeeds(f, withData, withoutData)

	f.Fuzz(func(t *testing.T, data []byte) {
		_, _ = codec.DecodeData(data)
		opened, openErr := task_data_pwk.OpenTaskDataLatest(data, pwkframe.EmbeddedLimits())
		if openErr == nil {
			_ = opened.Decode()
		}
	})
}

func FuzzTaskDataCodecDecodeConfig(f *testing.F) {
	codec := TaskDataCodec{}
	config, err := codec.EncodeConfig(TaskConfig{Timeout: time.Minute, MaxRetries: 3, Priority: PriorityHigh})
	require.NoError(f, err)
	pwkframetest.AddFuzzSeeds(f, config)

	f.Fuzz(func(t *testing.T, data []byte) {
		decoded, decodeErr := codec.DecodeConfig(data)
		if decodeErr != nil {
			require.Zero(t, decoded, "a failed decode returned a config")
		}
		opened, openErr := task_config_pwk.OpenTaskConfigLatest(data, pwkframe.EmbeddedLimits())
		if openErr == nil {
			_ = opened.Decode()
		}
	})
}

func FuzzEventUnmarshal(f *testing.F) {
	event := Event{Type: "workflow.completed", Payload: map[string]any{"workflowId": "workflow-fuzz", "attempt": int64(2)}}
	frame, err := event.Marshal()
	require.NoError(f, err)
	pwkframetest.AddFuzzSeeds(f, frame)

	f.Fuzz(func(t *testing.T, data []byte) {
		var decoded Event
		if decodeErr := decoded.Unmarshal(data); decodeErr != nil {
			require.Zero(t, decoded, "a failed decode changed the event")
		}
		opened, openErr := task_data_pwk.OpenEventLatest(data, pwkframe.EmbeddedLimits())
		if openErr == nil {
			_ = opened.Decode()
		}
	})
}
