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
	"encoding/binary"
	"errors"
	"fmt"
	"time"

	"piko.sh/json"
	"piko.sh/piko/internal/orchestrator/orchestrator_domain"
)

const (
	// taskCodecVersion2 identifies binary task records whose maps are embedded as JSON, as
	// earlier releases wrote them.
	taskCodecVersion2 byte = 0x02

	// taskCodecVersion3 identifies binary task records whose maps use the binary value
	// encoding. Legacy JSON records start with '{', so neither version byte is ambiguous.
	//
	// Releases before version 3 cannot read these records, so once one is written a task
	// store cannot be rolled back to an earlier release. To recover, restore a backup of
	// the task store taken before the upgrade, or start the earlier release with an empty
	// task store. docs/how-to/deployment/production-build.md describes both.
	taskCodecVersion3 byte = 0x03

	// firstTextByte is the lowest byte that is not an ASCII control character. A record
	// that starts below it, other than with JSON whitespace, is a binary record.
	firstTextByte byte = 0x20

	// taskVarintEstimate is the number of varints reserved when allocating a task encoding
	// buffer.
	taskVarintEstimate = 12

	// rerunVarintEstimate is the number of further varints room is reserved for when a task
	// carries a rerun request.
	rerunVarintEstimate = 4

	// mapEntrySizeEstimate is the number of bytes reserved per map entry when allocating a
	// task encoding buffer.
	mapEntrySizeEstimate = 32
)

const (
	// taskFlagFatal records the fatal-task flag.
	taskFlagFatal uint64 = 1 << iota

	// taskFlagBackground records the background-task flag.
	taskFlagBackground

	// taskFlagExecuteAt marks an encoded execution time.
	taskFlagExecuteAt

	// taskFlagCreatedAt marks an encoded creation time.
	taskFlagCreatedAt

	// taskFlagUpdatedAt marks an encoded update time.
	taskFlagUpdatedAt

	// taskFlagScheduledAt marks an encoded scheduled execution time.
	taskFlagScheduledAt

	// taskFlagPublishedAt marks an encoded publication time.
	taskFlagPublishedAt

	// taskFlagPayload marks an encoded task payload.
	taskFlagPayload

	// taskFlagResult marks an encoded task result.
	taskFlagResult

	// taskFlagRerun marks an encoded rerun request.
	taskFlagRerun

	// taskFlagRerunPayload marks an encoded rerun payload.
	taskFlagRerunPayload
)

var (
	// ErrUnsupportedTaskCodecVersion is returned when a task record carries a binary
	// version byte this release does not know, such as one written by a newer release.
	ErrUnsupportedTaskCodecVersion = errors.New("decoding task: unsupported codec version")

	// errTaskTruncated is returned when an encoded task ends before all of its fields.
	errTaskTruncated = errors.New("decoding task: encoding is truncated")

	// knownStatuses lists the task statuses decoding shares rather than allocating.
	knownStatuses = [...]orchestrator_domain.TaskStatus{
		orchestrator_domain.StatusComplete, orchestrator_domain.StatusProcessing, orchestrator_domain.StatusPending,
		orchestrator_domain.StatusScheduled, orchestrator_domain.StatusRetrying, orchestrator_domain.StatusFailed,
	}
)

// p15TaskCodec is the binary task codec of the p15 "v" release, kept so task stores it
// wrote stay readable after the move to Periwinkle frames (TaskCodec). TaskCodec
// falls back to it for records that are not Periwinkle frames.
//
// p15TaskCodec encodes tasks in binary, with their payload and result maps in the binary
// value encoding.
//
// It writes version 3 records, which releases before version 3 cannot read. It also
// decodes the version 2 binary form with JSON maps and the JSON records earlier releases
// wrote. A record with any other binary version byte fails with
// ErrUnsupportedTaskCodecVersion.
type p15TaskCodec struct{}

// EncodeValue serialises a Task in the binary form.
//
// Takes v (*orchestrator_domain.Task) which is the task to encode; nil encodes an empty
// task.
//
// Returns []byte which is the encoded task.
// Returns error when part of the payload or result cannot be marshalled.
func (c p15TaskCodec) EncodeValue(v *orchestrator_domain.Task) ([]byte, error) {
	return c.AppendValue(make([]byte, 0, taskSizeEstimate(v)), v)
}

// AppendValue appends a Task in the binary form to a buffer.
//
// Takes buffer ([]byte) which is the encoding so far.
// Takes v (*orchestrator_domain.Task) which is the task to encode; nil encodes an empty
// task.
//
// Returns []byte which is the extended encoding.
// Returns error when part of the payload or result cannot be marshalled; the buffer is
// then returned as it was.
func (p15TaskCodec) AppendValue(buffer []byte, v *orchestrator_domain.Task) ([]byte, error) {
	if v == nil {
		v = &orchestrator_domain.Task{}
	}
	start := len(buffer)
	flags := taskFlags(v)
	buffer = append(buffer, taskCodecVersion3)
	buffer = binary.AppendUvarint(buffer, flags)
	for _, field := range [...]string{v.ID, v.WorkflowID, v.Executor, string(v.Status), v.LastError,
		v.DeduplicationKey, v.BuildTag, v.OwnerInstance} {
		buffer = appendString(buffer, field)
	}
	buffer = binary.AppendVarint(buffer, int64(v.Attempt))
	buffer = appendTaskConfig(buffer, v.Config)
	for _, at := range [...]time.Time{v.ExecuteAt, v.CreatedAt, v.UpdatedAt, v.ScheduledExecuteAt, v.LastPublishedAt} {
		if !at.IsZero() {
			buffer = binary.AppendVarint(buffer, at.UnixNano())
		}
	}
	buffer, err := appendTaskMaps(buffer, v)
	if err != nil {
		return buffer[:start], err
	}
	return buffer, nil
}

// SizeHint returns a buffer capacity that usually holds a task's encoding, so callers
// can take a buffer of the right size before appending it.
//
// Takes v (*orchestrator_domain.Task) which is the task to encode, or nil.
//
// Returns int which is the estimated size in bytes.
func (p15TaskCodec) SizeHint(v *orchestrator_domain.Task) int {
	return taskSizeEstimate(v)
}

// DecodeValue deserialises a Task written in either binary form, or as JSON by an
// earlier release.
//
// Takes data ([]byte) which is the encoded task.
//
// Returns *orchestrator_domain.Task which is the decoded task.
// Returns error when the encoding is malformed, or wraps
// ErrUnsupportedTaskCodecVersion when the record has an unknown binary version.
func (p15TaskCodec) DecodeValue(data []byte) (*orchestrator_domain.Task, error) {
	if len(data) > 0 {
		switch version := data[0]; {
		case version == taskCodecVersion3, version == taskCodecVersion2:
			return decodeBinaryTask(data[1:], version)
		case version < firstTextByte && !isJSONWhitespace(version):
			return nil, fmt.Errorf("%w: version %d", ErrUnsupportedTaskCodecVersion, version)
		}
	}
	var v orchestrator_domain.Task
	if err := json.Unmarshal(data, &v); err != nil {
		return nil, fmt.Errorf("decoding task: %w", err)
	}
	return &v, nil
}

// taskReader reads the fields of a binary task, remembering the first error.
type taskReader struct {
	// err is the first decoding error, after which every read returns zero.
	err error

	// data is the unread remainder of the encoding.
	data []byte

	// claimable is how many more bytes the objects and arrays read so far may still claim
	// for their members. Members of every container take distinct bytes of the encoding,
	// so the claims of all containers together, at every depth, can never exceed its
	// length.
	claimable int

	// jsonMaps marks a version 2 record, whose maps are embedded as JSON.
	jsonMaps bool
}

// uvarint reads an unsigned varint.
//
// Returns uint64 which is the value, or zero after an error.
func (r *taskReader) uvarint() uint64 {
	if r.err != nil {
		return 0
	}
	value, n := binary.Uvarint(r.data)
	if n <= 0 {
		r.err = errTaskTruncated
		return 0
	}
	r.data = r.data[n:]
	return value
}

// varint reads a signed varint.
//
// Returns int64 which is the value, or zero after an error.
func (r *taskReader) varint() int64 {
	if r.err != nil {
		return 0
	}
	value, n := binary.Varint(r.data)
	if n <= 0 {
		r.err = errTaskTruncated
		return 0
	}
	r.data = r.data[n:]
	return value
}

// bytes reads a length-prefixed byte slice, which aliases the encoding.
//
// Returns []byte which is the slice, or nil after an error.
func (r *taskReader) bytes() []byte {
	length := r.uvarint()
	if r.err != nil {
		return nil
	}
	if length > uint64(len(r.data)) {
		r.err = errTaskTruncated
		return nil
	}
	value := r.data[:length]
	r.data = r.data[length:]
	return value
}

// string reads a length-prefixed string.
//
// Returns string which is the value, or empty after an error.
func (r *taskReader) string() string {
	return string(r.bytes())
}

// stringReusing reads a length-prefixed string, returning previous instead of a copy when
// the two are equal, as a task's workflow ID often equals its ID.
//
// Takes previous (string) which is a string already decoded.
//
// Returns string which is the value, or empty after an error.
func (r *taskReader) stringReusing(previous string) string {
	raw := r.bytes()
	if string(raw) == previous {
		return previous
	}
	return string(raw)
}

// status reads a task status, sharing the known statuses rather than allocating them.
//
// Returns orchestrator_domain.TaskStatus which is the status, or empty after an error.
func (r *taskReader) status() orchestrator_domain.TaskStatus {
	raw := r.bytes()
	for _, known := range knownStatuses {
		if string(raw) == string(known) {
			return known
		}
	}
	return orchestrator_domain.TaskStatus(raw)
}

// taskConfig reads a task's execution settings.
//
// Returns orchestrator_domain.TaskConfig which is the settings.
func (r *taskReader) taskConfig() orchestrator_domain.TaskConfig {
	return orchestrator_domain.TaskConfig{
		Timeout:    time.Duration(r.varint()),
		MaxRetries: int(r.varint()),
		Priority:   orchestrator_domain.TaskPriority(r.varint()),
	}
}

// taskMap reads one of a task's maps in its record's encoding into target.
//
// Takes target (*map[string]any) which receives the map.
func (r *taskReader) taskMap(target *map[string]any) {
	if r.jsonMaps {
		r.unmarshalJSON(target)
		return
	}
	r.object(target)
}

// appendTaskMaps appends the maps a task carries, and its rerun request, in the binary
// value encoding.
//
// Takes buffer ([]byte) which is the encoding so far.
// Takes v (*orchestrator_domain.Task) which is the task being encoded.
//
// Returns []byte which is the extended encoding.
// Returns error when part of a map cannot be marshalled.
func appendTaskMaps(buffer []byte, v *orchestrator_domain.Task) ([]byte, error) {
	var err error
	if v.Payload != nil {
		if buffer, err = appendObject(buffer, v.Payload); err != nil {
			return buffer, fmt.Errorf("encoding task %s payload: %w", v.ID, err)
		}
	}
	if v.Result != nil {
		if buffer, err = appendObject(buffer, v.Result); err != nil {
			return buffer, fmt.Errorf("encoding task %s result: %w", v.ID, err)
		}
	}
	if v.Rerun == nil {
		return buffer, nil
	}
	buffer = appendString(buffer, v.Rerun.ID)
	buffer = appendTaskConfig(buffer, v.Rerun.Config)
	if v.Rerun.Payload != nil {
		if buffer, err = appendObject(buffer, v.Rerun.Payload); err != nil {
			return buffer, fmt.Errorf("encoding task %s rerun payload: %w", v.ID, err)
		}
	}
	return buffer, nil
}

// taskSizeEstimate returns a buffer capacity that usually holds a task's encoding.
//
// Takes v (*orchestrator_domain.Task) which is the task to encode, or nil.
//
// Returns int which is the estimated size in bytes.
func taskSizeEstimate(v *orchestrator_domain.Task) int {
	if v == nil {
		return 1 + binary.MaxVarintLen64*taskVarintEstimate
	}
	size := 1 + binary.MaxVarintLen64*taskVarintEstimate + len(v.ID) + len(v.WorkflowID) + len(v.Executor) + len(v.Status) +
		len(v.LastError) + len(v.DeduplicationKey) + len(v.BuildTag) + len(v.OwnerInstance) +
		mapEntrySizeEstimate*(len(v.Payload)+len(v.Result))
	if v.Rerun != nil {
		size += len(v.Rerun.ID) + binary.MaxVarintLen64*rerunVarintEstimate + mapEntrySizeEstimate*len(v.Rerun.Payload)
	}
	return size
}

// taskFlags returns the flag word recording which optional parts of a task its encoding
// holds.
//
// Takes v (*orchestrator_domain.Task) which is the task being encoded.
//
// Returns uint64 which is the flag word.
func taskFlags(v *orchestrator_domain.Task) uint64 {
	return boolFlag(v.Payload != nil, taskFlagPayload) | boolFlag(v.Result != nil, taskFlagResult) |
		boolFlag(v.Rerun != nil, taskFlagRerun) |
		boolFlag(v.Rerun != nil && v.Rerun.Payload != nil, taskFlagRerunPayload) |
		boolFlag(v.IsFatal, taskFlagFatal) | boolFlag(v.Background, taskFlagBackground) |
		timeFlag(v.ExecuteAt, taskFlagExecuteAt) | timeFlag(v.CreatedAt, taskFlagCreatedAt) |
		timeFlag(v.UpdatedAt, taskFlagUpdatedAt) | timeFlag(v.ScheduledExecuteAt, taskFlagScheduledAt) |
		timeFlag(v.LastPublishedAt, taskFlagPublishedAt)
}

// decodeBinaryTask decodes a binary task after its version byte. The two binary versions
// differ only in how their maps are encoded.
//
// Takes data ([]byte) which is the encoding after the version byte.
// Takes version (byte) which is the version byte.
//
// Returns *orchestrator_domain.Task which is the decoded task.
// Returns error when the encoding is malformed.
func decodeBinaryTask(data []byte, version byte) (*orchestrator_domain.Task, error) {
	r := taskReader{data: data, err: nil, claimable: len(data), jsonMaps: version == taskCodecVersion2}
	flags := r.uvarint()
	task := &orchestrator_domain.Task{}
	task.ID = r.string()
	task.WorkflowID = r.stringReusing(task.ID)
	task.Executor = r.internedString()
	task.Status = r.status()
	task.LastError = r.string()
	task.DeduplicationKey = r.string()
	task.BuildTag = r.string()
	task.OwnerInstance = r.string()
	task.Attempt = int(r.varint())
	task.Config = r.taskConfig()
	task.IsFatal = flags&taskFlagFatal != 0
	task.Background = flags&taskFlagBackground != 0
	for _, field := range [...]struct {
		at   *time.Time
		flag uint64
	}{
		{at: &task.ExecuteAt, flag: taskFlagExecuteAt},
		{at: &task.CreatedAt, flag: taskFlagCreatedAt},
		{at: &task.UpdatedAt, flag: taskFlagUpdatedAt},
		{at: &task.ScheduledExecuteAt, flag: taskFlagScheduledAt},
		{at: &task.LastPublishedAt, flag: taskFlagPublishedAt},
	} {
		if flags&field.flag != 0 {
			*field.at = time.Unix(0, r.varint()).UTC()
		}
	}
	if flags&taskFlagPayload != 0 {
		r.taskMap(&task.Payload)
	}
	if flags&taskFlagResult != 0 {
		r.taskMap(&task.Result)
	}
	if flags&taskFlagRerun != 0 {
		rerun := &orchestrator_domain.RerunRequest{ID: r.string(), Config: r.taskConfig(), Payload: nil}
		if flags&taskFlagRerunPayload != 0 {
			r.taskMap(&rerun.Payload)
		}
		task.Rerun = rerun
	}
	if r.err != nil {
		return nil, fmt.Errorf("decoding task %q: %w", task.ID, r.err)
	}
	return task, nil
}

// appendTaskConfig appends a task's execution settings.
//
// Takes buffer ([]byte) which is the encoding so far.
// Takes config (orchestrator_domain.TaskConfig) which is the settings.
//
// Returns []byte which is the extended encoding.
func appendTaskConfig(buffer []byte, config orchestrator_domain.TaskConfig) []byte {
	buffer = binary.AppendVarint(buffer, int64(config.Timeout))
	buffer = binary.AppendVarint(buffer, int64(config.MaxRetries))
	return binary.AppendVarint(buffer, int64(config.Priority))
}

// appendString appends a length-prefixed string.
//
// Takes buffer ([]byte) which is the encoding so far.
// Takes value (string) which is the string.
//
// Returns []byte which is the extended encoding.
func appendString(buffer []byte, value string) []byte {
	buffer = binary.AppendUvarint(buffer, uint64(len(value)))
	return append(buffer, value...)
}

// appendBytes appends a length-prefixed byte slice.
//
// Takes buffer ([]byte) which is the encoding so far.
// Takes value ([]byte) which is the slice.
//
// Returns []byte which is the extended encoding.
func appendBytes(buffer, value []byte) []byte {
	buffer = binary.AppendUvarint(buffer, uint64(len(value)))
	return append(buffer, value...)
}

// boolFlag returns flag when set is true.
//
// Takes set (bool) which selects the flag.
// Takes flag (uint64) which is the flag bit.
//
// Returns uint64 which is flag or zero.
func boolFlag(set bool, flag uint64) uint64 {
	if set {
		return flag
	}
	return 0
}

// isJSONWhitespace reports whether a byte is whitespace JSON allows before a value.
//
// Takes value (byte) which is the byte to check.
//
// Returns bool which is true for a space, tab, line feed or carriage return.
func isJSONWhitespace(value byte) bool {
	return value == ' ' || value == '\t' || value == '\n' || value == '\r'
}

// timeFlag returns flag when at is not the zero time.
//
// Takes at (time.Time) which is the time.
// Takes flag (uint64) which is the flag bit.
//
// Returns uint64 which is flag or zero.
func timeFlag(at time.Time, flag uint64) uint64 {
	return boolFlag(!at.IsZero(), flag)
}
