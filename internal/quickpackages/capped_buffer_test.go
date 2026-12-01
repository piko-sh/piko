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
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCappedBufferKeepsWritesWithinTheLimit(t *testing.T) {
	t.Parallel()

	buffer := newCappedBuffer(8)
	written, err := buffer.Write([]byte("abc"))
	require.NoError(t, err)
	assert.Equal(t, 3, written)
	written, err = buffer.Write([]byte("defgh"))
	require.NoError(t, err)
	assert.Equal(t, 5, written)

	assert.False(t, buffer.truncated)
	assert.Equal(t, "abcdefgh", buffer.text())
}

func TestCappedBufferDiscardsAndFlagsWritesPastTheLimit(t *testing.T) {
	t.Parallel()

	buffer := newCappedBuffer(4)
	written, err := buffer.Write([]byte("abcdef"))
	require.NoError(t, err)
	assert.Equal(t, 6, written)
	written, err = buffer.Write([]byte("g"))
	require.NoError(t, err)
	assert.Equal(t, 1, written)

	assert.True(t, buffer.truncated)
	assert.Equal(t, "abcd", buffer.buffer.String())
	assert.Equal(t, "abcd\n(truncated)", buffer.text())
}

func TestCappedBufferNeverSplitsAMultiByteCharacter(t *testing.T) {
	t.Parallel()

	buffer := newCappedBuffer(5)
	_, err := buffer.Write([]byte("ééé"))
	require.NoError(t, err)

	assert.True(t, buffer.truncated)
	assert.Equal(t, "éé", buffer.buffer.String())
	assert.True(t, utf8.Valid(buffer.buffer.Bytes()))
}

func TestCappedBufferWithANonPositiveLimitKeepsNothing(t *testing.T) {
	t.Parallel()

	buffer := newCappedBuffer(-1)
	_, err := buffer.Write([]byte("a"))
	require.NoError(t, err)

	assert.True(t, buffer.truncated)
	assert.Zero(t, buffer.buffer.Len())
}
