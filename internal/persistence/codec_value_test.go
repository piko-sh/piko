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
	"math"
	"runtime"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/json"
	d "piko.sh/piko/internal/orchestrator/orchestrator_domain"
)

type namedString string

type rawNumber string

type payloadStruct struct {
	When  time.Time `json:"when"`
	Label string    `json:"label"`
	Count int       `json:"count"`
}

func (n rawNumber) MarshalJSON() ([]byte, error) {
	return []byte(n), nil
}

// encodeTaskV2 encodes a task in the version 2 form, with JSON maps, as releases before
// version 3 wrote it.
func encodeTaskV2(t *testing.T, v *d.Task) []byte {
	t.Helper()
	marshal := func(value map[string]any) []byte {
		encoded, err := json.Marshal(value)
		require.NoError(t, err)
		return encoded
	}
	buffer := []byte{taskCodecVersion2}
	buffer = binary.AppendUvarint(buffer, taskFlags(v))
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
	if v.Payload != nil {
		buffer = appendBytes(buffer, marshal(v.Payload))
	}
	if v.Result != nil {
		buffer = appendBytes(buffer, marshal(v.Result))
	}
	if v.Rerun != nil {
		buffer = appendString(buffer, v.Rerun.ID)
		buffer = appendTaskConfig(buffer, v.Rerun.Config)
		if v.Rerun.Payload != nil {
			buffer = appendBytes(buffer, marshal(v.Rerun.Payload))
		}
	}
	return buffer
}

// jsonRoundTrip returns what a map becomes after marshalling it as JSON and
// unmarshalling it back, which is what task maps decoded as before the binary encoding.
func jsonRoundTrip(t *testing.T, value map[string]any) map[string]any {
	t.Helper()
	encoded, err := json.Marshal(value)
	require.NoError(t, err)
	var decoded map[string]any
	require.NoError(t, json.Unmarshal(encoded, &decoded))
	return decoded
}

func TestTaskCodec_DecodesVersion2(t *testing.T) {
	for _, task := range []*d.Task{
		fullTask("v2-full"),
		{ID: "v2-bare", Status: d.StatusPending},
		{ID: "v2-empty-maps", Payload: map[string]any{}, Result: map[string]any{}, Rerun: &d.RerunRequest{ID: "r"}},
	} {
		decoded, err := p15TaskCodec{}.DecodeValue(encodeTaskV2(t, task))
		require.NoError(t, err)
		assertSameTask(t, task, decoded)
	}
}

func TestTaskCodec_MapsDecodeAsAJSONRoundTripWould(t *testing.T) {
	nested := map[string]any{"level": float64(0)}
	deepest := nested
	for depth := 1; depth < maxBinaryValueDepth+5; depth++ {
		next := map[string]any{"level": float64(depth)}
		deepest["child"] = next
		deepest = next
	}
	testCases := []struct {
		payload map[string]any
		name    string
	}{
		{name: "scalars", payload: map[string]any{"null": nil, "yes": true, "no": false, "text": "héllo   <b>", "float": 1.5, "negative zero": math.Copysign(0, -1)}},
		{name: "integers", payload: map[string]any{"int": 100, "int64": int64(-7), "int32": int32(9), "uint": uint(3), "uint32": uint32(4), "uint64": uint64(1 << 63), "big": int64(1<<53 + 1)}},
		{name: "small integer kinds", payload: map[string]any{"int8": int8(-3), "int16": int16(300), "uint8": uint8(200), "uint16": uint16(60000), "float32": float32(0.1)}},
		{name: "invalid UTF-8", payload: map[string]any{"bad value": "a\xffb", "bad\xfekey": "value"}},
		{name: "containers", payload: map[string]any{"list": []any{float64(1), "two", nil, []any{}, map[string]any{}}, "empty": map[string]any{}, "nil list": []any(nil), "nil map": map[string]any(nil)}},
		{name: "typed values", payload: map[string]any{"strings": []string{"a", "b"}, "labels": map[string]string{"k": "v"}, "named": namedString("n"), "number": rawNumber("12.50"), "bytes": []byte("raw")}},
		{name: "struct and time", payload: map[string]any{"struct": payloadStruct{When: time.Date(2026, 1, 2, 3, 4, 5, 6, time.UTC), Label: "x", Count: 2}, "time": time.Date(2026, 5, 6, 7, 8, 9, 0, time.UTC)}},
		{name: "deep nesting", payload: nested},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			task := &d.Task{ID: "maps", Payload: testCase.payload, Result: testCase.payload, Rerun: &d.RerunRequest{ID: "r", Payload: testCase.payload}}
			encoded, err := p15TaskCodec{}.EncodeValue(task)
			require.NoError(t, err)
			decoded, err := p15TaskCodec{}.DecodeValue(encoded)
			require.NoError(t, err)
			want := jsonRoundTrip(t, testCase.payload)
			assert.Equal(t, want, decoded.Payload)
			assert.Equal(t, want, decoded.Result)
			assert.Equal(t, want, decoded.Rerun.Payload)
		})
	}
}

func TestTaskCodec_RefusesMapsJSONCannotEncode(t *testing.T) {
	testCases := []struct {
		payload map[string]any
		name    string
	}{
		{name: "NaN", payload: map[string]any{"nan": math.NaN()}},
		{name: "infinity", payload: map[string]any{"inf": math.Inf(1)}},
		{name: "channel", payload: map[string]any{"channel": make(chan int)}},
		{name: "nested function", payload: map[string]any{"list": []any{func() {}}}},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			_, jsonErr := json.Marshal(testCase.payload)
			require.Error(t, jsonErr, "the case must be one JSON refuses")
			buffer := []byte("prefix")
			out, err := p15TaskCodec{}.AppendValue(buffer, &d.Task{ID: "refused", Payload: testCase.payload})
			require.Error(t, err)
			assert.Equal(t, "prefix", string(out), "a failed append leaves the buffer as it was")
		})
	}
}

func TestTaskCodec_AppendValueMatchesEncodeValue(t *testing.T) {
	task := fullTask("append")
	encoded, err := p15TaskCodec{}.EncodeValue(task)
	require.NoError(t, err)
	appended, err := p15TaskCodec{}.AppendValue([]byte("prefix"), task)
	require.NoError(t, err)
	require.Equal(t, "prefix", string(appended[:len("prefix")]))
	decoded, err := p15TaskCodec{}.DecodeValue(appended[len("prefix"):])
	require.NoError(t, err)
	assertSameTask(t, task, decoded)
	assert.Len(t, appended, len("prefix")+len(encoded))
}

func TestTaskCodec_RejectsEveryTruncationAndCorruptCount(t *testing.T) {
	task := fullTask("cut")
	task.Payload["nested"] = map[string]any{"list": []any{"a", float64(2), map[string]any{"deep": true}}}
	encoded, err := p15TaskCodec{}.EncodeValue(task)
	require.NoError(t, err)
	for cut := 1; cut < len(encoded); cut++ {
		_, err := p15TaskCodec{}.DecodeValue(encoded[:cut])
		assert.Error(t, err, "an encoding cut at %d bytes must not decode", cut)
	}

	huge := []byte{taskCodecVersion3}
	huge = binary.AppendUvarint(huge, taskFlagPayload)
	for range 8 {
		huge = appendString(huge, "")
	}
	huge = binary.AppendVarint(huge, 0)
	huge = appendTaskConfig(huge, d.TaskConfig{})
	huge = append(huge, valueTagObject)
	huge = binary.AppendUvarint(huge, math.MaxUint32)
	_, err = p15TaskCodec{}.DecodeValue(huge)
	assert.ErrorIs(t, err, errValueCount)
}

func TestTaskCodec_NestedCountsCannotClaimTheSameBytesTwice(t *testing.T) {
	const (
		paddingSize = 1 << 20
		nesting     = maxBinaryValueDepth - 1
	)
	record := []byte{taskCodecVersion3}
	record = binary.AppendUvarint(record, taskFlagPayload)
	for range 8 {
		record = appendString(record, "")
	}
	record = binary.AppendVarint(record, 0)
	record = appendTaskConfig(record, d.TaskConfig{})
	record = append(record, valueTagObject)
	record = binary.AppendUvarint(record, 1)
	record = appendString(record, "")
	for range nesting {
		record = append(record, valueTagArray)
		record = binary.AppendUvarint(record, paddingSize)
	}
	record = append(record, make([]byte, paddingSize)...)

	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	_, err := p15TaskCodec{}.DecodeValue(record)
	runtime.ReadMemStats(&after)

	require.ErrorIs(t, err, errValueCount, "the second nested array claims bytes the first already claimed")
	allocated := after.TotalAlloc - before.TotalAlloc
	assert.Less(t, allocated, uint64(len(record)),
		"decoding a corrupt record allocates less than the record's own size")
}

func TestTaskCodec_LargeArraysAndObjectsStillDecode(t *testing.T) {
	array := make([]any, 3*maxPreallocatedMembers)
	object := make(map[string]any, 2*maxPreallocatedMembers)
	for index := range array {
		array[index] = float64(index % boxedIntegerCount)
	}
	for index := range 2 * maxPreallocatedMembers {
		object["key-"+strconv.Itoa(index)] = true
	}
	task := fullTask("large")
	task.Payload["array"] = array
	task.Payload["object"] = object

	encoded, err := p15TaskCodec{}.EncodeValue(task)
	require.NoError(t, err)
	decoded, err := p15TaskCodec{}.DecodeValue(encoded)
	require.NoError(t, err)
	assert.Equal(t, array, decoded.Payload["array"])
	assert.Equal(t, object, decoded.Payload["object"])
}

func TestTaskCodec_SharesKnownStatusesAndWorkflowID(t *testing.T) {
	task := &d.Task{ID: "same", WorkflowID: "same", Status: d.StatusComplete}
	encoded, err := p15TaskCodec{}.EncodeValue(task)
	require.NoError(t, err)
	allocations := testing.AllocsPerRun(100, func() {
		_, _ = p15TaskCodec{}.DecodeValue(encoded)
	})
	assert.LessOrEqual(t, allocations, 2.0, "the task and its ID are the only allocations")
}

func TestInternTable_SharesStringsUntilFull(t *testing.T) {
	table := internTable{mu: sync.RWMutex{}, strings: make(map[string]string)}
	assert.Empty(t, table.intern(nil))

	long := make([]byte, maxInternedLength+1)
	assert.Len(t, table.intern(long), maxInternedLength+1)
	assert.Empty(t, table.strings, "long strings are not shared")

	var wait sync.WaitGroup
	for worker := range 8 {
		wait.Go(func() {
			for index := range maxInternedStrings {
				key := []byte("key-" + strconv.Itoa((index+worker)%(maxInternedStrings+100)))
				assert.Equal(t, string(key), table.intern(key))
			}
		})
	}
	wait.Wait()
	assert.Len(t, table.strings, maxInternedStrings)

	assert.Equal(t, "not-added", table.intern([]byte("not-added")))
	assert.NotContains(t, table.strings, "not-added")
}
