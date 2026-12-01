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

package lsp_adapters

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.lsp.dev/jsonrpc2"
)

type bufferConn struct {
	io.Reader
	written bytes.Buffer
}

func (c *bufferConn) Write(p []byte) (int, error) { return c.written.Write(p) }

func (*bufferConn) Close() error { return nil }

func framed(body string) string {
	return "Content-Length: " + strconv.Itoa(len(body)) + "\r\n\r\n" + body
}

func TestBoundedStreamRead(t *testing.T) {
	const notification = `{"jsonrpc":"2.0","method":"initialized","params":{}}`
	testCases := []struct {
		wantErr    error
		name       string
		input      string
		wantMethod string
		limit      int64
	}{
		{
			name:       "a message within the limit is decoded",
			input:      framed(notification),
			limit:      1024,
			wantMethod: "initialized",
		},
		{
			name:       "unknown headers are ignored",
			input:      "Content-Type: application/vscode-jsonrpc; charset=utf-8\r\n" + framed(notification),
			limit:      1024,
			wantMethod: "initialized",
		},
		{
			name:    "an announced size over the limit is refused before the body is read",
			input:   "Content-Length: 2147483647\r\n\r\n",
			limit:   1024,
			wantErr: errMessageTooLarge,
		},
		{
			name:    "a size over the default limit is refused when no limit is set",
			input:   "Content-Length: 67108865\r\n\r\n",
			wantErr: errMessageTooLarge,
		},
		{
			name:    "a header line longer than the buffer is refused",
			input:   "X-Padding: " + strings.Repeat("a", maxHeaderLineBytes) + "\r\n",
			limit:   1024,
			wantErr: errHeaderTooLarge,
		},
		{
			name:    "too many header lines are refused",
			input:   strings.Repeat("X-Padding: a\r\n", maxHeaderLines+1),
			limit:   1024,
			wantErr: errHeaderTooLarge,
		},
		{
			name:    "a header without a length is refused",
			input:   "Content-Type: json\r\n\r\n",
			limit:   1024,
			wantErr: errMalformedHeader,
		},
		{
			name:    "a header line without a colon is refused",
			input:   "Content-Length 12\r\n\r\n",
			limit:   1024,
			wantErr: errMalformedHeader,
		},
		{
			name:    "a length that is not a number is refused",
			input:   "Content-Length: twelve\r\n\r\n",
			limit:   1024,
			wantErr: errMalformedHeader,
		},
		{
			name:    "a negative length is refused",
			input:   "Content-Length: -4\r\n\r\n",
			limit:   1024,
			wantErr: errMalformedHeader,
		},
		{
			name:    "a body shorter than announced is a read error",
			input:   "Content-Length: 40\r\n\r\n{}",
			limit:   1024,
			wantErr: io.ErrUnexpectedEOF,
		},
		{
			name:    "an end of stream inside the header is a read error",
			input:   "Content-Length: 40",
			limit:   1024,
			wantErr: io.EOF,
		},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			stream := newBoundedStream(&bufferConn{Reader: strings.NewReader(testCase.input)}, testCase.limit)

			message, _, err := stream.Read(t.Context())

			if testCase.wantErr != nil {
				require.ErrorIs(t, err, testCase.wantErr)
				assert.Nil(t, message)
				return
			}
			require.NoError(t, err)
			decoded, ok := message.(*jsonrpc2.Notification)
			require.True(t, ok)
			assert.Equal(t, testCase.wantMethod, decoded.Method())
		})
	}
}

func TestBoundedStreamReadStopsWhenTheContextIsCancelled(t *testing.T) {
	stop := errors.New("connection closing")
	ctx, cancel := context.WithCancelCause(t.Context())
	cancel(stop)
	stream := newBoundedStream(&bufferConn{Reader: strings.NewReader(framed("{}"))}, 1024)

	_, _, err := stream.Read(ctx)

	require.ErrorIs(t, err, stop)
}

func TestBoundedStreamWritesFramesTheBoundedReaderAccepts(t *testing.T) {
	connection := &bufferConn{Reader: strings.NewReader("")}
	writer := newBoundedStream(connection, 1024)
	notification, err := jsonrpc2.NewNotification("piko/analysisComplete", map[string]string{"uri": "file:///a.pk"})
	require.NoError(t, err)

	written, err := writer.Write(t.Context(), notification)
	require.NoError(t, err)
	reader := newBoundedStream(&bufferConn{Reader: bytes.NewReader(connection.written.Bytes())}, 1024)
	message, read, err := reader.Read(t.Context())

	require.NoError(t, err)
	assert.Equal(t, written, read)
	decoded, ok := message.(*jsonrpc2.Notification)
	require.True(t, ok)
	assert.Equal(t, "piko/analysisComplete", decoded.Method())
}
