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

package daemon_adapters

import (
	"bytes"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type unwrapOnlyResponseWriter struct {
	http.ResponseWriter
}

func (w *unwrapOnlyResponseWriter) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}

func TestCompressedResponseWriter_FlushReachesWrappedFlusher(t *testing.T) {
	t.Parallel()

	recorder := httptest.NewRecorder()
	writer := &compressedResponseWriter{
		ResponseWriter: &unwrapOnlyResponseWriter{ResponseWriter: recorder},
		compressor:     nopWriteCloser{Writer: &bytes.Buffer{}},
	}

	writer.Flush()

	assert.True(t, recorder.Flushed, "Flush must reach net/http through wrappers that only implement Unwrap")
	assert.Same(t, writer.ResponseWriter, writer.Unwrap())
}

type plainResponseWriter struct {
	header http.Header
}

func (w *plainResponseWriter) Header() http.Header { return w.header }

func (*plainResponseWriter) Write(p []byte) (int, error) { return len(p), nil }

func (*plainResponseWriter) WriteHeader(int) {}

type failingFlushCompressor struct {
	nopWriteCloser
}

func (failingFlushCompressor) Flush() error { return errFlushTest }

var (
	errFlushTest = errors.New("flush failed")
)

func TestCompressedResponseWriter_FlushError(t *testing.T) {
	t.Parallel()

	t.Run("a response that cannot flush reports ErrNotSupported", func(t *testing.T) {
		t.Parallel()

		writer := &compressedResponseWriter{
			ResponseWriter: &plainResponseWriter{header: make(http.Header)},
			compressor:     nopWriteCloser{Writer: &bytes.Buffer{}},
		}

		require.ErrorIs(t, writer.FlushError(), http.ErrNotSupported)
		assert.NotPanics(t, writer.Flush, "Flush ignores a response that cannot flush")
	})

	t.Run("a compressor flush failure is reported", func(t *testing.T) {
		t.Parallel()

		recorder := httptest.NewRecorder()
		writer := &compressedResponseWriter{
			ResponseWriter: recorder,
			compressor:     failingFlushCompressor{nopWriteCloser: nopWriteCloser{Writer: &bytes.Buffer{}}},
		}

		require.ErrorIs(t, writer.FlushError(), errFlushTest)
		assert.False(t, recorder.Flushed, "the response is not flushed when the compressor failed")
		assert.NotPanics(t, writer.Flush, "Flush logs the failure")
	})

	t.Run("http.ResponseController reaches FlushError", func(t *testing.T) {
		t.Parallel()

		writer := &compressedResponseWriter{
			ResponseWriter: httptest.NewRecorder(),
			compressor:     failingFlushCompressor{nopWriteCloser: nopWriteCloser{Writer: &bytes.Buffer{}}},
		}

		require.ErrorIs(t, http.NewResponseController(writer).Flush(), errFlushTest)
	})
}
