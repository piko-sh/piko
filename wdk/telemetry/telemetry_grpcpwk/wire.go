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
	"cmp"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sync/atomic"
	"unicode/utf8"

	"piko.sh/periwinkle/wire"

	"piko.sh/piko/internal/pwkframe"
	"piko.sh/piko/wdk/telemetry/telemetry_grpcpwk/telemetry_schema/telemetry_pwk"
)

const (
	// MaxMessageSize limits a telemetry frame to 16 MiB by default.
	MaxMessageSize = 16 << 20

	// maxStringBytes limits each encoded batch string to 1 MiB.
	maxStringBytes = 1 << 20

	// defaultMaxSequenceLength limits the number of elements in each received sequence.
	defaultMaxSequenceLength = 1 << 20

	// defaultMaxRecordsTotal limits the records decoded per frame.
	defaultMaxRecordsTotal = 1 << 20

	// inlineProfileBudget reserves 2 MiB of each batch for data other than profile blobs.
	inlineProfileBudget = MaxMessageSize - (2 << 20)

	// blobOmittedFieldKey identifies the field that records why a blob was dropped.
	blobOmittedFieldKey = "blob_omitted"

	// blobOmittedBudget marks blobs dropped to meet the batch budget.
	blobOmittedBudget = "batch_budget"

	// pendingBlobReference marks a dropped inline blob with no existing reference.
	pendingBlobReference = "inline-dropped"
)

const (
	// AnalyticsKindUnspecified marks an event whose kind was not set.
	AnalyticsKindUnspecified = telemetry_pwk.AnalyticsKindUnspecified

	// AnalyticsKindPageView is recorded for each page request.
	AnalyticsKindPageView = telemetry_pwk.AnalyticsKindPageView

	// AnalyticsKindAction is recorded when a server action runs.
	AnalyticsKindAction = telemetry_pwk.AnalyticsKindAction

	// AnalyticsKindCustom is an event raised by application code.
	AnalyticsKindCustom = telemetry_pwk.AnalyticsKindCustom

	// LogLevelDebug marks diagnostic detail.
	LogLevelDebug = telemetry_pwk.LogLevelDebug

	// LogLevelInfo marks routine information.
	LogLevelInfo = telemetry_pwk.LogLevelInfo

	// LogLevelWarn marks a condition that may need attention.
	LogLevelWarn = telemetry_pwk.LogLevelWarn

	// LogLevelError marks a failure.
	LogLevelError = telemetry_pwk.LogLevelError

	// SpanKindUnspecified marks a span whose kind was not set.
	SpanKindUnspecified = telemetry_pwk.SpanKindUnspecified

	// SpanKindInternal marks an operation inside one service.
	SpanKindInternal = telemetry_pwk.SpanKindInternal

	// SpanKindServer marks the handling of a remote request.
	SpanKindServer = telemetry_pwk.SpanKindServer

	// SpanKindClient marks a request to a remote service.
	SpanKindClient = telemetry_pwk.SpanKindClient

	// SpanKindProducer marks the sending of a message for later processing.
	SpanKindProducer = telemetry_pwk.SpanKindProducer

	// SpanKindConsumer marks the processing of a received message.
	SpanKindConsumer = telemetry_pwk.SpanKindConsumer

	// OutcomeUnset marks an outcome that was not recorded.
	OutcomeUnset = telemetry_pwk.OutcomeUnset

	// OutcomeError marks a failure.
	OutcomeError = telemetry_pwk.OutcomeError

	// OutcomeOk marks a success.
	OutcomeOk = telemetry_pwk.OutcomeOk

	// MetricKindUnspecified marks a sample whose kind was not set.
	MetricKindUnspecified = telemetry_pwk.MetricKindUnspecified

	// MetricKindGauge is an instantaneous value.
	MetricKindGauge = telemetry_pwk.MetricKindGauge

	// MetricKindCounter is a monotonic running total.
	MetricKindCounter = telemetry_pwk.MetricKindCounter

	// MetricKindHistogram is a distribution of values.
	MetricKindHistogram = telemetry_pwk.MetricKindHistogram

	// MetricKindDependency is a readiness dependency check whose value is its latency.
	MetricKindDependency = telemetry_pwk.MetricKindDependency

	// WorkerStatusUnspecified marks a run whose status was not set.
	WorkerStatusUnspecified = telemetry_pwk.WorkerStatusUnspecified

	// WorkerStatusScheduled marks a run waiting for its start time.
	WorkerStatusScheduled = telemetry_pwk.WorkerStatusScheduled

	// WorkerStatusPending marks a run waiting for a worker.
	WorkerStatusPending = telemetry_pwk.WorkerStatusPending

	// WorkerStatusProcessing marks a run in progress.
	WorkerStatusProcessing = telemetry_pwk.WorkerStatusProcessing

	// WorkerStatusRetrying marks a run waiting for another attempt.
	WorkerStatusRetrying = telemetry_pwk.WorkerStatusRetrying

	// WorkerStatusFailed marks a run that did not succeed.
	WorkerStatusFailed = telemetry_pwk.WorkerStatusFailed

	// WorkerStatusComplete marks a run that succeeded.
	WorkerStatusComplete = telemetry_pwk.WorkerStatusComplete
)

var (
	// ErrFrameTooLarge marks encoding failures caused by a frame limit.
	ErrFrameTooLarge = errors.New("telemetry_grpcpwk: marshalled frame exceeds the frame limits")
)

var (
	// namedLogLevels lists the declared log levels from lowest to highest.
	namedLogLevels = [...]LogLevel{LogLevelDebug, LogLevelInfo, LogLevelWarn, LogLevelError}

	// identityTruncationCount counts identity fields shortened to their cap.
	identityTruncationCount atomic.Uint64

	// stringTruncationCount counts truncations of telemetry strings and field values.
	stringTruncationCount atomic.Uint64

	// wireEncodeOptions selects UTF-8 replacement and a CRC32C checksum.
	wireEncodeOptions = wire.ApplyEncodeOptions(
		wire.WithInvalidUTF8(wire.UTF8Replace),
		wire.WithChecksum(true),
	)
)

// KeyValue pairs a key with a string for properties, labels and attributes.
type KeyValue = telemetry_pwk.KeyValue

// Field pairs a key with an optional typed value.
//
// A nil Value omits the value. Use wire.NullValue to send an explicit null or FieldValue
// to convert a Go value.
type Field = telemetry_pwk.Field

// AnalyticsKind classifies an analytics event.
type AnalyticsKind = telemetry_pwk.AnalyticsKind

// LogLevel uses the severity numbers from Go's log/slog package.
type LogLevel = telemetry_pwk.LogLevel

// SpanKind is the role of a span in a trace, numbered as in OpenTelemetry.
type SpanKind = telemetry_pwk.SpanKind

// Outcome is the result of a span, query or email delivery.
type Outcome = telemetry_pwk.Outcome

// MetricKind is how a metric sample should be aggregated.
type MetricKind = telemetry_pwk.MetricKind

// WorkerStatus is the state of a job or worker run.
type WorkerStatus = telemetry_pwk.WorkerStatus

// Breadcrumb is one log line in the trail that led up to an error.
type Breadcrumb = telemetry_pwk.Breadcrumb

// AnalyticsEvent records a page view, action or custom event.
type AnalyticsEvent = telemetry_pwk.AnalyticsEvent

// WatchdogEvent records a watchdog notification.
type WatchdogEvent = telemetry_pwk.WatchdogEvent

// LogLine holds one structured log record.
type LogLine = telemetry_pwk.LogLine

// Span describes one operation in a distributed trace.
type Span = telemetry_pwk.Span

// MetricPoint records one numeric sample.
type MetricPoint = telemetry_pwk.MetricPoint

// ErrorEvent records one error or exception.
type ErrorEvent = telemetry_pwk.ErrorEvent

// ProfileMetadata describes a diagnostic profile with inline pprof data in Blob or an
// external reference in BlobReference.
type ProfileMetadata = telemetry_pwk.ProfileMetadata

// WorkerEvent records a worker or job event.
type WorkerEvent = telemetry_pwk.WorkerEvent

// QueryStatistic records a database query observation.
type QueryStatistic = telemetry_pwk.QueryStatistic

// EmailEvent describes a delivery attempt or status change.
type EmailEvent = telemetry_pwk.EmailEvent

// Batch groups telemetry events and their shared sender details in one frame.
type Batch telemetry_pwk.TelemetryBatch

// IngestAck reports the server's totals after the client half-closes the stream.
type IngestAck telemetry_pwk.IngestAck

// EventCount counts events across all sequences in the batch.
//
// Returns int which is the total event count.
func (bt *Batch) EventCount() int {
	return len(bt.Analytics) + len(bt.Watchdog) + len(bt.Logs) + len(bt.Spans) +
		len(bt.Metrics) + len(bt.Errors) + len(bt.Profiles) + len(bt.Workers) +
		len(bt.QueryStatistics) + len(bt.Emails)
}

// Marshal encodes a checksummed Periwinkle frame without modifying the batch.
//
// Invalid UTF-8 becomes U+FFFD. Strings are shortened at rune boundaries. Field values
// also have limits on byte length, nesting and node count.
//
// Returns []byte which contains the encoded frame.
// Returns error which wraps the encoding failure and also ErrFrameTooLarge when the frame
// exceeds the registered limits.
func (bt *Batch) Marshal() ([]byte, error) {
	var encoder telemetry_pwk.TelemetryBatchEncoder
	return bt.encode(&encoder, nil)
}

// Unmarshal verifies a telemetry frame and replaces the batch with a detached copy.
//
// Failed verification leaves the batch unchanged. Successful decoding clips identity
// strings to their byte limits and resets negative start times and process IDs to zero.
//
// Decoded strings share storage owned by the batch. Use strings.Clone to retain one
// string without keeping the entire string table alive.
//
// Takes data ([]byte) which holds a checksummed frame and may be reused after the call.
//
// Returns error which wraps the verification failure, if any.
func (bt *Batch) Unmarshal(data []byte) error {
	return bt.unmarshalWithLimits(data, nil)
}

// unmarshalWithLimits verifies a telemetry frame under the given limits and replaces the
// batch with a detached copy.
//
// Takes data ([]byte) which contains the checksummed Periwinkle frame.
// Takes limits (*wire.VerifyLimits) which bound the frame, or nil for the registered
// limits.
//
// Returns error which wraps the verification failure, if any.
func (bt *Batch) unmarshalWithLimits(data []byte, limits *wire.VerifyLimits) error {
	telemetryBatchDefault.Ensure()
	view, err := telemetry_pwk.OpenTelemetryBatchLatest(data, limits)
	if err != nil {
		return fmt.Errorf("telemetry_grpcpwk: open batch: %w", err)
	}
	*bt = Batch(view.Decode())
	bt.normaliseIdentity()
	return nil
}

// encode appends a checksummed frame without modifying the batch.
//
// Takes encoder (*telemetry_pwk.TelemetryBatchEncoder) which only one goroutine may use
// at a time.
// Takes destination ([]byte) which receives the frame. Pass nil for a new buffer.
//
// Returns []byte which contains the original prefix and the frame.
// Returns error which wraps the encoding failure and also ErrFrameTooLarge when the frame
// exceeds the registered limits.
func (bt *Batch) encode(encoder *telemetry_pwk.TelemetryBatchEncoder, destination []byte) ([]byte, error) {
	sendable := bt.sendable()
	telemetryBatchDefault.Ensure()
	frame, err := encoder.EncodeWithOptions(destination, (*telemetry_pwk.TelemetryBatch)(&sendable), wireEncodeOptions)
	if err != nil {
		return nil, encodeError("batch", err)
	}
	return frame, nil
}

// capInlineProfiles drops the largest inline blobs until the batch meets its budget.
//
// Later profiles lose their blobs first when sizes match. Each affected profile keeps
// SizeBytes and any existing BlobReference. A missing reference becomes
// pendingBlobReference. The blob_omitted field records the reason on a copy of Fields,
// leaving the caller's slice untouched.
//
// Returns int which counts the dropped blobs.
func (bt *Batch) capInlineProfiles() int {
	var total int
	for i := range bt.Profiles {
		total += len(bt.Profiles[i].Blob)
	}
	if total <= inlineProfileBudget {
		return 0
	}

	order := make([]int, 0, len(bt.Profiles))
	for i := range bt.Profiles {
		if len(bt.Profiles[i].Blob) > 0 {
			order = append(order, i)
		}
	}
	slices.SortFunc(order, func(a, b int) int {
		return cmp.Or(cmp.Compare(len(bt.Profiles[b].Blob), len(bt.Profiles[a].Blob)), cmp.Compare(b, a))
	})
	dropped := 0
	for _, i := range order {
		if total <= inlineProfileBudget {
			break
		}
		total -= len(bt.Profiles[i].Blob)
		bt.Profiles[i].Blob = nil

		bt.Profiles[i].Fields = append(slices.Clip(bt.Profiles[i].Fields), KeyValue{Key: blobOmittedFieldKey, Value: blobOmittedBudget})
		if bt.Profiles[i].BlobReference == "" {
			bt.Profiles[i].BlobReference = pendingBlobReference
		}
		dropped++
	}
	return dropped
}

// Marshal encodes a checksummed frame without modifying the acknowledgement.
//
// Invalid UTF-8 becomes U+FFFD. Message is shortened at a rune boundary to fit
// maxStringBytes.
//
// Returns []byte which contains the encoded frame.
// Returns error which wraps the encoding failure and also ErrFrameTooLarge when the frame
// exceeds the registered limits.
func (a *IngestAck) Marshal() ([]byte, error) {
	ack := *a
	capString(&ack.Message)
	ingestAckDefault.Ensure()
	frame, err := telemetry_pwk.EncodeIngestAckWithOptions(nil, (*telemetry_pwk.IngestAck)(&ack), wireEncodeOptions)
	if err != nil {
		return nil, encodeError("ack", err)
	}
	return frame, nil
}

// Unmarshal replaces the acknowledgement only after verifying the frame.
//
// Takes data ([]byte) which contains the checksummed Periwinkle frame.
//
// Returns error which wraps the verification failure, if any.
func (a *IngestAck) Unmarshal(data []byte) error {
	return a.unmarshalWithLimits(data, nil)
}

// unmarshalWithLimits replaces the acknowledgement after verifying the frame under the
// given limits.
//
// Takes data ([]byte) which contains the checksummed Periwinkle frame.
// Takes limits (*wire.VerifyLimits) which bound the frame, or nil for the registered
// limits.
//
// Returns error which wraps the verification failure, if any.
func (a *IngestAck) unmarshalWithLimits(data []byte, limits *wire.VerifyLimits) error {
	ingestAckDefault.Ensure()
	view, err := telemetry_pwk.OpenIngestAckLatest(data, limits)
	if err != nil {
		return fmt.Errorf("telemetry_grpcpwk: open ack: %w", err)
	}
	*a = IngestAck(view.Decode())
	return nil
}

// TruncateUTF8 shortens a UTF-8 string without splitting a rune.
//
// Takes s (string) which supplies the text.
// Takes maxBytes (int) which limits the byte length. Negative limits count as zero.
//
// Returns string which is the longest prefix of s that fits.
// Returns bool which reports whether s was shortened.
func TruncateUTF8(s string, maxBytes int) (string, bool) {
	maxBytes = max(maxBytes, 0)
	if len(s) <= maxBytes {
		return s, false
	}
	cut := maxBytes
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut], true
}

// TruncatedStrings counts truncations of identity strings, telemetry strings and field
// values across the process.
//
// Returns uint64 which includes one truncation per list or map that exhausts its node
// budget.
func TruncatedStrings() uint64 {
	return stringTruncationCount.Load() + identityTruncationCount.Load()
}

// LogLevelFromSlog maps a slog level to the nearest named level at or below it.
//
// Levels below Debug map to Debug.
//
// Takes level (slog.Level) which is the severity to convert.
//
// Returns LogLevel which is the named level.
// Returns string which is empty for an exact match or the original slog name otherwise.
func LogLevelFromSlog(level slog.Level) (LogLevel, string) {
	named := LogLevelDebug
	for _, candidate := range namedLogLevels {
		if level >= slog.Level(candidate) {
			named = candidate
		}
	}
	if slog.Level(named) == level {
		return named, ""
	}
	return named, level.String()
}

// newFrameLimits builds the verification limits for telemetry frames.
//
// Takes frameBytes (uint64) which limits the frame size.
// Takes stringBytes (uint32) which limits each string.
// Takes sequenceLength (uint32) which limits the elements in each sequence.
// Takes recordsTotal (uint64) which limits the records in the frame.
//
// Returns *wire.VerifyLimits which holds the normalised limits.
func newFrameLimits(frameBytes uint64, stringBytes, sequenceLength uint32, recordsTotal uint64) *wire.VerifyLimits {
	return pwkframe.NetworkLimits(
		wire.WithMaxBytes(frameBytes),
		wire.WithMaxStringBytes(stringBytes),
		wire.WithMaxSliceLength(sequenceLength),
		wire.WithMaxRecordsTotal(recordsTotal),
	)
}

// encodeError wraps an encoding failure and marks limit failures with ErrFrameTooLarge.
//
// Takes what (string) which names the frame in the message.
// Takes err (error) which is the encoder's error.
//
// Returns error which wraps err, and ErrFrameTooLarge when a limit was exceeded.
func encodeError(what string, err error) error {
	if errors.Is(err, wire.ErrLimitExceeded) {
		return fmt.Errorf("telemetry_grpcpwk: encode %s: %w: %w", what, ErrFrameTooLarge, err)
	}
	return fmt.Errorf("telemetry_grpcpwk: encode %s: %w", what, err)
}
