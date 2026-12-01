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
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"strconv"

	"go.lsp.dev/jsonrpc2"
)

const (
	// DefaultMaxMessageBytes limits incoming JSON-RPC message bodies to 64 MiB by default.
	DefaultMaxMessageBytes int64 = 64 * 1024 * 1024

	// maxHeaderLineBytes limits the size of a header line including its terminator.
	maxHeaderLineBytes = 4096

	// maxHeaderLines limits the number of header lines including the terminating blank line.
	maxHeaderLines = 16

	// headerContentLength is the header that carries the size of the message body.
	headerContentLength = "Content-Length"
)

var (
	// errMessageTooLarge reports an announced body size above the stream's limit.
	errMessageTooLarge = errors.New("lsp: message exceeds maximum size")

	// errHeaderTooLarge reports a header with too many lines or an oversized line.
	errHeaderTooLarge = errors.New("lsp: message header exceeds maximum size")

	// errMalformedHeader is returned when a header block cannot be parsed.
	errMalformedHeader = errors.New("lsp: malformed message header")
)

// boundedStream reads Content-Length-framed JSON-RPC messages with bounded headers and
// rejects oversized bodies before allocation.
type boundedStream struct {
	jsonrpc2.Stream

	// in buffers header and body reads from the connection.
	in *bufio.Reader

	// maxMessageBytes is the largest message body the stream accepts.
	maxMessageBytes int64
}

// Read decodes one framed JSON-RPC message. An oversized Content-Length produces an error
// wrapping errMessageTooLarge before Read reads or allocates the body.
//
// Returns jsonrpc2.Message which is the decoded message, or nil on error.
// Returns int64 which counts header bytes read and includes body bytes only after the
// entire body has been read.
// Returns error when cancelled before reading, when reading fails or when the framing or
// message is invalid.
func (s *boundedStream) Read(ctx context.Context) (jsonrpc2.Message, int64, error) {
	if err := ctx.Err(); err != nil {
		return nil, 0, context.Cause(ctx)
	}
	length, total, err := s.readHeader()
	if err != nil {
		return nil, total, err
	}
	data := make([]byte, length)
	if _, err := io.ReadFull(s.in, data); err != nil {
		return nil, total, fmt.Errorf("reading LSP message body: %w", err)
	}
	total += length
	message, err := jsonrpc2.DecodeMessage(data)
	if err != nil {
		return nil, total, fmt.Errorf("decoding LSP message: %w", err)
	}
	return message, total, nil
}

// readHeader reads and validates the next JSON-RPC header block.
//
// Returns length (int64) which is the announced body length, or zero on error.
// Returns total (int64) which counts header bytes read, including on error.
// Returns err (error) when a read fails, the header exceeds its limits or the header
// contains a malformed line or lacks a valid Content-Length.
func (s *boundedStream) readHeader() (length, total int64, err error) {
	for range maxHeaderLines {
		var line []byte
		line, err = s.in.ReadSlice('\n')
		total += int64(len(line))
		if errors.Is(err, bufio.ErrBufferFull) {
			return 0, total, fmt.Errorf("%w: a header line is longer than %d bytes", errHeaderTooLarge, maxHeaderLineBytes)
		}
		if err != nil {
			return 0, total, fmt.Errorf("reading LSP message header: %w", err)
		}
		line = bytes.TrimSpace(line)
		if len(line) == 0 {
			return s.checkLength(length, total)
		}
		name, value, found := bytes.Cut(line, []byte(":"))
		if !found {
			return 0, total, fmt.Errorf("%w: line %q has no colon", errMalformedHeader, line)
		}
		if string(name) != headerContentLength {
			continue
		}
		length, err = strconv.ParseInt(string(bytes.TrimSpace(value)), 10, 64)
		if err != nil {
			return 0, total, fmt.Errorf("%w: parsing %s: %w", errMalformedHeader, headerContentLength, err)
		}
	}
	return 0, total, fmt.Errorf("%w: more than %d header lines", errHeaderTooLarge, maxHeaderLines)
}

// checkLength validates the Content-Length of a complete header block.
//
// Takes length (int64) which is the announced body length, zero when absent.
// Takes total (int64) which is the number of header bytes read.
//
// Returns validLength (int64) which is length when it is valid.
// Returns headerBytes (int64) which is total.
// Returns err (error) when length is missing, not positive, or over the limit.
func (s *boundedStream) checkLength(length, total int64) (validLength, headerBytes int64, err error) {
	switch {
	case length <= 0:
		return 0, total, fmt.Errorf("%w: missing or non-positive %s", errMalformedHeader, headerContentLength)
	case length > s.maxMessageBytes:
		return 0, total, fmt.Errorf("%w: %s %d is over the limit of %d bytes",
			errMessageTooLarge, headerContentLength, length, s.maxMessageBytes)
	}
	return length, total, nil
}

// newBoundedStream frames JSON-RPC messages over conn, refusing messages larger than
// maxMessageBytes.
//
// Takes conn (io.ReadWriteCloser) which is the connection to the editor.
// Takes maxMessageBytes (int64) which limits incoming body bytes. A nonpositive limit
// selects DefaultMaxMessageBytes.
//
// Returns jsonrpc2.Stream which reads bounded messages and writes framed ones.
func newBoundedStream(conn io.ReadWriteCloser, maxMessageBytes int64) jsonrpc2.Stream {
	if maxMessageBytes <= 0 {
		maxMessageBytes = DefaultMaxMessageBytes
	}
	return &boundedStream{
		Stream:          jsonrpc2.NewStream(conn),
		in:              bufio.NewReaderSize(conn, maxHeaderLineBytes),
		maxMessageBytes: maxMessageBytes,
	}
}
