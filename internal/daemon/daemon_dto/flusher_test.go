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

package daemon_dto

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type nonFlushResponseWriter struct {
	header http.Header
}

func (w *nonFlushResponseWriter) Header() http.Header       { return w.header }
func (*nonFlushResponseWriter) Write(p []byte) (int, error) { return len(p), nil }
func (*nonFlushResponseWriter) WriteHeader(int)             {}

type flushErrorOnlyWriter struct {
	header  http.Header
	flushed int
}

func (w *flushErrorOnlyWriter) Header() http.Header       { return w.header }
func (*flushErrorOnlyWriter) Write(p []byte) (int, error) { return len(p), nil }
func (*flushErrorOnlyWriter) WriteHeader(int)             {}
func (w *flushErrorOnlyWriter) FlushError() error {
	w.flushed++
	return nil
}

type cyclicUnwrapWriter struct {
	header http.Header
	next   http.ResponseWriter
}

func (w *cyclicUnwrapWriter) Header() http.Header         { return w.header }
func (*cyclicUnwrapWriter) Write(p []byte) (int, error)   { return len(p), nil }
func (*cyclicUnwrapWriter) WriteHeader(int)               {}
func (w *cyclicUnwrapWriter) Unwrap() http.ResponseWriter { return w.next }

func TestSupportsFlushingAndResolveFlusher(t *testing.T) {
	t.Parallel()

	t.Run("nil writer is not flushable", func(t *testing.T) {
		t.Parallel()

		assert.False(t, SupportsFlushing(nil))
		flusher, ok := ResolveFlusher(nil)
		assert.False(t, ok)
		assert.Nil(t, flusher)
	})

	t.Run("direct http.Flusher is detected and flushed", func(t *testing.T) {
		t.Parallel()

		recorder := httptest.NewRecorder()
		assert.True(t, SupportsFlushing(recorder))
		flusher, ok := ResolveFlusher(recorder)
		require.True(t, ok)
		flusher.Flush()
		assert.True(t, recorder.Flushed)
	})

	t.Run("FlushError writer is detected and flushed", func(t *testing.T) {
		t.Parallel()

		writer := &flushErrorOnlyWriter{header: make(http.Header)}
		assert.True(t, SupportsFlushing(writer))
		flusher, ok := ResolveFlusher(writer)
		require.True(t, ok)
		flusher.Flush()
		assert.Equal(t, 1, writer.flushed)
	})

	t.Run("PikoRequestCtx unwraps to underlying flusher", func(t *testing.T) {
		t.Parallel()

		recorder := httptest.NewRecorder()
		pctx := &PikoRequestCtx{ResponseWriter: recorder}

		_, directlyImplementsFlusher := http.ResponseWriter(pctx).(http.Flusher)
		assert.False(t, directlyImplementsFlusher, "PikoRequestCtx must not unconditionally implement http.Flusher")
		assert.True(t, SupportsFlushing(pctx))

		flusher, ok := ResolveFlusher(pctx)
		require.True(t, ok)
		flusher.Flush()
		assert.True(t, recorder.Flushed)
	})

	t.Run("PikoRequestCtx over non-flusher reports unsupported", func(t *testing.T) {
		t.Parallel()

		pctx := &PikoRequestCtx{ResponseWriter: &nonFlushResponseWriter{header: make(http.Header)}}
		assert.False(t, SupportsFlushing(pctx))

		flusher, ok := ResolveFlusher(pctx)
		assert.False(t, ok)
		assert.Nil(t, flusher)
		assert.ErrorIs(t, http.NewResponseController(pctx).Flush(), http.ErrNotSupported)
	})

	t.Run("cyclic Unwrap chain terminates safely", func(t *testing.T) {
		t.Parallel()

		cyclic := &cyclicUnwrapWriter{header: make(http.Header)}
		cyclic.next = cyclic
		assert.False(t, SupportsFlushing(cyclic))
	})
}
