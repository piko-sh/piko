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

package log_collector_grpcpwk

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/test/bufconn"

	"piko.sh/periwinkle/wire"

	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/piko/wdk/clock"
	"piko.sh/piko/wdk/telemetry/telemetry_grpcpwk"
)

func TestToErrorLiftsFields(t *testing.T) {
	r := slog.NewRecord(time.Unix(0, 0), slog.LevelError, "boom", 0)
	line := telemetry_grpcpwk.LogLine{Message: "boom", Logger: "svc"}
	ev := New(nil).toError(&r, line, nil, extractedFields{culprit: "doThing", stack: "frame1\nframe2", errSuffix: "disk full"}, nil)
	assert.Equal(t, "doThing", ev.Culprit)
	assert.Equal(t, "boom: disk full", ev.Value)
	assert.Equal(t, []string{"frame1", "frame2"}, ev.Stack)
	assert.Equal(t, "svc", ev.Type)
	assert.True(t, ev.Handled)
}

func TestToErrorBoundsStackAndValue(t *testing.T) {
	r := slog.NewRecord(time.Unix(0, 0), slog.LevelError, strings.Repeat("a", maxErrorValueLen*2), 0)
	line := telemetry_grpcpwk.LogLine{Message: r.Message}
	ev := New(nil).toError(&r, line, nil, extractedFields{stack: strings.Repeat("x\n", maxStackLen)}, nil)
	assert.LessOrEqual(t, len(ev.Value), maxErrorValueLen)

	assert.Len(t, ev.Stack, maxStackLen/2, "the stack is bounded before it is split into lines")
}

func TestRateLimiterBurst(t *testing.T) {
	l := newRateLimiter(0, 3, clock.RealClock())
	allowed := 0
	for range 10 {
		if first(l.allow()) {
			allowed++
		}
	}
	assert.Equal(t, 3, allowed, "burst allowance")

	var nilLimiter *rateLimiter
	assert.True(t, first(nilLimiter.allow()), "nil limiter must allow")
}

func TestRateLimiterRefill(t *testing.T) {
	mock := clock.NewMockClock(time.Unix(1_700_000_000, 0))
	l := newRateLimiter(10, 1, mock)
	assert.True(t, first(l.allow()), "first call spends the burst token")
	assert.False(t, first(l.allow()), "no tokens left without refill")
	mock.Advance(200 * time.Millisecond)
	assert.True(t, first(l.allow()), "refilled after advancing the clock")
}

func TestFingerprintDigitStable(t *testing.T) {
	a := fingerprint("svc", "fn", "request 123 failed")
	b := fingerprint("svc", "fn", "request 456 failed")
	assert.Equal(t, a, b, "fingerprint should be digit-stable")
}

func TestCapFieldUTF8Safe(t *testing.T) {
	long := strings.Repeat("é", maxFieldValueLen)
	got := capField(long)
	assert.LessOrEqual(t, len(got), maxFieldValueLen)
	assert.True(t, utf8.ValidString(got), "truncated value must remain valid UTF-8")
}

func TestCollectFieldsLiftsAndExtracts(t *testing.T) {
	h := &Handler{group: "grp"}
	r := slog.NewRecord(time.Unix(0, 0), slog.LevelError, "boom", 0)
	r.AddAttrs(
		slog.String("trace_id", "t-1"),
		slog.String("span_id", "s-1"),
		slog.String("logger", "mysvc"),
		slog.String("functionName", "doThing"),
		slog.String("error", "disk full"),
		slog.String("plan", "pro"),
	)
	var line telemetry_grpcpwk.LogLine
	fields, extracted := h.collectFields(&r, &line)

	assert.Equal(t, "t-1", line.TraceID)
	assert.Equal(t, "s-1", line.SpanID)
	assert.Equal(t, "mysvc", line.Logger)
	assert.Equal(t, "doThing", extracted.culprit)
	assert.Equal(t, "disk full", extracted.errSuffix)

	keys := make(map[string]string, len(fields))
	for _, f := range fields {
		keys[f.Key] = fieldText(t, f)
	}
	assert.Equal(t, "pro", keys["grp.plan"], "generic attrs are group-prefixed")
	assert.Equal(t, "disk full", keys["grp.error"], "error attr is also kept as a field")
	assert.NotContains(t, keys, "grp.trace_id", "lifted attrs are not duplicated as fields")
}

func TestEnabledRespectsLevel(t *testing.T) {
	h := New(nil).WithLevel(slog.LevelWarn)
	assert.False(t, h.Enabled(context.Background(), slog.LevelInfo))
	assert.True(t, h.Enabled(context.Background(), slog.LevelError))
}

func TestHandleNilClientIsNoop(t *testing.T) {
	h := New(nil)
	r := slog.NewRecord(time.Unix(0, 0), slog.LevelInfo, "hi", 0)
	require.NoError(t, h.Handle(context.Background(), r))
}

func TestWithAttrsPresetsFields(t *testing.T) {
	h, ok := New(nil).WithAttrs([]slog.Attr{slog.String("preset", "v")}).(*Handler)
	require.True(t, ok)
	r := slog.NewRecord(time.Unix(0, 0), slog.LevelInfo, "m", 0)
	var line telemetry_grpcpwk.LogLine
	fields, _ := h.collectFields(&r, &line)
	require.Len(t, fields, 1)
	assert.Equal(t, "preset", fields[0].Key)
	assert.Equal(t, "v", fieldText(t, fields[0]))
}

func TestWithGroupNamespacesRecordAttrs(t *testing.T) {
	h, ok := New(nil).WithGroup("g").(*Handler)
	require.True(t, ok)
	r := slog.NewRecord(time.Unix(0, 0), slog.LevelInfo, "m", 0)
	r.AddAttrs(slog.String("plan", "pro"))
	var line telemetry_grpcpwk.LogLine
	fields, _ := h.collectFields(&r, &line)
	require.Len(t, fields, 1)
	assert.Equal(t, "g.plan", fields[0].Key)
}

type logSink struct {
	lines []telemetry_grpcpwk.LogLine
	errs  []telemetry_grpcpwk.ErrorEvent
	mu    sync.Mutex
}

func (s *logSink) Ingest(stream telemetry_grpcpwk.IngestStream) error {
	for {
		b, err := stream.Recv()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return err
		}
		s.mu.Lock()
		s.lines = append(s.lines, b.Logs...)
		s.errs = append(s.errs, b.Errors...)
		s.mu.Unlock()
	}
	return stream.SendAndClose(&telemetry_grpcpwk.IngestAck{OK: true})
}

func (s *logSink) snapshot() ([]telemetry_grpcpwk.LogLine, []telemetry_grpcpwk.ErrorEvent) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]telemetry_grpcpwk.LogLine(nil), s.lines...), append([]telemetry_grpcpwk.ErrorEvent(nil), s.errs...)
}

func startSink(t *testing.T) (*logSink, *bufconn.Listener, func()) {
	t.Helper()
	lis := bufconn.Listen(1 << 20)
	srv := telemetry_grpcpwk.NewServer()
	snk := &logSink{}
	telemetry_grpcpwk.RegisterServer(srv, snk)
	go func() { _ = srv.Serve(lis) }()
	return snk, lis, srv.Stop
}

func bufDialOpts(lis *bufconn.Listener) []grpc.DialOption {
	return []grpc.DialOption{
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) {
			return lis.DialContext(ctx)
		}),
		grpc.WithTransportCredentials(insecure.NewCredentials()),
	}
}

func dialSink(t *testing.T, lis *bufconn.Listener) *grpc.ClientConn {
	t.Helper()
	conn, err := grpc.NewClient("passthrough:///bufnet", append(bufDialOpts(lis),
		grpc.WithDefaultCallOptions(grpc.ForceCodecV2(telemetry_grpcpwk.CodecV2{})))...)
	require.NoError(t, err)
	return conn
}

func TestHandleForwardsLogAndError(t *testing.T) {
	snk, lis, stop := startSink(t)
	defer stop()
	conn := dialSink(t, lis)
	defer conn.Close()

	client := telemetry_grpcpwk.New(conn, telemetry_grpcpwk.Config{SiteID: "s", FlushInterval: time.Hour})
	client.Start(context.Background())
	h := New(client)

	rec := slog.NewRecord(time.Unix(0, 0), slog.LevelError, "disk failed", 0)
	rec.AddAttrs(slog.String("logger", "store"), slog.String("error", "no space"))
	require.NoError(t, h.Handle(context.Background(), rec))

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	require.NoError(t, client.Close(ctx))

	lines, errs := snk.snapshot()
	require.Len(t, lines, 1)
	assert.Equal(t, "disk failed", lines[0].Message)
	require.Len(t, errs, 1)
	assert.Equal(t, "disk failed: no space", errs[0].Value)
	assert.Equal(t, "store", errs[0].Type)
}

func TestWithErrorEventsDisablesErrorForwarding(t *testing.T) {
	snk, lis, stop := startSink(t)
	defer stop()
	conn := dialSink(t, lis)
	defer conn.Close()

	client := telemetry_grpcpwk.New(conn, telemetry_grpcpwk.Config{SiteID: "s", FlushInterval: time.Hour})
	client.Start(context.Background())
	h := New(client).WithErrorEvents(false)

	rec := slog.NewRecord(time.Unix(0, 0), slog.LevelError, "boom", 0)
	require.NoError(t, h.Handle(context.Background(), rec))

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	require.NoError(t, client.Close(ctx))

	lines, errs := snk.snapshot()
	assert.Len(t, lines, 1)
	assert.Empty(t, errs, "ErrorEvents must be suppressed when WithErrorEvents(false)")
}

func TestDialOwnsAndClosesClient(t *testing.T) {
	_, lis, stop := startSink(t)
	defer stop()

	h, err := Dial("passthrough:///bufnet", telemetry_grpcpwk.Config{SiteID: "s", FlushInterval: time.Hour}, bufDialOpts(lis)...)
	require.NoError(t, err)
	require.True(t, h.owns, "Dial-built handler must own its client")

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	rec := slog.NewRecord(time.Unix(0, 0), slog.LevelInfo, "hello", 0)
	require.NoError(t, h.Handle(ctx, rec))
	require.NoError(t, h.Close(ctx))
}

func TestCloseSharedHandlerIsNoop(t *testing.T) {
	client := telemetry_grpcpwk.New(nil, telemetry_grpcpwk.Config{SiteID: "s"})
	h := New(client)
	require.NoError(t, h.Close(context.Background()))
}

func TestCollectFieldsCapsGroupRecursionDepth(t *testing.T) {
	attr := slog.String("leaf", "too-deep")
	for depth := range maxGroupDepth + 5 {
		attr = slog.Group("g"+strconv.Itoa(depth), attr)
	}
	r := slog.NewRecord(time.Unix(0, 0), slog.LevelInfo, "nested", 0)
	r.AddAttrs(attr, slog.String("kept", "yes"))

	var line telemetry_grpcpwk.LogLine
	fields, _ := New(nil).collectFields(&r, &line)
	require.Len(t, fields, 1)
	assert.Equal(t, "kept", fields[0].Key)
	assert.Equal(t, "yes", fieldText(t, fields[0]))
}

func TestCollectFieldsCapsTotalAttributeCount(t *testing.T) {
	r := slog.NewRecord(time.Unix(0, 0), slog.LevelInfo, "wide", 0)
	for i := range maxLogFields + 50 {
		r.AddAttrs(slog.String("k"+strconv.Itoa(i), "v"))
	}

	var line telemetry_grpcpwk.LogLine
	fields, _ := New(nil).collectFields(&r, &line)
	assert.Len(t, fields, maxLogFields)
}

type panicOnceClock struct {
	clock.Clock
	tripped atomic.Bool
}

func (c *panicOnceClock) Now() time.Time {
	if c.tripped.CompareAndSwap(false, true) {
		panic("clock boom")
	}
	return c.Clock.Now()
}

type blockingReentryHandler struct {
	target  slog.Handler
	entered chan struct{}
	release chan struct{}
	once    sync.Once
}

func (b *blockingReentryHandler) Enabled(context.Context, slog.Level) bool { return true }

func (b *blockingReentryHandler) Handle(ctx context.Context, r slog.Record) error {
	b.once.Do(func() {
		close(b.entered)
		<-b.release
	})
	return b.target.Handle(ctx, r)
}

func (b *blockingReentryHandler) WithAttrs([]slog.Attr) slog.Handler { return b }

func (b *blockingReentryHandler) WithGroup(string) slog.Handler { return b }

func TestHandlePanicRecoveryDoesNotBlockConcurrentGoroutines(t *testing.T) {
	snk, lis, stop := startSink(t)
	defer stop()
	conn := dialSink(t, lis)
	defer conn.Close()

	client := telemetry_grpcpwk.New(conn, telemetry_grpcpwk.Config{SiteID: "s", FlushInterval: time.Hour})
	client.Start(context.Background())
	h := New(client).WithClock(&panicOnceClock{Clock: clock.RealClock()})

	reentry := &blockingReentryHandler{
		target:  h,
		entered: make(chan struct{}),
		release: make(chan struct{}),
	}
	panicCtx := logger_domain.WithLogger(context.Background(), logger_domain.New(slog.New(reentry), "test"))

	panicDone := make(chan struct{})
	go func() {
		defer close(panicDone)
		bad := slog.NewRecord(time.Unix(0, 0), slog.LevelInfo, "bad", 0)
		_ = h.Handle(panicCtx, bad)
	}()

	<-reentry.entered

	good := slog.NewRecord(time.Unix(0, 0), slog.LevelInfo, "concurrent-good", 0)
	require.NoError(t, h.Handle(context.Background(), good))

	close(reentry.release)
	<-panicDone

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	require.NoError(t, client.Close(ctx))

	lines, _ := snk.snapshot()
	require.Len(t, lines, 1, "re-entrant panic warning must be suppressed while concurrent normal log is forwarded")
	assert.Equal(t, "concurrent-good", lines[0].Message)
}

func TestHandle_SendsTypedLevelsAndBreadcrumbs(t *testing.T) {
	snk, listener, stop := startSink(t)
	defer stop()
	connection := dialSink(t, listener)
	defer connection.Close()

	client := telemetry_grpcpwk.New(connection, telemetry_grpcpwk.Config{SiteID: "s", FlushInterval: time.Hour})
	client.Start(context.Background())
	h := New(client)

	require.NoError(t, h.Handle(context.Background(), slog.NewRecord(time.UnixMilli(5), slog.LevelInfo+2, "between", 0)))
	require.NoError(t, h.Handle(context.Background(), slog.NewRecord(time.UnixMilli(6), slog.LevelError, "failed", 0)))

	ctx, cancel := context.WithTimeoutCause(context.Background(), 5*time.Second, errors.New("sink did not drain"))
	defer cancel()
	require.NoError(t, client.Close(ctx))

	logs, errs := snk.snapshot()
	require.Len(t, logs, 2)
	assert.Equal(t, telemetry_grpcpwk.LogLevelInfo, logs[0].Level)
	assert.Equal(t, "INFO+2", logs[0].LevelName)
	assert.Equal(t, telemetry_grpcpwk.LogLevelError, logs[1].Level)
	assert.Empty(t, logs[1].LevelName)

	require.Len(t, errs, 1)
	assert.Equal(t, telemetry_grpcpwk.LogLevelError, errs[0].Level)
	assert.Equal(t, []telemetry_grpcpwk.Breadcrumb{
		{TimestampMilliseconds: 5, Message: "between", Level: telemetry_grpcpwk.LogLevelInfo},
	}, errs[0].Breadcrumbs)
}

func fieldText(t *testing.T, field telemetry_grpcpwk.Field) string {
	t.Helper()
	require.NotNil(t, field.Value, "field %q has no value", field.Key)
	text, ok := field.Value.AsString()
	require.True(t, ok, "field %q is not a string", field.Key)
	return text
}

func appendStrings(values []string, value wire.Value) []string {
	if text, ok := value.AsString(); ok {
		return append(values, text)
	}
	if items, ok := value.AsList(); ok {
		for _, item := range items {
			values = appendStrings(values, item)
		}
	}
	if entries, ok := value.AsMap(); ok {
		for _, entry := range entries {
			values = appendStrings(values, entry)
		}
	}
	return values
}

func TestCollectFieldsKeepsValueTypes(t *testing.T) {
	instant := time.Date(2026, 1, 2, 3, 4, 5, 0, time.FixedZone("", 3600))
	r := slog.NewRecord(time.Unix(0, 0), slog.LevelInfo, "typed", 0)
	r.AddAttrs(
		slog.Int("count", 3),
		slog.Uint64("size", 7),
		slog.Float64("ratio", 0.25),
		slog.Bool("ok", true),
		slog.Duration("took", 2*time.Second),
		slog.Time("at", instant),
		slog.String("name", strings.Repeat("n", maxFieldValueLen+10)),
		slog.Any("tags", []string{"a", "b"}),
		slog.Any("err", errors.New("disk full")),
		slog.Int("count", 4),
	)
	var line telemetry_grpcpwk.LogLine
	fields, _ := New(nil).collectFields(&r, &line)

	want := []telemetry_grpcpwk.Field{
		{Key: "count", Value: new(wire.IntValue(3))},
		{Key: "size", Value: new(wire.IntValue(7))},
		{Key: "ratio", Value: new(wire.FloatValue(0.25))},
		{Key: "ok", Value: new(wire.BoolValue(true))},
		{Key: "took", Value: new(wire.IntValue(int64(2 * time.Second)))},
		{Key: "at", Value: new(wire.TimeValue(instant))},
		{Key: "name", Value: new(wire.StringValue(strings.Repeat("n", maxFieldValueLen)))},
		{Key: "tags", Value: new(wire.ListValue(wire.StringValue("a"), wire.StringValue("b")))},
		{Key: "err", Value: new(wire.StringValue("disk full"))},
		{Key: "count", Value: new(wire.IntValue(4))},
	}
	assert.Equal(t, want, fields, "fields keep their order, type and duplicate keys")
}

func TestCollectFieldsSendsGroupsAsMaps(t *testing.T) {
	h, ok := New(nil).WithGroup("svc").(*Handler)
	require.True(t, ok)
	r := slog.NewRecord(time.Unix(0, 0), slog.LevelInfo, "grouped", 0)
	r.AddAttrs(
		slog.Group("request",
			slog.String("method", "GET"),
			slog.Int("status", 200),
			slog.Group("", slog.Bool("inline", true)),
			slog.Group("timing", slog.Duration("total", time.Millisecond)),
			slog.Group("empty"),
		),
		slog.Group("", slog.String("flat", "yes")),
		slog.Group("nothing"),
	)
	var line telemetry_grpcpwk.LogLine
	fields, _ := h.collectFields(&r, &line)

	request := wire.MapValue(map[string]wire.Value{
		"method": wire.StringValue("GET"),
		"status": wire.IntValue(200),
		"inline": wire.BoolValue(true),
		"timing": wire.MapValue(map[string]wire.Value{"total": wire.IntValue(int64(time.Millisecond))}),
	})
	assert.Equal(t, []telemetry_grpcpwk.Field{
		{Key: "svc.request", Value: &request},
		{Key: "svc.flat", Value: new(wire.StringValue("yes"))},
	}, fields)
}

func TestCollectFieldsLiftsDottedGroupPaths(t *testing.T) {
	r := slog.NewRecord(time.Unix(0, 0), slog.LevelError, "grouped", 0)
	r.AddAttrs(slog.Group("user", slog.String("id", "u-1")))
	var line telemetry_grpcpwk.LogLine
	fields, extracted := New(nil).collectFields(&r, &line)
	assert.Empty(t, fields, "a group whose members are all withheld is left out")
	assert.Empty(t, extracted.userID)
}
