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

package quickpackages

import (
	"bytes"

	"piko.sh/piko/internal/runeutil"
)

// cappedBuffer retains a bounded prefix of the bytes written and records whether it
// discarded any bytes.
type cappedBuffer struct {
	// buffer holds the kept bytes.
	buffer bytes.Buffer

	// limit is the most bytes kept.
	limit int

	// truncated is true once any written byte was discarded.
	truncated bool
}

// Write keeps as much of data as fits under the limit.
//
// Takes data ([]byte) which contains the bytes to write.
//
// Returns int which is always len(data), as discarded bytes count as written.
// Returns error which is always nil.
func (c *cappedBuffer) Write(data []byte) (int, error) {
	if c.truncated {
		return len(data), nil
	}
	room := c.limit - c.buffer.Len()
	if len(data) <= room {
		_, _ = c.buffer.Write(data)
		return len(data), nil
	}
	c.truncated = true
	_, _ = c.buffer.WriteString(runeutil.TruncateBytes(string(data[:room+1]), room))
	return len(data), nil
}

// text returns the kept bytes as text, noting when some were discarded.
//
// Returns string which is the kept text.
func (c *cappedBuffer) text() string {
	if c.truncated {
		return c.buffer.String() + "\n(truncated)"
	}
	return c.buffer.String()
}

// newCappedBuffer creates a buffer that keeps at most limit bytes.
//
// Takes limit (int) which is the most bytes kept. Zero or less keeps nothing.
//
// Returns *cappedBuffer which is empty.
func newCappedBuffer(limit int) *cappedBuffer {
	return &cappedBuffer{buffer: bytes.Buffer{}, limit: max(0, limit), truncated: false}
}
