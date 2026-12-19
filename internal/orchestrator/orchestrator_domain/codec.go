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
	"cmp"
	"errors"
	"fmt"
	"time"

	"piko.sh/periwinkle/wire"
	"piko.sh/piko/internal/orchestrator/orchestrator_schema/task_config_pwk"
	"piko.sh/piko/internal/orchestrator/orchestrator_schema/task_data_pwk"
	"piko.sh/piko/internal/pwkvalue"
	"piko.sh/safeconv"
)

const (
	// DefaultMaxTaskDataBytes bounds an encoded payload, result or event unless
	// TaskDataCodec sets another limit.
	DefaultMaxTaskDataBytes int64 = 64 << 20

	// DefaultMaxTaskDataDepth bounds how deeply the lists and maps of a payload, result or
	// event nest unless TaskDataCodec sets another limit.
	DefaultMaxTaskDataDepth = wire.DefaultValueMaxDepth

	// DefaultMaxTaskDataValues bounds the values in a payload, result or event unless
	// TaskDataCodec sets another limit.
	DefaultMaxTaskDataValues = wire.DefaultValueMaxNodes

	// DefaultMaxTaskConfigBytes bounds an encoded task config unless TaskDataCodec sets
	// another limit.
	DefaultMaxTaskConfigBytes int64 = 4096

	// frameRecordsPerValue allows one node and one map entry per value.
	frameRecordsPerValue = 2

	// frameRecordAllowance covers the records of a frame that are not part of its values,
	// such as the root record.
	frameRecordAllowance = 8

	// wrappedErrorFormat wraps a cause error inside a sentinel error.
	wrappedErrorFormat = "%w: %w"
)

var (
	// ErrInvalidEvent reports bytes that do not hold an encoded event.
	ErrInvalidEvent = errors.New("orchestrator: invalid encoded event")

	// ErrInvalidTaskConfig reports bytes that do not hold an encoded task config.
	ErrInvalidTaskConfig = errors.New("orchestrator: invalid encoded task config")

	// ErrInvalidTaskData reports bytes that do not hold an encoded payload or result.
	ErrInvalidTaskData = errors.New("orchestrator: invalid encoded task data")

	// eventCodec converts event payloads with the default task data limits.
	eventCodec = TaskDataCodec{}

	// eventEncodeOptions adds a checksum to events sent between processes.
	eventEncodeOptions = wire.ApplyEncodeOptions(wire.WithChecksum(true))
)

// Marshal encodes the event as a checksummed Periwinkle frame.
//
// Returns []byte which holds the encoded event.
// Returns error when the payload or event cannot be encoded.
func (e *Event) Marshal() ([]byte, error) {
	payload, err := pwkvalue.FromMap(e.Payload, eventCodec.ValueOptions()...)
	if err != nil {
		return nil, fmt.Errorf("encoding event %s payload: %w", e.Type, err)
	}
	eventDefault.Ensure()
	frame, err := task_data_pwk.EncodeEventWithOptions(nil, &task_data_pwk.Event{Type: string(e.Type), Payload: payload}, eventEncodeOptions)
	if err != nil {
		return nil, fmt.Errorf("encoding event %s: %w", e.Type, err)
	}
	return frame, nil
}

// Unmarshal replaces the event only after decoding the frame and its payload.
//
// Takes data ([]byte) which holds the encoded event.
//
// Returns error which wraps ErrInvalidEvent for an invalid frame or payload.
func (e *Event) Unmarshal(data []byte) error {
	eventDefault.Ensure()
	view, err := task_data_pwk.OpenEventLatest(data, nil)
	if err != nil {
		return fmt.Errorf(wrappedErrorFormat, ErrInvalidEvent, err)
	}
	payloadView, _ := view.Payload()
	payload, err := pwkvalue.ToMap(payloadView, eventCodec.ValueOptions()...)
	if err != nil {
		return fmt.Errorf("%w: payload: %w", ErrInvalidEvent, err)
	}
	e.Type = EventType(view.Type())
	e.Payload = payload
	return nil
}

// TaskDataCodec encodes and decodes task payloads, results and configs.
//
// Non-positive limits use the defaults. Database columns use separate frames
// with a compatibility ID and no checksum. MaxDataBytes applies to each payload
// and result separately. The persistence log's record limit covers the payload,
// result and rerun payload together.
type TaskDataCodec struct {
	// MaxDataBytes limits each encoded payload or result to 64 MiB by default.
	MaxDataBytes int64

	// MaxConfigBytes limits each encoded task config to 4 KiB by default.
	MaxConfigBytes int64

	// MaxDataDepth limits the nesting depth of lists and maps in a payload or result.
	MaxDataDepth int

	// MaxDataValues limits the number of values in a payload or result.
	MaxDataValues int
}

// EncodeData encodes a task payload or result as a short-header frame of its own. A nil
// map encodes as a frame without data, so the result is never empty.
//
// Takes data (map[string]any) which is the payload or result.
//
// Returns []byte which holds the encoding.
// Returns error when a value has no dynamic value form or a limit is exceeded.
func (c TaskDataCodec) EncodeData(data map[string]any) ([]byte, error) {
	value, err := c.DataValue(data)
	if err != nil {
		return nil, err
	}
	taskDataDefault.Ensure()
	frame, err := task_data_pwk.EncodeTaskData(nil, &task_data_pwk.TaskData{Data: value}, wire.WithShortHeader(true))
	if err != nil {
		return nil, fmt.Errorf("encoding task data: %w", err)
	}
	if maxBytes := c.maxDataBytes(); uint64(len(frame)) > maxBytes {
		return nil, fmt.Errorf("encoding task data: %w: %d bytes, limit %d", wire.ErrLimitExceeded, len(frame), maxBytes)
	}
	return frame, nil
}

// DecodeData decodes a task payload or result.
//
// Takes data ([]byte) which holds a task data frame or an empty slice.
//
// Returns map[string]any which is nil for empty input or an absent or null payload.
// Returns error which wraps ErrInvalidTaskData for a malformed frame, a non-map
// payload or a limit violation.
func (c TaskDataCodec) DecodeData(data []byte) (map[string]any, error) {
	if len(data) == 0 {
		return nil, nil
	}
	if maxBytes := c.maxDataBytes(); uint64(len(data)) > maxBytes {
		return nil, fmt.Errorf("%w: %w: %d bytes, limit %d", ErrInvalidTaskData, wire.ErrLimitExceeded, len(data), maxBytes)
	}
	taskDataDefault.Ensure()
	view, err := task_data_pwk.OpenTaskDataLatest(data, nil)
	if err != nil {
		return nil, fmt.Errorf(wrappedErrorFormat, ErrInvalidTaskData, err)
	}
	value, _ := view.Data()
	return c.DataMap(value)
}

// DataValue converts a payload or result to a dynamic value.
//
// Takes data (map[string]any) which is the payload or result.
//
// Returns *wire.Value which holds the map, or nil for a nil map.
// Returns error when a type is unsupported or the depth or value count exceeds its limit.
func (c TaskDataCodec) DataValue(data map[string]any) (*wire.Value, error) {
	value, err := pwkvalue.FromMap(data, c.ValueOptions()...)
	if err != nil {
		return nil, fmt.Errorf("encoding task data: %w", err)
	}
	return value, nil
}

// DataMap reads a task payload or result from a verified dynamic value.
//
// Takes value (wire.ValueView) which holds the data or a zero view for an absent field.
//
// Returns map[string]any which is nil for an absent or null field.
// Returns error which wraps ErrInvalidTaskData for a non-map field or a limit
// violation.
func (c TaskDataCodec) DataMap(value wire.ValueView) (map[string]any, error) {
	data, err := pwkvalue.ToMap(value, c.ValueOptions()...)
	if err != nil {
		return nil, fmt.Errorf(wrappedErrorFormat, ErrInvalidTaskData, err)
	}
	return data, nil
}

// EncodeConfig encodes a task config as a short-header frame with a compact root.
//
// Takes config (TaskConfig) which is the config.
//
// Returns []byte which holds the encoding.
// Returns error when the config cannot be encoded.
func (c TaskDataCodec) EncodeConfig(config TaskConfig) ([]byte, error) {
	taskConfigDefault.Ensure()
	frame, err := task_config_pwk.EncodeTaskConfig(nil, &task_config_pwk.TaskConfig{
		TimeoutNanoseconds: int64(config.Timeout),
		MaxRetries:         int64(config.MaxRetries),
		Priority:           int64(config.Priority),
	}, wire.WithShortHeader(true), wire.WithCompactRoot(true))
	if err != nil {
		return nil, fmt.Errorf("encoding task config: %w", err)
	}
	if maxBytes := c.maxConfigBytes(); uint64(len(frame)) > maxBytes {
		return nil, fmt.Errorf("encoding task config: %w: %d bytes, limit %d", wire.ErrLimitExceeded, len(frame), maxBytes)
	}
	return frame, nil
}

// DecodeConfig decodes a task configuration.
//
// Takes data ([]byte) which holds the configuration frame.
//
// Returns TaskConfig which holds the timeout, retry limit and priority.
// Returns error which wraps ErrInvalidTaskConfig for an invalid or oversized frame.
func (c TaskDataCodec) DecodeConfig(data []byte) (TaskConfig, error) {
	if maxBytes := c.maxConfigBytes(); uint64(len(data)) > maxBytes {
		return TaskConfig{}, fmt.Errorf("%w: %w: %d bytes, limit %d", ErrInvalidTaskConfig, wire.ErrLimitExceeded, len(data), maxBytes)
	}
	taskConfigDefault.Ensure()
	view, err := task_config_pwk.OpenTaskConfigLatest(data, nil)
	if err != nil {
		return TaskConfig{}, fmt.Errorf(wrappedErrorFormat, ErrInvalidTaskConfig, err)
	}
	return TaskConfig{
		Timeout:    time.Duration(view.TimeoutNanoseconds()),
		MaxRetries: safeconv.Int64ToInt(view.MaxRetries()),
		Priority:   TaskPriority(safeconv.Int64ToInt(view.Priority())),
	}, nil
}

// ValueOptions returns the conversion limits for payloads and results.
//
// Returns []wire.ValueOption which bound the depth and the number of values.
func (c TaskDataCodec) ValueOptions() []wire.ValueOption {
	return []wire.ValueOption{
		wire.WithValueMaxDepth(c.maxDepth()),
		wire.WithValueMaxNodes(c.maxValues()),
	}
}

// FrameDepth allows one extra level for the innermost value in a frame.
//
// Returns uint32 which is the converted nesting limit plus one.
func (c TaskDataCodec) FrameDepth() uint32 {
	return safeconv.IntToUint32(c.maxDepth()) + 1
}

// FrameRecords allows a node and a map entry for each payload or result value.
//
// Returns uint64 which is twice the value limit.
func (c TaskDataCodec) FrameRecords() uint64 {
	return safeconv.IntToUint64(c.maxValues()) * frameRecordsPerValue
}

// maxDepth returns the depth limit, or the default when it is not set.
//
// Returns int which is the limit.
func (c TaskDataCodec) maxDepth() int {
	if c.MaxDataDepth > 0 {
		return c.MaxDataDepth
	}
	return DefaultMaxTaskDataDepth
}

// maxValues returns the value limit, or the default when it is not set.
//
// Returns int which is the limit.
func (c TaskDataCodec) maxValues() int {
	if c.MaxDataValues > 0 {
		return c.MaxDataValues
	}
	return DefaultMaxTaskDataValues
}

// maxDataBytes returns the payload and result size limit, or the default when it is not
// set.
//
// Returns uint64 which is the limit.
func (c TaskDataCodec) maxDataBytes() uint64 {
	return safeconv.Int64ToUint64(cmp.Or(max(c.MaxDataBytes, 0), DefaultMaxTaskDataBytes))
}

// maxConfigBytes returns the config size limit, or the default when it is not set.
//
// Returns uint64 which is the limit.
func (c TaskDataCodec) maxConfigBytes() uint64 {
	return safeconv.Int64ToUint64(cmp.Or(max(c.MaxConfigBytes, 0), DefaultMaxTaskConfigBytes))
}

// dataLimits returns the verification limits for a payload or result frame. The reader
// still checks the schema's compatibility ID, which the short header carries.
//
// Returns *wire.VerifyLimits which bounds the frame.
func (c TaskDataCodec) dataLimits() *wire.VerifyLimits {
	return new(wire.DefaultVerifyLimits(c.dataLimitOptions()...))
}

// dataLimitOptions returns the size, depth and record limits of a payload, result or
// event frame.
//
// Returns []wire.VerifyOption which apply the limits.
func (c TaskDataCodec) dataLimitOptions() []wire.VerifyOption {
	return []wire.VerifyOption{
		wire.WithMaxBytes(c.maxDataBytes()),
		wire.WithMaxDepth(c.FrameDepth()),
		wire.WithMaxRecordsTotal(c.FrameRecords() + frameRecordAllowance),
	}
}

// configLimits returns the verification limits for configs.
//
// Returns *wire.VerifyLimits which bounds a config frame.
func (c TaskDataCodec) configLimits() *wire.VerifyLimits {
	return new(wire.DefaultVerifyLimits(wire.WithMaxBytes(c.maxConfigBytes())))
}
