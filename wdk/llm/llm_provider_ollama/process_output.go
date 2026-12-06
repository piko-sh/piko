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

package llm_provider_ollama

import (
	"bytes"
	"context"
	"sync"
	"unicode/utf8"

	"piko.sh/piko/wdk/logger"
)

const (
	// maxOutputLineBytes caps one relayed line of managed Ollama output; longer lines are
	// cut at this length and the remainder is counted and discarded.
	maxOutputLineBytes = 64 << 10
)

// outputRelay logs managed Ollama output one line at a time and bounds the partial-line
// buffer.
type outputRelay struct {
	// relayLine logs a line and may be called concurrently outside mu.
	relayLine func(line relayedLine)

	// pending holds the current partial line.
	pending []byte

	// droppedBytes counts the bytes of the current line cut off by maxOutputLineBytes.
	droppedBytes int

	// mu guards pending and droppedBytes.
	mu sync.Mutex
}

// relayedLine is one complete line of subprocess output ready to be logged.
type relayedLine struct {
	// output holds the line without its line ending.
	output string

	// truncatedBytes counts the bytes cut off the line by maxOutputLineBytes.
	truncatedBytes int
}

// Write relays every complete line in data and buffers any trailing partial line.
//
// Each call waits for its lines to be logged. Concurrent writes can log out of order.
//
// Takes data ([]byte) which is the next chunk of subprocess output.
//
// Returns int which is always len(data).
// Returns error which is always nil.
func (r *outputRelay) Write(data []byte) (int, error) {
	written := len(data)
	for _, line := range r.collectLines(data) {
		r.relayLine(line)
	}
	return written, nil
}

// Flush relays any buffered partial line.
//
// Concurrency: Flush releases the buffer lock before logging and may overlap a write.
func (r *outputRelay) Flush() {
	r.mu.Lock()
	hasPending := len(r.pending) > 0 || r.droppedBytes > 0
	var line relayedLine
	if hasPending {
		line = r.takePending()
	}
	r.mu.Unlock()

	if hasPending {
		r.relayLine(line)
	}
}

// collectLines splits subprocess output into lines and keeps the unfinished line.
//
// Takes data ([]byte) which is the next chunk of subprocess output.
//
// Returns []relayedLine which holds the completed lines in order.
//
// Concurrency: The relay locks the partial-line buffer while appending data.
func (r *outputRelay) collectLines(data []byte) []relayedLine {
	r.mu.Lock()
	defer r.mu.Unlock()

	var lines []relayedLine
	for len(data) > 0 {
		line, rest, found := bytes.Cut(data, []byte{'\n'})
		r.appendPending(line)
		if !found {
			break
		}
		lines = append(lines, r.takePending())
		data = rest
	}
	return lines
}

// appendPending adds chunk to the partial line, cutting it at a rune boundary once the
// line reaches maxOutputLineBytes.
//
// Takes chunk ([]byte) which is the next part of the current line.
func (r *outputRelay) appendPending(chunk []byte) {
	room := maxOutputLineBytes - len(r.pending)
	if len(chunk) <= room {
		r.pending = append(r.pending, chunk...)
		return
	}

	cut := max(room, 0)
	for cut > 0 && !utf8.RuneStart(chunk[cut]) {
		cut--
	}
	r.pending = append(r.pending, chunk[:cut]...)
	r.droppedBytes += len(chunk) - cut
}

// takePending returns the buffered line and resets the buffer.
//
// The caller must hold mu.
//
// Returns relayedLine which is the buffered line.
func (r *outputRelay) takePending() relayedLine {
	line := relayedLine{
		output:         string(bytes.TrimSuffix(r.pending, []byte{'\r'})),
		truncatedBytes: r.droppedBytes,
	}
	r.pending = r.pending[:0]
	r.droppedBytes = 0
	return line
}

// newOutputRelay creates an output relay that logs through the context logger.
//
// Returns *outputRelay which is ready to be used as a subprocess output writer.
func newOutputRelay(ctx context.Context) *outputRelay {
	return &outputRelay{
		relayLine: func(line relayedLine) {
			ctx, l := logger.From(ctx, log)
			if line.truncatedBytes > 0 {
				l.Trace(ctx, "Ollama output",
					logger.String("output", line.output),
					logger.Int("truncated_bytes", line.truncatedBytes),
				)
				return
			}
			l.Trace(ctx, "Ollama output", logger.String("output", line.output))
		},
		pending:      nil,
		droppedBytes: 0,
		mu:           sync.Mutex{},
	}
}
