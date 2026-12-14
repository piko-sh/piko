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

package telemetry_grpcpwk

import (
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/mem"
	"piko.sh/periwinkle/wire"
)

type panickingMessage struct{}

func (panickingMessage) Marshal() ([]byte, error) { return nil, nil }
func (panickingMessage) Unmarshal([]byte) error   { panic("decoder bug") }

func unmarshalFrame(data []byte, v any) error {
	return CodecV2{}.Unmarshal(mem.BufferSlice{mem.SliceBuffer(data)}, v)
}

func TestCodecRecoversFromAPanickingMessage(t *testing.T) {
	err := unmarshalFrame([]byte{1}, panickingMessage{})
	assert.ErrorIs(t, err, ErrMalformedBuffer)
	assert.Contains(t, err.Error(), "decoder bug")
}

func TestCodecV2RoundTripAndGuards(t *testing.T) {
	codec := CodecV2{}
	assert.Equal(t, CodecName, codec.Name())

	_, err := codec.Marshal(struct{}{})
	assert.ErrorIs(t, err, ErrNotMessage)
	assert.ErrorIs(t, codec.Unmarshal(mem.BufferSlice{mem.SliceBuffer{1}}, &struct{}{}), ErrNotMessage)
	assert.ErrorIs(t, codec.Unmarshal(mem.BufferSlice{mem.SliceBuffer{1}}, panickingMessage{}), ErrMalformedBuffer)

	sent := fullBatch()
	buffers, err := codec.Marshal(sent)
	require.NoError(t, err)
	defer buffers.Free()

	raw := buffers.Materialize()
	mid := len(raw) / 2
	split := mem.BufferSlice{mem.SliceBuffer(raw[:mid]), mem.SliceBuffer(raw[mid:])}
	var got Batch
	require.NoError(t, codec.Unmarshal(split, &got))
	assert.Equal(t, *sent, got)
}

func TestCodecV2AppliesItsLimits(t *testing.T) {
	frame, err := (&Batch{SiteID: strings.Repeat("s", 4096)}).Marshal()
	require.NoError(t, err)

	tight := CodecV2{limits: newFrameLimits(MaxMessageSize, 1024, defaultMaxSequenceLength, defaultMaxRecordsTotal)}
	var batch Batch
	assert.ErrorIs(t, tight.Unmarshal(mem.BufferSlice{mem.SliceBuffer(frame)}, &batch), wire.ErrLimitExceeded)
	require.NoError(t, CodecV2{}.Unmarshal(mem.BufferSlice{mem.SliceBuffer(frame)}, &batch))

	ackFrame, err := (&IngestAck{OK: true, Message: strings.Repeat("m", 4096)}).Marshal()
	require.NoError(t, err)
	var ack IngestAck
	assert.ErrorIs(t, tight.Unmarshal(mem.BufferSlice{mem.SliceBuffer(ackFrame)}, &ack), wire.ErrLimitExceeded)
}

func corruptionFrames(t testing.TB) map[string][]byte {
	t.Helper()
	frames := make(map[string][]byte)
	for _, testCase := range []telemetryCase{{name: "Full", batch: fullBatch()}, {name: "Small8", batch: telemetryCases()[0].batch}, {name: "Empty", batch: &Batch{}}} {
		frame, err := testCase.batch.Marshal()
		require.NoError(t, err)
		frames[testCase.name] = frame
	}
	ack, err := (&IngestAck{OK: true, Frames: 1, Events: 2, Message: "ok"}).Marshal()
	require.NoError(t, err)
	frames["Ack"] = ack
	return frames
}

func decodeUntrusted(t testing.TB, data []byte) {
	t.Helper()
	var batch Batch
	batchErr := unmarshalFrame(data, &batch)
	require.NotErrorIs(t, batchErr, ErrMalformedBuffer, "batch decode panicked on %d bytes", len(data))
	if batchErr == nil {
		reencoded, err := batch.Marshal()
		if !errors.Is(err, ErrFrameTooLarge) {
			require.NoError(t, err, "a frame that decoded did not re-encode")
		}
		if err == nil {
			var again Batch
			require.NoError(t, again.Unmarshal(reencoded))
			require.Equal(t, batch.sendable(), again, "decode, encode, decode must be stable once undeclared enum values are normalised")
		}
	}
	var ack IngestAck
	require.NotErrorIs(t, unmarshalFrame(data, &ack), ErrMalformedBuffer, "ack decode panicked on %d bytes", len(data))
}

func TestCorruptFramesFailWithoutPanicking(t *testing.T) {
	for name, frame := range corruptionFrames(t) {
		t.Run(name, func(t *testing.T) {
			mutated := make([]byte, len(frame))
			for position := range frame {
				for bit := range 8 {
					copy(mutated, frame)
					mutated[position] ^= 1 << bit
					decodeUntrusted(t, mutated)
				}
			}
		})
	}
}

func TestTruncatedFramesAreRejected(t *testing.T) {
	for name, frame := range corruptionFrames(t) {
		t.Run(name, func(t *testing.T) {
			for length := range len(frame) {
				var batch Batch
				err := unmarshalFrame(frame[:length], &batch)
				require.Error(t, err, "a frame cut to %d of %d bytes must be rejected", length, len(frame))
				require.NotErrorIs(t, err, ErrMalformedBuffer)
			}
		})
	}
}

func FuzzCodecUnmarshal(f *testing.F) {
	for _, frame := range corruptionFrames(f) {
		f.Add(frame)
	}
	f.Add([]byte{})
	f.Add([]byte{0xff, 0xff, 0xff, 0xff})
	f.Fuzz(func(t *testing.T, data []byte) {
		decodeUntrusted(t, data)
	})
}
