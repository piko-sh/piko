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

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/periwinkle/wire"
	"piko.sh/piko/internal/orchestrator/orchestrator_schema/task_config_pwk"
	"piko.sh/piko/internal/orchestrator/orchestrator_schema/task_data_pwk"
	"piko.sh/piko/internal/pwkvalue"
)

func TestEventRoundTrip(t *testing.T) {
	t.Parallel()

	event := Event{Type: EventType("task.completed"), Payload: map[string]any{"taskID": "t1", "attempt": int64(2)}}
	frame, err := event.Marshal()
	require.NoError(t, err)

	var decoded Event
	require.NoError(t, decoded.Unmarshal(frame))
	assert.Equal(t, event, decoded)

	empty := Event{Type: EventType("tick"), Payload: nil}
	frame, err = empty.Marshal()
	require.NoError(t, err)
	var decodedEmpty Event
	require.NoError(t, decodedEmpty.Unmarshal(frame))
	assert.Equal(t, empty, decodedEmpty)
}

func TestEventUnmarshalRejectsMalformedEvents(t *testing.T) {
	t.Parallel()

	var event Event
	require.ErrorIs(t, event.Unmarshal([]byte("{}")), ErrInvalidEvent)

	frame, err := task_data_pwk.EncodeEvent(nil, &task_data_pwk.Event{Type: "x", Payload: new(wire.StringValue("text"))}, wire.WithChecksum(true))
	require.NoError(t, err)
	err = event.Unmarshal(frame)
	require.ErrorIs(t, err, ErrInvalidEvent)
	require.ErrorIs(t, err, pwkvalue.ErrNotMap)

	unsealed, err := task_data_pwk.EncodeEvent(nil, &task_data_pwk.Event{Type: "x"}, wire.WithEncodeLimits(wire.VerifyLimits{}))
	require.NoError(t, err)
	require.ErrorIs(t, event.Unmarshal(unsealed), ErrInvalidEvent, "events must carry a checksum")
}

func TestEventMarshalRejectsUnsupportedPayloads(t *testing.T) {
	t.Parallel()

	event := Event{Type: "bad", Payload: map[string]any{"channel": make(chan int)}}
	_, err := event.Marshal()
	require.ErrorIs(t, err, wire.ErrValueUnsupported)
}

func TestTaskDataRoundTrip(t *testing.T) {
	t.Parallel()

	data := map[string]any{"artefactID": "a", "attempt": 3, "at": time.Unix(5, 0).UTC()}
	encoded, err := TaskDataCodec{}.EncodeData(data)
	require.NoError(t, err)
	decoded, err := TaskDataCodec{}.DecodeData(encoded)
	require.NoError(t, err)
	assert.Equal(t, map[string]any{"artefactID": "a", "attempt": int64(3), "at": time.Unix(5, 0).UTC()}, decoded)

	encodedNil, err := TaskDataCodec{}.EncodeData(nil)
	require.NoError(t, err)
	assert.NotEmpty(t, encodedNil, "a nil map still encodes as a frame")
	decodedNil, err := TaskDataCodec{}.DecodeData(encodedNil)
	require.NoError(t, err)
	assert.Nil(t, decodedNil)

	decodedEmpty, err := TaskDataCodec{}.DecodeData(nil)
	require.NoError(t, err)
	assert.Nil(t, decodedEmpty)

	_, err = TaskDataCodec{}.EncodeData(map[string]any{"bad": func() {}})
	require.ErrorIs(t, err, wire.ErrValueUnsupported)
	_, err = TaskDataCodec{}.DecodeData([]byte("{}"))
	require.ErrorIs(t, err, ErrInvalidTaskData)
}

func TestTaskDataCodecAppliesLimits(t *testing.T) {
	t.Parallel()

	nested := map[string]any{"a": map[string]any{"b": map[string]any{"c": int64(1)}}}
	_, err := TaskDataCodec{MaxDataDepth: 2}.EncodeData(nested)
	require.ErrorIs(t, err, wire.ErrValueTooDeep)

	_, err = TaskDataCodec{MaxDataValues: 2}.EncodeData(map[string]any{"a": int64(1), "b": int64(2)})
	require.ErrorIs(t, err, wire.ErrValueTooManyNodes)

	_, err = TaskDataCodec{MaxDataBytes: 64}.EncodeData(map[string]any{"text": string(make([]byte, 256))})
	require.ErrorIs(t, err, wire.ErrLimitExceeded)

	encoded, err := TaskDataCodec{}.EncodeData(nested)
	require.NoError(t, err)
	_, err = TaskDataCodec{MaxDataDepth: 2}.DecodeData(encoded)
	require.ErrorIs(t, err, ErrInvalidTaskData)
}

func TestTaskDataCodecFrameLimits(t *testing.T) {
	t.Parallel()

	assert.Equal(t, uint32(DefaultMaxTaskDataDepth+1), TaskDataCodec{}.FrameDepth())
	assert.Equal(t, uint32(9), TaskDataCodec{MaxDataDepth: 8}.FrameDepth())
	assert.Equal(t, uint64(DefaultMaxTaskDataValues*2), TaskDataCodec{}.FrameRecords())
	assert.Equal(t, uint64(10), TaskDataCodec{MaxDataValues: 5}.FrameRecords())
	assert.Len(t, TaskDataCodec{}.ValueOptions(), 2)
}

func TestTaskDataCodecDataValueAndMap(t *testing.T) {
	t.Parallel()

	value, err := TaskDataCodec{}.DataValue(nil)
	require.NoError(t, err)
	assert.Nil(t, value)

	data, err := TaskDataCodec{}.DataMap(wire.ValueView{})
	require.NoError(t, err)
	assert.Nil(t, data)

	frame, err := task_data_pwk.EncodeTaskData(nil, &task_data_pwk.TaskData{Data: new(wire.IntValue(1))}, wire.WithChecksum(true))
	require.NoError(t, err)
	_, err = TaskDataCodec{}.DecodeData(frame)
	require.ErrorIs(t, err, ErrInvalidTaskData)
	require.ErrorIs(t, err, pwkvalue.ErrNotMap)
}

func TestTaskConfigRoundTrip(t *testing.T) {
	t.Parallel()

	config := TaskConfig{Timeout: 3 * time.Second, MaxRetries: 4, Priority: PriorityHigh}
	encoded, err := TaskDataCodec{}.EncodeConfig(config)
	require.NoError(t, err)
	decoded, err := TaskDataCodec{}.DecodeConfig(encoded)
	require.NoError(t, err)
	assert.Equal(t, config, decoded)

	_, err = TaskDataCodec{}.DecodeConfig([]byte(`{"max_retries":2}`))
	require.ErrorIs(t, err, ErrInvalidTaskConfig)
	payload, err := TaskDataCodec{}.EncodeData(map[string]any{})
	require.NoError(t, err)
	_, err = TaskDataCodec{}.DecodeConfig(payload)
	require.ErrorIs(t, err, ErrInvalidTaskConfig, "a payload frame is not a config")
}

func TestTaskColumnFramesUseCompactLayouts(t *testing.T) {
	t.Parallel()

	config, err := TaskDataCodec{}.EncodeConfig(TaskConfig{Timeout: time.Minute, MaxRetries: 3})
	require.NoError(t, err)
	_, configHeader, err := task_config_pwk.DetectTaskConfigRevision(config, nil)
	require.NoError(t, err)
	assert.NotZero(t, configHeader.Flags&wire.FlagShortHeader)
	assert.NotZero(t, configHeader.Flags&wire.FlagCompactRoot)
	assert.Equal(t, task_config_pwk.ExpectedTaskConfigSchemaCompatibilityID, configHeader.SchemaCompatibilityID)

	data, err := TaskDataCodec{}.EncodeData(map[string]any{"k": "v"})
	require.NoError(t, err)
	_, dataHeader, err := task_data_pwk.DetectTaskDataRevision(data, nil)
	require.NoError(t, err)
	assert.NotZero(t, dataHeader.Flags&wire.FlagShortHeader)

	event := Event{Type: "tick"}
	frame, err := event.Marshal()
	require.NoError(t, err)
	_, eventHeader, err := task_data_pwk.DetectEventRevision(frame, nil)
	require.NoError(t, err)
	assert.Zero(t, eventHeader.Flags&wire.FlagShortHeader, "events keep the full header and checksum")
}
