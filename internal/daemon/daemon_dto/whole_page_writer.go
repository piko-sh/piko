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
	"strconv"
)

const (
	// wholePageHeaderContentLength is the canonical Content-Length response header key.
	wholePageHeaderContentLength = "Content-Length"

	// wholePageHeaderContentEncoding is the canonical Content-Encoding response header key.
	wholePageHeaderContentEncoding = "Content-Encoding"
)

// WholePageWriter is an optional http.ResponseWriter extension that commits statusCode
// and writes the three page segments (header, body, footer) in one call. A zero
// statusCode preserves any already-written status code or defaults to 200 OK when headers
// have not yet been written.
type WholePageWriter interface {
	// WriteWholePage writes the status code and the three ordered page segments.
	//
	// Takes statusCode (int) which sets the HTTP status, or zero to use the writer's current
	// status.
	// Takes header ([]byte) which holds the leading page segment.
	// Takes body ([]byte) which holds the rendered body segment.
	// Takes footer ([]byte) which holds the trailing page segment.
	//
	// Returns error which reports the first write failure.
	WriteWholePage(statusCode int, header, body, footer []byte) error
}

// ForwardWholePage forwards a three-segment page write to writer when it implements
// WholePageWriter, or sets Content-Length (when PageContentLengthAllowed), optionally
// writes a non-zero statusCode, and writes each non-empty segment sequentially via
// standard http.ResponseWriter methods.
//
// Takes writer (http.ResponseWriter) which receives the response.
// Takes statusCode (int) which is the HTTP status code to commit, or zero to preserve an
// already-written status or default to 200 OK on first write.
// Takes header ([]byte) which is the leading HTML head segment.
// Takes body ([]byte) which is the main rendered body segment.
// Takes footer ([]byte) which is the trailing HTML footer segment.
//
// Returns error when writing any segment fails.
func ForwardWholePage(writer http.ResponseWriter, statusCode int, header, body, footer []byte) error {
	if fastWriter, ok := writer.(WholePageWriter); ok {
		return fastWriter.WriteWholePage(statusCode, header, body, footer)
	}
	total := len(header) + len(body) + len(footer)
	if total > 0 {
		responseHeader := writer.Header()
		if PageContentLengthAllowed(responseHeader) {
			responseHeader[wholePageHeaderContentLength] = []string{strconv.Itoa(total)}
		}
	}
	if statusCode != 0 {
		writer.WriteHeader(statusCode)
	}
	for _, segment := range [...][]byte{header, body, footer} {
		if len(segment) == 0 {
			continue
		}
		if _, err := writer.Write(segment); err != nil {
			return err
		}
	}
	return nil
}

// IsInterimStatusCode reports whether statusCode is an interim 1xx HTTP status code other
// than 101 Switching Protocols, which commits the connection upgrade.
//
// Takes statusCode (int) which is the HTTP status code to classify.
//
// Returns bool which is true for non-terminal 1xx interim status codes.
func IsInterimStatusCode(statusCode int) bool {
	return statusCode >= http.StatusContinue && statusCode < http.StatusOK && statusCode != http.StatusSwitchingProtocols
}
