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

package pwkframe

import (
	"bytes"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/periwinkle/wire"
)

func TestIsTruncated(t *testing.T) {
	t.Parallel()

	header := make([]byte, wire.HeaderSize)
	copy(header, []byte("PWK1"))
	longHeader := append(bytes.Clone(header), make([]byte, 16)...)

	fullValid := make([]byte, wire.HeaderSize+16)
	require.NoError(t, wire.WriteFrameHeader(fullValid, wire.Header{
		FormatVersion:   wire.FormatVersionV1,
		TotalByteLength: uint32(len(fullValid)),
	}))

	fullDeclaredLonger := make([]byte, wire.HeaderSize+16)
	require.NoError(t, wire.WriteFrameHeader(fullDeclaredLonger, wire.Header{
		FormatVersion:   wire.FormatVersionV1,
		TotalByteLength: uint32(len(fullDeclaredLonger) + 32),
	}))

	shortHeaderFrame := make([]byte, wire.ShortHeaderSize+8)
	require.NoError(t, wire.WriteFrameHeader(shortHeaderFrame, wire.Header{
		FormatVersion:   wire.FormatVersionV1,
		Flags:           wire.FlagShortHeader,
		TotalByteLength: uint32(len(shortHeaderFrame)),
	}))

	shortDeclaredLonger := make([]byte, wire.ShortHeaderSize+8)
	require.NoError(t, wire.WriteFrameHeader(shortDeclaredLonger, wire.Header{
		FormatVersion:   wire.FormatVersionV1,
		Flags:           wire.FlagShortHeader,
		TotalByteLength: uint32(len(shortDeclaredLonger) + 16),
	}))

	incompleteFullHeader := bytes.Clone(fullValid[:wire.ShortHeaderSize+8])

	assert.True(t, IsTruncated(nil, errors.New("any")), "empty buffer")
	assert.True(t, IsTruncated(make([]byte, wire.ShortHeaderSize-1), errors.New("any")), "shorter than short header")
	assert.True(t, IsTruncated(make([]byte, 100), wire.ErrTruncated), "wire.ErrTruncated")
	assert.False(t, IsTruncated(longHeader, wire.ErrInvalidMagic), "unparseable header")
	assert.True(t, IsTruncated(fullDeclaredLonger, wire.ErrBoundsViolation), "full header declaring more bytes than present")
	assert.False(t, IsTruncated(fullValid, wire.ErrSchemaMismatch), "full header matching buffer length")
	assert.False(t, IsTruncated(shortHeaderFrame, wire.ErrSchemaMismatch), "short header under 48 bytes with non-truncation error")
	assert.True(t, IsTruncated(shortDeclaredLonger, wire.ErrBoundsViolation), "short header declaring more bytes than present")
	assert.True(t, IsTruncated(incompleteFullHeader, wire.ErrBoundsViolation), "incomplete full header")
}

func TestIsSchemaMismatch(t *testing.T) {
	t.Parallel()

	assert.True(t, IsSchemaMismatch(wire.ErrSchemaMismatch))
	assert.True(t, IsSchemaMismatch(wire.ErrUnsupportedVersion))
	assert.True(t, IsSchemaMismatch(wire.ErrInvalidMagic))
	assert.False(t, IsSchemaMismatch(wire.ErrChecksumMismatch))
	assert.False(t, IsSchemaMismatch(wire.ErrTruncated))
}
