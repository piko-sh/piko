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

package framecompress

import (
	"bytes"
	"fmt"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/periwinkle/wire"
	"piko.sh/piko/internal/generator/generator_schema/generation_state_pwk"
)

func TestCodecRoundTrip(t *testing.T) {
	t.Parallel()

	frame := testFrame(t, 200)
	codec := New(nil)
	t.Cleanup(func() { require.NoError(t, codec.Close()) })

	stored, err := codec.Encode(frame)
	require.NoError(t, err)
	assert.True(t, codec.Compressed())
	assert.True(t, bytes.HasPrefix(stored, []byte(zstdMagic)))
	assert.Less(t, len(stored), len(frame))

	decoded, err := codec.Decode(stored)
	require.NoError(t, err)
	assert.Equal(t, frame, decoded)
}

func TestCodecReadsPlainFrames(t *testing.T) {
	t.Parallel()

	frame := testFrame(t, 10)
	codec := New(nil)
	t.Cleanup(func() { require.NoError(t, codec.Close()) })

	decoded, err := codec.Decode(frame)
	require.NoError(t, err)
	assert.Equal(t, frame, decoded)
}

func TestCodecWithCompressionOff(t *testing.T) {
	t.Parallel()

	frame := testFrame(t, 10)
	codec := New(nil, WithCompression(false))
	t.Cleanup(func() { require.NoError(t, codec.Close()) })

	stored, err := codec.Encode(frame)
	require.NoError(t, err)
	assert.False(t, codec.Compressed())
	assert.Equal(t, frame, stored)

	compressed, err := New(nil).Encode(frame)
	require.NoError(t, err)
	decoded, err := codec.Decode(compressed)
	require.NoError(t, err, "a codec with compression off still reads compressed data")
	assert.Equal(t, frame, decoded)
}

func TestCodecRejectsUnknownData(t *testing.T) {
	t.Parallel()

	codec := New(nil)
	t.Cleanup(func() { require.NoError(t, codec.Close()) })

	for _, data := range [][]byte{nil, []byte("PW"), []byte("not a frame")} {
		_, err := codec.Decode(data)
		require.ErrorIs(t, err, ErrUnknownFormat)
	}
}

func TestCodecEnforcesSizeLimits(t *testing.T) {
	t.Parallel()

	frame := testFrame(t, 200)
	limits := wire.DefaultVerifyLimits(wire.WithMaxBytes(1024))
	codec := New(&limits)
	t.Cleanup(func() { require.NoError(t, codec.Close()) })

	_, err := codec.Decode(frame)
	require.ErrorIs(t, err, ErrFrameTooLarge)

	_, err = codec.Encode(frame)
	require.Error(t, err)

	compressed, err := New(nil).Encode(frame)
	require.NoError(t, err)
	_, err = codec.Decode(compressed)
	require.ErrorIs(t, err, wire.ErrLimitExceeded)
}

func TestCodecRejectsCorruptStreams(t *testing.T) {
	t.Parallel()

	codec := New(nil)
	t.Cleanup(func() { require.NoError(t, codec.Close()) })

	stored, err := codec.Encode(testFrame(t, 100))
	require.NoError(t, err)
	corrupt := bytes.Clone(stored[:len(stored)/2])

	_, err = codec.Decode(corrupt)
	require.Error(t, err)
}

func TestCodecRejectsInvalidFrames(t *testing.T) {
	t.Parallel()

	codec := New(nil)
	t.Cleanup(func() { require.NoError(t, codec.Close()) })

	_, err := codec.Encode([]byte("PWK1 but not a frame"))
	require.Error(t, err)
}

func TestIsPlainFrame(t *testing.T) {
	t.Parallel()

	codec := New(nil)
	t.Cleanup(func() { require.NoError(t, codec.Close()) })
	frame := testFrame(t, 2)
	stored, err := codec.Encode(frame)
	require.NoError(t, err)

	assert.True(t, IsPlainFrame(frame))
	assert.False(t, IsPlainFrame(stored))
	assert.False(t, IsPlainFrame([]byte("PW")))
	assert.False(t, IsPlainFrame(nil))
}

func TestCodecClose(t *testing.T) {
	t.Parallel()

	codec := New(nil)
	stored, err := codec.Encode(testFrame(t, 2))
	require.NoError(t, err)
	require.NoError(t, codec.Close())
	require.NoError(t, codec.Close())

	_, err = codec.Encode(testFrame(t, 2))
	require.ErrorIs(t, err, ErrClosed)
	_, err = codec.Decode(stored)
	require.ErrorIs(t, err, ErrClosed)
}

func TestCodecIdleBound(t *testing.T) {
	t.Parallel()

	codec := New(nil, WithMaxIdleCodecs(-1), nil)
	t.Cleanup(func() { require.NoError(t, codec.Close()) })

	_, err := codec.Encode(testFrame(t, 2))
	require.NoError(t, err)
	assert.Empty(t, codec.idle)
}

func TestCodecConcurrentUse(t *testing.T) {
	t.Parallel()

	frame := testFrame(t, 50)
	codec := New(nil, WithMaxIdleCodecs(2))
	t.Cleanup(func() { require.NoError(t, codec.Close()) })

	var group sync.WaitGroup
	for range 8 {
		group.Go(func() {
			stored, err := codec.Encode(frame)
			assert.NoError(t, err)
			decoded, err := codec.Decode(stored)
			assert.NoError(t, err)
			assert.Equal(t, frame, decoded)
		})
	}
	group.Wait()
	assert.LessOrEqual(t, len(codec.idle), 2)
}

func testFrame(t *testing.T, records int) []byte {
	t.Helper()

	ledger := &generation_state_pwk.PageOutputLedger{Records: make([]generation_state_pwk.PageOutputRecord, records)}
	for index := range ledger.Records {
		ledger.Records[index] = generation_state_pwk.PageOutputRecord{
			Key:                fmt.Sprintf("page-%06d", index),
			Path:               fmt.Sprintf("dist/pages/page_%06d/generated.go", index),
			Size:               int64(index * 31),
			ModTimeNanoseconds: int64(index) * 1_000_000,
			ContentHash:        uint64(index) * 0x9e3779b97f4a7c15,
		}
	}
	frame, err := generation_state_pwk.EncodePageOutputLedger(nil, ledger, wire.WithChecksum(true))
	require.NoError(t, err)
	return frame
}
