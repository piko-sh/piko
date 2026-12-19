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
	"io"
	"net"
	"testing"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/test/bufconn"

	"piko.sh/piko/wdk/telemetry/telemetry_grpcpwk/telemetry_schema/telemetry_pwk"
)

func BenchmarkTelemetryEncode(b *testing.B) {
	for _, testCase := range telemetryCases() {
		b.Run(testCase.name, func(b *testing.B) {
			b.ReportAllocs()
			var encoder telemetry_pwk.TelemetryBatchEncoder
			var frameBytes int
			for b.Loop() {
				frame, err := testCase.batch.encode(&encoder, nil)
				if err != nil {
					b.Fatal(err)
				}
				frameBytes = len(frame)
			}
			b.ReportMetric(float64(frameBytes), "frame-B")
		})
	}
}

func BenchmarkTelemetryDecode(b *testing.B) {
	for _, testCase := range telemetryCases() {
		b.Run(testCase.name, func(b *testing.B) {
			b.ReportAllocs()
			frame, err := testCase.batch.Marshal()
			if err != nil {
				b.Fatal(err)
			}
			b.SetBytes(int64(len(frame)))
			for b.Loop() {
				var decoded Batch
				if err := decoded.Unmarshal(frame); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func BenchmarkTelemetryVerifyAuth(b *testing.B) {
	for _, testCase := range telemetryCases() {
		b.Run(testCase.name, func(b *testing.B) {
			b.ReportAllocs()
			frame, err := testCase.batch.Marshal()
			if err != nil {
				b.Fatal(err)
			}
			var sink int
			for b.Loop() {
				view, err := telemetry_pwk.OpenTelemetryBatchLatest(frame, nil)
				if err != nil {
					b.Fatal(err)
				}
				sink += len(view.SiteIDBytes()) + len(view.APIKeyBytes()) + view.LogsLen() + view.SpansLen() + view.MetricsLen()
			}
			_ = sink
		})
	}
}

type discardServer struct{}

func (discardServer) Ingest(stream IngestStream) error {
	var frames, events int64
	for {
		batch, err := stream.Recv()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return err
		}
		frames++
		events += int64(batch.EventCount())
	}
	return stream.SendAndClose(&IngestAck{OK: true, Frames: frames, Events: events})
}

func BenchmarkTelemetryStreamSend(b *testing.B) {
	for _, testCase := range telemetryCases() {
		b.Run(testCase.name, func(b *testing.B) {
			lis := bufconn.Listen(4 << 20)
			srv := NewServer()
			RegisterServer(srv, discardServer{})
			go func() { _ = srv.Serve(lis) }()
			b.Cleanup(srv.Stop)

			conn, err := grpc.NewClient("passthrough:///bufnet",
				grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) {
					return lis.DialContext(ctx)
				}),
				grpc.WithTransportCredentials(insecure.NewCredentials()),
			)
			if err != nil {
				b.Fatal(err)
			}
			b.Cleanup(func() { _ = conn.Close() })

			ctx := b.Context()
			stream, err := conn.NewStream(ctx, &serviceDesc.Streams[0], ingestFullMethod,
				grpc.ForceCodecV2(CodecV2{}), grpc.MaxCallSendMsgSize(MaxMessageSize))
			if err != nil {
				b.Fatal(err)
			}

			var encoder telemetry_pwk.TelemetryBatchEncoder
			b.ReportAllocs()
			b.ResetTimer()
			for b.Loop() {
				buffer, encodeErr := encodeWithEncoder(&encoder, testCase.batch)
				if encodeErr != nil {
					b.Fatal(encodeErr)
				}
				consumed := false
				sendErr := stream.SendMsg(preEncodedBatch{buffer: buffer, consumed: &consumed})
				if !consumed {
					buffer.Free()
				}
				if sendErr != nil {
					b.Fatal(sendErr)
				}
			}
			b.StopTimer()
			_ = stream.CloseSend()
			var ack IngestAck
			if recvErr := stream.RecvMsg(&ack); recvErr != nil {
				b.Fatal(recvErr)
			}
		})
	}
}
