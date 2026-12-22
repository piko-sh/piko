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

package persistence

import (
	"errors"
	"fmt"
	"time"

	"piko.sh/periwinkle/wire"
	"piko.sh/piko/internal/orchestrator/orchestrator_domain"
	"piko.sh/piko/internal/persistence/persistence_schema/wal_records_pwk"
	"piko.sh/piko/internal/registry/registry_dto"
	"piko.sh/piko/internal/registry/registry_schema"
	"piko.sh/piko/internal/wal/wal_domain"
	"piko.sh/safeconv"
)

const (
	// DefaultMaxRecordBytes bounds a stored artefact or task record unless the codec sets
	// another limit.
	DefaultMaxRecordBytes int64 = 64 << 20

	// taskValueFields counts the payload, result and rerun payload in a task record.
	taskValueFields = 3

	// taskRecordDepth counts the task and its nested rerun before any payloads.
	taskRecordDepth = 2

	// taskRecordAllowance reserves space for records outside the dynamic fields.
	taskRecordAllowance = 8
)

var (
	// errNilArtefact is returned when a nil artefact is encoded.
	errNilArtefact = errors.New("encoding artefact: artefact is nil")

	// errInvalidRecord is returned when stored bytes do not hold a valid record.
	errInvalidRecord = errors.New("invalid write-ahead log record")

	_ wal_domain.KeyCodec[string] = StringKeyCodec{}

	_ wal_domain.ValueCodec[*registry_dto.ArtefactMeta] = ArtefactMetaCodec{}

	_ wal_domain.ValueCodec[*orchestrator_domain.Task] = TaskCodec{}

	// recordEncodeOptions enables a checksum on each write-ahead log record.
	recordEncodeOptions = wire.ApplyEncodeOptions(wire.WithChecksum(true))
)

// StringKeyCodec implements wal_domain.KeyCodec for string keys. Uses simple byte
// conversion for minimal overhead.
type StringKeyCodec struct{}

// EncodeKey converts a string key to bytes.
//
// Takes key (string) which is the key to encode.
//
// Returns []byte which is the encoded key.
// Returns error which is always nil.
func (StringKeyCodec) EncodeKey(key string) ([]byte, error) {
	return []byte(key), nil
}

// AppendKey appends a string key's bytes to a buffer.
//
// Takes buffer ([]byte) which is the encoding so far.
// Takes key (string) which is the key to encode.
//
// Returns []byte which is the extended encoding.
// Returns error which is always nil.
func (StringKeyCodec) AppendKey(buffer []byte, key string) ([]byte, error) {
	return append(buffer, key...), nil
}

// DecodeKey converts bytes back to a string key.
//
// Takes data ([]byte) which is the encoded key.
//
// Returns string which is the decoded key.
// Returns error which is always nil.
func (StringKeyCodec) DecodeKey(data []byte) (string, error) {
	return string(data), nil
}

// ArtefactMetaCodec stores artefact metadata and its release ID in a log record.
type ArtefactMetaCodec struct{}

// EncodeValue encodes an ArtefactMeta.
//
// Takes v (*registry_dto.ArtefactMeta) which is the artefact to encode.
//
// Returns []byte which is the encoded artefact.
// Returns error when the artefact is nil or cannot be encoded.
func (ArtefactMetaCodec) EncodeValue(v *registry_dto.ArtefactMeta) ([]byte, error) {
	if v == nil {
		return nil, errNilArtefact
	}
	metadata, err := registry_schema.EncodeArtefactMeta(v)
	if err != nil {
		return nil, fmt.Errorf("encoding artefact %q: %w", v.ID, err)
	}
	artefactRecordDefault.Ensure()
	frame, err := wal_records_pwk.EncodeArtefactRecordWithOptions(nil,
		&wal_records_pwk.ArtefactRecord{ReleaseID: v.ReleaseID, Metadata: metadata}, recordEncodeOptions)
	if err != nil {
		return nil, fmt.Errorf("encoding artefact record %q: %w", v.ID, err)
	}
	return frame, nil
}

// DecodeValue decodes an ArtefactMeta encoded by EncodeValue.
//
// Takes data ([]byte) which is the encoded artefact.
//
// Returns *registry_dto.ArtefactMeta which is the decoded artefact.
// Returns error which wraps errInvalidRecord if the frame fails verification or
// describes why the embedded metadata could not be decoded.
func (ArtefactMetaCodec) DecodeValue(data []byte) (*registry_dto.ArtefactMeta, error) {
	artefactRecordDefault.Ensure()
	view, err := wal_records_pwk.OpenArtefactRecordLatest(data, nil)
	if err != nil {
		return nil, fmt.Errorf("%w: artefact: %w", errInvalidRecord, err)
	}
	artefact, err := registry_schema.DecodeArtefactMeta(view.Metadata())
	if err != nil {
		return nil, fmt.Errorf("decoding artefact meta: %w", err)
	}
	artefact.ReleaseID = view.ReleaseID()
	return artefact, nil
}

// TaskCodec stores an orchestrator task in a single Periwinkle frame.
//
// Data limits the nesting depth and value count of each payload and result.
// Its zero value selects the defaults. ConfigureFrameLimits sets the byte limit
// for the whole record, so Data.MaxDataBytes does not apply to individual fields.
type TaskCodec struct {
	// Data bounds the depth and values of the payload, result and rerun payload.
	Data orchestrator_domain.TaskDataCodec
}

// EncodeValue encodes a task.
//
// Takes v (*orchestrator_domain.Task) which is the task to store. Nil encodes an empty
// task.
//
// Returns []byte which is the encoded task.
// Returns error when a field cannot be encoded or the record exceeds its limits.
func (c TaskCodec) EncodeValue(v *orchestrator_domain.Task) ([]byte, error) {
	if v == nil {
		v = &orchestrator_domain.Task{}
	}
	record, err := taskRecord(c.Data, v)
	if err != nil {
		return nil, err
	}
	taskRecordDefault.Ensure()
	frame, err := wal_records_pwk.EncodeTaskRecordWithOptions(nil, record, recordEncodeOptions)
	if err != nil {
		return nil, fmt.Errorf("encoding task %q: %w", v.ID, err)
	}
	return frame, nil
}

// DecodeValue decodes a task encoded by EncodeValue.
//
// Takes data ([]byte) which is the encoded task.
//
// Returns *orchestrator_domain.Task which is the decoded task.
// Returns error which wraps errInvalidRecord if the frame fails verification or
// orchestrator_domain.ErrInvalidTaskData if a payload or result cannot be decoded.
func (c TaskCodec) DecodeValue(data []byte) (*orchestrator_domain.Task, error) {
	taskRecordDefault.Ensure()
	view, err := wal_records_pwk.OpenTaskRecordLatest(data, nil)
	if err != nil {
		if isLegacyTaskRecord(data) {
			return p15TaskCodec{}.DecodeValue(data)
		}
		return nil, fmt.Errorf("%w: task: %w", errInvalidRecord, err)
	}
	task := &orchestrator_domain.Task{
		ID:                 view.ID(),
		WorkflowID:         view.WorkflowID(),
		Executor:           view.Executor(),
		Status:             orchestrator_domain.TaskStatus(view.Status()),
		LastError:          view.LastError(),
		DeduplicationKey:   view.DeduplicationKey(),
		BuildTag:           view.BuildTag(),
		OwnerInstance:      view.OwnerInstance(),
		Attempt:            safeconv.Int64ToInt(view.Attempt()),
		Config:             taskConfig(view.Settings()),
		ExecuteAt:          optionalTime(view.ExecuteAtNanoseconds()),
		CreatedAt:          optionalTime(view.CreatedAtNanoseconds()),
		UpdatedAt:          optionalTime(view.UpdatedAtNanoseconds()),
		ScheduledExecuteAt: optionalTime(view.ScheduledExecuteAtNanoseconds()),
		LastPublishedAt:    optionalTime(view.LastPublishedAtNanoseconds()),
		IsFatal:            view.IsFatal(),
		Background:         view.Background(),
		Payload:            nil,
		Result:             nil,
		Rerun:              nil,
	}
	payload, _ := view.Payload()
	if task.Payload, err = c.Data.DataMap(payload); err != nil {
		return nil, fmt.Errorf("decoding task %q payload: %w", task.ID, err)
	}
	result, _ := view.Result()
	if task.Result, err = c.Data.DataMap(result); err != nil {
		return nil, fmt.Errorf("decoding task %q result: %w", task.ID, err)
	}
	if rerun, found := view.Rerun(); found {
		request := &orchestrator_domain.RerunRequest{ID: rerun.ID(), Config: taskConfig(rerun.Settings()), Payload: nil}
		rerunPayload, _ := rerun.Payload()
		if request.Payload, err = c.Data.DataMap(rerunPayload); err != nil {
			return nil, fmt.Errorf("decoding task %q rerun payload: %w", task.ID, err)
		}
		task.Rerun = request
	}
	return task, nil
}

// taskRecord converts a task to its stored record.
//
// Takes codec (orchestrator_domain.TaskDataCodec) which bounds the payloads.
// Takes v (*orchestrator_domain.Task) which is the task.
//
// Returns *wal_records_pwk.TaskRecord which omits nil payloads and results.
// Returns error when the payload, result or rerun payload cannot be encoded.
func taskRecord(codec orchestrator_domain.TaskDataCodec, v *orchestrator_domain.Task) (*wal_records_pwk.TaskRecord, error) {
	payload, err := codec.DataValue(v.Payload)
	if err != nil {
		return nil, fmt.Errorf("encoding task %q payload: %w", v.ID, err)
	}
	result, err := codec.DataValue(v.Result)
	if err != nil {
		return nil, fmt.Errorf("encoding task %q result: %w", v.ID, err)
	}
	record := &wal_records_pwk.TaskRecord{
		ExecuteAtNanoseconds:          nanosecondsOrNil(v.ExecuteAt),
		CreatedAtNanoseconds:          nanosecondsOrNil(v.CreatedAt),
		UpdatedAtNanoseconds:          nanosecondsOrNil(v.UpdatedAt),
		ScheduledExecuteAtNanoseconds: nanosecondsOrNil(v.ScheduledExecuteAt),
		LastPublishedAtNanoseconds:    nanosecondsOrNil(v.LastPublishedAt),
		Rerun:                         nil,
		ID:                            v.ID,
		WorkflowID:                    v.WorkflowID,
		Executor:                      v.Executor,
		Status:                        string(v.Status),
		LastError:                     v.LastError,
		DeduplicationKey:              v.DeduplicationKey,
		BuildTag:                      v.BuildTag,
		OwnerInstance:                 v.OwnerInstance,
		Payload:                       payload,
		Result:                        result,
		Settings:                      taskSettings(v.Config),
		Attempt:                       int64(v.Attempt),
		IsFatal:                       v.IsFatal,
		Background:                    v.Background,
	}
	if v.Rerun != nil {
		rerunPayload, err := codec.DataValue(v.Rerun.Payload)
		if err != nil {
			return nil, fmt.Errorf("encoding task %q rerun payload: %w", v.ID, err)
		}
		record.Rerun = &wal_records_pwk.TaskRerun{ID: v.Rerun.ID, Settings: taskSettings(v.Rerun.Config), Payload: rerunPayload}
	}
	return record, nil
}

// taskSettings converts a task config to its stored form.
//
// Takes config (orchestrator_domain.TaskConfig) which is the config.
//
// Returns wal_records_pwk.TaskSettings which is the stored form.
func taskSettings(config orchestrator_domain.TaskConfig) wal_records_pwk.TaskSettings {
	return wal_records_pwk.TaskSettings{
		TimeoutNanoseconds: int64(config.Timeout),
		MaxRetries:         int64(config.MaxRetries),
		Priority:           int64(config.Priority),
	}
}

// taskConfig converts stored task settings back to a task config.
//
// Takes settings (wal_records_pwk.TaskSettingsView) which is the stored form.
//
// Returns orchestrator_domain.TaskConfig which is the config.
func taskConfig(settings wal_records_pwk.TaskSettingsView) orchestrator_domain.TaskConfig {
	return orchestrator_domain.TaskConfig{
		Timeout:    time.Duration(settings.TimeoutNanoseconds()),
		MaxRetries: safeconv.Int64ToInt(settings.MaxRetries()),
		Priority:   orchestrator_domain.TaskPriority(safeconv.Int64ToInt(settings.Priority())),
	}
}

// nanosecondsOrNil returns a time in nanoseconds since the epoch, or nil for the zero time.
//
// Takes at (time.Time) which is the time.
//
// Returns *int64 which is the nanoseconds, or nil.
func nanosecondsOrNil(at time.Time) *int64 {
	if at.IsZero() {
		return nil
	}
	return new(at.UnixNano())
}

// optionalTime restores a time stored as nanoseconds since the epoch, in UTC.
//
// Takes nanoseconds (int64) which is the stored time.
// Takes present (bool) which is false when no time was stored.
//
// Returns time.Time which is the time, or the zero time.
func optionalTime(nanoseconds int64, present bool) time.Time {
	if !present {
		return time.Time{}
	}
	return time.Unix(0, nanoseconds).UTC()
}

// isLegacyTaskRecord reports whether data is a binary task record of the codec the p15
// "v" release wrote (version 2 or 3), from before the move to Periwinkle frames. JSON
// records from earlier releases are still rejected.
//
// Takes data ([]byte) which is the stored record.
//
// Returns bool which is true when the legacy codec should decode the record.
func isLegacyTaskRecord(data []byte) bool {
	return len(data) > 0 && (data[0] == taskCodecVersion2 || data[0] == taskCodecVersion3)
}
