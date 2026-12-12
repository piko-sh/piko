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

package render_domain

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type stubDirectPageWriter struct {
	header     http.Header
	body       []byte
	statusCode int
	called     bool
}

func (w *stubDirectPageWriter) Header() http.Header       { return w.header }
func (*stubDirectPageWriter) Write(p []byte) (int, error) { return len(p), nil }
func (*stubDirectPageWriter) WriteHeader(int)             {}
func (w *stubDirectPageWriter) WriteWholePage(statusCode int, header, body, footer []byte) error {
	w.called = true
	w.statusCode = statusCode
	w.body = append(w.body, header...)
	w.body = append(w.body, body...)
	w.body = append(w.body, footer...)
	return nil
}

func TestWritePageBytes_SendsACompletePageWithItsLength(t *testing.T) {
	t.Parallel()

	recorder := httptest.NewRecorder()
	require.NoError(t, writePageBytes(recorder, recorder, []byte("<html>ok</html>")))

	assert.Equal(t, "15", recorder.Header().Get(headerContentLength))
	assert.Equal(t, "<html>ok</html>", recorder.Body.String())
}

func TestWritePageBytes_LeavesTheLengthToAnEncodedResponse(t *testing.T) {
	t.Parallel()

	recorder := httptest.NewRecorder()
	recorder.Header().Set(headerContentEncoding, "br")

	require.NoError(t, writePageBytes(recorder, recorder, []byte("body")))

	assert.Empty(t, recorder.Header().Get(headerContentLength))
	assert.Equal(t, "body", recorder.Body.String())
}

func TestWritePageBytes_WritesNothingForAnEmptyPage(t *testing.T) {
	t.Parallel()

	recorder := httptest.NewRecorder()

	require.NoError(t, writePageBytes(recorder, recorder, nil))

	assert.Empty(t, recorder.Header().Get(headerContentLength))
	assert.False(t, recorder.Flushed)
	assert.Zero(t, recorder.Body.Len())
}

func TestWriteThreeSegmentPage_PassesZeroStatusToDirectPageWriter(t *testing.T) {
	t.Parallel()

	writer := &stubDirectPageWriter{header: make(http.Header)}
	err := writeThreeSegmentPage(writer, writer, []byte("<h>"), []byte("<b>"), []byte("<f>"))
	require.NoError(t, err)

	assert.True(t, writer.called)
	assert.Zero(t, writer.statusCode, "status 0 preserves already-written status codes such as 404/500")
	assert.Equal(t, "<h><b><f>", string(writer.body))
}

func TestWriteThreeSegmentPage_KeepsPriorStatus(t *testing.T) {
	t.Parallel()

	recorder := httptest.NewRecorder()
	err := writeThreeSegmentPage(recorder, recorder, []byte("<h>"), []byte("<b>"), []byte("<f>"))
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, recorder.Code)
	assert.Equal(t, "9", recorder.Header().Get(headerContentLength))
	assert.Equal(t, "<h><b><f>", recorder.Body.String())

	errRecorder := httptest.NewRecorder()
	errRecorder.WriteHeader(http.StatusNotFound)
	err = writeThreeSegmentPage(errRecorder, errRecorder, []byte("<h>"), []byte("404"), []byte("<f>"))
	require.NoError(t, err)
	assert.Equal(t, http.StatusNotFound, errRecorder.Code)
	assert.Equal(t, "<h>404<f>", errRecorder.Body.String())
}

func TestWritePageBytes_SendsANoStorePageWithoutALength(t *testing.T) {
	t.Parallel()

	recorder := httptest.NewRecorder()
	recorder.Header().Set("Cache-Control", "private, no-store")

	require.NoError(t, writePageBytes(recorder, recorder, []byte("<html>ok</html>")))

	assert.Empty(t, recorder.Header().Get(headerContentLength))
	assert.Equal(t, "<html>ok</html>", recorder.Body.String())
}

func TestWriteThreeSegmentPage_SendsANoStorePageWithoutALength(t *testing.T) {
	t.Parallel()

	recorder := httptest.NewRecorder()
	recorder.Header().Set("Cache-Control", "no-store")

	require.NoError(t, writeThreeSegmentPage(recorder, recorder, []byte("<h>"), []byte("<b>"), []byte("<f>")))

	assert.Empty(t, recorder.Header().Get(headerContentLength))
	assert.Equal(t, "<h><b><f>", recorder.Body.String())
}
