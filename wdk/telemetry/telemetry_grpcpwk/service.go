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
	"fmt"
	"runtime/debug"
	"slices"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"piko.sh/periwinkle/wire"
	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/safeconv"
)

const (
	// ServiceName identifies the v2 telemetry service in gRPC requests.
	ServiceName = "piko.telemetry.v2.Telemetry"

	// IngestMethod is the client-streaming RPC method name.
	IngestMethod = "Ingest"

	// defaultMaxReceiveMessageSize bounds the largest single frame the server will accept
	// off the wire. It matches MaxMessageSize so the gRPC transport rejects oversized frames
	// before they reach the verifier.
	defaultMaxReceiveMessageSize = MaxMessageSize

	// defaultMaxConcurrentStreams bounds how many concurrent ingest streams one connection
	// may open.
	defaultMaxConcurrentStreams = 256

	// ingestFullMethod is the fully-qualified stream path used by the client.
	ingestFullMethod = "/" + ServiceName + "/" + IngestMethod
)

// IngestStream is the server's view of the inbound client stream.
type IngestStream interface {
	// Context returns the stream's context (deadline/cancellation, peer, metadata).
	//
	// Returns context.Context which carries the stream's deadline and metadata.
	Context() context.Context

	// Recv reads the next batch; it returns io.EOF once the client half-closes.
	//
	// Returns *Batch which is the decoded telemetry batch.
	// Returns error which is io.EOF on half-close, or non-nil on failure.
	Recv() (*Batch, error)

	// SendAndClose sends the terminal ack and closes the stream.
	//
	// Takes ack (*IngestAck) which is the terminal acknowledgement to send.
	//
	// Returns error which is non-nil when sending the ack fails.
	SendAndClose(*IngestAck) error
}

// Server is the telemetry ingestion handler.
type Server interface {
	// Ingest consumes the client stream of TelemetryBatch frames and returns an ack.
	//
	// Takes stream (IngestStream) which is the inbound client stream of batches.
	//
	// Returns error which is non-nil when ingestion fails.
	Ingest(stream IngestStream) error
}

var (
	// serviceDesc registers Ingest as a client-streaming RPC.
	serviceDesc = grpc.ServiceDesc{
		ServiceName: ServiceName,
		HandlerType: (*Server)(nil),
		Methods:     []grpc.MethodDesc{},
		Streams: []grpc.StreamDesc{
			{
				StreamName:    IngestMethod,
				Handler:       ingestHandler,
				ClientStreams: true,
			},
		},
		Metadata: "piko/telemetry",
	}
)

// serverStream adapts a gRPC server stream to IngestStream.
type serverStream struct {
	grpc.ServerStream
}

// ServerOption configures telemetry limits before any additional gRPC options apply.
type ServerOption func(*serverOptions)

// serverOptions holds the resolved server configuration.
type serverOptions struct {
	// maxReceiveMessageSize bounds the largest single frame the server accepts.
	maxReceiveMessageSize int

	// maxRecordsTotal bounds the records decoded from one frame.
	maxRecordsTotal uint64

	// maxConcurrentStreams bounds concurrent ingest streams per connection.
	maxConcurrentStreams uint32

	// maxStringBytes bounds each string in a received frame.
	maxStringBytes uint32

	// maxSequenceLength bounds the elements in each received sequence.
	maxSequenceLength uint32
}

// frameLimits builds the verification limits that match the server's options.
//
// Returns *wire.VerifyLimits which bounds every received frame.
func (o *serverOptions) frameLimits() *wire.VerifyLimits {
	return newFrameLimits(safeconv.IntToUint64(o.maxReceiveMessageSize), o.maxStringBytes, o.maxSequenceLength, o.maxRecordsTotal)
}

// Recv reads the next batch from the stream, returning io.EOF on client half-close.
//
// Returns *Batch which is the decoded telemetry batch.
// Returns error which is io.EOF on half-close, or non-nil on failure.
func (s *serverStream) Recv() (*Batch, error) {
	m := new(Batch)
	if err := s.RecvMsg(m); err != nil {
		return nil, err
	}
	return m, nil
}

// SendAndClose sends the terminal ack and closes the stream.
//
// Takes a (*IngestAck) which is the terminal acknowledgement to send.
//
// Returns error which is non-nil when sending the ack fails.
func (s *serverStream) SendAndClose(a *IngestAck) error {
	return s.SendMsg(a)
}

// ingestHandler adapts the raw gRPC stream to the typed Server.Ingest entry point.
//
// Takes server (any) which is the registered Server implementation.
// Takes stream (grpc.ServerStream) which is the raw inbound gRPC stream.
//
// Returns error which is whatever Server.Ingest returns.
func ingestHandler(server any, stream grpc.ServerStream) error {
	return server.(Server).Ingest(&serverStream{ServerStream: stream})
}

// recoverStreamInterceptor logs a handler panic and ends the stream with codes.Internal.
//
// Takes server (any) which handles telemetry ingestion.
// Takes stream (grpc.ServerStream) which supplies the inbound stream.
// Takes info (*grpc.StreamServerInfo) which identifies the method in panic reports.
// Takes handler (grpc.StreamHandler) which processes the stream.
//
// Returns err (error) which is the handler's result or a gRPC internal error on panic.
func recoverStreamInterceptor(server any, stream grpc.ServerStream, info *grpc.StreamServerInfo, handler grpc.StreamHandler) (err error) {
	defer func() {
		if r := recover(); r != nil {
			ctx, l := logger_domain.From(stream.Context(), log)
			l.Warn(ctx, "recovered from ingest handler panic", logger_domain.String("panic", fmt.Sprint(r)),
				logger_domain.String("method", info.FullMethod), logger_domain.String("stack", string(debug.Stack())))
			err = status.Error(codes.Internal, "internal error")
		}
	}()
	return handler(server, stream)
}

// WithMaxReceiveMessageSize limits each incoming frame at transport and verification.
//
// Takes n (int) which sets the byte limit when positive.
//
// Returns ServerOption which applies the receive limit.
func WithMaxReceiveMessageSize(n int) ServerOption {
	return func(o *serverOptions) {
		if n > 0 {
			o.maxReceiveMessageSize = n
		}
	}
}

// WithMaxConcurrentStreams bounds the concurrent ingest streams one connection may open.
// A zero value leaves the default (defaultMaxConcurrentStreams) in place.
//
// Takes n (uint32) which is the maximum concurrent ingest streams per connection.
//
// Returns ServerOption which applies the concurrent stream limit.
func WithMaxConcurrentStreams(n uint32) ServerOption {
	return func(o *serverOptions) {
		if n > 0 {
			o.maxConcurrentStreams = n
		}
	}
}

// WithMaxStringBytes limits each string in an incoming frame.
//
// Takes n (uint32) which sets the byte limit when positive.
//
// Returns ServerOption which applies the string limit.
func WithMaxStringBytes(n uint32) ServerOption {
	return func(o *serverOptions) {
		if n > 0 {
			o.maxStringBytes = n
		}
	}
}

// WithMaxSequenceLength limits each sequence in an incoming frame.
//
// Takes n (uint32) which sets the maximum element count when positive.
//
// Returns ServerOption which applies the sequence limit.
func WithMaxSequenceLength(n uint32) ServerOption {
	return func(o *serverOptions) {
		if n > 0 {
			o.maxSequenceLength = n
		}
	}
}

// WithMaxRecordsTotal limits the total records in an incoming frame.
//
// Takes n (uint64) which sets the maximum record count when positive.
//
// Returns ServerOption which applies the record limit.
func WithMaxRecordsTotal(n uint64) ServerOption {
	return func(o *serverOptions) {
		if n > 0 {
			o.maxRecordsTotal = n
		}
	}
}

// RegisterServer registers a telemetry ingestion handler with a gRPC server.
//
// Use NewServer or pass grpc.ForceServerCodecV2(CodecV2{}) to grpc.NewServer to decode
// incoming Periwinkle frames.
//
// Takes registrar (grpc.ServiceRegistrar) which registers the service.
// Takes server (Server) which handles incoming telemetry streams.
func RegisterServer(registrar grpc.ServiceRegistrar, server Server) {
	registrar.RegisterService(&serviceDesc, server)
}

// NewServer builds a gRPC server for Periwinkle telemetry.
//
// By default the server accepts 16 MiB per frame, 1 MiB per string and 256 concurrent
// streams per connection. Each sequence may contain up to 1,048,576 elements and each
// frame up to 1,048,576 records. A panic in the ingest handler ends the stream with
// codes.Internal.
//
// Takes opts (...ServerOption) which override the frame and stream limits.
//
// Returns *grpc.Server which is ready for RegisterServer.
func NewServer(opts ...ServerOption) *grpc.Server {
	return newServer(opts, nil)
}

// NewServerWithGRPCOptions is NewServer extended with raw grpc.ServerOption values
// (transport credentials, interceptors, keepalive). They apply after the telemetry
// defaults, so a caller-supplied option wins on conflict.
//
// Takes opts ([]ServerOption) which tune the resolved telemetry defaults.
// Takes grpcOpts (...grpc.ServerOption) which apply last and win on conflict.
//
// Returns *grpc.Server which is the configured telemetry server.
func NewServerWithGRPCOptions(opts []ServerOption, grpcOpts ...grpc.ServerOption) *grpc.Server {
	return newServer(opts, grpcOpts)
}

// newServer configures the telemetry codec, stream limits and panic recovery.
//
// Takes opts ([]ServerOption) which override the telemetry defaults.
// Takes grpcOpts ([]grpc.ServerOption) which apply after the telemetry options.
//
// Returns *grpc.Server which is ready for RegisterServer.
func newServer(opts []ServerOption, grpcOpts []grpc.ServerOption) *grpc.Server {
	o := serverOptions{
		maxReceiveMessageSize: defaultMaxReceiveMessageSize,
		maxRecordsTotal:       defaultMaxRecordsTotal,
		maxConcurrentStreams:  defaultMaxConcurrentStreams,
		maxStringBytes:        maxStringBytes,
		maxSequenceLength:     defaultMaxSequenceLength,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(&o)
		}
	}
	base := []grpc.ServerOption{
		grpc.ForceServerCodecV2(CodecV2{limits: o.frameLimits()}),
		grpc.MaxRecvMsgSize(o.maxReceiveMessageSize),
		grpc.MaxConcurrentStreams(o.maxConcurrentStreams),
		grpc.ChainStreamInterceptor(recoverStreamInterceptor),
	}
	return grpc.NewServer(slices.Concat(base, grpcOpts)...)
}
