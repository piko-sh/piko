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
	"cmp"
	"context"
	"fmt"
	"hash/fnv"
	"log/slog"
	"math"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"google.golang.org/grpc"

	"piko.sh/periwinkle/wire"

	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/piko/wdk/clock"
	"piko.sh/piko/wdk/telemetry/telemetry_grpcpwk"
)

const (
	// maxFieldValueLen bounds a generic field value's length so a pathological attribute
	// cannot bloat a frame.
	maxFieldValueLen = 1024

	// maxStackLen bounds the dedicated ErrorEvent stack so an unbounded panic stack cannot
	// blow the frame budget.
	maxStackLen = 16384

	// maxErrorValueLen bounds the dedicated ErrorEvent error value so an unbounded error
	// string cannot blow the frame budget.
	maxErrorValueLen = 4096

	// fingerprintNormLen bounds the digit-normalised message prefix the fingerprint hashes.
	fingerprintNormLen = 80

	// initialStackFrameCap is the initial capacity hint for the parsed stack frame slice.
	initialStackFrameCap = 16

	// defaultLogRate bounds how many non-error records the handler forwards per second, so a
	// chatty Info/Warn source cannot dominate the shared lossy stream. Error+ records pass.
	defaultLogRate = 200

	// defaultLogBurst bounds the non-error burst allowance before the per-second rate gates
	// further records. Error+ records always pass.
	defaultLogBurst = 400

	// maxGroupDepth bounds nested slog.Group recursion so deeply nested attributes cannot
	// exhaust the call stack.
	maxGroupDepth = 32

	// maxLogFields limits how many named groups and leaf attributes a record can contribute.
	maxLogFields = 256

	// maxPanicReportDepth bounds concurrent or re-entrant panic reports per handler even
	// when a downstream logger discards context values.
	maxPanicReportDepth = 4

	// releaseAttrKey is the OTel semantic-convention attribute name carrying the build
	// version piko's environment detection stamps on every record.
	releaseAttrKey = "service.version"

	// environmentAttrKey is the OTel semantic-convention attribute name carrying the
	// deployment name piko's environment detection stamps on every record.
	environmentAttrKey = "deployment.environment.name"
)

var (
	_ slog.Handler = (*Handler)(nil)

	// fieldLimits bounds the typed value of each forwarded field.
	fieldLimits = telemetry_grpcpwk.FieldLimits{
		MaxStringBytes: maxFieldValueLen,
		MaxDepth:       maxGroupDepth,
		MaxNodes:       maxLogFields,
	}
)

// suppressReentryKey marks contexts used for internal diagnostics so warnings emitted by
// Handle do not re-enter the same handler on the current call chain.
type suppressReentryKey struct{}

// Handler forwards slog records and optional error events to a telemetry client.
type Handler struct {
	// client queues log lines and errors for delivery.
	client *telemetry_grpcpwk.Client

	// limiter is the shared token bucket gating non-error forwards; nil allows everything.
	limiter *rateLimiter

	// clock supplies the time the limiter refills against; replaceable for testing.
	clock clock.Clock

	// breadcrumbs is the shared ring of recent forwarded lines, attached as the trail
	// leading up to each emitted error.
	breadcrumbs *breadcrumbRing

	// panicDepth counts active panic reports across this handler and its derived handlers.
	panicDepth *atomic.Int32

	// group is the dotted attribute namespace applied by WithGroup, empty for the root.
	group string

	// release is the explicit application release stamped on every ErrorEvent. Empty means
	// "use whatever the record's own attrs report".
	release string

	// environment is the explicit deployment environment stamped on every ErrorEvent. Empty
	// means "use whatever the record's own attrs report".
	environment string

	// attrs are the preset attributes prepended to every forwarded record.
	attrs []slog.Attr

	// minLevel is the lowest level forwarded; records below it are dropped.
	minLevel slog.Level

	// owns reports whether this handler created the client and must close it.
	owns bool

	// emitErrors reports whether Error+ records are also forwarded as ErrorEvents.
	emitErrors bool

	// emitUserID reports whether a user identifier found on a record may be lifted onto the
	// ErrorEvent.
	emitUserID bool

	// emitClientIP reports whether a client IP found on a record may reach the wire.
	emitClientIP bool
}

// extractedFields holds the un-prefixed attribute values lifted for the ErrorEvent
// (resolved from a.Key so they survive WithGroup, which prefixes the field key).
type extractedFields struct {
	// culprit is the function name attributed as the error's origin.
	culprit string

	// stack is the raw newline-separated stack trace for the ErrorEvent.
	stack string

	// errSuffix is the error value appended to the message to form the ErrorEvent value.
	errSuffix string

	// release is the application release the record was produced by.
	release string

	// environment is the deployment environment the record was produced in.
	environment string

	// userID is the affected user, lifted only when the handler opts in.
	userID string
}

// rateLimiter is a shared token bucket bounding the non-error log forward rate. It is
// shared (by pointer) across WithAttrs/WithGroup-derived handlers so the limit is global.
type rateLimiter struct {
	// clock supplies the current time for token refills, swappable in tests.
	clock clock.Clock

	// last is the time tokens were last refilled.
	last time.Time

	// rate is the tokens replenished per second.
	rate float64

	// burst is the maximum tokens the bucket holds.
	burst float64

	// tokens is the current number of available tokens.
	tokens float64

	// dropped counts records the bucket has shed.
	dropped int64

	// warnedOnce reports whether the first shed has been announced.
	warnedOnce bool

	// mu serialises concurrent allow calls.
	mu sync.Mutex
}

// allow reports whether a token is available, refilling by elapsed time. A nil limiter
// allows everything.
//
// Returns allowed (bool) which is true when a token was consumed and the record may
// forward.
// Returns firstShed (bool) which is true only on the first shed, so the caller can
// announce that records are being dropped without repeating it for every one.
//
// Concurrency: safe for concurrent callers; serialised by l.mu.
func (l *rateLimiter) allow() (allowed, firstShed bool) {
	if l == nil {
		return true, false
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.clock.Now()
	if l.last.IsZero() {
		l.last = now
	}
	l.tokens += now.Sub(l.last).Seconds() * l.rate
	l.last = now
	l.tokens = min(l.tokens, l.burst)
	if l.tokens >= 1 {
		l.tokens--

		return true, false
	}
	l.dropped++

	firstShed = !l.warnedOnce
	l.warnedOnce = true

	return false, firstShed
}

// settings reports the configured rate and burst, zero for a nil limiter.
//
// Returns rate (float64) which is the sustained rate.
// Returns burst (float64) which is the bucket size.
//
// Concurrency: safe for concurrent callers; the paired read is serialised by l.mu.
func (l *rateLimiter) settings() (rate, burst float64) {
	if l == nil {
		return 0, 0
	}
	l.mu.Lock()
	defer l.mu.Unlock()

	return l.rate, l.burst
}

// droppedCount reports how many records the bucket has shed since the handler was built.
//
// Returns int64 which is the shed count, zero for a nil limiter (which sheds nothing).
//
// Concurrency: safe for concurrent callers; the read of dropped is serialised by l.mu.
func (l *rateLimiter) droppedCount() int64 {
	if l == nil {
		return 0
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.dropped
}

// Enabled reports whether records at the given level are forwarded. Records below the
// configured minimum level (default Info) are dropped before translation.
//
// Takes lvl (slog.Level) which is the record level to test against the minimum.
//
// Returns bool which is true when records at lvl are forwarded.
func (h *Handler) Enabled(_ context.Context, lvl slog.Level) bool {
	return lvl >= h.minLevel
}

// Handle queues a log line and optionally an error event without waiting for delivery.
//
// The rate limit applies only below Error level. A panic during processing is reported
// and recovered so logging can continue.
//
// Takes r (slog.Record) which supplies the message and attributes.
//
// Returns error which is always nil, even when the record is dropped.
//
//nolint:gocritic // hugeParam: slog.Handler requires a record by value.
func (h *Handler) Handle(ctx context.Context, r slog.Record) error {
	if h.client == nil {
		return nil
	}

	if ctx != nil && ctx.Value(suppressReentryKey{}) != nil {
		return nil
	}

	defer func() { h.recoverHandlePanic(ctx, recover()) }()

	if r.Level < slog.LevelError {
		allowed, firstShed := h.limiter.allow()
		if !allowed {
			if firstShed {
				h.warnRateLimited(ctx)
			}

			return nil
		}
	}
	level, levelName := telemetry_grpcpwk.LogLevelFromSlog(r.Level)
	line := telemetry_grpcpwk.LogLine{
		Level:                 level,
		LevelName:             levelName,
		Message:               r.Message,
		TimestampMilliseconds: r.Time.UnixMilli(),
		Logger:                "",
		TraceID:               "",
		SpanID:                "",
		Fields:                nil,
	}
	fields, extracted := h.collectFields(&r, &line)
	line.Fields = fields

	var crumbs []telemetry_grpcpwk.Breadcrumb
	if h.emitErrors && r.Level >= slog.LevelError {
		crumbs = toBreadcrumbs(h.breadcrumbs.recent(maxBreadcrumbs, line.TraceID))
	}
	h.breadcrumbs.add(breadcrumb{
		timestampMilliseconds: line.TimestampMilliseconds,
		level:                 line.Level,
		logger:                line.Logger,
		message:               line.Message,
		traceID:               line.TraceID,
	})

	h.client.AddLog(ctx, line)

	if h.emitErrors && r.Level >= slog.LevelError {
		h.client.AddError(ctx, h.toError(&r, line, fields, extracted, crumbs))
	}
	return nil
}

// WithAttrs returns a handler that prepends attrs to every record it forwards.
//
// Takes attrs ([]slog.Attr) which are the attributes to preset on the derived handler.
//
// Returns slog.Handler which is the derived handler carrying the combined attributes.
func (h *Handler) WithAttrs(attrs []slog.Attr) slog.Handler {
	next := *h
	next.attrs = slices.Concat(h.attrs, attrs)
	return &next
}

// WithGroup returns a handler that namespaces subsequent attributes under name.
//
// Takes name (string) which is the group prefix; an empty name returns the receiver.
//
// Returns slog.Handler which is the derived handler carrying the extended namespace.
func (h *Handler) WithGroup(name string) slog.Handler {
	if name == "" {
		return h
	}
	next := *h
	if h.group != "" {
		next.group = h.group + "." + name
	} else {
		next.group = name
	}
	return &next
}

// Close releases the underlying telemetry client when the handler owns it (built via
// Dial); a no-op for the shared-client case (New), where the caller owns the lifecycle.
//
// Returns error which is the client's close error, or nil when nothing is owned.
func (h *Handler) Close(ctx context.Context) error {
	if h != nil && h.owns && h.client != nil {
		return h.client.Close(ctx)
	}
	return nil
}

// WithErrorEvents controls whether Error+ records are also forwarded as ErrorEvents (on
// by default). Disable it when a separate error reporter owns that path.
//
// Takes on (bool) which enables forwarding Error+ records as ErrorEvents.
//
// Returns *Handler which is a copy carrying the updated error-event setting.
func (h *Handler) WithErrorEvents(on bool) *Handler {
	next := *h
	next.emitErrors = on
	return &next
}

// WithRelease returns a copy of the handler that stamps release on every ErrorEvent,
// overriding whatever the records themselves report.
//
// Takes release (string) which is the application release.
//
// Returns *Handler which is a copy carrying the explicit release.
func (h *Handler) WithRelease(release string) *Handler {
	next := *h
	next.release = release
	return &next
}

// WithEnvironment returns a copy of the handler that stamps environment on every
// ErrorEvent, overriding whatever the records themselves report.
//
// Takes environment (string) which is the deployment environment.
//
// Returns *Handler which is a copy carrying the explicit environment.
func (h *Handler) WithEnvironment(environment string) *Handler {
	next := *h
	next.environment = environment
	return &next
}

// WithUserID controls whether a user identifier present on a record may be lifted onto
// the ErrorEvent (off by default).
//
// Takes on (bool) which enables lifting the user identifier.
//
// Returns *Handler which is a copy carrying the updated setting.
func (h *Handler) WithUserID(on bool) *Handler {
	next := *h
	next.emitUserID = on
	return &next
}

// WithClientIP controls whether a client IP address present on a record may reach the
// wire (off by default).
//
// Takes on (bool) which enables forwarding the client IP.
//
// Returns *Handler which is a copy carrying the updated setting.
func (h *Handler) WithClientIP(on bool) *Handler {
	next := *h
	next.emitClientIP = on
	return &next
}

// WithRateLimit returns a copy of the handler with the non-error forward rate
// reconfigured.
//
// Takes perSecond (float64) which is the sustained forward rate; <= 0 disables limiting.
// Takes burst (float64) which is the bucket size; clamped up to perSecond when smaller.
//
// Returns *Handler which is a copy carrying the new limit.
func (h *Handler) WithRateLimit(perSecond, burst float64) *Handler {
	next := *h

	if math.IsNaN(perSecond) || math.IsNaN(burst) ||
		math.IsInf(perSecond, 0) || math.IsInf(burst, 0) || perSecond <= 0 {
		next.limiter = nil
		return &next
	}

	burst = max(burst, perSecond)
	next.limiter = newRateLimiter(perSecond, burst, next.clockOrReal())
	return &next
}

// WithClock sets the clock the rate limiter refills against.
//
// Takes clk (clock.Clock) which supplies the current time.
//
// Returns *Handler which is a copy using the given clock.
func (h *Handler) WithClock(clk clock.Clock) *Handler {
	next := *h
	if clk == nil {
		return &next
	}
	next.clock = clk
	if next.limiter != nil {
		next.limiter = newRateLimiter(next.limiter.rate, next.limiter.burst, clk)
	}
	return &next
}

// Dropped reports how many non-error records this handler's limiter has shed.
//
// Returns int64 which is the shed count.
func (h *Handler) Dropped() int64 {
	if h == nil {
		return 0
	}
	return h.limiter.droppedCount()
}

// WithLevel returns a copy of the handler that forwards records at or above lvl.
//
// Takes lvl (slog.Level) which is the new minimum level to forward.
//
// Returns *Handler which is a copy carrying the updated minimum level.
func (h *Handler) WithLevel(lvl slog.Level) *Handler {
	next := *h
	next.minLevel = lvl
	return &next
}

// recoverHandlePanic logs a recovered panic unless too many reports are already in
// progress.
//
// The diagnostic context prevents the report from re-entering the handler.
//
// Takes recovered (any) which holds the recovered value, or nil when no panic occurred.
func (h *Handler) recoverHandlePanic(ctx context.Context, recovered any) {
	if recovered == nil {
		return
	}
	if h.panicDepth != nil {
		if h.panicDepth.Add(1) > maxPanicReportDepth {
			h.panicDepth.Add(-1)
			return
		}
		defer h.panicDepth.Add(-1)
	}
	if ctx == nil {
		ctx = context.Background()
	}
	reportCtx := context.WithValue(ctx, suppressReentryKey{}, struct{}{})
	_, l := logger_domain.From(reportCtx, log)
	l.Warn(reportCtx, "log_collector_grpcpwk recovered from panic in Handle",
		logger_domain.String("panic", fmt.Sprint(recovered)),
		logger_domain.String("stack", string(debug.Stack())),
	)
}

// liftAttr extracts log and error fields from a resolved attribute.
//
// Takes a (slog.Attr) which supplies a single non-group attribute.
// Takes line (*telemetry_grpcpwk.LogLine) which receives trace, span and logger fields.
// Takes extracted (*extractedFields) which collects error details.
//
// Returns text (string) which replaces the typed value in ordinary context when
// non-empty, as for a stack trace joined into lines.
// Returns withheld (bool) which excludes the attribute from ordinary context when the key
// identifies a dedicated log field or a disabled personal field.
func (h *Handler) liftAttr(
	a slog.Attr,
	line *telemetry_grpcpwk.LogLine,
	extracted *extractedFields,
) (text string, withheld bool) {
	switch a.Key {
	case "trace_id", "traceID", "traceId":
		line.TraceID = a.Value.String()
		return "", true
	case "span_id", "spanID", "spanId":
		line.SpanID = a.Value.String()
		return "", true
	case "logger", "component", "scope":
		if line.Logger == "" {
			line.Logger = a.Value.String()
		}
		return "", true
	case "functionName", "function", "func":
		setIfUnset(&extracted.culprit, a.Value.String())
	case "error", "err":
		setIfUnset(&extracted.errSuffix, a.Value.String())
	case "stack_trace", "stack", "stackTrace", "panic_info":
		text = resolveStack(a.Value, a.Value.String())
		setIfUnset(&extracted.stack, text)
		return text, false
	case releaseAttrKey, "release":
		setIfUnset(&extracted.release, a.Value.String())
	case environmentAttrKey, "environment", "env":
		setIfUnset(&extracted.environment, a.Value.String())
	case "user_id", "userID", "userId", "user.id":
		if !h.emitUserID {
			return "", true
		}
		setIfUnset(&extracted.userID, a.Value.String())
	case "client_ip", "clientIP", "clientIp", "ip", "remote_addr":
		if !h.emitClientIP {
			return "", true
		}
	}
	return "", false
}

// warnRateLimited announces, once, that the limiter has begun shedding records.
func (h *Handler) warnRateLimited(ctx context.Context) {
	if ctx == nil {
		ctx = context.Background()
	}
	if ctx.Value(suppressReentryKey{}) != nil {
		return
	}

	rate, burst := h.limiter.settings()

	reportCtx := context.WithValue(ctx, suppressReentryKey{}, struct{}{})
	_, l := logger_domain.From(reportCtx, log)
	l.Warn(reportCtx, "log_collector_grpcpwk is shedding non-error records; the rate limit is saturated",
		logger_domain.Float64("records_per_second", rate),
		logger_domain.Float64("burst", burst),
	)
}

// toError builds an error event from a log record.
//
// The handler's release and environment take precedence over record attributes.
//
// Takes r (*slog.Record) which supplies the level and timestamp.
// Takes line (telemetry_grpcpwk.LogLine) which supplies the message and logger.
// Takes fields ([]telemetry_grpcpwk.Field) which the event shares as its context.
// Takes extracted (extractedFields) which supplies error and deployment details.
// Takes breadcrumbs ([]telemetry_grpcpwk.Breadcrumb) which holds the recent log lines.
//
// Returns telemetry_grpcpwk.ErrorEvent which describes the logged error.
func (h *Handler) toError(
	r *slog.Record,
	line telemetry_grpcpwk.LogLine,
	fields []telemetry_grpcpwk.Field,
	extracted extractedFields,
	breadcrumbs []telemetry_grpcpwk.Breadcrumb,
) telemetry_grpcpwk.ErrorEvent {
	value := line.Message
	if extracted.errSuffix != "" {
		value = line.Message + ": " + extracted.errSuffix
	}
	value, _ = telemetry_grpcpwk.TruncateUTF8(value, maxErrorValueLen)
	culprit, _ := telemetry_grpcpwk.TruncateUTF8(extracted.culprit, maxFieldValueLen)
	errorType := cmp.Or(line.Logger, "error")

	release := cmp.Or(h.release, extracted.release)
	environment := cmp.Or(h.environment, extracted.environment)
	return telemetry_grpcpwk.ErrorEvent{
		Fingerprint:           fingerprint(line.Logger, extracted.culprit, line.Message),
		Type:                  errorType,
		Value:                 value,
		Culprit:               culprit,
		Level:                 line.Level,
		LevelName:             line.LevelName,
		Stack:                 stackLines(extracted.stack),
		Breadcrumbs:           breadcrumbs,
		Context:               fields,
		Release:               capField(release),
		Environment:           capField(environment),
		UserID:                capField(extracted.userID),
		TimestampMilliseconds: r.Time.UnixMilli(),
		Handled:               true,
	}
}

// collectFields processes preset attributes before the record's own attributes, stopping
// once maxLogFields attributes have been processed.
//
// Takes r (*slog.Record) which supplies the record attributes.
// Takes line (*telemetry_grpcpwk.LogLine) which receives trace, span and logger fields.
//
// Returns []telemetry_grpcpwk.Field which contains ordinary context fields.
// Returns extractedFields which holds details for the error event.
func (h *Handler) collectFields(r *slog.Record, line *telemetry_grpcpwk.LogLine) ([]telemetry_grpcpwk.Field, extractedFields) {
	fields := make([]telemetry_grpcpwk.Field, 0, min(len(h.attrs)+r.NumAttrs(), maxLogFields))
	var extracted extractedFields
	visited := 0
	for _, a := range h.attrs {
		if visited >= maxLogFields {
			break
		}
		h.addAttr(a, line, &fields, &extracted, 0, &visited)
	}
	r.Attrs(func(a slog.Attr) bool {
		if visited >= maxLogFields {
			return false
		}
		h.addAttr(a, line, &fields, &extracted, 0, &visited)
		return visited < maxLogFields
	})
	return fields, extracted
}

// addAttr resolves an attribute and separates log fields from ordinary context.
//
// WithGroup prefixes context keys only. A group attribute becomes one field whose value
// is a map of its members, and a group with an empty key adds its members as separate
// fields, as log/slog does. Group members are checked for dedicated fields under their
// dotted path, such as user.id.
//
// Takes a (slog.Attr) which supplies the attribute.
// Takes line (*telemetry_grpcpwk.LogLine) which receives dedicated log fields.
// Takes fields (*[]telemetry_grpcpwk.Field) which collects group-prefixed context.
// Takes extracted (*extractedFields) which collects error details.
// Takes depth (int) which tracks current group nesting depth.
// Takes visited (*int) which tracks total attributes processed for this record.
func (h *Handler) addAttr(a slog.Attr, line *telemetry_grpcpwk.LogLine, fields *[]telemetry_grpcpwk.Field, extracted *extractedFields, depth int, visited *int) {
	if *visited >= maxLogFields {
		return
	}
	a.Value = a.Value.Resolve()

	if a.Value.Kind() == slog.KindGroup {
		h.addGroupAttr(a, line, fields, extracted, depth, visited)
		return
	}
	*visited++

	text, withheld := h.liftAttr(a, line, extracted)
	if withheld {
		return
	}
	value := slogFieldValue(a.Value)
	if text != "" {
		value = wire.StringValue(capField(text))
	}
	*fields = append(*fields, telemetry_grpcpwk.Field{Key: h.fieldKey(a.Key), Value: &value})
}

// addGroupAttr adds a group attribute as one map field, or adds the members of a group
// with an empty key as separate fields.
//
// Takes a (slog.Attr) which supplies the resolved group.
// Takes line (*telemetry_grpcpwk.LogLine) which receives dedicated log fields.
// Takes fields (*[]telemetry_grpcpwk.Field) which collects group-prefixed context.
// Takes extracted (*extractedFields) which collects error details.
// Takes depth (int) which tracks current group nesting depth.
// Takes visited (*int) which tracks total attributes processed for this record.
func (h *Handler) addGroupAttr(a slog.Attr, line *telemetry_grpcpwk.LogLine, fields *[]telemetry_grpcpwk.Field, extracted *extractedFields, depth int, visited *int) {
	members := a.Value.Group()
	if depth >= maxGroupDepth || len(members) == 0 {
		return
	}
	if a.Key == "" {
		for _, member := range members {
			h.addAttr(member, line, fields, extracted, depth+1, visited)
		}
		return
	}
	*visited++
	if value, ok := h.groupFieldValue(members, a.Key, line, extracted, depth+1, visited); ok {
		*fields = append(*fields, telemetry_grpcpwk.Field{Key: h.fieldKey(a.Key), Value: &value})
	}
}

// groupFieldValue converts the members of a group into a map value.
//
// Each member is also checked under its dotted path, such as user.id, so a dedicated or
// personal field inside a group is lifted or withheld as if it were flattened.
//
// Takes members ([]slog.Attr) which are the group's attributes.
// Takes path (string) which is the dotted path of the group.
// Takes line (*telemetry_grpcpwk.LogLine) which receives dedicated log fields.
// Takes extracted (*extractedFields) which collects error details.
// Takes depth (int) which is the group's nesting depth.
// Takes visited (*int) which tracks total attributes processed for this record.
//
// Returns wire.Value which holds the members by key. Later members replace earlier ones
// with the same key.
// Returns bool which is false when no member remains.
func (h *Handler) groupFieldValue(members []slog.Attr, path string, line *telemetry_grpcpwk.LogLine, extracted *extractedFields, depth int, visited *int) (wire.Value, bool) {
	entries := make(map[string]wire.Value, min(len(members), max(maxLogFields-*visited, 0)))
	h.addGroupMembers(entries, members, path, line, extracted, depth, visited)
	if len(entries) == 0 {
		return wire.NullValue(), false
	}
	return wire.MapValue(entries), true
}

// addGroupMembers adds the members of a group to entries, up to maxGroupDepth levels and
// maxLogFields values for the record.
//
// A member group with an empty key adds its members to the same map, as log/slog does.
// Empty groups are left out.
//
// Takes entries (map[string]wire.Value) which receives the members by key.
// Takes members ([]slog.Attr) which are the group's attributes.
// Takes path (string) which is the dotted path of the group.
// Takes line (*telemetry_grpcpwk.LogLine) which receives dedicated log fields.
// Takes extracted (*extractedFields) which collects error details.
// Takes depth (int) which is the group's nesting depth.
// Takes visited (*int) which tracks total attributes processed for this record.
func (h *Handler) addGroupMembers(entries map[string]wire.Value, members []slog.Attr, path string, line *telemetry_grpcpwk.LogLine, extracted *extractedFields, depth int, visited *int) {
	for _, member := range members {
		if *visited >= maxLogFields {
			return
		}
		member.Value = member.Value.Resolve()
		if member.Value.Kind() != slog.KindGroup {
			*visited++
			if value, kept := h.groupLeafValue(member, path, line, extracted); kept {
				entries[capField(member.Key)] = value
			}
			continue
		}
		if depth+1 >= maxGroupDepth || len(member.Value.Group()) == 0 {
			continue
		}
		if member.Key == "" {
			h.addGroupMembers(entries, member.Value.Group(), path, line, extracted, depth+1, visited)
			continue
		}
		*visited++
		if value, ok := h.groupFieldValue(member.Value.Group(), path+"."+member.Key, line, extracted, depth+1, visited); ok {
			entries[capField(member.Key)] = value
		}
	}
}

// groupLeafValue lifts a non-group member under its dotted path and converts it into a
// typed value.
//
// Takes member (slog.Attr) which is the resolved, non-group member.
// Takes path (string) which is the dotted path of the enclosing group.
// Takes line (*telemetry_grpcpwk.LogLine) which receives dedicated log fields.
// Takes extracted (*extractedFields) which collects error details.
//
// Returns wire.Value which holds the member's value.
// Returns bool which is false when the member is withheld.
func (h *Handler) groupLeafValue(member slog.Attr, path string, line *telemetry_grpcpwk.LogLine, extracted *extractedFields) (wire.Value, bool) {
	text, withheld := h.liftAttr(slog.Attr{Key: path + "." + member.Key, Value: member.Value}, line, extracted)
	if withheld {
		return wire.NullValue(), false
	}
	if text != "" {
		return wire.StringValue(capField(text)), true
	}
	return slogFieldValue(member.Value), true
}

// fieldKey applies the handler's WithGroup namespace to a context key.
//
// Takes key (string) which is the attribute key.
//
// Returns string which is the key with the group prefix, if any.
func (h *Handler) fieldKey(key string) string {
	if h.group == "" {
		return key
	}
	return h.group + "." + key
}

// clockOrReal returns the handler's clock, defaulting to the wall clock.
//
// Returns clock.Clock which the limiter refills against.
func (h *Handler) clockOrReal() clock.Clock {
	if h.clock == nil {
		return clock.RealClock()
	}
	return h.clock
}

// New creates a handler that forwards records at Info level and above.
//
// Takes client (*telemetry_grpcpwk.Client) which the caller owns and closes.
//
// Returns *Handler which queues records without waiting and may drop them under load.
func New(client *telemetry_grpcpwk.Client) *Handler {
	realClock := clock.RealClock()
	return &Handler{
		client:       client,
		minLevel:     slog.LevelInfo,
		emitErrors:   true,
		limiter:      newRateLimiter(defaultLogRate, defaultLogBurst, realClock),
		clock:        realClock,
		breadcrumbs:  newBreadcrumbRing(breadcrumbRingCap),
		panicDepth:   &atomic.Int32{},
		group:        "",
		release:      "",
		environment:  "",
		attrs:        nil,
		owns:         false,
		emitUserID:   false,
		emitClientIP: false,
	}
}

// Dial creates a log handler with its own telemetry client.
//
// The sender stays stopped, so queued records cannot reach the server.
// For delivery, pass a started client to New.
//
// Takes target (string) which identifies the telemetry endpoint.
// Takes config (telemetry_grpcpwk.Config) which configures the new client.
// Takes dialOpts (...grpc.DialOption) which configure the gRPC connection.
//
// Returns *Handler which owns the client and must be closed.
// Returns error which wraps any failure to create the client.
func Dial(target string, config telemetry_grpcpwk.Config, dialOpts ...grpc.DialOption) (*Handler, error) {
	client, err := telemetry_grpcpwk.Dial(target, config, dialOpts...)
	if err != nil {
		return nil, fmt.Errorf("log_collector_grpcpwk: dial %q: %w", target, err)
	}
	realClock := clock.RealClock()
	return &Handler{
		client:       client,
		minLevel:     slog.LevelInfo,
		owns:         true,
		emitErrors:   true,
		limiter:      newRateLimiter(defaultLogRate, defaultLogBurst, realClock),
		clock:        realClock,
		breadcrumbs:  newBreadcrumbRing(breadcrumbRingCap),
		panicDepth:   &atomic.Int32{},
		group:        "",
		release:      "",
		environment:  "",
		attrs:        nil,
		emitUserID:   false,
		emitClientIP: false,
	}, nil
}

// newRateLimiter builds a token bucket starting full at burst, refilled at rate.
//
// Takes rate (float64) which is the tokens replenished per second.
// Takes burst (float64) which is the maximum tokens the bucket holds.
// Takes clk (clock.Clock) which supplies the current time for refills.
//
// Returns *rateLimiter which is the initialised limiter.
func newRateLimiter(rate, burst float64, clk clock.Clock) *rateLimiter {
	return &rateLimiter{
		clock: clk, last: time.Time{}, rate: rate, burst: burst, tokens: burst, dropped: 0,
		warnedOnce: false,
		mu:         sync.Mutex{},
	}
}

// slogFieldValue converts a resolved, non-group slog value into a typed field value.
//
// Integers, floats, bools, strings and times keep their type, and durations become
// integer nanoseconds. Other values go through telemetry_grpcpwk.FieldValue.
//
// Takes value (slog.Value) which is the resolved value.
//
// Returns wire.Value which holds the typed value within fieldLimits.
func slogFieldValue(value slog.Value) wire.Value {
	switch value.Kind() {
	case slog.KindInt64:
		return wire.IntValue(value.Int64())
	case slog.KindFloat64:
		return wire.FloatValue(value.Float64())
	case slog.KindBool:
		return wire.BoolValue(value.Bool())
	case slog.KindDuration:
		return wire.IntValue(int64(value.Duration()))
	case slog.KindString:
		return wire.StringValue(capField(value.String()))
	default:
		converted, _ := telemetry_grpcpwk.FieldValue(value.Any(), fieldLimits)
		return converted
	}
}

// capField limits a text field to maxFieldValueLen bytes.
//
// Takes v (string) which supplies the field text.
//
// Returns string which is shortened at a rune boundary when necessary.
func capField(v string) string {
	out, _ := telemetry_grpcpwk.TruncateUTF8(v, maxFieldValueLen)
	return out
}

// fingerprint groups recurring errors by logger, culprit and message prefix.
//
// ASCII digits become '#' before the message is cut to 80 bytes at a rune boundary.
//
// Takes logger (string) which identifies the logger or component.
// Takes culprit (string) which names the function associated with the error.
// Takes message (string) which supplies the log message.
//
// Returns string which contains the hexadecimal FNV-1a hash.
func fingerprint(logger, culprit, message string) string {
	digitsToHash := func(r rune) rune {
		if r >= '0' && r <= '9' {
			return '#'
		}
		return r
	}
	norm, _ := telemetry_grpcpwk.TruncateUTF8(strings.Map(digitsToHash, message), fingerprintNormLen)
	h := fnv.New64a()
	_, _ = h.Write([]byte(logger + "|" + culprit + "|" + norm))
	return strconv.FormatUint(h.Sum64(), 16)
}

// stackLines splits a stack trace into its nonempty, trimmed lines.
//
// Takes stack (string) which supplies the raw trace, limited to maxStackLen bytes before
// splitting into lines.
//
// Returns []string which holds the lines, or nil if none remain.
func stackLines(stack string) []string {
	stack, _ = telemetry_grpcpwk.TruncateUTF8(stack, maxStackLen)
	if strings.TrimSpace(stack) == "" {
		return nil
	}
	frames := make([]string, 0, initialStackFrameCap)
	for line := range strings.SplitSeq(stack, "\n") {
		if trimmed := strings.TrimSpace(line); trimmed != "" {
			frames = append(frames, trimmed)
		}
	}
	return frames
}

// resolveStack resolves a stack_trace attribute to a newline-separated frame string.
//
// Takes v (slog.Value) which is the raw stack_trace attribute value.
// Takes fallback (string) which is returned when v is not a resolvable frame slice.
//
// Returns string which is the newline-joined frames, or fallback.
func resolveStack(v slog.Value, fallback string) string {
	rv := v.Resolve()
	if rv.Kind() == slog.KindAny {
		switch frames := rv.Any().(type) {
		case []string:
			return strings.Join(frames, "\n")
		case []any:
			parts := make([]string, 0, len(frames))
			for _, f := range frames {
				parts = append(parts, fmt.Sprint(f))
			}
			return strings.Join(parts, "\n")
		}
	}
	return fallback
}

// setIfUnset writes value into dst only when dst is still empty, so the first attribute
// that stated a value is the one kept.
//
// Takes dst (*string) which is the field to fill.
// Takes value (string) which is the candidate value.
func setIfUnset(dst *string, value string) {
	*dst = cmp.Or(*dst, value)
}
