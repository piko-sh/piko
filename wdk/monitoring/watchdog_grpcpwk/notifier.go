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

package watchdog_grpcpwk

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"time"

	"google.golang.org/grpc"

	"piko.sh/piko/internal/monitoring/monitoring_domain"
	"piko.sh/piko/wdk/telemetry/telemetry_grpcpwk"
	"piko.sh/safeconv"
)

const (
	// maxInlineProfile bounds an inline pprof blob, leaving headroom under the frame size
	// cap. Larger profiles are reported meta-only (the bytes are dropped and noted) rather
	// than producing an unsendable oversized frame.
	maxInlineProfile = 12 << 20

	// maxMessageLen bounds the caller-influenced event message so a pathological breach
	// event cannot bloat a telemetry frame. Generously high.
	maxMessageLen = 4096

	// maxFieldValueLen bounds each event field value so a pathological breach event cannot
	// bloat a telemetry frame. Generously high.
	maxFieldValueLen = 1024

	// maxFields bounds the event field count so a pathological breach event cannot bloat a
	// telemetry frame. Generously high.
	maxFields = 128
)

var (
	// ErrEmptyProfileType is returned by Upload when called without a profile type.
	ErrEmptyProfileType = errors.New("watchdog_grpcpwk: empty profile type")

	_ monitoring_domain.WatchdogNotifier = (*Notifier)(nil)

	_ monitoring_domain.WatchdogProfileUploader = (*Notifier)(nil)
)

// Notifier streams watchdog events and profiles to a telemetry sink.
type Notifier struct {
	// client queues watchdog events and profiles for delivery.
	client *telemetry_grpcpwk.Client

	// ownsClient reports whether Close should drain and close client rather than flush.
	ownsClient bool
}

// Start enables streaming once, even when several notifiers share a client and start
// concurrently.
//
// A nil notifier or client has no effect.
func (n *Notifier) Start(ctx context.Context) {
	if n == nil || n.client == nil {
		return
	}
	n.client.Start(ctx)
}

// Notify queues a watchdog event without waiting for delivery.
//
// Takes event (monitoring_domain.WatchdogEvent) which describes the threshold breach.
//
// Returns error which is always nil, including when no client is configured.
func (n *Notifier) Notify(ctx context.Context, event monitoring_domain.WatchdogEvent) error {
	if n == nil || n.client == nil {
		return nil
	}
	message, _ := telemetry_grpcpwk.TruncateUTF8(event.Message, maxMessageLen)
	ev := telemetry_grpcpwk.WatchdogEvent{
		EventType:             string(event.EventType),
		Priority:              safeconv.IntToInt32(int(event.Priority)),
		Message:               message,
		TimestampMilliseconds: time.Now().UnixMilli(),
		Fields:                nil,
	}
	ev.Fields = cappedEventFields(event.Fields)
	n.client.AddWatchdog(ctx, ev)
	return nil
}

// Upload queues a diagnostic profile without waiting for delivery.
//
// A profile larger than 12 MiB is reported without its data. Smaller profiles can also
// lose their data if the batch exceeds its inline profile budget.
//
// Takes profileType (string) which names the pprof profile.
// Takes data ([]byte) which contains gzip-compressed pprof data copied for inline use.
// Takes metadata (map[string]string) which supplies the reason and profile fields.
//
// Returns error which wraps ErrEmptyProfileType for an empty profile type, even when the
// client is nil.
func (n *Notifier) Upload(ctx context.Context, profileType string, data []byte, metadata map[string]string) error {
	if profileType == "" {
		return fmt.Errorf("watchdog_grpcpwk: upload: %w", ErrEmptyProfileType)
	}
	if n == nil || n.client == nil {
		return nil
	}
	pm := telemetry_grpcpwk.ProfileMetadata{
		ProfileType:           profileType,
		TimestampMilliseconds: time.Now().UnixMilli(),
		SizeBytes:             int64(len(data)),
		ContentEncoding:       "gzip",
		Reason:                metadata["reason"],
		BlobReference:         "",
		Fields:                nil,
		Blob:                  nil,
	}
	pm.Fields = cappedFields(metadata)
	switch {
	case len(data) == 0:

	case len(data) <= maxInlineProfile:
		pm.Blob = bytes.Clone(data)
	default:
		pm.Fields = append(pm.Fields, telemetry_grpcpwk.KeyValue{Key: "blob_omitted", Value: "oversize"})
	}
	n.client.AddProfile(ctx, pm)
	return nil
}

// Flush queues the current partial batch (no-op when the client is nil).
//
// Returns error which is non-nil when the client flush fails.
func (n *Notifier) Flush(ctx context.Context) error {
	if n == nil || n.client == nil {
		return nil
	}
	if err := n.client.Flush(ctx); err != nil {
		return fmt.Errorf("watchdog_grpcpwk: flush: %w", err)
	}
	return nil
}

// Close drains and closes an owned client or flushes a shared client.
//
// Returns error when closing or flushing fails, or nil if no client is configured.
func (n *Notifier) Close(ctx context.Context) error {
	if n == nil || n.client == nil {
		return nil
	}
	if n.ownsClient {
		if err := n.client.Close(ctx); err != nil {
			return fmt.Errorf("watchdog_grpcpwk: close: %w", err)
		}
		return nil
	}
	if err := n.client.Flush(ctx); err != nil {
		return fmt.Errorf("watchdog_grpcpwk: flush on close: %w", err)
	}
	return nil
}

// New creates a notifier that flushes the shared client on Close.
//
// Takes client (*telemetry_grpcpwk.Client) which the caller owns and closes.
//
// Returns *Notifier which streams events and profiles through client.
func New(client *telemetry_grpcpwk.Client) *Notifier {
	return &Notifier{client: client, ownsClient: false}
}

// Dial creates a notifier with its own telemetry connection.
//
// Takes target (string) which identifies the telemetry endpoint.
// Takes config (telemetry_grpcpwk.Config) which configures the telemetry client.
// Takes dialOpts (...grpc.DialOption) which configure the gRPC connection.
//
// Returns *Notifier which drains and closes its own client on Close.
// Returns error which wraps the client creation failure.
func Dial(target string, config telemetry_grpcpwk.Config, dialOpts ...grpc.DialOption) (*Notifier, error) {
	client, err := telemetry_grpcpwk.Dial(target, config, dialOpts...)
	if err != nil {
		return nil, fmt.Errorf("watchdog_grpcpwk: dial %q: %w", target, err)
	}
	return &Notifier{client: client, ownsClient: true}, nil
}

// cappedEventFields copies up to maxFields entries as string fields in unspecified map
// order.
//
// Takes fields (map[string]string) which supplies the watchdog fields.
//
// Returns []telemetry_grpcpwk.Field which holds values shortened at rune boundaries to
// maxFieldValueLen, or nil for an empty map.
func cappedEventFields(fields map[string]string) []telemetry_grpcpwk.Field {
	return cappedPairs(fields, telemetry_grpcpwk.StringField)
}

// cappedFields copies up to maxFields entries in unspecified map order.
//
// Takes fields (map[string]string) which supplies the watchdog fields.
//
// Returns []telemetry_grpcpwk.KeyValue which holds values shortened at rune boundaries to
// maxFieldValueLen, or nil for an empty map.
func cappedFields(fields map[string]string) []telemetry_grpcpwk.KeyValue {
	return cappedPairs(fields, func(key, value string) telemetry_grpcpwk.KeyValue {
		return telemetry_grpcpwk.KeyValue{Key: key, Value: value}
	})
}

// cappedPairs copies up to maxFields entries in unspecified map order, shortening each
// value at a rune boundary to maxFieldValueLen.
//
// Takes fields (map[string]string) which supplies the watchdog fields.
// Takes pair (func(key, value string) T) which builds one entry.
//
// Returns []T which holds the entries, or nil for an empty map.
func cappedPairs[T any](fields map[string]string, pair func(key, value string) T) []T {
	if len(fields) == 0 {
		return nil
	}
	out := make([]T, 0, min(len(fields), maxFields))
	for key, value := range fields {
		if len(out) >= maxFields {
			break
		}
		capped, _ := telemetry_grpcpwk.TruncateUTF8(value, maxFieldValueLen)
		out = append(out, pair(key, capped))
	}
	return out
}
