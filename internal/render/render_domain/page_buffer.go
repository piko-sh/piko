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
	"io"
	"net/http"
	"strconv"

	"piko.sh/piko/internal/daemon/daemon_dto"
)

const (
	// headerContentLength is the Content-Length response header.
	headerContentLength = "Content-Length"

	// headerContentEncoding is the Content-Encoding response header.
	headerContentEncoding = "Content-Encoding"
)

// writePageBytes writes a complete rendered page with one write. When
// daemon_dto.PageContentLengthAllowed permits it, it also sets Content-Length, so the
// response is sent whole instead of in chunks.
//
// Takes w (io.Writer) which receives the rendered output.
// Takes response (http.ResponseWriter) which provides the HTTP response headers, or nil.
// Takes page ([]byte) which contains the complete rendered page bytes.
//
// Returns error which reports a page write failure.
func writePageBytes(w io.Writer, response http.ResponseWriter, page []byte) error {
	if len(page) == 0 {
		return nil
	}
	if response != nil {
		header := response.Header()
		if daemon_dto.PageContentLengthAllowed(header) {
			header.Set(headerContentLength, strconv.Itoa(len(page)))
		}
	}
	_, err := w.Write(page)
	return err
}

// writeThreeSegmentPage delivers header, body, and footer directly to w without copying
// body into a combined page buffer. When w implements daemon_dto.WholePageWriter and no
// Content-Encoding is set, it delegates directly to WriteWholePage.
//
// Takes w (io.Writer) which receives the segments.
// Takes response (http.ResponseWriter) which carries the response headers, or nil.
// Takes header ([]byte) which is the leading document head segment.
// Takes body ([]byte) which is the pre-rendered body segment.
// Takes footer ([]byte) which is the trailing document footer segment.
//
// It differs from daemon_dto.ForwardWholePage, which writes to the response itself: here
// the bytes go to w, which may be a different writer than the response whose headers are
// set, and a response with a Content-Encoding is never sent through the whole-page fast
// path.
//
// Returns error when writing any segment fails.
func writeThreeSegmentPage(
	w io.Writer,
	response http.ResponseWriter,
	header, body, footer []byte,
) error {
	total := len(header) + len(body) + len(footer)
	if total == 0 {
		return nil
	}

	if handled, err := tryDirectPageWrite(w, response, header, body, footer, total); handled {
		return err
	}

	for _, segment := range [...][]byte{header, body, footer} {
		if len(segment) == 0 {
			continue
		}
		if _, err := w.Write(segment); err != nil {
			return err
		}
	}
	return nil
}

// tryDirectPageWrite delegates to daemon_dto.WholePageWriter when available and sets
// Content-Length on standard responses that daemon_dto.PageContentLengthAllowed permits.
//
// Takes w (io.Writer) which receives the rendered output.
// Takes response (http.ResponseWriter) which provides the HTTP response headers.
// Takes header ([]byte) which holds the leading page segment.
// Takes body ([]byte) which holds the rendered body segment.
// Takes footer ([]byte) which holds the trailing page segment.
// Takes total (int) which gives the combined length of the three segments.
//
// Returns bool which reports whether the writer handled the segmented write.
// Returns error which reports a failure from that write.
func tryDirectPageWrite(
	w io.Writer,
	response http.ResponseWriter,
	header, body, footer []byte,
	total int,
) (bool, error) {
	if response == nil {
		return false, nil
	}
	responseHeader := response.Header()
	if len(responseHeader[headerContentEncoding]) > 0 {
		return false, nil
	}
	if fastWriter, ok := w.(daemon_dto.WholePageWriter); ok {
		return true, fastWriter.WriteWholePage(0, header, body, footer)
	}
	if daemon_dto.PageContentLengthAllowed(responseHeader) {
		responseHeader[headerContentLength] = []string{strconv.Itoa(total)}
	}
	return false, nil
}
