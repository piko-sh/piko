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
	"context"
	"errors"
	"fmt"
	"runtime/debug"

	"google.golang.org/grpc/encoding"
	"google.golang.org/grpc/mem"
	"piko.sh/periwinkle/wire"

	"piko.sh/piko/internal/logger/logger_domain"
)

const (
	// CodecName identifies the Periwinkle telemetry codec in gRPC requests.
	CodecName = "x-piko-telemetry-pwk"
)

var (
	// ErrNotMessage identifies a message type the codec cannot encode or decode.
	ErrNotMessage = errors.New("telemetry_grpcpwk: value is not a telemetry wire message")

	// ErrMalformedBuffer marks a panic recovered during decoding.
	ErrMalformedBuffer = errors.New("telemetry_grpcpwk: malformed buffer")
)

// wireMessage encodes and decodes Periwinkle telemetry frames.
//
// Implementations must verify untrusted input before exposing any field.
type wireMessage interface {
	// Marshal serialises the wire message to its Periwinkle frame.
	//
	// Returns []byte which is the encoded message.
	// Returns error which is non-nil when encoding fails.
	Marshal() ([]byte, error)

	// Unmarshal decodes data into the wire message after verifying untrusted input.
	//
	// Takes data ([]byte) which is the untrusted Periwinkle frame to decode.
	//
	// Returns error which is non-nil when the frame is invalid.
	Unmarshal(data []byte) error
}

// limitedWireMessage decodes a Periwinkle telemetry frame under caller-supplied limits.
type limitedWireMessage interface {
	// unmarshalWithLimits decodes data after verifying it under limits.
	//
	// Takes data ([]byte) which is the untrusted Periwinkle frame to decode.
	// Takes limits (*wire.VerifyLimits) which bound the frame.
	//
	// Returns error which is non-nil when the frame is invalid.
	unmarshalWithLimits(data []byte, limits *wire.VerifyLimits) error
}

// wireBufferMessage supplies an encoded frame in a gRPC buffer.
type wireBufferMessage interface {
	// marshalBuffer transfers an encoded frame to gRPC.
	//
	// Returns mem.Buffer which holds a reference for gRPC to release after writing.
	// Returns error when encoding fails.
	marshalBuffer() (mem.Buffer, error)
}

// CodecV2 encodes and decodes Periwinkle telemetry frames using gRPC's pooled buffer API.
//
// The zero value verifies received frames under the default limits. NewServer builds a
// codec that uses the limits set by its ServerOptions.
type CodecV2 struct {
	// limits bounds received frames, or is nil for the default limits.
	limits *wire.VerifyLimits
}

// Name identifies the codec in the gRPC content subtype.
//
// Returns string which is CodecName.
func (CodecV2) Name() string { return CodecName }

// Marshal encodes a telemetry message into a gRPC buffer slice.
//
// Takes v (any) which must implement wireBufferMessage or wireMessage.
//
// Returns mem.BufferSlice which contains the encoded frame buffers for gRPC to free.
// Returns error which wraps ErrNotMessage for unsupported types or the encoding error.
func (CodecV2) Marshal(v any) (mem.BufferSlice, error) {
	if bufferMessage, ok := v.(wireBufferMessage); ok {
		buffer, err := bufferMessage.marshalBuffer()
		if err != nil {
			return nil, fmt.Errorf("telemetry_grpcpwk: marshal %T: %w", v, err)
		}
		return mem.BufferSlice{buffer}, nil
	}
	message, ok := v.(wireMessage)
	if !ok {
		return nil, fmt.Errorf("telemetry_grpcpwk: cannot marshal %T: %w", v, ErrNotMessage)
	}
	data, err := message.Marshal()
	if err != nil {
		return nil, fmt.Errorf("telemetry_grpcpwk: marshal %T: %w", v, err)
	}
	return mem.BufferSlice{mem.SliceBuffer(data)}, nil
}

// Unmarshal verifies and decodes a telemetry frame into v.
//
// Decoders must not retain the input bytes. Single-buffer frames share the caller's
// storage. The codec joins split frames in a pooled buffer and releases its reference
// before returning. A panic during decoding is logged with its stack and converted to an
// error.
//
// Takes data (mem.BufferSlice) which holds the untrusted frame.
// Takes v (any) which must implement wireMessage to receive the decoded data.
//
// Returns err (error) which wraps ErrNotMessage for an unsupported type,
// ErrMalformedBuffer for a panic or the decoding error.
func (c CodecV2) Unmarshal(data mem.BufferSlice, v any) (err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			err = decodePanicError(v, recovered)
		}
	}()
	m, ok := v.(wireMessage)
	if !ok {
		return fmt.Errorf("telemetry_grpcpwk: cannot unmarshal into %T: %w", v, ErrNotMessage)
	}
	buf := data.MaterializeToBuffer(mem.DefaultBufferPool())
	defer buf.Free()
	if err := c.unmarshal(m, buf.ReadOnlyData()); err != nil {
		return fmt.Errorf("telemetry_grpcpwk: unmarshal into %T: %w", v, err)
	}
	return nil
}

// unmarshal decodes a frame under the codec's limits when the message supports them.
//
// Takes m (wireMessage) which receives the decoded data.
// Takes frame ([]byte) which is the untrusted Periwinkle frame.
//
// Returns error which is non-nil when the frame is invalid.
func (c CodecV2) unmarshal(m wireMessage, frame []byte) error {
	limited, ok := m.(limitedWireMessage)
	if !ok || c.limits == nil {
		return m.Unmarshal(frame)
	}
	return limited.unmarshalWithLimits(frame, c.limits)
}

// decodePanicError logs a recovered decode panic with its stack and converts it to an
// error.
//
// Takes v (any) which is the message that was being decoded.
// Takes recovered (any) which is the recovered panic value.
//
// Returns error which wraps ErrMalformedBuffer.
func decodePanicError(v any, recovered any) error {
	ctx, l := logger_domain.From(context.Background(), log)
	l.Warn(ctx, "telemetry codec recovered from decode panic",
		logger_domain.String("message_type", fmt.Sprintf("%T", v)),
		logger_domain.String("panic", fmt.Sprint(recovered)),
		logger_domain.String("stack", string(debug.Stack())))
	return fmt.Errorf("%w: recovered from %v", ErrMalformedBuffer, recovered)
}

func init() {
	encoding.RegisterCodecV2(CodecV2{limits: nil})
}
