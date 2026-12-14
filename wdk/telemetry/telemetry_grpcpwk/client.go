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
	"io"
	"runtime/debug"
	"sync"
	"sync/atomic"
	"time"

	"github.com/sony/gobreaker/v2"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/mem"
	"google.golang.org/grpc/status"
	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/piko/wdk/telemetry/telemetry_grpcpwk/telemetry_schema/telemetry_pwk"
)

const (
	// defaultFlushSize is the event count that triggers a flush when FlushSize is unset.
	defaultFlushSize = 256

	// defaultFlushInterval is the flush period used when FlushInterval is unset.
	defaultFlushInterval = 5 * time.Second

	// defaultMaxQueuedBatches bounds the send queue when MaxQueuedBatches is unset.
	defaultMaxQueuedBatches = 64

	// defaultMaxFailures sets how many consecutive failures open the circuit breaker.
	defaultMaxFailures = 5

	// defaultOpenTimeout is how long the breaker stays open by default.
	defaultOpenTimeout = 10 * time.Second

	// closeGracePeriod limits how long Close waits for workers after cancelling the stream.
	closeGracePeriod = 2 * time.Second

	// logKeyEvents names the event count in structured warnings.
	logKeyEvents = "events"
)

var (
	// ErrEmptyTarget reports an empty dial target.
	ErrEmptyTarget = errors.New("telemetry_grpcpwk: empty dial target")

	// errClientClosed identifies Close as the cause of stream cancellation.
	errClientClosed = errors.New("telemetry_grpcpwk: client closed")
)

// Client queues telemetry batches for delivery over a gRPC stream.
//
// Start the client before adding events. The Add methods copy each event by value. Keep
// shared slices and nested fields unchanged while the client can still send the event. A
// full queue drops the batch without waiting for space.
type Client struct {
	// currentBatch is the partially-filled batch accumulating appended events, nil when
	// empty.
	currentBatch *Batch

	// breaker guards the send path, opening after repeated stream failures.
	breaker *gobreaker.CircuitBreaker[struct{}]

	// cancel stops the stream when Close begins cancellation.
	cancel context.CancelCauseFunc

	// ticker triggers periodic flushes of partial batches.
	ticker *time.Ticker

	// stop signals the background goroutines to exit; closed by Close.
	stop chan struct{}

	// sendCh is the bounded queue of sealed batches the sender drains over the stream.
	sendCh chan *Batch

	// clientConnection is the underlying gRPC connection, closed on Close only when
	// ownsConnection.
	clientConnection *grpc.ClientConn

	// encoder belongs to the sender goroutine and is reused across batches.
	encoder *telemetry_pwk.TelemetryBatchEncoder

	// encodeBatch prepares a sealed batch for gRPC.
	//
	// Takes encoder (*telemetry_pwk.TelemetryBatchEncoder) which the sender reuses.
	// Takes batch (*Batch) which contains the events to send.
	//
	// Returns mem.Buffer which the sender must free or transfer to gRPC.
	// Returns error when encoding fails.
	encodeBatch func(encoder *telemetry_pwk.TelemetryBatchEncoder, batch *Batch) (mem.Buffer, error)

	// config is the effective configuration after defaults are applied.
	config Config

	// wg tracks the sender and flusher goroutines for Close to await.
	wg sync.WaitGroup

	// sequence is the monotonically increasing sequence number stamped on sealed batches.
	sequence int64

	// currentEventCount is the event count of the current batch, used to trigger a
	// size-based flush.
	currentEventCount int

	// sent counts events the server acknowledged ingesting.
	sent atomic.Int64

	// dropped counts events lost to a full queue, send failure, close or ack shortfall.
	dropped atomic.Int64

	// rejected counts events the server explicitly refused.
	rejected atomic.Int64

	// stringTruncationBaseline records the process-wide truncation count at creation.
	stringTruncationBaseline uint64

	// identityTruncationBaseline records the identity truncation count at creation.
	identityTruncationBaseline uint64

	// mu guards the current batch, event count, sequence, ticker, cancellation and client
	// and queue shutdown state.
	mu sync.Mutex

	// dropWarned ensures the queue-full warning is logged at most once.
	dropWarned atomic.Bool

	// stringTruncationWarned limits string truncation warnings to one per client.
	stringTruncationWarned atomic.Bool

	// identityTruncationWarned limits identity truncation warnings to one per client.
	identityTruncationWarned atomic.Bool

	// ownsConnection reports whether the Client created clientConnection and must close it
	// on Close.
	ownsConnection bool

	// started records whether Start launched the sender and flusher.
	started bool

	// closed records whether Close has begun.
	closed bool

	// sendClosed reports whether sendCh has been closed, guarded by mu.
	sendClosed bool
}

// preEncodedBatch passes a size-checked frame to gRPC without encoding it again.
type preEncodedBatch struct {
	// buffer holds the encoded frame until gRPC takes ownership.
	buffer mem.Buffer

	// consumed records whether CodecV2.Marshal took ownership of buffer.
	consumed *bool
}

// Config configures a Client. Zero values fall back to sensible defaults.
type Config struct {
	// Breaker tunes the send-path circuit breaker; nil uses the package defaults.
	Breaker *BreakerConfig

	// SiteID identifies the originating site, stamped on every batch.
	SiteID string

	// APIKey is the delivery key authenticating the stream, stamped on every batch.
	APIKey string

	// Source labels the producing component, stamped on every batch.
	Source string

	// Identity describes the emitting process and is stamped on every batch.
	Identity Identity

	// FlushSize is the event count that triggers a size-based flush; 0 uses the default.
	FlushSize int

	// FlushInterval is the period between time-based flushes; 0 uses the default.
	FlushInterval time.Duration

	// MaxQueuedBatches bounds the send queue; 0 uses the default.
	MaxQueuedBatches int
}

// Identity describes the process producing a telemetry stream.
type Identity struct {
	// InstanceID identifies this process among sibling replicas of the same service, stable
	// for the process lifetime.
	InstanceID string

	// Hostname is the emitting machine's hostname.
	Hostname string

	// ServiceName is the deployed service's name.
	ServiceName string

	// ServiceVersion is the running build's version.
	ServiceVersion string

	// Environment is the deployment environment ("production", "staging").
	Environment string

	// Region is the SERVICE's cloud region, not the user's: a user region needs licensed
	// GeoIP and cannot be derived here.
	Region string

	// StartedAtMilliseconds is when the process started, in epoch milliseconds.
	StartedAtMilliseconds int64

	// PID is the operating-system process identifier.
	PID int32
}

// BreakerConfig tunes the send-path circuit breaker.
type BreakerConfig struct {
	// MaxConsecutiveFailures is the failure count that trips the breaker open.
	MaxConsecutiveFailures int

	// OpenTimeout is how long the breaker stays open before probing again.
	OpenTimeout time.Duration
}

// streamSession tracks a client stream and its unacknowledged events.
//
// A successful SendMsg can still be followed by a stream failure. The client counts
// events as sent only after the server acknowledges them.
type streamSession struct {
	// stream is the open client stream, nil before the first send or after a close.
	stream grpc.ClientStream

	// pending is the count of events buffered to stream but not yet acknowledged.
	pending int64
}

// withDefaults returns a copy of the config with unset fields replaced by their package
// defaults.
//
// Returns Config which is the config with FlushSize, FlushInterval and MaxQueuedBatches
// filled in where they were non-positive.
func (c *Config) withDefaults() Config {
	out := *c
	if out.FlushSize <= 0 {
		out.FlushSize = defaultFlushSize
	}
	if out.FlushInterval <= 0 {
		out.FlushInterval = defaultFlushInterval
	}
	if out.MaxQueuedBatches <= 0 {
		out.MaxQueuedBatches = defaultMaxQueuedBatches
	}
	return out
}

// marshalBuffer hands the pre-encoded buffer to CodecV2 without copying.
//
// Returns mem.Buffer which gRPC frees after writing the frame.
// Returns error which is always nil.
func (p preEncodedBatch) marshalBuffer() (mem.Buffer, error) {
	if p.consumed != nil {
		*p.consumed = true
	}
	if p.buffer == nil {
		return mem.SliceBuffer(nil), nil
	}
	return p.buffer, nil
}

// Start launches the sender and the periodic flusher.
//
// Concurrency: Only the first call before Close starts the workers. Calls after Close do
// nothing.
func (c *Client) Start(ctx context.Context) {
	c.mu.Lock()
	if c.started || c.closed {
		c.mu.Unlock()
		return
	}
	streamCtx, cancel := context.WithCancelCause(ctx)
	ticker := time.NewTicker(c.config.FlushInterval)
	c.cancel = cancel
	c.ticker = ticker
	c.started = true
	c.wg.Go(func() { c.runSender(streamCtx) })
	c.wg.Go(func() { c.runFlusher(streamCtx, ticker) })
	c.mu.Unlock()
}

// AddAnalytics enqueues an analytics event (non-blocking).
//
// Takes e (AnalyticsEvent) which is the analytics event to enqueue.
//
//nolint:gocritic // hugeParam: a by-value event is the idiomatic public Add API.
func (c *Client) AddAnalytics(ctx context.Context, e AnalyticsEvent) {
	c.add(ctx, func(batch *Batch) { batch.Analytics = append(batch.Analytics, e) })
}

// AddWatchdog enqueues a watchdog event (non-blocking).
//
// Takes e (WatchdogEvent) which is the watchdog event to enqueue.
func (c *Client) AddWatchdog(ctx context.Context, e WatchdogEvent) {
	c.add(ctx, func(batch *Batch) { batch.Watchdog = append(batch.Watchdog, e) })
}

// AddLog enqueues a log line (non-blocking).
//
// Takes e (LogLine) which is the log line to enqueue.
func (c *Client) AddLog(ctx context.Context, e LogLine) {
	c.add(ctx, func(batch *Batch) { batch.Logs = append(batch.Logs, e) })
}

// AddSpan enqueues a trace span (non-blocking).
//
// Takes e (Span) which is the trace span to enqueue.
func (c *Client) AddSpan(ctx context.Context, e Span) {
	c.add(ctx, func(batch *Batch) { batch.Spans = append(batch.Spans, e) })
}

// AddMetric enqueues a metric point (non-blocking).
//
// Takes e (MetricPoint) which is the metric point to enqueue.
func (c *Client) AddMetric(ctx context.Context, e MetricPoint) {
	c.add(ctx, func(batch *Batch) { batch.Metrics = append(batch.Metrics, e) })
}

// AddError enqueues an error occurrence (non-blocking).
//
// Takes e (ErrorEvent) which is the error occurrence to enqueue.
func (c *Client) AddError(ctx context.Context, e ErrorEvent) {
	c.add(ctx, func(batch *Batch) { batch.Errors = append(batch.Errors, e) })
}

// AddProfile queues a profile without waiting for delivery.
//
// The inline blob shares the batch's size budget. For externally stored profiles, leave
// Blob empty and set BlobReference.
//
// Takes e (ProfileMetadata) which supplies the profile metadata and any compressed pprof
// bytes. The client may retain the blob and fields until delivery.
func (c *Client) AddProfile(ctx context.Context, e ProfileMetadata) {
	c.add(ctx, func(batch *Batch) { batch.Profiles = append(batch.Profiles, e) })
}

// AddWorkerEvent enqueues a worker or job run-telemetry record (non-blocking).
//
// Takes e (WorkerEvent) which is the worker run-telemetry record to enqueue.
//
//nolint:gocritic // hugeParam: a by-value event is the idiomatic public Add API.
func (c *Client) AddWorkerEvent(ctx context.Context, e WorkerEvent) {
	c.add(ctx, func(batch *Batch) { batch.Workers = append(batch.Workers, e) })
}

// AddQueryStatistic enqueues a database query observation (non-blocking).
//
// Takes e (QueryStatistic) which is the database query observation to enqueue.
//
//nolint:gocritic // hugeParam: a by-value event is the idiomatic public Add API.
func (c *Client) AddQueryStatistic(ctx context.Context, e QueryStatistic) {
	c.add(ctx, func(batch *Batch) { batch.QueryStatistics = append(batch.QueryStatistics, e) })
}

// AddEmailEvent enqueues an email lifecycle observation (non-blocking).
//
// Takes e (EmailEvent) which is the email lifecycle observation to enqueue.
//
//nolint:gocritic // hugeParam: a by-value event is the idiomatic public Add API.
func (c *Client) AddEmailEvent(ctx context.Context, e EmailEvent) {
	c.add(ctx, func(batch *Batch) { batch.Emails = append(batch.Emails, e) })
}

// Flush seals and queues the current partial batch (non-blocking).
//
// Returns error which is always nil; the signature matches the flusher interface.
//
// Concurrency: safe for concurrent callers; the seal is serialised by c.mu.
func (c *Client) Flush(ctx context.Context) error {
	c.mu.Lock()
	batch, droppedProfiles := c.sealLocked()
	c.mu.Unlock()
	if batch != nil {
		c.warnDroppedProfiles(ctx, batch, droppedProfiles)
		c.enqueue(ctx, batch)
	}
	return nil
}

// Close stops accepting events and closes the connection if the client owns it.
//
// A started client queues the final batch and waits for the sender to drain. On
// cancellation or timeout, the client cancels the stream and waits up to two more seconds
// for the workers. A client that never started cannot drain its queue.
//
// Returns error only if closing an owned connection fails.
//
// Concurrency: Only the first caller performs shutdown. Other calls return nil without
// waiting for shutdown to finish.
func (c *Client) Close(ctx context.Context) error {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return nil
	}
	c.closed = true
	ticker := c.ticker
	cancel := c.cancel
	started := c.started
	batch, droppedProfiles := c.sealLocked()
	c.mu.Unlock()

	ctx, l := logger_domain.From(ctx, log)
	if ticker != nil {
		ticker.Stop()
	}
	close(c.stop)

	if batch != nil {
		c.warnDroppedProfiles(ctx, batch, droppedProfiles)
		c.enqueue(ctx, batch)
	}
	c.mu.Lock()
	if !c.sendClosed {
		c.sendClosed = true
		close(c.sendCh)
	}
	c.mu.Unlock()

	if !started {
		return c.closeConnection()
	}

	done := make(chan struct{})
	go func() {
		c.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-ctx.Done():
		l.Warn(ctx, "telemetry client close timed out before drain completed",
			logger_domain.Error(context.Cause(ctx)))
	}
	if cancel != nil {
		cancel(errClientClosed)
	}
	grace := time.NewTimer(closeGracePeriod)
	defer grace.Stop()
	select {
	case <-done:
	case <-grace.C:
	}
	return c.closeConnection()
}

// Sent returns the number of events the server acknowledged ingesting.
//
// A batch is counted Sent only once the stream it rode closes with an ack confirming at
// least that many events; events buffered to a stream that later errors before its ack
// are reclassified as Dropped, never Sent.
//
// Returns int64 which is the running count of acknowledged events.
func (c *Client) Sent() int64 { return c.sent.Load() }

// Dropped returns the number of events dropped, whether from a full queue, a send
// failure, a closed client, a stream error before ack, or an ack shortfall.
//
// Returns int64 which is the running count of dropped events.
func (c *Client) Dropped() int64 { return c.dropped.Load() }

// Rejected counts events refused by the server.
//
// An unsuccessful acknowledgement, a negative event count or an Unauthenticated status
// marks all pending events as both rejected and dropped.
//
// Returns int64 which is the running count of rejected events.
func (c *Client) Rejected() int64 { return c.rejected.Load() }

// add appends an event and queues the batch when it reaches FlushSize.
//
// Events added after Close begins count as dropped.
//
// Takes mutate (func(*Batch)) which appends one event to the current batch.
//
// Concurrency: The client serialises batch updates without waiting for space in the send
// queue.
func (c *Client) add(ctx context.Context, mutate func(*Batch)) {
	c.mu.Lock()
	if c.closed || c.sendClosed {
		c.mu.Unlock()
		c.dropped.Add(1)
		return
	}
	if c.currentBatch == nil {
		c.currentBatch = newBatch(&c.config)
	}
	mutate(c.currentBatch)
	c.currentEventCount++
	var ready *Batch
	var droppedProfiles int
	if c.currentEventCount >= c.config.FlushSize {
		ready, droppedProfiles = c.sealLocked()
	}
	c.mu.Unlock()
	if ready != nil {
		c.warnDroppedProfiles(ctx, ready, droppedProfiles)
		c.enqueue(ctx, ready)
	}
}

// sealLocked finalises the current batch and clears it, ready to enqueue.
//
// It stamps the sequence number and sent-at time, then enforces the inline profile budget
// at the seal point so a sealed batch is always within the profile cap. The caller MUST
// hold c.mu. The caller logs the shed-profile count via warnDroppedProfiles AFTER
// releasing c.mu, because a log handler may re-enter an Add method, take c.mu and
// self-deadlock.
//
// Returns *Batch which is the sealed batch, or nil when there is nothing to send.
// Returns int which is the number of profiles whose inline blob was shed.
func (c *Client) sealLocked() (*Batch, int) {
	if c.currentBatch == nil || c.currentEventCount == 0 {
		c.currentBatch = nil
		c.currentEventCount = 0
		return nil, 0
	}
	batch := c.currentBatch
	c.sequence++
	batch.Sequence = c.sequence
	batch.SentAtMilliseconds = time.Now().UnixMilli()
	c.currentBatch = nil
	c.currentEventCount = 0
	droppedProfiles := batch.capInlineProfiles()
	return batch, droppedProfiles
}

// warnDroppedProfiles logs, once per sealed batch, that inline profile blobs were shed to
// fit the frame cap.
//
// It MUST be called WITHOUT holding c.mu (see sealLocked).
//
// Takes batch (*Batch) which is the sealed batch the shed profiles belonged to.
// Takes droppedProfiles (int) which is the count of profiles whose blob was shed.
func (*Client) warnDroppedProfiles(ctx context.Context, batch *Batch, droppedProfiles int) {
	if batch == nil || droppedProfiles <= 0 {
		return
	}
	_, l := logger_domain.From(ctx, log)
	l.Warn(ctx, "inline profile blobs dropped to fit frame cap",
		logger_domain.Int64("seq", batch.Sequence), logger_domain.Int("profiles", droppedProfiles))
}

// enqueue offers a sealed batch to the send queue, dropping and counting it when the
// queue is full or already closed. Never blocks.
//
// Takes batch (*Batch) which is the sealed batch to queue for streaming.
//
// Concurrency: safe for concurrent callers; the queue state is guarded by c.mu.
func (c *Client) enqueue(ctx context.Context, batch *Batch) {
	c.mu.Lock()
	if c.sendClosed {
		c.mu.Unlock()
		c.dropped.Add(int64(batch.EventCount()))
		return
	}
	select {
	case c.sendCh <- batch:
		c.mu.Unlock()
	default:
		c.mu.Unlock()
		c.dropped.Add(int64(batch.EventCount()))
		c.warnQueueFullOnce(ctx)
	}
}

// warnQueueFullOnce logs the first time the bounded send queue overflows. Further drops
// are silent (counted in Dropped()) so a sustained overload cannot itself become a log
// storm on the host.
func (c *Client) warnQueueFullOnce(ctx context.Context) {
	_, l := logger_domain.From(ctx, log)
	if c.dropWarned.CompareAndSwap(false, true) {
		l.Warn(ctx, "telemetry send queue full; dropping batches (further drops counted in Dropped())")
	}
}

// runFlusher periodically queues partial batches until the client stops.
//
// Takes ticker (*time.Ticker) which sets the flush interval.
func (c *Client) runFlusher(ctx context.Context, ticker *time.Ticker) {
	ctx, l := logger_domain.From(ctx, log)
	defer func() {
		if r := recover(); r != nil {
			l.Warn(ctx, "telemetry flusher recovered from panic", logger_domain.Field("panic", r))
		}
	}()
	for {
		select {
		case <-c.stop:
			return
		case <-ticker.C:
			_ = c.Flush(ctx)
		}
	}
}

// runSender drains the queue over a stream shared by successive batches.
//
// After a stream failure, the circuit breaker controls when the sender may reconnect.
// Closing the queue lets the sender finish pending batches and read the final
// acknowledgement.
func (c *Client) runSender(ctx context.Context) {
	ctx, l := logger_domain.From(ctx, log)
	var session streamSession
	defer func() {
		defer func() {
			if r := recover(); r != nil {
				l.Warn(ctx, "telemetry sender recovered from panic during teardown",
					logger_domain.String("panic", fmt.Sprint(r)))
			}
		}()
		c.reconcile(ctx, &session)
	}()
	for batch := range c.sendCh {
		c.deliver(ctx, &session, batch)
	}
}

// deliver sends a batch through the circuit breaker and counts dropped events.
//
// If encoding or transport panics, the client drops the batch and resets the encoder so
// the next batch cannot inherit partial records.
//
// Takes session (*streamSession) which tracks the stream and pending events.
// Takes batch (*Batch) which contains the sealed batch to send.
func (c *Client) deliver(ctx context.Context, session *streamSession, batch *Batch) {
	ctx, l := logger_domain.From(ctx, log)
	events := int64(batch.EventCount())
	defer func() {
		if r := recover(); r != nil {
			c.encoder.Reset()
			c.dropped.Add(events)
			l.Warn(ctx, "telemetry sender recovered from panic",
				logger_domain.String("panic", fmt.Sprint(r)),
				logger_domain.String("stack", string(debug.Stack())))
		}
	}()
	_, err := c.breaker.Execute(func() (struct{}, error) {
		return struct{}{}, c.sendOne(ctx, session, batch)
	})
	if err != nil {
		c.dropped.Add(events)
	}
}

// sendOne queues a batch on the stream and counts its events as pending.
//
// An encoding error drops the batch without tripping the circuit breaker. Each send needs
// a fresh buffer because gRPC can retain the bytes after SendMsg returns. A failed send
// settles earlier batches against any available acknowledgement and clears the stream so
// the next call can reconnect.
//
// Takes session (*streamSession) which tracks the stream and pending events.
// Takes batch (*Batch) which contains the sealed batch to send.
//
// Returns error when opening the stream or sending the batch fails.
func (c *Client) sendOne(ctx context.Context, session *streamSession, batch *Batch) error {
	ctx, l := logger_domain.From(ctx, log)
	buf, err := c.encodeBatch(c.encoder, batch)
	if err != nil {
		c.dropped.Add(int64(batch.EventCount()))
		l.Warn(ctx, "telemetry batch dropped before send",
			logger_domain.Int64("seq", batch.Sequence), logger_domain.Int(logKeyEvents, batch.EventCount()),
			logger_domain.Error(err))

		return nil
	}
	c.reportTruncatedStrings(ctx)
	if session.stream == nil {
		stream, err := c.clientConnection.NewStream(ctx, &serviceDesc.Streams[0], ingestFullMethod,
			grpc.ForceCodecV2(CodecV2{}), grpc.MaxCallSendMsgSize(MaxMessageSize))
		if err != nil {
			buf.Free()
			return fmt.Errorf("telemetry_grpcpwk: open stream: %w", err)
		}
		session.stream = stream
		session.pending = 0
	}
	consumed := false
	sendErr := session.stream.SendMsg(preEncodedBatch{buffer: buf, consumed: &consumed})
	if !consumed {
		buf.Free()
	}
	if sendErr != nil {
		c.reconcile(ctx, session)
		return fmt.Errorf("telemetry_grpcpwk: send batch: %w", sendErr)
	}
	session.pending += int64(batch.EventCount())
	return nil
}

// reconcile closes the stream, accounts for pending events and resets the session.
//
// A successful acknowledgement counts at most the pending total as sent. Any shortfall
// counts as dropped. A negative count, unsuccessful acknowledgement or Unauthenticated
// status counts all pending events as both rejected and dropped. Other receive errors
// drop the pending events without marking them rejected.
//
// Takes session (*streamSession) which holds the stream and pending count. A nil stream
// clears the count without updating the totals.
func (c *Client) reconcile(ctx context.Context, session *streamSession) {
	_, l := logger_domain.From(ctx, log)
	if session.stream == nil {
		session.pending = 0
		return
	}
	pending := session.pending
	closeErr := session.stream.CloseSend()
	var ack IngestAck
	recvErr := session.stream.RecvMsg(&ack)
	session.stream = nil
	session.pending = 0
	if pending == 0 {
		return
	}

	if status.Code(recvErr) == codes.Unauthenticated {
		c.rejected.Add(pending)
		c.dropped.Add(pending)
		l.Warn(ctx, "telemetry stream rejected",
			logger_domain.String("reason", "unauthenticated"), logger_domain.Int64(logKeyEvents, pending),
			logger_domain.Error(recvErr))
		return
	}
	if recvErr != nil && !errors.Is(recvErr, io.EOF) {
		c.dropped.Add(pending)
		l.Warn(ctx, "telemetry stream closed before ack",
			logger_domain.Int64(logKeyEvents, pending),
			logger_domain.Error(errors.Join(recvErr, closeErr)))
		return
	}
	if !ack.OK {
		c.rejected.Add(pending)
		c.dropped.Add(pending)
		l.Warn(ctx, "telemetry stream rejected",
			logger_domain.String("reason", "ack_not_ok"), logger_domain.Int64(logKeyEvents, pending),
			logger_domain.String("message", ack.Message))
		return
	}
	if ack.Events < 0 {
		c.rejected.Add(pending)
		c.dropped.Add(pending)
		l.Warn(ctx, "telemetry ack reported negative event count",
			logger_domain.Int64("streamed", pending), logger_domain.Int64("acked", ack.Events))
		return
	}
	if ack.Events < pending {
		shortfall := pending - ack.Events
		c.sent.Add(ack.Events)
		c.dropped.Add(shortfall)
		l.Warn(ctx, "telemetry ack short of streamed events",
			logger_domain.Int64("streamed", pending), logger_domain.Int64("acked", ack.Events),
			logger_domain.Int64("dropped", shortfall))
		return
	}
	c.sent.Add(pending)
}

// reportTruncatedStrings warns each client once per kind of truncation detected in the
// process since the client was created.
func (c *Client) reportTruncatedStrings(ctx context.Context) {
	if stringTruncationCount.Load() > c.stringTruncationBaseline && c.stringTruncationWarned.CompareAndSwap(false, true) {
		_, l := logger_domain.From(ctx, log)
		l.Warn(ctx, "telemetry string or field value truncated to its cap before encoding; "+
			"read TruncatedStrings for the running total",
			logger_domain.Int("max_bytes", maxStringBytes))
	}
	if identityTruncationCount.Load() > c.identityTruncationBaseline && c.identityTruncationWarned.CompareAndSwap(false, true) {
		_, l := logger_domain.From(ctx, log)
		l.Warn(ctx, "telemetry identity field shortened to fit its cap; "+
			"two emitters with a long shared prefix will report as one")
	}
}

// closeConnection closes the underlying connection when the Client owns it.
//
// Returns error which is non-nil only when closing an owned connection failed.
func (c *Client) closeConnection() error {
	if c.ownsConnection && c.clientConnection != nil {
		if err := c.clientConnection.Close(); err != nil {
			return fmt.Errorf("telemetry_grpcpwk: close connection: %w", err)
		}
	}
	return nil
}

// New builds a Client that streams over an existing connection.
//
// The caller owns clientConnection and must supply a non-nil connection. Call Start
// before producing events and Close to drain and stop.
//
// Takes clientConnection (*grpc.ClientConn) which is the caller-owned connection to
// stream over.
// Takes config (Config) which configures the client; zero fields take their defaults.
//
// Returns *Client which streams over clientConnection but does not close it.
func New(clientConnection *grpc.ClientConn, config Config) *Client {
	return newClient(clientConnection, false, config)
}

// Dial creates a client with its own gRPC connection.
//
// Takes target (string) which identifies the telemetry endpoint.
// Takes config (Config) which configures batching and stream failures.
// Takes dialOpts (...grpc.DialOption) which must supply transport credentials.
//
// Returns *Client which closes the connection on Close.
// Returns error which is ErrEmptyTarget for an empty target or wraps a failure to create
// the gRPC client.
func Dial(target string, config Config, dialOpts ...grpc.DialOption) (*Client, error) {
	if target == "" {
		return nil, ErrEmptyTarget
	}
	opts := append([]grpc.DialOption{
		grpc.WithDefaultCallOptions(grpc.ForceCodecV2(CodecV2{})),
	}, dialOpts...)
	clientConnection, err := grpc.NewClient(target, opts...)
	if err != nil {
		return nil, fmt.Errorf("telemetry_grpcpwk: dial %q: %w", target, err)
	}
	return newClient(clientConnection, true, config), nil
}

// newClient configures batching and the circuit breaker for a connection.
//
// Takes clientConnection (*grpc.ClientConn) which carries the telemetry stream.
// Takes ownsConnection (bool) which tells Close whether to close clientConnection.
// Takes config (Config) which supplies client settings before defaults are applied.
//
// Returns *Client which is ready to Start.
func newClient(clientConnection *grpc.ClientConn, ownsConnection bool, config Config) *Client {
	config = config.withDefaults()
	breakerConfig := config.Breaker
	maxFailures := defaultMaxFailures
	openTimeout := defaultOpenTimeout
	if breakerConfig != nil {
		if breakerConfig.MaxConsecutiveFailures > 0 {
			maxFailures = breakerConfig.MaxConsecutiveFailures
		}
		if breakerConfig.OpenTimeout > 0 {
			openTimeout = breakerConfig.OpenTimeout
		}
	}
	return &Client{
		config:           config,
		clientConnection: clientConnection,
		encoder:          &telemetry_pwk.TelemetryBatchEncoder{},
		encodeBatch:      encodeWithEncoder,
		ownsConnection:   ownsConnection,
		stop:             make(chan struct{}),
		sendCh:           make(chan *Batch, config.MaxQueuedBatches),
		breaker: gobreaker.NewCircuitBreaker[struct{}](gobreaker.Settings{
			Name:        "telemetry-grpcpwk-send",
			MaxRequests: 1,
			Timeout:     openTimeout,
			ReadyToTrip: func(counts gobreaker.Counts) bool {
				return int(counts.ConsecutiveFailures) >= maxFailures
			},
			IsExcluded: func(err error) bool {
				return errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)
			},
		}),
		currentBatch:               nil,
		cancel:                     nil,
		ticker:                     nil,
		wg:                         sync.WaitGroup{},
		sequence:                   0,
		currentEventCount:          0,
		sent:                       atomic.Int64{},
		dropped:                    atomic.Int64{},
		rejected:                   atomic.Int64{},
		stringTruncationBaseline:   stringTruncationCount.Load(),
		identityTruncationBaseline: identityTruncationCount.Load(),
		mu:                         sync.Mutex{},
		dropWarned:                 atomic.Bool{},
		stringTruncationWarned:     atomic.Bool{},
		identityTruncationWarned:   atomic.Bool{},
		started:                    false,
		closed:                     false,
		sendClosed:                 false,
	}
}

// encodeWithEncoder writes a batch into a pooled gRPC buffer when possible.
//
// Takes encoder (*telemetry_pwk.TelemetryBatchEncoder) which belongs to the sender.
// Takes batch (*Batch) which contains the sealed batch.
//
// Returns mem.Buffer which the caller must free or transfer to gRPC.
// Returns error which wraps the encoding failure and ErrFrameTooLarge for a limit
// violation.
func encodeWithEncoder(encoder *telemetry_pwk.TelemetryBatchEncoder, batch *Batch) (mem.Buffer, error) {
	pool := mem.DefaultBufferPool()
	hint := estimateBatchSize(batch)
	bufferPointer := pool.Get(hint)
	backing := *bufferPointer
	frame, err := batch.encode(encoder, backing[:0])
	if err != nil {
		pool.Put(bufferPointer)
		return nil, err
	}
	if len(frame) > 0 && cap(frame) == cap(backing) && &frame[0] == &backing[:1][0] {
		*bufferPointer = frame
		return mem.NewBuffer(bufferPointer, pool), nil
	}
	pool.Put(bufferPointer)
	return mem.SliceBuffer(frame), nil
}

// estimateBatchSize estimates the buffer size for a batch.
//
// Takes batch (*Batch) which supplies the event count and inline profile sizes.
//
// Returns int which is the size in bytes capped at 1 MiB.
func estimateBatchSize(batch *Batch) int {
	const baseBytes = 512
	const bytesPerEvent = 120
	const maxPooledHint = 1 << 20
	estimate := baseBytes + batch.EventCount()*bytesPerEvent
	for index := range batch.Profiles {
		estimate += len(batch.Profiles[index].Blob)
	}
	return min(estimate, maxPooledHint)
}

// newBatch starts a frame carrying the site, key, source and the emitter's identity.
//
// Takes config (*Config) which holds the values stamped on every frame.
//
// Returns *Batch which is an empty frame ready for events.
func newBatch(config *Config) *Batch {
	identity := config.Identity
	return &Batch{
		SiteID: config.SiteID, APIKey: config.APIKey, Source: config.Source,
		InstanceID: identity.InstanceID, Hostname: identity.Hostname,
		ServiceName: identity.ServiceName, ServiceVersion: identity.ServiceVersion,
		Environment: identity.Environment, Region: identity.Region,
		StartedAtMilliseconds: identity.StartedAtMilliseconds, PID: identity.PID,
		Analytics:          nil,
		Watchdog:           nil,
		Logs:               nil,
		Spans:              nil,
		Metrics:            nil,
		Errors:             nil,
		Profiles:           nil,
		Workers:            nil,
		QueryStatistics:    nil,
		Emails:             nil,
		SentAtMilliseconds: 0,
		Sequence:           0,
	}
}
