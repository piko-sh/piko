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
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
	"unsafe"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/mem"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"
	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/piko/wdk/telemetry/telemetry_grpcpwk/telemetry_schema/telemetry_pwk"
)

var (
	errTestTimeout = errors.New("telemetry client test timed out")
)

func oversizedBatch() *Batch {
	logs := make([]LogLine, 20)
	for i := range logs {
		logs[i] = LogLine{Message: strings.Repeat(string(rune('a'+i)), maxStringBytes)}
	}
	return &Batch{SiteID: "s", Logs: logs}
}

func TestOversizedBatchDroppedNotStreamed(t *testing.T) {
	listener := bufconn.Listen(1 << 20)
	server := NewServer()
	recorder := &captureServer{}
	RegisterServer(server, recorder)
	go func() { _ = server.Serve(listener) }()
	defer server.Stop()

	connection := dialBufconn(t, listener)
	defer connection.Close()

	client := New(connection, Config{SiteID: "s", FlushInterval: time.Hour})
	client.Start(context.Background())

	client.enqueue(context.Background(), oversizedBatch())
	client.enqueue(context.Background(), &Batch{SiteID: "s", Analytics: []AnalyticsEvent{{EventName: "p"}}})

	ctx, cancel := context.WithTimeoutCause(context.Background(), 5*time.Second, errTestTimeout)
	defer cancel()
	require.NoError(t, client.Close(ctx))

	assert.Equal(t, int64(1), client.Sent(), "the in-budget batch must still be delivered")
	assert.Equal(t, int64(20), client.Dropped(), "the oversized batch's events must be dropped")
	batches := recorder.snapshot()
	for _, b := range batches {
		assert.Empty(t, b.Logs, "the oversized log batch must never reach the server")
	}
}

func TestEnqueueDropsWhenQueueFull(t *testing.T) {
	client := New(nil, Config{SiteID: "s", MaxQueuedBatches: 1})

	client.enqueue(context.Background(), &Batch{Analytics: []AnalyticsEvent{{EventName: "a"}}})
	client.enqueue(context.Background(), &Batch{Analytics: []AnalyticsEvent{{EventName: "b"}}})
	client.enqueue(context.Background(), &Batch{Analytics: []AnalyticsEvent{{EventName: "c"}}})
	assert.Equal(t, int64(2), client.Dropped(), "two batches should overflow the depth-1 queue")
	assert.True(t, client.dropWarned.Load(), "queue-full drop must warn once")
}

func TestReportTruncatedStrings_WarnsOnceThroughTheSendersContextLogger(t *testing.T) {
	testCases := []struct {
		truncate     func()
		name         string
		wantMessages []string
	}{
		{name: "nothing truncated logs nothing", truncate: func() {}, wantMessages: nil},
		{
			name:         "a truncated frame string is reported",
			truncate:     func() { value := strings.Repeat("a", maxStringBytes+1); capString(&value) },
			wantMessages: []string{"telemetry string or field value truncated to its cap"},
		},
		{
			name:         "a clipped identity field is reported",
			truncate:     func() { clip(strings.Repeat("h", maxHostnameLen+1), maxHostnameLen) },
			wantMessages: []string{"telemetry identity field shortened to fit its cap"},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			client := New(nil, Config{SiteID: "s"})
			var buffer bytes.Buffer
			ctx := logger_domain.WithLogger(t.Context(), logger_domain.New(slog.New(slog.NewJSONHandler(&buffer, &slog.HandlerOptions{Level: slog.LevelDebug})), "test"))

			tc.truncate()
			assert.Empty(t, buffer.String(), "encoding logs nothing")
			client.reportTruncatedStrings(ctx)
			client.reportTruncatedStrings(ctx)

			assert.Equal(t, len(tc.wantMessages), strings.Count(buffer.String(), "\n"))
			for _, message := range tc.wantMessages {
				assert.Contains(t, buffer.String(), message)
			}
		})
	}
}

func TestDeliverPanicMidEncodeLeavesNextBatchClean(t *testing.T) {
	listener := bufconn.Listen(1 << 20)
	server := NewServer()
	recorder := &captureServer{}
	RegisterServer(server, recorder)
	go func() { _ = server.Serve(listener) }()
	defer server.Stop()

	connection := dialBufconn(t, listener)
	defer connection.Close()

	client := New(connection, Config{SiteID: "s", FlushInterval: time.Hour})
	var buffer bytes.Buffer
	ctx := logger_domain.WithLogger(t.Context(), logger_domain.New(slog.New(slog.NewJSONHandler(&buffer, &slog.HandlerOptions{Level: slog.LevelDebug})), "test"))

	stale := KeyValue{Key: "stale", Value: "leaked"}
	client.encodeBatch = func(encoder *telemetry_pwk.TelemetryBatchEncoder, _ *Batch) (mem.Buffer, error) {
		leaveStaleKeyValue(t, encoder, &stale)
		panic("encode boom")
	}
	failedEncoder := client.encoder

	var session streamSession
	client.deliver(ctx, &session, &Batch{SiteID: "s", Analytics: []AnalyticsEvent{{EventName: "stale", Properties: []KeyValue{stale}}}})
	assert.Same(t, failedEncoder, client.encoder, "the encoder is reset and reused after a panic")
	assert.Equal(t, int64(1), client.Dropped())

	client.encodeBatch = encodeWithEncoder
	client.deliver(ctx, &session, &Batch{SiteID: "s", Analytics: []AnalyticsEvent{{EventName: "fresh", Properties: []KeyValue{{Key: "fresh", Value: "ok"}}}}})
	client.reconcile(ctx, &session)

	batches := recorder.snapshot()
	require.Len(t, batches, 1)
	require.Len(t, batches[0].Analytics, 1, "the failed batch's records leaked into the next frame")
	assert.Equal(t, "fresh", batches[0].Analytics[0].EventName)
	assert.Equal(t, []KeyValue{{Key: "fresh", Value: "ok"}}, batches[0].Analytics[0].Properties)
	assert.Equal(t, int64(1), client.Sent())

	logged := buffer.String()
	assert.Equal(t, 1, strings.Count(logged, "telemetry sender recovered from panic"))
	assert.Contains(t, logged, `"level":"WARN"`)
	assert.Contains(t, logged, "encode boom")
	assert.Contains(t, logged, `"stack"`)
}

func leaveStaleKeyValue(t *testing.T, encoder *telemetry_pwk.TelemetryBatchEncoder, record *KeyValue) {
	t.Helper()
	field := reflect.ValueOf(encoder).Elem().FieldByName("queue_KeyValue")
	require.True(t, field.IsValid(), "generated encoder no longer has a KeyValue queue")
	queue := reflect.NewAt(field.Type(), unsafe.Pointer(field.UnsafeAddr())).Elem()
	queue.Set(reflect.Append(queue, reflect.ValueOf(record)))
}

func TestClientStartAfterCloseIsNoOpAndAddCountsDropped(t *testing.T) {
	listener := bufconn.Listen(1 << 20)
	server := NewServer()
	RegisterServer(server, &captureServer{})
	go func() { _ = server.Serve(listener) }()
	defer server.Stop()

	connection := dialBufconn(t, listener)
	defer connection.Close()

	client := New(connection, Config{SiteID: "s", FlushSize: 10, FlushInterval: 5 * time.Millisecond})

	ctx, cancel := context.WithTimeoutCause(context.Background(), 5*time.Second, errTestTimeout)
	defer cancel()
	require.NoError(t, client.Close(ctx))

	client.Start(ctx)
	client.AddAnalytics(ctx, AnalyticsEvent{EventName: "after_close"})
	client.AddLog(ctx, LogLine{Message: "after_close"})

	assert.Equal(t, int64(0), client.Sent())
	assert.Equal(t, int64(2), client.Dropped(), "events added after Close must be counted as dropped")
}

func TestClientConcurrentStartCloseAndAdd(t *testing.T) {
	listener := bufconn.Listen(1 << 20)
	server := NewServer()
	RegisterServer(server, &captureServer{})
	go func() { _ = server.Serve(listener) }()
	defer server.Stop()

	connection := dialBufconn(t, listener)
	defer connection.Close()

	const iterations = 20
	for range iterations {
		client := New(connection, Config{SiteID: "s", FlushSize: 4, FlushInterval: 2 * time.Millisecond})
		ctx, cancel := context.WithTimeoutCause(context.Background(), 5*time.Second, errTestTimeout)

		const producers = 4
		const eventsPerProducer = 25
		var wg sync.WaitGroup
		startGate := make(chan struct{})

		wg.Go(func() {
			<-startGate
			client.Start(ctx)
		})
		wg.Go(func() {
			<-startGate
			_ = client.Close(ctx)
		})
		for range producers {
			wg.Go(func() {
				<-startGate
				for range eventsPerProducer {
					client.AddAnalytics(ctx, AnalyticsEvent{EventName: "race"})
				}
			})
		}

		close(startGate)
		wg.Wait()
		require.NoError(t, client.Close(ctx))
		cancel()

		total := int64(producers * eventsPerProducer)
		assert.LessOrEqual(t, client.Sent()+client.Dropped(), total)
		assert.GreaterOrEqual(t, client.Sent(), int64(0))
		assert.GreaterOrEqual(t, client.Dropped(), int64(0))
	}
}

type rejectingServer struct{}

func (rejectingServer) Ingest(stream IngestStream) error {
	for {
		_, err := stream.Recv()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return err
		}
	}
	return status.Error(codes.Unauthenticated, "bad delivery key")
}

type shortAckServer struct {
	accept int64
}

func (s shortAckServer) Ingest(stream IngestStream) error {
	var frames int64
	for {
		_, err := stream.Recv()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return err
		}
		frames++
	}
	return stream.SendAndClose(&IngestAck{OK: true, Frames: frames, Events: s.accept})
}

type notOKServer struct{}

func (notOKServer) Ingest(stream IngestStream) error {
	for {
		_, err := stream.Recv()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return err
		}
	}
	return stream.SendAndClose(&IngestAck{OK: false, Message: "quota exceeded"})
}

func startServer(t *testing.T, srvImpl Server) *bufconn.Listener {
	t.Helper()
	lis := bufconn.Listen(1 << 20)
	srv := NewServer()
	RegisterServer(srv, srvImpl)
	go func() { _ = srv.Serve(lis) }()
	t.Cleanup(srv.Stop)
	return lis
}

func TestReconcileNormalAck(t *testing.T) {
	lis := startServer(t, &captureServer{})
	conn := dialBufconn(t, lis)
	defer conn.Close()

	client := New(conn, Config{SiteID: "s", FlushSize: 2, FlushInterval: time.Hour})
	client.Start(context.Background())
	client.AddAnalytics(context.Background(), AnalyticsEvent{Kind: AnalyticsKindPageView, Path: "/a"})
	client.AddAnalytics(context.Background(), AnalyticsEvent{Kind: AnalyticsKindPageView, Path: "/b"})
	client.AddAnalytics(context.Background(), AnalyticsEvent{Kind: AnalyticsKindPageView, Path: "/c"})

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	require.NoError(t, client.Close(ctx))

	assert.Equal(t, int64(3), client.Sent(), "Sent must equal the acked event count")
	assert.Equal(t, int64(0), client.Dropped())
	assert.Equal(t, int64(0), client.Rejected())
}

func TestReconcileUnauthenticated(t *testing.T) {
	lis := startServer(t, rejectingServer{})
	conn := dialBufconn(t, lis)
	defer conn.Close()

	client := New(conn, Config{
		SiteID:        "s",
		APIKey:        "wrong",
		FlushSize:     2,
		FlushInterval: time.Hour,
	})
	client.Start(context.Background())
	client.AddAnalytics(context.Background(), AnalyticsEvent{Kind: AnalyticsKindPageView, Path: "/a"})
	client.AddAnalytics(context.Background(), AnalyticsEvent{Kind: AnalyticsKindPageView, Path: "/b"})

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	require.NoError(t, client.Close(ctx))

	assert.Equal(t, int64(0), client.Sent(), "rejected events must never count as Sent")
	assert.GreaterOrEqual(t, client.Rejected(), int64(2), "rejected events must be surfaced")
	assert.GreaterOrEqual(t, client.Dropped(), int64(2), "rejected events are also dropped")
	assert.Equal(t, client.Rejected(), client.Dropped(), "every rejected event is a dropped event")
}

func TestReconcileShortAck(t *testing.T) {
	lis := startServer(t, shortAckServer{accept: 1})
	conn := dialBufconn(t, lis)
	defer conn.Close()

	client := New(conn, Config{
		SiteID:        "s",
		FlushSize:     3,
		FlushInterval: time.Hour,
	})
	client.Start(context.Background())
	client.AddAnalytics(context.Background(), AnalyticsEvent{Kind: AnalyticsKindPageView, Path: "/a"})
	client.AddAnalytics(context.Background(), AnalyticsEvent{Kind: AnalyticsKindPageView, Path: "/b"})
	client.AddAnalytics(context.Background(), AnalyticsEvent{Kind: AnalyticsKindPageView, Path: "/c"})

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	require.NoError(t, client.Close(ctx))

	assert.Equal(t, int64(1), client.Sent(), "only acked events count as Sent")
	assert.Equal(t, int64(2), client.Dropped(), "the ack shortfall is dropped")
	assert.Equal(t, int64(0), client.Rejected(), "a short ack is not a rejection")
}

func TestReconcileNotOK(t *testing.T) {
	lis := startServer(t, notOKServer{})
	conn := dialBufconn(t, lis)
	defer conn.Close()

	client := New(conn, Config{
		SiteID:        "s",
		FlushSize:     2,
		FlushInterval: time.Hour,
	})
	client.Start(context.Background())
	client.AddAnalytics(context.Background(), AnalyticsEvent{Kind: AnalyticsKindPageView, Path: "/a"})
	client.AddAnalytics(context.Background(), AnalyticsEvent{Kind: AnalyticsKindPageView, Path: "/b"})

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	require.NoError(t, client.Close(ctx))

	assert.Equal(t, int64(0), client.Sent())
	assert.Equal(t, int64(2), client.Rejected())
	assert.Equal(t, int64(2), client.Dropped())
}

func TestReconcileNegativeAckEvents(t *testing.T) {
	lis := startServer(t, shortAckServer{accept: -5})
	conn := dialBufconn(t, lis)
	defer conn.Close()

	client := New(conn, Config{
		SiteID:        "s",
		FlushSize:     3,
		FlushInterval: time.Hour,
	})
	client.sent.Store(2)
	client.Start(context.Background())
	client.AddAnalytics(context.Background(), AnalyticsEvent{Kind: AnalyticsKindPageView, Path: "/a"})
	client.AddAnalytics(context.Background(), AnalyticsEvent{Kind: AnalyticsKindPageView, Path: "/b"})
	client.AddAnalytics(context.Background(), AnalyticsEvent{Kind: AnalyticsKindPageView, Path: "/c"})

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	require.NoError(t, client.Close(ctx))

	assert.Equal(t, int64(2), client.Sent(), "negative ack.Events must never decrement Sent")
	assert.Equal(t, int64(3), client.Dropped(), "negative ack.Events must not inflate Dropped past pending")
	assert.Equal(t, int64(3), client.Rejected(), "negative ack.Events must count pending as Rejected")
}
