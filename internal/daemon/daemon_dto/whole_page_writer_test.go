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

type stubWholePageRecorder struct {
	*httptest.ResponseRecorder
	header     string
	body       string
	footer     string
	statusCode int
	called     bool
}

func (s *stubWholePageRecorder) WriteWholePage(statusCode int, header, body, footer []byte) error {
	s.called = true
	s.statusCode = statusCode
	s.header = string(header)
	s.body = string(body)
	s.footer = string(footer)
	return nil
}

type statusCountingWriter struct {
	header   http.Header
	statuses []int
	body     []byte
}

func (w *statusCountingWriter) Header() http.Header { return w.header }
func (w *statusCountingWriter) WriteHeader(code int) {
	w.statuses = append(w.statuses, code)
}
func (w *statusCountingWriter) Write(p []byte) (int, error) {
	w.body = append(w.body, p...)
	return len(p), nil
}

func TestIsInterimStatusCode(t *testing.T) {
	t.Parallel()

	assert.True(t, IsInterimStatusCode(http.StatusContinue))
	assert.True(t, IsInterimStatusCode(http.StatusProcessing))
	assert.True(t, IsInterimStatusCode(http.StatusEarlyHints))
	assert.False(t, IsInterimStatusCode(http.StatusSwitchingProtocols))
	assert.False(t, IsInterimStatusCode(http.StatusOK))
	assert.False(t, IsInterimStatusCode(http.StatusNotFound))
}

func TestForwardWholePage(t *testing.T) {
	t.Parallel()

	t.Run("forwards directly when WholePageWriter is implemented", func(t *testing.T) {
		t.Parallel()

		recorder := &stubWholePageRecorder{ResponseRecorder: httptest.NewRecorder()}
		err := ForwardWholePage(recorder, http.StatusCreated, []byte("<h>"), []byte("<b>"), []byte("<f>"))
		require.NoError(t, err)
		assert.True(t, recorder.called)
		assert.Equal(t, http.StatusCreated, recorder.statusCode)
		assert.Equal(t, "<h>", recorder.header)
		assert.Equal(t, "<b>", recorder.body)
		assert.Equal(t, "<f>", recorder.footer)
	})

	t.Run("falls back to sequential writes and sets Content-Length", func(t *testing.T) {
		t.Parallel()

		recorder := httptest.NewRecorder()
		err := ForwardWholePage(recorder, http.StatusAccepted, []byte("<h>"), nil, []byte("<f>"))
		require.NoError(t, err)
		assert.Equal(t, http.StatusAccepted, recorder.Code)
		assert.Equal(t, "6", recorder.Header().Get("Content-Length"))
		assert.Equal(t, "<h><f>", recorder.Body.String())
	})

	t.Run("skips Content-Length when Content-Encoding is set", func(t *testing.T) {
		t.Parallel()

		recorder := httptest.NewRecorder()
		recorder.Header().Set("Content-Encoding", "gzip")
		err := ForwardWholePage(recorder, 0, []byte("<h>"), []byte("<b>"), []byte("<f>"))
		require.NoError(t, err)
		assert.Equal(t, http.StatusOK, recorder.Code)
		assert.Empty(t, recorder.Header().Get("Content-Length"))
		assert.Equal(t, "<h><b><f>", recorder.Body.String())
	})

	t.Run("zero status preserves already written status without extra WriteHeader", func(t *testing.T) {
		t.Parallel()

		writer := &statusCountingWriter{header: make(http.Header)}
		writer.WriteHeader(http.StatusNotFound)
		err := ForwardWholePage(writer, 0, []byte("<h>"), []byte("404"), []byte("<f>"))
		require.NoError(t, err)
		assert.Equal(t, []int{http.StatusNotFound}, writer.statuses)
		assert.Equal(t, "<h>404<f>", string(writer.body))
	})
}

func TestPikoRequestCtx_WriteWholePageZeroStatus(t *testing.T) {
	t.Parallel()

	t.Run("records 200 when no prior status was written", func(t *testing.T) {
		t.Parallel()

		recorder := httptest.NewRecorder()
		requestCarrier := &PikoRequestCtx{ResponseWriter: recorder}
		require.NoError(t, requestCarrier.WriteWholePage(0, []byte("<h>"), []byte("<b>"), []byte("<f>")))
		assert.Equal(t, http.StatusOK, requestCarrier.ResponseStatusCode)
		assert.Equal(t, http.StatusOK, recorder.Code)
		assert.Equal(t, "9", recorder.Header().Get("Content-Length"))
	})

	t.Run("preserves already recorded error status", func(t *testing.T) {
		t.Parallel()

		writer := &statusCountingWriter{header: make(http.Header)}
		requestCarrier := &PikoRequestCtx{ResponseWriter: writer}
		requestCarrier.WriteHeader(http.StatusNotFound)
		require.NoError(t, requestCarrier.WriteWholePage(0, []byte("<h>"), []byte("404"), []byte("<f>")))
		assert.Equal(t, http.StatusNotFound, requestCarrier.ResponseStatusCode)
		assert.Equal(t, []int{http.StatusNotFound}, writer.statuses)
	})
}

func TestPikoRequestCtx_WriteHeaderIgnoresInterimAndPreservesFirstFinal(t *testing.T) {
	t.Parallel()

	recorder := httptest.NewRecorder()
	requestCarrier := &PikoRequestCtx{ResponseWriter: recorder}

	requestCarrier.WriteHeader(http.StatusEarlyHints)
	assert.Zero(t, requestCarrier.ResponseStatusCode, "103 Early Hints must not record final status")

	requestCarrier.WriteHeader(http.StatusNotFound)
	assert.Equal(t, http.StatusNotFound, requestCarrier.ResponseStatusCode)

	requestCarrier.WriteHeader(http.StatusOK)
	assert.Equal(t, http.StatusNotFound, requestCarrier.ResponseStatusCode, "subsequent WriteHeader must not overwrite final status")
}
