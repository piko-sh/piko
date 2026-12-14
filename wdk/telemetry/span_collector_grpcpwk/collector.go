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

package span_collector_grpcpwk

import (
	"context"
	"fmt"
	"runtime/debug"
	"strings"
	"sync"
	"sync/atomic"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"
	"google.golang.org/grpc"

	"piko.sh/periwinkle/wire"

	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/piko/wdk/telemetry/telemetry_grpcpwk"
)

const (
	// markerAttributeSlots is the number of marker attributes (dropped count, truncated
	// count and status description) that may follow the copied span attributes.
	markerAttributeSlots = 3

	// defaultMaxAttrValueLen bounds a single (non-redacted) span attribute value so one
	// pathological attribute cannot bloat a frame; the value is truncated UTF-8 safe.
	defaultMaxAttrValueLen = 2048

	// maxAttributeValueDepth sets the depth at which nested lists and maps become text.
	maxAttributeValueDepth = 8

	// maxAttributeValueNodes limits the number of values retained per attribute, including
	// the root.
	maxAttributeValueNodes = 1024

	// defaultMaxAttributes caps how many attributes are copied from an arbitrary OTel span
	// so a pathological span cannot bloat a frame; once reached, copying stops and a marker
	// attribute records that attributes were dropped.
	defaultMaxAttributes = 256

	// redactedPlaceholder replaces a sensitive attribute value before it leaves the box.
	redactedPlaceholder = "[redacted]"

	// serviceNameKey is the OTEL resource attribute key carrying the service name.
	serviceNameKey attribute.Key = "service.name"

	// attrsDroppedKey marks a span whose attributes hit the maxAttributes cap; its value is
	// the number of attributes that were not copied.
	attrsDroppedKey = "otel.attributes_dropped"

	// attrTruncatedKey marks a span that carried at least one attribute value clipped to the
	// maxAttrValueLen cap; its value is the number of values truncated.
	attrTruncatedKey = "otel.attributes_truncated"
)

var (
	_ sdktrace.SpanProcessor = (*Collector)(nil)

	// sensitiveAttrKeys are span attribute keys whose value is replaced wholesale: they
	// routinely carry secrets or PII (query strings with tokens, raw SQL, full URLs).
	sensitiveAttrKeys = map[string]struct{}{
		"url.query":         {},
		"url.full":          {},
		"http.url":          {},
		"http.target":       {},
		"db.statement":      {},
		"db.statement.text": {},
	}

	// sensitiveAttrSubstrings redact any key containing one of these tokens (e.g.
	// "http.request.header.authorization"), catching secret-bearing attributes by name.
	sensitiveAttrSubstrings = []string{"authorization", "cookie", "password", "secret", "token", "api_key", "apikey"}
)

// AttributeRedactor decides whether to keep a span attribute and what to send.
//
// Takes key (string) which names the attribute.
// Takes value (attribute.Value) which holds its original typed value.
//
// Returns attribute.Value which replaces the original value before size limits apply.
// Returns bool which reports whether to keep the attribute.
type AttributeRedactor func(key string, value attribute.Value) (attribute.Value, bool)

// Collector forwards completed OpenTelemetry spans to a telemetry client.
type Collector struct {
	// client queues completed spans for delivery.
	client *telemetry_grpcpwk.Client

	// redact decides how each span attribute is emitted to the remote sink.
	redact AttributeRedactor

	// filter decides whether a finished span is forwarded at all; nil forwards every span.
	filter SpanFilter

	// panics counts spans lost to a recovered panic, so a single bad span is tellable from a
	// filter that panics on every one.
	panics atomic.Int64

	// filtered counts the spans the filter dropped. Shedding that nothing counts is
	// indistinguishable from a broken pipe: the operator who narrowed the filter to cut
	// volume has no way to tell a working filter from a collector that stopped exporting.
	filtered atomic.Int64

	// maxAttributes caps how many attributes are copied from a single span.
	maxAttributes int

	// maxAttrValueLen bounds a single attribute value (UTF-8 safe) before it leaves the box.
	maxAttrValueLen int

	// panicReportOnce keeps the panic report to one line: OnEnd runs per span, so a
	// deterministic panic would otherwise flood the log at the span rate.
	panicReportOnce sync.Once

	// ownsClient reports whether Shutdown should close client rather than no-op.
	ownsClient bool
}

// Option configures a Collector.
type Option func(*Collector)

// OnStart is a no-op; spans are forwarded once, on completion, in OnEnd.
//
// Takes span (sdktrace.ReadWriteSpan) which is the span just started, and is ignored.
func (*Collector) OnStart(context.Context, sdktrace.ReadWriteSpan) {}

// OnEnd queues a copy of a completed span if the filter accepts it.
//
// Delivery is non-blocking and can drop spans under load. The collector counts recovered
// panics and logs the first one.
//
// Takes s (sdktrace.ReadOnlySpan) which supplies the span and is never retained.
func (c *Collector) OnEnd(s sdktrace.ReadOnlySpan) {
	if c == nil || c.client == nil || s == nil {
		return
	}

	defer func() {
		recovered := recover()
		if recovered == nil {
			return
		}

		c.panics.Add(1)
		spanFilterPanicCount.Add(context.Background(), 1)
		c.panicReportOnce.Do(func() {
			ctx, l := logger_domain.From(context.Background(), log)
			l.Warn(ctx, "span_collector_grpcpwk recovered from panic in OnEnd; "+
				"read Panics for the running total",
				logger_domain.String("panic", fmt.Sprint(recovered)),
				logger_domain.String("stack", string(debug.Stack())))
		})
	}()

	if c.filter != nil && !c.filter(s) {
		c.filtered.Add(1)
		spansFilteredCount.Add(context.Background(), 1)
		return
	}

	span := telemetry_grpcpwk.Span{
		TraceID:              s.SpanContext().TraceID().String(),
		SpanID:               s.SpanContext().SpanID().String(),
		Service:              serviceName(s),
		Operation:            s.Name(),
		Kind:                 spanKind(s.SpanKind()),
		Status:               spanOutcome(s.Status().Code),
		StartMilliseconds:    s.StartTime().UnixMilli(),
		DurationMicroseconds: s.EndTime().Sub(s.StartTime()).Microseconds(),
		ParentID:             "",
		Attributes:           nil,
	}
	if parent := s.Parent(); parent.HasSpanID() {
		span.ParentID = parent.SpanID().String()
	}
	span.Attributes = c.collectAttributes(s)

	c.client.AddSpan(context.Background(), span)
}

// Filtered reports how many finished spans the configured filter has dropped since the
// collector was created. It is zero when no filter is installed.
//
// Returns int64 which is the cumulative count of spans dropped by the filter.
func (c *Collector) Filtered() int64 {
	if c == nil {
		return 0
	}
	return c.filtered.Load()
}

// Recovered reports how many spans the collector has lost to a recovered panic.
//
// Returns int64 which is the cumulative count of recovered panics.
func (c *Collector) Recovered() int64 {
	if c == nil {
		return 0
	}
	return c.panics.Load()
}

// Shutdown closes an owned telemetry client and leaves a shared client open.
//
// Returns error which wraps any failure to close an owned client.
func (c *Collector) Shutdown(ctx context.Context) error {
	if c != nil && c.ownsClient && c.client != nil {
		if err := c.client.Close(ctx); err != nil {
			return fmt.Errorf("span_collector_grpcpwk: shutdown: %w", err)
		}
	}
	return nil
}

// ForceFlush queues the current partial batch on the telemetry client.
//
// Returns error which wraps any failure from the underlying client flush.
func (c *Collector) ForceFlush(ctx context.Context) error {
	if c == nil || c.client == nil {
		return nil
	}
	if err := c.client.Flush(ctx); err != nil {
		return fmt.Errorf("span_collector_grpcpwk: force flush: %w", err)
	}
	return nil
}

// collectAttributes applies redaction and size limits to span attributes.
//
// Only retained attributes count towards the limit. The collector appends counts of
// excess and shortened attributes and the optional status description outside that limit.
//
// Takes s (sdktrace.ReadOnlySpan) which supplies the attributes and status.
//
// Returns []telemetry_grpcpwk.Field which holds the typed attributes and any extra
// fields.
func (c *Collector) collectAttributes(s sdktrace.ReadOnlySpan) []telemetry_grpcpwk.Field {
	redact := c.redact
	if redact == nil {
		redact = defaultRedactAttribute
	}
	maxAttributes := c.maxAttributes
	if maxAttributes <= 0 {
		maxAttributes = defaultMaxAttributes
	}
	maxValueLen := c.maxAttrValueLen
	if maxValueLen <= 0 {
		maxValueLen = defaultMaxAttrValueLen
	}
	limits := telemetry_grpcpwk.FieldLimits{
		MaxStringBytes: maxValueLen,
		MaxDepth:       maxAttributeValueDepth,
		MaxNodes:       maxAttributeValueNodes,
	}

	attrs := s.Attributes()

	out := make([]telemetry_grpcpwk.Field, 0, min(len(attrs), maxAttributes)+markerAttributeSlots)
	var dropped, truncated int
	for _, a := range attrs {
		if len(out) >= maxAttributes {
			dropped++
			continue
		}
		key := string(a.Key)
		value, keep := redact(key, a.Value)
		if !keep {
			continue
		}
		converted, clipped := telemetry_grpcpwk.FieldValue(attributeAny(value, 1), limits)
		if clipped {
			truncated++
		}
		out = append(out, telemetry_grpcpwk.Field{Key: key, Value: &converted})
	}
	if dropped > 0 {
		out = append(out, telemetry_grpcpwk.Field{Key: attrsDroppedKey, Value: new(wire.IntValue(int64(dropped)))})
	}
	if truncated > 0 {
		out = append(out, telemetry_grpcpwk.Field{Key: attrTruncatedKey, Value: new(wire.IntValue(int64(truncated)))})
	}
	if msg := s.Status().Description; msg != "" {
		value, _ := telemetry_grpcpwk.TruncateUTF8(msg, maxValueLen)
		out = append(out, telemetry_grpcpwk.StringField("otel.status_description", value))
	}
	return out
}

// WithAttributeRedactor replaces the default filter for sensitive attribute keys.
//
// Returning the original value and true disables redaction. Size limits still apply.
//
// Takes fn (AttributeRedactor) which filters or replaces attributes before conversion.
//
// Returns Option which leaves the current redactor unchanged if fn is nil.
func WithAttributeRedactor(fn AttributeRedactor) Option {
	return func(c *Collector) {
		if fn != nil {
			c.redact = fn
		}
	}
}

// WithMaxAttributes limits how many span attributes survive redaction and collection.
//
// Takes n (int) which sets the limit when positive. The default is 256.
//
// Returns Option which excludes count markers and the status description from the limit.
func WithMaxAttributes(n int) Option {
	return func(c *Collector) {
		if n > 0 {
			c.maxAttributes = n
		}
	}
}

// WithMaxAttributeValueLen limits each string, map key and byte slice in a span
// attribute.
//
// The same limit applies to the status description. Text is shortened at a rune boundary.
//
// Takes n (int) which sets the byte limit when positive. The default is 2048.
//
// Returns Option which applies the limit after redaction.
func WithMaxAttributeValueLen(n int) Option {
	return func(c *Collector) {
		if n > 0 {
			c.maxAttrValueLen = n
		}
	}
}

// New creates a span processor that leaves the shared client open on Shutdown.
//
// Takes client (*telemetry_grpcpwk.Client) which the caller owns and closes.
// Takes opts (...Option) which configure redaction, attribute limits and filtering.
//
// Returns *Collector which forwards completed spans through client.
func New(client *telemetry_grpcpwk.Client, opts ...Option) *Collector {
	c := &Collector{
		client:          client,
		redact:          defaultRedactAttribute,
		maxAttributes:   defaultMaxAttributes,
		maxAttrValueLen: defaultMaxAttrValueLen,
		filter:          nil,
		panics:          atomic.Int64{},
		filtered:        atomic.Int64{},
		panicReportOnce: sync.Once{},
		ownsClient:      false,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(c)
		}
	}
	return c
}

// Dial creates a span collector with its own telemetry client.
//
// The sender stays stopped, so queued spans cannot reach the server.
// For delivery, pass a started client to New.
//
// Takes target (string) which identifies the telemetry endpoint.
// Takes config (telemetry_grpcpwk.Config) which configures the new client.
// Takes opts ([]Option) which configure the collector.
// Takes dialOpts (...grpc.DialOption) which configure the gRPC connection.
//
// Returns *Collector which closes the owned client on Shutdown.
// Returns error which wraps any failure to create the client.
func Dial(
	target string,
	config telemetry_grpcpwk.Config,
	opts []Option,
	dialOpts ...grpc.DialOption,
) (*Collector, error) {
	client, err := telemetry_grpcpwk.Dial(target, config, dialOpts...)
	if err != nil {
		return nil, fmt.Errorf("span_collector_grpcpwk: dial %q: %w", target, err)
	}

	collector := New(client, opts...)
	collector.ownsClient = true

	return collector, nil
}

// defaultRedactAttribute masks values whose keys match a sensitive name or substring.
//
// Takes key (string) which is matched without regard to case.
// Takes value (attribute.Value) which holds the original attribute value.
//
// Returns attribute.Value which contains "[redacted]" for a matching key or the original
// value otherwise.
// Returns bool which is always true.
func defaultRedactAttribute(key string, value attribute.Value) (attribute.Value, bool) {
	lower := strings.ToLower(key)
	if _, ok := sensitiveAttrKeys[lower]; ok {
		return attribute.StringValue(redactedPlaceholder), true
	}
	for _, needle := range sensitiveAttrSubstrings {
		if strings.Contains(lower, needle) {
			return attribute.StringValue(redactedPlaceholder), true
		}
	}
	return value, true
}

// attributeAny converts an OpenTelemetry value to a Go value for FieldValue.
//
// Lists and maps at maxAttributeValueDepth or deeper become text.
//
// Takes value (attribute.Value) which supplies the attribute to convert.
// Takes depth (int) which starts at 1 for the outermost value.
//
// Returns any which holds a []any for a list, a map[string]any for a map or the
// corresponding scalar value.
func attributeAny(value attribute.Value, depth int) any {
	switch value.Type() {
	case attribute.SLICE:
		if depth >= maxAttributeValueDepth {
			return value.String()
		}
		items := value.AsSlice()
		converted := make([]any, len(items))
		for index, item := range items {
			converted[index] = attributeAny(item, depth+1)
		}
		return converted
	case attribute.MAP:
		if depth >= maxAttributeValueDepth {
			return value.String()
		}
		entries := value.AsMap()
		converted := make(map[string]any, len(entries))
		for _, entry := range entries {
			converted[string(entry.Key)] = attributeAny(entry.Value, depth+1)
		}
		return converted
	default:
		return value.AsInterface()
	}
}

// serviceName extracts service.name from the span's OTEL resource ("" when absent).
//
// Takes s (sdktrace.ReadOnlySpan) which is the span whose resource is inspected.
//
// Returns string which is the service.name attribute value, or "" when absent.
func serviceName(s sdktrace.ReadOnlySpan) string {
	res := s.Resource()
	if res == nil {
		return ""
	}
	if value, ok := res.Set().Value(serviceNameKey); ok {
		return value.AsString()
	}
	return ""
}

// spanOutcome maps an OTEL status code to the wire outcome.
//
// Takes code (codes.Code) which is the OTEL status code to map.
//
// Returns telemetry_grpcpwk.Outcome which is the matching outcome, or OutcomeUnset for an
// unknown code.
func spanOutcome(code codes.Code) telemetry_grpcpwk.Outcome {
	switch code {
	case codes.Ok:
		return telemetry_grpcpwk.OutcomeOk
	case codes.Error:
		return telemetry_grpcpwk.OutcomeError
	default:
		return telemetry_grpcpwk.OutcomeUnset
	}
}

// spanKind maps an OTEL span kind to the wire span kind.
//
// Takes kind (trace.SpanKind) which is the OTEL span kind to map.
//
// Returns telemetry_grpcpwk.SpanKind which is the matching kind, or SpanKindUnspecified
// for an unknown kind.
func spanKind(kind trace.SpanKind) telemetry_grpcpwk.SpanKind {
	switch kind {
	case trace.SpanKindInternal:
		return telemetry_grpcpwk.SpanKindInternal
	case trace.SpanKindServer:
		return telemetry_grpcpwk.SpanKindServer
	case trace.SpanKindClient:
		return telemetry_grpcpwk.SpanKindClient
	case trace.SpanKindProducer:
		return telemetry_grpcpwk.SpanKindProducer
	case trace.SpanKindConsumer:
		return telemetry_grpcpwk.SpanKindConsumer
	default:
		return telemetry_grpcpwk.SpanKindUnspecified
	}
}
