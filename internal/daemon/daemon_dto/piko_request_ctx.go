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

package daemon_dto

import (
	"context"
	"maps"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"unicode/utf8"

	"piko.sh/piko/wdk/maths"
	"piko.sh/piko/wdk/useragent"
)

const (
	// maxAnalyticsNameLength bounds a caller-supplied analytics event or action name.
	maxAnalyticsNameLength = 256
)

// PikoRequestCtx is the single per-request carrier stored in the context via one
// context.WithValue call.
//
// Downstream middleware mutates the same pointer, eliminating additional context
// allocations. The struct is pooled to amortise allocation cost to zero after warmup, so
// it must not be read once the request has finished. Work that outlives the request takes
// its context from DetachRequestContext, which carries an unpooled snapshot instead.
type PikoRequestCtx struct {
	// cachedLogger holds the first request logger stored under mu.
	cachedLogger any

	// pinnedRunner holds the first manifest runner selected for this request under mu.
	pinnedRunner any

	// CachedAuth stores the resolved authentication context (as AuthContext). Nil when no
	// provider is registered or the request is unauthenticated.
	CachedAuth any

	// CookieAccumulator holds the per-request response cookie accumulator (as
	// *templater_dto.CookieAccumulator) while a page or partial is rendering. Nil outside a
	// render pass and cleared before the accumulator is returned to its pool.
	CookieAccumulator any

	// ResponseWriter holds the original http.ResponseWriter for the current request. Nil
	// when analytics is not enabled.
	ResponseWriter http.ResponseWriter

	// ErrorPage holds error page context on the error path. Nil for normal requests.
	ErrorPage *ErrorPageContext

	// Locale is the current route locale (e.g., "en", "de"). Set by the route handler
	// closure.
	Locale string

	// CSPToken holds the per-request CSP single-use token. Set by the SecurityHeaders
	// middleware when CSP request tokens are enabled.
	CSPToken string

	// ForwardedRequestID holds a request ID forwarded from a trusted proxy via the
	// X-Request-Id header. Only set when RequestIDCounter is zero.
	ForwardedRequestID string

	// ClientIP is the real client IP address, extracted using trusted proxy rules. Set by
	// the RealIP middleware.
	ClientIP string

	// MatchedPattern is the route pattern that matched the request (e.g., "/blog/{slug}").
	// Set by the route handler closure.
	MatchedPattern string

	// AnalyticsActionName is the server action that handled this request, stamped by the
	// action handler.
	AnalyticsActionName string

	// UserAgent is the raw User-Agent header for the current request.
	UserAgent string

	// AnalyticsRevenue holds optional revenue data stashed by action handlers during request
	// processing; nil when no revenue is associated with the request.
	AnalyticsRevenue *maths.Money

	// AnalyticsProperties holds key-value metadata stashed by action handlers during request
	// processing; nil when no properties have been set (the map is allocated lazily on first
	// use).
	AnalyticsProperties map[string]string

	// Hostname is the request host (e.g. "example.com"), set by the analytics middleware
	// from r.Host for enriching custom events.
	Hostname string

	// AnalyticsEventName is an explicit event name stashed by action handlers. When set, the
	// analytics middleware changes the automatic event type from EventPageView to
	// EventCustom and uses this as the EventName.
	AnalyticsEventName string

	// userAgentClass memoises the classification derived from UserAgent, guarded by mu.
	userAgentClass useragent.Classification

	// RequestIDCounter holds the raw counter for server-generated request IDs. When
	// non-zero, the formatted string is produced lazily by FormatRequestID.
	//
	// Counter values start at 1 (via NextRequestIDCounter), so zero is never a valid
	// generated ID.
	RequestIDCounter uint64

	// CookieAccumulatorGeneration is the generation CookieAccumulator had when it was
	// attached. A cookie is only added while the accumulator still has this generation, so
	// an accumulator that was reused by another request is never written to.
	CookieAccumulatorGeneration uint64

	// ResponseStatusCode is the HTTP status code written by downstream handlers, set by
	// WriteHeader when ResponseWriter is non-nil (zero means WriteHeader was not called
	// explicitly).
	ResponseStatusCode int

	// FromTrustedProxy indicates whether the connection originated from a trusted proxy CIDR
	// range, allowing downstream code to trust forwarding headers such as X-Request-Id.
	FromTrustedProxy bool

	// OtelExtracted marks that OpenTelemetry trace context has been extracted from request
	// headers. Prevents repeated header parsing when multiple middleware call trace context
	// extraction functions.
	OtelExtracted bool

	// DevelopmentMode indicates whether the daemon is running with the developer profile
	// (dev or dev-i). When true, internal error details are shown to users instead of safe
	// messages.
	DevelopmentMode bool

	// userAgentClassified records whether userAgentClass has been derived, so an agent that
	// classifies to all-empty is not derived again on every record.
	userAgentClassified bool

	// detached marks an unpooled snapshot made by DetachRequestContext, which is never
	// returned to the pool and so may be shared by any number of background goroutines.
	detached bool

	// loggerOverridden records that logger_domain.WithLogger was called on a child context
	// derived from this carrier, so From checks loggerCtxKey before the cached logger.
	loggerOverridden atomic.Bool

	// hasCachedLogger publishes that cachedLogger has been written and may be read without
	// taking mu.
	hasCachedLogger atomic.Bool

	// hasPinnedRunner publishes that pinnedRunner has been written and may be read without
	// taking mu.
	hasPinnedRunner atomic.Bool

	// mu guards the cached logger, the analytics fields and the memoised User-Agent
	// classification.
	mu sync.Mutex
}

// AnalyticsFields is a consistent copy of the analytics values that action handlers stash
// on a request, safe to hand to asynchronous collectors.
type AnalyticsFields struct {
	// Revenue is a copy of the revenue recorded against the request; nil when none was.
	Revenue *maths.Money

	// Properties is a copy of the custom properties; nil when none were set.
	Properties map[string]string

	// EventName is the explicit custom event name; empty when none was set.
	EventName string

	// ActionName is the server action the request is attributed to; empty for page views.
	ActionName string
}

// RequestID returns the formatted request ID. For server-generated IDs the string is
// produced lazily from RequestIDCounter; for forwarded IDs the original string is
// returned.
//
// Returns string which is the formatted or forwarded request ID.
func (p *PikoRequestCtx) RequestID() string {
	if p.RequestIDCounter != 0 {
		return FormatRequestID(p.RequestIDCounter)
	}
	return p.ForwardedRequestID
}

// Header delegates to the underlying ResponseWriter.
//
// Returns http.Header which is the response header map.
func (p *PikoRequestCtx) Header() http.Header {
	return p.ResponseWriter.Header()
}

// Write delegates to the underlying ResponseWriter, defaulting the status to 200 if
// WriteHeader was not called.
//
// Takes b ([]byte) which is the data to write.
//
// Returns int which is the number of bytes written.
// Returns error when the underlying writer fails.
func (p *PikoRequestCtx) Write(b []byte) (int, error) {
	if p.ResponseStatusCode == 0 {
		p.ResponseStatusCode = http.StatusOK
	}
	return p.ResponseWriter.Write(b)
}

// WriteHeader captures the first final status code and delegates to the underlying
// ResponseWriter. Interim 1xx status codes are forwarded without recording a final
// status.
//
// Takes code (int) which is the HTTP status code.
func (p *PikoRequestCtx) WriteHeader(code int) {
	if !IsInterimStatusCode(code) && p.ResponseStatusCode == 0 {
		p.ResponseStatusCode = code
	}
	p.ResponseWriter.WriteHeader(code)
}

// WriteWholePage captures the status code and forwards a three-segment page write when
// the underlying ResponseWriter supports it. A zero statusCode preserves any
// already-recorded status code or records 200 OK if no status was written yet.
//
// Takes statusCode (int) which sets the HTTP status, or zero to use the writer's current
// status.
// Takes header ([]byte) which holds the leading page segment.
// Takes body ([]byte) which holds the rendered body segment.
// Takes footer ([]byte) which holds the trailing page segment.
//
// Returns error which reports the first write failure.
func (p *PikoRequestCtx) WriteWholePage(statusCode int, header, body, footer []byte) error {
	if p.ResponseStatusCode == 0 {
		if statusCode == 0 {
			p.ResponseStatusCode = http.StatusOK
		} else if !IsInterimStatusCode(statusCode) {
			p.ResponseStatusCode = statusCode
		}
	}
	return ForwardWholePage(p.ResponseWriter, statusCode, header, body, footer)
}

// Unwrap returns the underlying ResponseWriter so that middleware further down the chain
// can access optional interfaces (Flusher, Hijacker, Pusher, etc.) via
// http.ResponseController.
//
// Returns http.ResponseWriter which is the wrapped response writer.
func (p *PikoRequestCtx) Unwrap() http.ResponseWriter {
	return p.ResponseWriter
}

// SetAnalyticsProperty records a custom analytics property, keeping the map within limit
// entries. An existing key may always be updated; only a new key is refused once the
// limit is reached, so the cap bounds distinct properties rather than writes.
//
// Takes key (string) which is the property name.
// Takes value (string) which is the property value.
// Takes limit (int) which is the most distinct properties to hold.
//
// Returns bool which is false when the property was refused because the limit was
// reached.
//
// Safe for concurrent use; mu is held for the whole body, so the lazy map allocation and
// existence test that enforces limit cannot interleave with another entry of the same
// batch request.
func (p *PikoRequestCtx) SetAnalyticsProperty(key, value string, limit int) bool {
	p.mu.Lock()
	defer p.mu.Unlock()

	if p.AnalyticsProperties == nil {
		p.AnalyticsProperties = make(map[string]string)
	}
	if _, exists := p.AnalyticsProperties[key]; !exists && len(p.AnalyticsProperties) >= limit {
		return false
	}
	p.AnalyticsProperties[key] = value

	return true
}

// SetAnalyticsEvent records an explicit analytics event name.
//
// Takes name (string) which is the event name, already clamped by the caller.
//
// Safe for concurrent use; mu guards the write to AnalyticsEventName. Two entries of one
// batch naming different events do not merge - the last write is the one the analytics
// middleware reports.
func (p *PikoRequestCtx) SetAnalyticsEvent(name string) {
	p.mu.Lock()
	defer p.mu.Unlock()

	p.AnalyticsEventName = name
}

// SetAnalyticsAction records the action the request is attributed to.
//
// Takes name (string) which is the action name, already clamped by the caller.
//
// Safe for concurrent use; mu guards the write to AnalyticsActionName. A string header is
// two words wide, so an unsynchronised overwrite could otherwise be read back with one
// action's pointer and another's length.
func (p *PikoRequestCtx) SetAnalyticsAction(name string) {
	p.mu.Lock()
	defer p.mu.Unlock()

	p.AnalyticsActionName = name
}

// SetAnalyticsRevenue records revenue against the request's analytics event.
//
// Takes revenue (*maths.Money) which is the amount to attach.
//
// Safe for concurrent use; mu guards the pointer write to AnalyticsRevenue. An amount
// replaces the one before it rather than adding to it, so a batch whose entries record
// revenue twice reports whichever write landed last, not the sum of the two.
func (p *PikoRequestCtx) SetAnalyticsRevenue(revenue *maths.Money) {
	p.mu.Lock()
	defer p.mu.Unlock()

	p.AnalyticsRevenue = revenue
}

// PinnedRunnerValue returns the manifest runner pinned for this request, or nil.
//
// Readers can access the published runner concurrently without taking mu.
//
// Returns any which holds the published runner, or nil before publication.
func (p *PikoRequestCtx) PinnedRunnerValue() any {
	if p.hasPinnedRunner.Load() {
		return p.pinnedRunner
	}
	return nil
}

// StorePinnedRunner pins the first runner supplied for the request.
//
// Takes runner (any) which is the runner to pin.
//
// Returns any which is the runner the request uses.
//
// Concurrency: The request mutex serialises writers so the first non-nil runner stays
// pinned and is published via hasPinnedRunner.
func (p *PikoRequestCtx) StorePinnedRunner(runner any) any {
	if p.hasPinnedRunner.Load() {
		return p.pinnedRunner
	}

	p.mu.Lock()
	defer p.mu.Unlock()

	if p.pinnedRunner != nil {
		return p.pinnedRunner
	}
	if runner != nil {
		p.pinnedRunner = runner
		p.hasPinnedRunner.Store(true)
	}

	return runner
}

// MarkLoggerOverride records that a child context carries an explicit logger override.
func (p *PikoRequestCtx) MarkLoggerOverride() {
	p.loggerOverridden.Store(true)
}

// HasLoggerOverride reports whether any child context may carry an explicit logger
// override.
//
// Returns bool which is true when logger_domain.WithLogger was called under this carrier.
func (p *PikoRequestCtx) HasLoggerOverride() bool {
	return p.loggerOverridden.Load()
}

// CachedLoggerValue returns the request-scoped logger cached on the carrier.
//
// Callers may read the logger without a lock while another goroutine publishes it.
//
// Returns any which holds a *logger_domain.Logger, or nil before publication.
func (p *PikoRequestCtx) CachedLoggerValue() any {
	if p.hasCachedLogger.Load() {
		return p.cachedLogger
	}
	return nil
}

// StoreCachedLogger caches candidate as the request-scoped logger unless another
// goroutine cached one first.
//
// Takes candidate (any) which is the logger (as *logger_domain.Logger) to cache.
//
// Returns any which is either candidate or the logger cached before this call.
//
// Concurrency: Concurrent calls return the first non-nil cached logger, published via
// hasCachedLogger.
func (p *PikoRequestCtx) StoreCachedLogger(candidate any) any {
	if p.hasCachedLogger.Load() {
		return p.cachedLogger
	}

	p.mu.Lock()
	defer p.mu.Unlock()

	if p.cachedLogger != nil {
		return p.cachedLogger
	}
	if candidate != nil {
		p.cachedLogger = candidate
		p.hasCachedLogger.Store(true)
	}

	return candidate
}

// Analytics returns a copy of the analytics values stashed on the request.
//
// Returns AnalyticsFields which owns its property map and revenue, so later writes to the
// carrier never reach it.
//
// Safe for concurrent use; mu is held while the values are copied.
func (p *PikoRequestCtx) Analytics() AnalyticsFields {
	p.mu.Lock()
	defer p.mu.Unlock()

	fields := AnalyticsFields{
		Revenue:    nil,
		Properties: maps.Clone(p.AnalyticsProperties),
		EventName:  p.AnalyticsEventName,
		ActionName: p.AnalyticsActionName,
	}
	if p.AnalyticsRevenue != nil {
		fields.Revenue = new(*p.AnalyticsRevenue)
	}

	return fields
}

// UserAgentClass returns the classification of this request's User-Agent, deriving it at
// most once.
//
// Returns useragent.Classification which describes the client.
//
// Safe for concurrent use; mu is held across the memo check and the derivation alike, so
// useragent.Classify runs at most once, however many error records ask for the client
// classification at once.
func (p *PikoRequestCtx) UserAgentClass() useragent.Classification {
	p.mu.Lock()
	defer p.mu.Unlock()

	if !p.userAgentClassified {
		p.userAgentClass = useragent.Classify(p.UserAgent)
		p.userAgentClassified = true
	}

	return p.userAgentClass
}

// reset returns every field to its zero value, so a pooled carrier never shows one
// request anything belonging to another.
//
// Not safe for concurrent use with a live request; mu is held throughout, but the rest of
// the carrier is written by the request goroutine without it, so the clear is sound only
// under exclusive ownership.
func (p *PikoRequestCtx) reset() {
	p.mu.Lock()
	defer p.mu.Unlock()

	p.hasCachedLogger.Store(false)
	p.hasPinnedRunner.Store(false)
	p.cachedLogger = nil
	p.pinnedRunner = nil
	p.CachedAuth = nil
	p.CookieAccumulator = nil
	p.CookieAccumulatorGeneration = 0
	p.ResponseWriter = nil
	p.ErrorPage = nil
	p.Locale = ""
	p.CSPToken = ""
	p.ForwardedRequestID = ""
	p.ClientIP = ""
	p.MatchedPattern = ""
	p.AnalyticsActionName = ""
	p.UserAgent = ""
	p.AnalyticsRevenue = nil
	p.AnalyticsProperties = nil
	p.Hostname = ""
	p.AnalyticsEventName = ""
	p.RequestIDCounter = 0
	p.ResponseStatusCode = 0
	p.FromTrustedProxy = false
	p.OtelExtracted = false
	p.DevelopmentMode = false
	p.userAgentClass = useragent.Classification{}
	p.userAgentClassified = false
	p.detached = false
	p.loggerOverridden.Store(false)
}

// snapshot copies the carrier into a new, unpooled carrier that owns its maps and
// pointers and has no ResponseWriter or CookieAccumulator.
//
// Returns *PikoRequestCtx which is marked detached.
//
// Safe for concurrent use with the mu-guarded writers; the remaining fields are written
// by the middleware chain before handlers run, so a handler may snapshot them while the
// request is live.
func (p *PikoRequestCtx) snapshot() *PikoRequestCtx {
	p.mu.Lock()
	defer p.mu.Unlock()

	copied := new(PikoRequestCtx)
	copied.CachedAuth = p.CachedAuth
	if p.ErrorPage != nil {
		copied.ErrorPage = new(*p.ErrorPage)
	}
	copied.Locale = p.Locale
	copied.CSPToken = p.CSPToken
	copied.ForwardedRequestID = p.ForwardedRequestID
	copied.ClientIP = p.ClientIP
	copied.MatchedPattern = p.MatchedPattern
	copied.AnalyticsActionName = p.AnalyticsActionName
	copied.UserAgent = p.UserAgent
	if p.AnalyticsRevenue != nil {
		copied.AnalyticsRevenue = new(*p.AnalyticsRevenue)
	}
	copied.AnalyticsProperties = maps.Clone(p.AnalyticsProperties)
	copied.Hostname = p.Hostname
	copied.AnalyticsEventName = p.AnalyticsEventName
	copied.userAgentClass = p.userAgentClass
	copied.RequestIDCounter = p.RequestIDCounter
	copied.ResponseStatusCode = p.ResponseStatusCode
	copied.FromTrustedProxy = p.FromTrustedProxy
	copied.OtelExtracted = p.OtelExtracted
	copied.DevelopmentMode = p.DevelopmentMode
	copied.userAgentClassified = p.userAgentClassified
	copied.detached = true
	copied.loggerOverridden.Store(p.loggerOverridden.Load())

	return copied
}

// ctxKeyPikoRequestCtx is the context key for the per-request carrier.
type ctxKeyPikoRequestCtx struct{}

var (
	// pikoRequestCtxPool provides reusable PikoRequestCtx instances.
	pikoRequestCtxPool = sync.Pool{
		New: func() any { return &PikoRequestCtx{} },
	}
)

// AcquirePikoRequestCtx returns a zeroed PikoRequestCtx from the pool.
//
// Returns *PikoRequestCtx which is a reset instance ready for use.
func AcquirePikoRequestCtx() *PikoRequestCtx {
	requestCarrier, ok := pikoRequestCtxPool.Get().(*PikoRequestCtx)
	if !ok {
		return &PikoRequestCtx{}
	}
	requestCarrier.reset()
	return requestCarrier
}

// ReleasePikoRequestCtx clears a PikoRequestCtx and returns it to the pool. The caller
// must not use the struct after this call, and neither may any goroutine still holding
// the request context; such work must run under DetachRequestContext.
//
// Takes requestCarrier (*PikoRequestCtx) which is the instance to return. A detached
// snapshot is never pooled, so passing one is a no-op.
func ReleasePikoRequestCtx(requestCarrier *PikoRequestCtx) {
	if requestCarrier == nil || requestCarrier.detached {
		return
	}
	requestCarrier.reset()
	pikoRequestCtxPool.Put(requestCarrier)
}

// DetachRequestContext prepares a request context for work that outlives the request.
//
// The result keeps every context value but drops cancellation, and replaces the pooled
// per-request carrier with an unpooled snapshot containing copied scalar fields and
// cloned maps and pointers, with no ResponseWriter or cached logger. Releasing or reusing
// the original carrier therefore never reaches the background work. The request's cached
// logger is bound to the original context, so it is left behind; the first
// logger_domain.From on the detached context binds a logger to the detached context
// instead.
//
// Returns context.Context which is safe to use after the request has finished. Without a
// carrier it is a cancellation-free copy of the context; a context already detached keeps
// its snapshot, which is safe to share.
func DetachRequestContext(ctx context.Context) context.Context {
	detached := context.WithoutCancel(ctx)

	requestCarrier := PikoRequestCtxFromContext(ctx)
	if requestCarrier == nil || requestCarrier.detached {
		return detached
	}

	return WithPikoRequestCtx(detached, requestCarrier.snapshot())
}

// WithPikoRequestCtx returns a new context carrying the given PikoRequestCtx.
//
// Takes requestCarrier (*PikoRequestCtx) which is the carrier to store.
//
// Returns context.Context which contains the PikoRequestCtx.
func WithPikoRequestCtx(ctx context.Context, requestCarrier *PikoRequestCtx) context.Context {
	return context.WithValue(ctx, ctxKeyPikoRequestCtx{}, requestCarrier)
}

// PikoRequestCtxFromContext retrieves the PikoRequestCtx from the context, or nil if not
// present.
//
// Returns *PikoRequestCtx which is the carrier, or nil if absent.
func PikoRequestCtxFromContext(ctx context.Context) *PikoRequestCtx {
	requestCarrier, ok := ctx.Value(ctxKeyPikoRequestCtx{}).(*PikoRequestCtx)
	if !ok {
		return nil
	}
	return requestCarrier
}

// ClampAnalyticsName shortens a caller-supplied analytics name to maxAnalyticsNameLength,
// keeping the result valid UTF-8.
//
// Takes name (string) which is the caller-supplied name.
//
// Returns string which is at most maxAnalyticsNameLength bytes.
// Returns bool which is true when the name had to be shortened, so a caller can report
// the loss rather than let two long names collapse into one series unnoticed.
func ClampAnalyticsName(name string) (string, bool) {
	if len(name) <= maxAnalyticsNameLength {
		return name, false
	}

	cut := maxAnalyticsNameLength
	for cut > 0 && !utf8.RuneStart(name[cut]) {
		cut--
	}

	if cut == 0 {
		cut = maxAnalyticsNameLength
	}
	return strings.Clone(name[:cut]), true
}
