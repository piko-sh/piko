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
	"flag"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/periwinkle/wire"
	"piko.sh/piko/internal/orchestrator/orchestrator_domain"
	"piko.sh/piko/internal/persistence/persistence_schema/wal_records_pwk"
	"piko.sh/piko/internal/registry/registry_dto"
	"piko.sh/piko/internal/wal/wal_adapters/driven_disk"
	"piko.sh/piko/internal/wal/wal_domain"
)

var (
	// updateTaskGolden rewrites testdata/task_v3.bin from the current encoder.
	updateTaskGolden = flag.Bool("update", false, "rewrite testdata/task_v3.bin from the current encoder")
)

func TestStringKeyCodec_RoundTrip(t *testing.T) {
	codec := StringKeyCodec{}

	testCases := []struct {
		name string
		key  string
	}{
		{name: "simple key", key: "artefact-123"},
		{name: "empty key", key: ""},
		{name: "uuid key", key: "550e8400-e29b-41d4-a716-446655440000"},
		{name: "key with special chars", key: "path/to/file.jpg"},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			encoded, err := codec.EncodeKey(tc.key)
			require.NoError(t, err, "EncodeKey failed")

			decoded, err := codec.DecodeKey(encoded)
			require.NoError(t, err, "DecodeKey failed")

			assert.Equal(t, tc.key, decoded, "round-trip failed: got %q, want %q", decoded, tc.key)
		})
	}
}

func TestArtefactMetaCodec_RoundTrip(t *testing.T) {
	codec := ArtefactMetaCodec{}

	now := time.Now().Truncate(time.Millisecond)

	testCases := []struct {
		artefact *registry_dto.ArtefactMeta
		name     string
	}{
		{
			name: "minimal artefact",
			artefact: &registry_dto.ArtefactMeta{
				ID:         "artefact-1",
				ReleaseID:  "release-1",
				SourcePath: "/images/test.jpg",
				Status:     registry_dto.VariantStatusReady,
				CreatedAt:  now,
				UpdatedAt:  now,
			},
		},
		{
			name: "artefact with variants",
			artefact: &registry_dto.ArtefactMeta{
				ID:         "artefact-2",
				SourcePath: "/images/photo.png",
				Status:     registry_dto.VariantStatusReady,
				CreatedAt:  now,
				UpdatedAt:  now,
				ActualVariants: []registry_dto.Variant{
					{
						VariantID:        "variant-1",
						StorageKey:       "storage/variant-1.webp",
						StorageBackendID: "default",
						MimeType:         "image/webp",
						Status:           registry_dto.VariantStatusReady,
						SizeBytes:        12345,
						CreatedAt:        now,
					},
				},
			},
		},
		{
			name: "artefact with profiles",
			artefact: &registry_dto.ArtefactMeta{
				ID:         "artefact-3",
				SourcePath: "/videos/clip.mp4",
				Status:     registry_dto.VariantStatusPending,
				CreatedAt:  now,
				UpdatedAt:  now,
				DesiredProfiles: []registry_dto.NamedProfile{
					{
						Name: "thumbnail",
						Profile: registry_dto.DesiredProfile{
							Priority:       registry_dto.PriorityNeed,
							CapabilityName: "image.resize",
						},
					},
				},
			},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			encoded, err := codec.EncodeValue(tc.artefact)
			require.NoError(t, err, "EncodeValue failed")

			decoded, err := codec.DecodeValue(encoded)
			require.NoError(t, err, "DecodeValue failed")

			assert.Equal(t, tc.artefact.ID, decoded.ID, "ID mismatch: got %q, want %q", decoded.ID, tc.artefact.ID)
			assert.Equal(t, tc.artefact.ReleaseID, decoded.ReleaseID, "the release layer survives")
			assert.Equal(t, tc.artefact.SourcePath, decoded.SourcePath,
				"SourcePath mismatch: got %q, want %q", decoded.SourcePath, tc.artefact.SourcePath)
			assert.Equal(t, tc.artefact.ComputeStatus(), decoded.Status,
				"the status is derived from the variants and profiles")
			assert.Len(t, decoded.ActualVariants, len(tc.artefact.ActualVariants),
				"ActualVariants length mismatch: got %d, want %d",
				len(decoded.ActualVariants), len(tc.artefact.ActualVariants))
			assert.Len(t, decoded.DesiredProfiles, len(tc.artefact.DesiredProfiles),
				"DesiredProfiles length mismatch: got %d, want %d",
				len(decoded.DesiredProfiles), len(tc.artefact.DesiredProfiles))
		})
	}
}

func TestArtefactMetaCodec_NilArtefact(t *testing.T) {
	codec := ArtefactMetaCodec{}

	_, err := codec.EncodeValue(nil)
	require.ErrorIs(t, err, errNilArtefact)
}

func TestTaskCodec_RoundTrip(t *testing.T) {
	codec := TaskCodec{}

	now := time.Now().Truncate(time.Millisecond)

	testCases := []struct {
		task *orchestrator_domain.Task
		name string
	}{
		{
			name: "minimal task",
			task: &orchestrator_domain.Task{
				ID:         "task-1",
				WorkflowID: "workflow-1",
				Executor:   "image.process",
				Status:     orchestrator_domain.StatusPending,
				CreatedAt:  now,
				UpdatedAt:  now,
				ExecuteAt:  now,
			},
		},
		{
			name: "task with payload",
			task: &orchestrator_domain.Task{
				ID:         "task-2",
				WorkflowID: "workflow-2",
				Executor:   "video.transcode",
				Status:     orchestrator_domain.StatusProcessing,
				CreatedAt:  now,
				UpdatedAt:  now,
				ExecuteAt:  now,
				Payload: map[string]any{
					"source":  "/videos/input.mp4",
					"format":  "webm",
					"quality": 80,
				},
			},
		},
		{
			name: "task with config",
			task: &orchestrator_domain.Task{
				ID:               "task-3",
				WorkflowID:       "workflow-3",
				Executor:         "email.send",
				Status:           orchestrator_domain.StatusRetrying,
				DeduplicationKey: "email-user-123",
				Attempt:          2,
				LastError:        "connection timeout",
				CreatedAt:        now,
				UpdatedAt:        now,
				ExecuteAt:        now,
				Config: orchestrator_domain.TaskConfig{
					Priority:   orchestrator_domain.PriorityHigh,
					MaxRetries: 5,
					Timeout:    30 * time.Second,
				},
			},
		},
		{
			name: "scheduled task",
			task: &orchestrator_domain.Task{
				ID:                 "task-4",
				WorkflowID:         "workflow-4",
				Executor:           "report.generate",
				Status:             orchestrator_domain.StatusScheduled,
				CreatedAt:          now,
				UpdatedAt:          now,
				ExecuteAt:          now.Add(time.Hour),
				ScheduledExecuteAt: now.Add(time.Hour),
			},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			encoded, err := codec.EncodeValue(tc.task)
			require.NoError(t, err, "EncodeValue failed")

			decoded, err := codec.DecodeValue(encoded)
			require.NoError(t, err, "DecodeValue failed")

			assert.Equal(t, tc.task.ID, decoded.ID, "ID mismatch: got %q, want %q", decoded.ID, tc.task.ID)
			assert.Equal(t, tc.task.WorkflowID, decoded.WorkflowID,
				"WorkflowID mismatch: got %q, want %q", decoded.WorkflowID, tc.task.WorkflowID)
			assert.Equal(t, tc.task.Executor, decoded.Executor,
				"Executor mismatch: got %q, want %q", decoded.Executor, tc.task.Executor)
			assert.Equal(t, tc.task.Status, decoded.Status,
				"Status mismatch: got %v, want %v", decoded.Status, tc.task.Status)
			assert.Equal(t, tc.task.Attempt, decoded.Attempt,
				"Attempt mismatch: got %d, want %d", decoded.Attempt, tc.task.Attempt)
			assert.Equal(t, tc.task.DeduplicationKey, decoded.DeduplicationKey,
				"DeduplicationKey mismatch: got %q, want %q",
				decoded.DeduplicationKey, tc.task.DeduplicationKey)
			assert.Equal(t, tc.task.Config.Priority, decoded.Config.Priority,
				"Config.Priority mismatch: got %v, want %v",
				decoded.Config.Priority, tc.task.Config.Priority)
		})
	}
}

func TestTaskCodec_NilTask(t *testing.T) {
	codec := TaskCodec{}

	encoded, err := codec.EncodeValue(nil)
	require.NoError(t, err, "EncodeValue(nil) failed")

	decoded, err := codec.DecodeValue(encoded)
	require.NoError(t, err, "DecodeValue failed")

	assert.NotNil(t, decoded, "a nil task encodes as an empty task")
}

func TestTaskCodec_InvalidRecord(t *testing.T) {
	codec := TaskCodec{}

	_, err := codec.DecodeValue([]byte(`{"id":"json"}`))
	require.ErrorIs(t, err, errInvalidRecord, "an older JSON record is rejected")

	artefact, err := ArtefactMetaCodec{}.EncodeValue(&registry_dto.ArtefactMeta{ID: "a"})
	require.NoError(t, err)
	_, err = codec.DecodeValue(artefact)
	require.ErrorIs(t, err, errInvalidRecord, "an artefact record is not a task")
}

func TestTaskCodec_RejectsUnsupportedPayloads(t *testing.T) {
	codec := TaskCodec{}

	for name, task := range map[string]*orchestrator_domain.Task{
		"payload":       {ID: "p", Payload: map[string]any{"bad": make(chan int)}},
		"result":        {ID: "r", Result: map[string]any{"bad": make(chan int)}},
		"rerun payload": {ID: "rr", Rerun: &orchestrator_domain.RerunRequest{Payload: map[string]any{"bad": func() {}}}},
	} {
		_, err := codec.EncodeValue(task)
		require.ErrorIs(t, err, wire.ErrValueUnsupported, name)
	}
}

func TestTaskCodec_NilResultHasNoValue(t *testing.T) {
	codec := TaskCodec{}

	frame, err := codec.EncodeValue(&orchestrator_domain.Task{ID: "t", Payload: map[string]any{"k": "v"}})
	require.NoError(t, err)
	view, err := wal_records_pwk.OpenTaskRecordLatest(frame, nil)
	require.NoError(t, err)
	assert.True(t, view.HasPayload())
	assert.False(t, view.HasResult())

	decoded, err := codec.DecodeValue(frame)
	require.NoError(t, err)
	assert.Equal(t, map[string]any{"k": "v"}, decoded.Payload)
	assert.Nil(t, decoded.Result)
}

func TestTaskCodec_AppliesDataLimits(t *testing.T) {
	nested := map[string]any{"a": map[string]any{"b": map[string]any{"c": int64(1)}}}

	_, err := TaskCodec{Data: orchestrator_domain.TaskDataCodec{MaxDataDepth: 2}}.EncodeValue(&orchestrator_domain.Task{ID: "deep", Payload: nested})
	require.ErrorIs(t, err, wire.ErrValueTooDeep)

	_, err = TaskCodec{Data: orchestrator_domain.TaskDataCodec{MaxDataValues: 2}}.EncodeValue(&orchestrator_domain.Task{ID: "many", Result: map[string]any{"a": 1, "b": 2}})
	require.ErrorIs(t, err, wire.ErrValueTooManyNodes)

	frame, err := TaskCodec{}.EncodeValue(&orchestrator_domain.Task{ID: "deep", Payload: nested})
	require.NoError(t, err)
	_, err = TaskCodec{Data: orchestrator_domain.TaskDataCodec{MaxDataDepth: 2}}.DecodeValue(frame)
	require.ErrorIs(t, err, orchestrator_domain.ErrInvalidTaskData, "a reader with a lower depth limit rejects the record")

}

func TestConfigureFrameLimits_RecordLimitBoundsThePayloads(t *testing.T) {
	t.Cleanup(resetFrameLimits)

	ConfigureFrameLimits(FrameLimits{MaxRecordBytes: 256})
	_, err := TaskCodec{}.EncodeValue(&orchestrator_domain.Task{ID: "big", Payload: map[string]any{"text": string(make([]byte, 512))}})
	require.ErrorIs(t, err, wire.ErrLimitExceeded, "the record limit bounds the payloads")

	ConfigureFrameLimits(FrameLimits{TaskData: orchestrator_domain.TaskDataCodec{MaxDataDepth: 8}})
	assert.Equal(t, uint32(9), taskRecordDefault.Limits().MaxDepth)
}

func TestUnconfiguredRecordsEnforceTheirPreset(t *testing.T) {
	resetFrameLimits()
	t.Cleanup(resetFrameLimits)

	unsealed, err := wal_records_pwk.EncodeTaskRecord(nil, &wal_records_pwk.TaskRecord{ID: "t"}, wire.WithEncodeLimits(wire.VerifyLimits{}))
	require.NoError(t, err)
	_, err = wal_records_pwk.OpenTaskRecordLatest(unsealed, new(wire.DefaultVerifyLimits()))
	require.NoError(t, err, "the standard limits accept a record without a checksum")

	_, err = TaskCodec{}.DecodeValue(unsealed)
	require.ErrorIs(t, err, errInvalidRecord, "an unconfigured package still requires a checksum")
	assert.Equal(t, uint64(DefaultMaxRecordBytes), artefactRecordDefault.Limits().MaxBytes)
}

func resetFrameLimits() {
	artefactRecordDefault.Reset()
	taskRecordDefault.Reset()
}

func TestArtefactMetaCodec_InvalidRecord(t *testing.T) {
	codec := ArtefactMetaCodec{}

	_, err := codec.DecodeValue([]byte(`{"id":"json"}`))
	require.ErrorIs(t, err, errInvalidRecord, "an older JSON record is rejected")

	record, err := wal_records_pwk.EncodeArtefactRecord(nil, &wal_records_pwk.ArtefactRecord{ReleaseID: "r", Metadata: []byte("bad")})
	require.NoError(t, err)
	_, err = codec.DecodeValue(record)
	require.Error(t, err, "a record whose metadata is not an artefact frame is rejected")
}

// goldenTask returns the task the testdata fixtures hold; index sets its ID and count.
func goldenTask(index int) *orchestrator_domain.Task {
	base := time.Date(2026, 3, 14, 15, 9, 26, 535897932, time.UTC)
	return &orchestrator_domain.Task{
		ID:                 "task-" + string(rune('a'+index)),
		WorkflowID:         "workflow-1",
		Executor:           "email.send",
		Status:             orchestrator_domain.StatusRetrying,
		LastError:          "smtp: connection refused",
		DeduplicationKey:   "dedupe-key",
		BuildTag:           "build-42",
		OwnerInstance:      "instance-7",
		Attempt:            3,
		Config:             orchestrator_domain.TaskConfig{Timeout: 30 * time.Second, MaxRetries: 5, Priority: orchestrator_domain.TaskPriority(2)},
		Background:         true,
		ExecuteAt:          base,
		CreatedAt:          base.Add(-time.Hour),
		UpdatedAt:          base.Add(time.Minute),
		ScheduledExecuteAt: base.Add(2 * time.Minute),
		LastPublishedAt:    base.Add(3 * time.Minute),
		Payload: map[string]any{
			"recipient": "someone@example.com",
			"count":     float64(index + 1),
			"ratio":     0.25,
			"flags":     []any{true, false, nil, "x", float64(-7)},
			"nested":    map[string]any{"depth": float64(2), "name": "inner"},
		},
		Result: map[string]any{"status": "queued", "attempts": float64(3)},
		Rerun: &orchestrator_domain.RerunRequest{
			ID:      "rerun-1",
			Config:  orchestrator_domain.TaskConfig{Timeout: time.Minute, MaxRetries: 1, Priority: orchestrator_domain.TaskPriority(1)},
			Payload: map[string]any{"reason": "manual"},
		},
	}
}

// goldenSnapshotEntries returns the entries the testdata snapshot fixtures hold.
func goldenSnapshotEntries() []wal_domain.Entry[string, *orchestrator_domain.Task] {
	var entries []wal_domain.Entry[string, *orchestrator_domain.Task]
	for index := range 3 {
		task := goldenTask(index)
		entries = append(entries, wal_domain.Entry[string, *orchestrator_domain.Task]{
			Operation: wal_domain.OpSet, Key: task.ID, Value: task,
			Timestamp: time.Date(2026, 3, 14, 15, 0, index, 0, time.UTC).UnixNano(),
		})
	}
	return append(entries, wal_domain.Entry[string, *orchestrator_domain.Task]{
		Operation: wal_domain.OpDelete, Key: "task-z", Timestamp: time.Date(2026, 3, 14, 15, 1, 0, 0, time.UTC).UnixNano(),
	})
}

// readGolden returns the bytes of a file under testdata.
func readGolden(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", name))
	require.NoError(t, err)
	return data
}

func TestTaskCodec_DecodesVersion2Golden(t *testing.T) {
	data := readGolden(t, "task_v2.bin")
	require.Equal(t, taskCodecVersion2, data[0])
	decoded, err := TaskCodec{}.DecodeValue(data)
	require.NoError(t, err)
	assertSameTask(t, goldenTask(0), decoded)
}

func TestTaskCodec_EncodesVersion3Golden(t *testing.T) {
	encoded, err := p15TaskCodec{}.EncodeValue(goldenTask(0))
	require.NoError(t, err)
	if *updateTaskGolden {
		require.NoError(t, os.WriteFile(filepath.Join("testdata", "task_v3.bin"), encoded, 0o600))
	}
	data := readGolden(t, "task_v3.bin")
	require.Equal(t, taskCodecVersion3, data[0])
	assert.Equal(t, data, encoded, "the encoder writes the golden bytes")
	decoded, err := p15TaskCodec{}.DecodeValue(data)
	require.NoError(t, err)
	assertSameTask(t, goldenTask(0), decoded)
}

func TestTaskCodec_LoadsGoldenSnapshots(t *testing.T) {
	for _, testCase := range []struct {
		file       string
		compressed bool
	}{
		{file: "snapshot_v1.bin", compressed: false},
		{file: "snapshot_v1_zstd.bin", compressed: true},
	} {
		t.Run(testCase.file, func(t *testing.T) {
			directory := t.TempDir()
			config := wal_domain.Config{Dir: directory, EnableCompression: testCase.compressed}.WithDefaults()
			require.NoError(t, os.WriteFile(filepath.Join(directory, config.SnapshotFileName), readGolden(t, testCase.file), 0o600))
			snapshot, err := driven_disk.NewDiskSnapshot(t.Context(), config, newTaskBinaryCodec())
			require.NoError(t, err)
			t.Cleanup(func() { assert.NoError(t, snapshot.Close()) })

			want := goldenSnapshotEntries()
			var loaded []wal_domain.Entry[string, *orchestrator_domain.Task]
			for entry, err := range snapshot.Load(t.Context()) {
				require.NoError(t, err)
				loaded = append(loaded, entry)
			}
			require.Len(t, loaded, len(want))
			for index := range want {
				assert.Equal(t, want[index].Operation, loaded[index].Operation)
				assert.Equal(t, want[index].Key, loaded[index].Key)
				assert.Equal(t, want[index].Timestamp, loaded[index].Timestamp)
				if want[index].Value != nil {
					assertSameTask(t, want[index].Value, loaded[index].Value)
				}
			}
		})
	}
}

func TestTaskCodec_RejectsUnknownBinaryVersion(t *testing.T) {
	for _, version := range []byte{0x00, 0x01, 0x04, 0x08, 0x1f} {
		_, err := p15TaskCodec{}.DecodeValue([]byte{version, 0x00, 0x00})
		require.ErrorIs(t, err, ErrUnsupportedTaskCodecVersion, "version %d", version)
		assert.ErrorContains(t, err, "version "+strconv.Itoa(int(version)))
	}
}

func TestTaskCodec_DecodesJSONWithLeadingWhitespace(t *testing.T) {
	for _, prefix := range []string{" ", "\t", "\n", "\r\n"} {
		decoded, err := p15TaskCodec{}.DecodeValue([]byte(prefix + `{"ID":"spaced","Status":"PENDING"}`))
		require.NoError(t, err)
		assert.Equal(t, "spaced", decoded.ID)
	}
}

func TestTaskCodec_EqualMapsEncodeToEqualBytes(t *testing.T) {
	payload := make(map[string]any, 40)
	for index := range 40 {
		payload["key-"+strconv.Itoa(index)] = map[string]any{"a": float64(index), "b": "x", "c": []any{"y"}}
	}
	task := &orchestrator_domain.Task{ID: "sorted", Payload: payload, Result: map[string]any{"z": true, "a": false, "m": nil}}
	first, err := TaskCodec{}.EncodeValue(task)
	require.NoError(t, err)
	for range 20 {
		again, err := TaskCodec{}.EncodeValue(task)
		require.NoError(t, err)
		require.Equal(t, first, again)
	}
}

func TestTaskCodec_SizeHintMatchesEstimate(t *testing.T) {
	for _, task := range []*orchestrator_domain.Task{nil, goldenTask(0), {ID: "bare"}} {
		assert.Equal(t, taskSizeEstimate(task), p15TaskCodec{}.SizeHint(task))
	}
}
