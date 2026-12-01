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

package watermill

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"sync"
	"testing"

	watermillLog "github.com/ThreeDotsLabs/watermill"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/piko/internal/logger/logger_domain"
)

type recordedLog struct {
	attrs   map[string]string
	message string
	level   slog.Level
}

type recordStore struct {
	records []recordedLog
	mu      sync.Mutex
}

func (s *recordStore) snapshot() []recordedLog {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.records)
}

type recordingHandler struct {
	store *recordStore
	attrs []slog.Attr
}

func (*recordingHandler) Enabled(context.Context, slog.Level) bool { return true }

func (h *recordingHandler) Handle(_ context.Context, record slog.Record) error {
	attrs := make(map[string]string, len(h.attrs)+record.NumAttrs())
	for _, attribute := range h.attrs {
		attrs[attribute.Key] = attribute.Value.String()
	}
	record.Attrs(func(attribute slog.Attr) bool {
		attrs[attribute.Key] = attribute.Value.String()
		return true
	})

	h.store.mu.Lock()
	defer h.store.mu.Unlock()
	h.store.records = append(h.store.records, recordedLog{attrs: attrs, message: record.Message, level: record.Level})

	return nil
}

func (h *recordingHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return &recordingHandler{store: h.store, attrs: slices.Concat(h.attrs, attrs)}
}

func (h *recordingHandler) WithGroup(string) slog.Handler { return h }

func newRecordingLogger() (*logger_domain.Logger, *recordStore) {
	store := &recordStore{}
	return logger_domain.New(slog.New(&recordingHandler{store: store}), "watermill_test"), store
}

func TestNewAdapter(t *testing.T) {
	t.Parallel()

	logger, _ := newRecordingLogger()
	adapter := NewAdapter(logger)

	require.NotNil(t, adapter)
	assert.Implements(t, (*watermillLog.LoggerAdapter)(nil), adapter)
}

func TestConvertFields(t *testing.T) {
	t.Parallel()

	logger, _ := newRecordingLogger()
	adapter := &Adapter{logger: logger}

	t.Run("string field produces logger_domain String", func(t *testing.T) {
		t.Parallel()

		fields := watermillLog.LogFields{"name": "alice"}
		result := adapter.convertFields(fields)

		require.Len(t, result, 1)
		assert.Equal(t, "name", result[0].Key)
		assert.Equal(t, "alice", result[0].Value.String())
	})

	t.Run("int field produces logger_domain Int", func(t *testing.T) {
		t.Parallel()

		fields := watermillLog.LogFields{"count": 42}
		result := adapter.convertFields(fields)

		require.Len(t, result, 1)
		assert.Equal(t, "count", result[0].Key)
		assert.Equal(t, int64(42), result[0].Value.Int64())
	})

	t.Run("int64 field produces logger_domain Int64", func(t *testing.T) {
		t.Parallel()

		fields := watermillLog.LogFields{"offset": int64(9999)}
		result := adapter.convertFields(fields)

		require.Len(t, result, 1)
		assert.Equal(t, "offset", result[0].Key)
		assert.Equal(t, int64(9999), result[0].Value.Int64())
	})

	t.Run("bool field produces logger_domain Bool", func(t *testing.T) {
		t.Parallel()

		fields := watermillLog.LogFields{"active": true}
		result := adapter.convertFields(fields)

		require.Len(t, result, 1)
		assert.Equal(t, "active", result[0].Key)
		assert.Equal(t, true, result[0].Value.Bool())
	})

	t.Run("error field produces logger_domain Error", func(t *testing.T) {
		t.Parallel()

		testError := errors.New("connection refused")
		fields := watermillLog.LogFields{"err": testError}
		result := adapter.convertFields(fields)

		require.Len(t, result, 1)
		assert.Equal(t, "error", result[0].Key)
		assert.Equal(t, "connection refused", result[0].Value.String())
	})

	t.Run("unknown type produces logger_domain Field with Any", func(t *testing.T) {
		t.Parallel()

		customValue := struct{ Name string }{Name: "test"}
		fields := watermillLog.LogFields{"custom": customValue}
		result := adapter.convertFields(fields)

		require.Len(t, result, 1)
		assert.Equal(t, "custom", result[0].Key)
		assert.Equal(t, customValue, result[0].Value.Any())
	})

	t.Run("extra fields are appended", func(t *testing.T) {
		t.Parallel()

		fields := watermillLog.LogFields{"key": "value"}
		extra := logger_domain.String("extra", "data")
		result := adapter.convertFields(fields, extra)

		require.Len(t, result, 2)

		found := false
		for _, attribute := range result {
			if attribute.Key == "extra" {
				found = true
				assert.Equal(t, "data", attribute.Value.String())
			}
		}
		assert.True(t, found)
	})
}

func TestAdapter_LogsAtTheMappedLevel(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		log       func(adapter *Adapter)
		wantAttrs map[string]string
		name      string
		wantText  string
		wantLevel slog.Level
	}{
		{
			name: "error carries the error and the fields",
			log: func(adapter *Adapter) {
				adapter.Error("handler crashed", errors.New("something failed"), watermillLog.LogFields{"topic": "events"})
			},
			wantText:  "handler crashed",
			wantLevel: slog.LevelError,
			wantAttrs: map[string]string{"error": "something failed", "topic": "events"},
		},
		{
			name:      "info is internal",
			log:       func(adapter *Adapter) { adapter.Info("subscriber started", watermillLog.LogFields{"topic": "orders"}) },
			wantText:  "subscriber started",
			wantLevel: logger_domain.LevelInternal,
			wantAttrs: map[string]string{"topic": "orders"},
		},
		{
			name:      "debug is internal",
			log:       func(adapter *Adapter) { adapter.Debug("processing message", watermillLog.LogFields{"id": "abc-123"}) },
			wantText:  "processing message",
			wantLevel: logger_domain.LevelInternal,
			wantAttrs: map[string]string{"id": "abc-123"},
		},
		{
			name: "trace is trace",
			log: func(adapter *Adapter) {
				adapter.Trace("entering handler", watermillLog.LogFields{"handler": "process"})
			},
			wantText:  "entering handler",
			wantLevel: logger_domain.LevelTrace,
			wantAttrs: map[string]string{"handler": "process"},
		},
		{
			name: "with adds its fields to later records",
			log: func(adapter *Adapter) {
				adapter.With(watermillLog.LogFields{"component": "router"}).Info("routing", nil)
			},
			wantText:  "routing",
			wantLevel: logger_domain.LevelInternal,
			wantAttrs: map[string]string{"component": "router"},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			logger, store := newRecordingLogger()
			tc.log(&Adapter{logger: logger})

			records := store.snapshot()
			require.Len(t, records, 1)
			assert.Equal(t, tc.wantText, records[0].message)
			assert.Equal(t, tc.wantLevel, records[0].level)
			for key, value := range tc.wantAttrs {
				assert.Equal(t, value, records[0].attrs[key], "attribute %q", key)
			}
		})
	}
}
