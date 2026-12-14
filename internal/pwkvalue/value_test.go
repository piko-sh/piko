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

package pwkvalue

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/periwinkle/wire"
	"piko.sh/piko/internal/orchestrator/orchestrator_schema/task_data_pwk"
)

func TestFromMapAndToMapRoundTrip(t *testing.T) {
	t.Parallel()

	when := time.Date(2026, 1, 2, 3, 4, 5, 6, time.FixedZone("", 3600))
	want := map[string]any{
		"null": nil, "bool": true, "int": int64(-7), "uint": uint64(1 << 63), "float": 2.5,
		"string": "text", "bytes": []byte{1, 2}, "time": when, "list": []any{int64(1), "two"},
		"map": map[string]any{"nested": false},
	}

	value, err := FromMap(want)
	require.NoError(t, err)
	require.NotNil(t, value)

	got, err := ToMap(openData(t, value))
	require.NoError(t, err)
	assert.Equal(t, want, got)
}

func TestFromMapNilHasNoValue(t *testing.T) {
	t.Parallel()

	value, err := FromMap(nil)
	require.NoError(t, err)
	assert.Nil(t, value)
}

func TestFromMapReportsTheKey(t *testing.T) {
	t.Parallel()

	_, err := FromMap(map[string]any{"callback": make(chan int)})
	require.ErrorIs(t, err, wire.ErrValueUnsupported)
	assert.Contains(t, err.Error(), `"callback"`)

	_, err = FromMap(map[string]any{"a": map[string]any{"b": 1}}, wire.WithValueMaxDepth(1))
	require.ErrorIs(t, err, wire.ErrValueTooDeep)
}

func TestToMapAbsentAndNullReadAsNil(t *testing.T) {
	t.Parallel()

	got, err := ToMap(wire.ValueView{})
	require.NoError(t, err)
	assert.Nil(t, got)

	got, err = ToMap(openData(t, new(wire.NullValue())))
	require.NoError(t, err)
	assert.Nil(t, got)
}

func TestToMapRejectsOtherKinds(t *testing.T) {
	t.Parallel()

	_, err := ToMap(openData(t, new(wire.StringValue("text"))))
	require.ErrorIs(t, err, ErrNotMap)
	assert.Contains(t, err.Error(), "String")
}

func TestToMapAppliesLimits(t *testing.T) {
	t.Parallel()

	value, err := FromMap(map[string]any{"a": int64(1), "b": int64(2)})
	require.NoError(t, err)

	_, err = ToMap(openData(t, value), wire.WithValueMaxNodes(2))
	require.ErrorIs(t, err, wire.ErrValueTooManyNodes)
}

func openData(t *testing.T, value *wire.Value) wire.ValueView {
	t.Helper()

	frame, err := task_data_pwk.EncodeTaskData(nil, &task_data_pwk.TaskData{Data: value})
	require.NoError(t, err)
	view, err := task_data_pwk.OpenTaskDataLatest(frame, nil)
	require.NoError(t, err)
	data, found := view.Data()
	require.True(t, found)
	return data
}
