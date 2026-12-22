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

package security_adapters

import (
	"crypto/rand"
	"net/http"
	"strings"
	"sync"

	"piko.sh/piko/internal/daemon/daemon_dto"
	"piko.sh/piko/internal/security/security_dto"
)

const (
	// requestTokenPlaceholder is the marker text replaced with the actual CSP token.
	requestTokenPlaceholder = "{{REQUEST_TOKEN}}"

	// maxStaticHeaders is the maximum number of static security headers that can be
	// configured. This allows the staticHeaders array to be embedded directly in the struct
	// with no separate backing array allocation.
	maxStaticHeaders = 9
)

var (
	// headerStripperWriterPool reuses per-request header stripping wrappers for non-flushing
	// response writers.
	headerStripperWriterPool = sync.Pool{New: func() any { return &headerStripperWriter{} }}

	// headerStripperFlusherWriterPool reuses per-request header stripping wrappers for
	// flush-capable response writers.
	headerStripperFlusherWriterPool = sync.Pool{New: func() any { return &headerStripperFlusherWriter{} }}
)

// staticHeader is a pre-computed header entry with a reusable []string value. By
// assigning directly to the header map (h[key] = value) instead of calling Header.Set(),
// we avoid both the []string{v} allocation and the CanonicalMIMEHeaderKey
// canonicalisation on every request.
type staticHeader struct {
	// key is the canonical HTTP header name.
	key string

	// value is the pre-allocated header value slice.
	value []string
}

// SecurityHeadersMiddleware adds OWASP-recommended HTTP security headers to responses. It
// protects against common web vulnerabilities like clickjacking, XSS, and MIME sniffing.
//
// Static header values are pre-computed once at construction time as []string slices and
// assigned directly to the header map on each request, bypassing Header.Set() entirely to
// avoid per-request allocations for security headers.
type SecurityHeadersMiddleware struct {
	// tokenGenerator creates secure random per-request tokens for CSP. Defaults to
	// generateSecureToken; injectable for testing.
	tokenGenerator func() string

	// cspHeaderName is the pre-resolved CSP header key. Either "Content-Security-Policy" or
	// "Content-Security-Policy-Report-Only".
	cspHeaderName string

	// staticHeaders holds pre-computed header entries that are assigned directly to the
	// response header map on every request with zero allocations. The fixed-size array is
	// embedded inline in the struct, avoiding a separate slice backing array allocation.
	staticHeaders [maxStaticHeaders]staticHeader

	// config holds the security header settings for the middleware.
	config SecurityHeadersValues

	// cspConfig holds the computed CSP configuration, kept separate from config to maintain
	// immutability of the base config.
	cspConfig security_dto.CSPRuntimeConfig

	// staticCSPValue is the pre-allocated CSP header value for policies that don't use
	// per-request tokens. Nil when tokens are enabled.
	staticCSPValue []string

	// cspPolicyParts holds cspConfig.Policy pre-split around requestTokenPlaceholder when
	// per-request tokens are enabled, avoiding repeated scanning on every request.
	cspPolicyParts []string

	// cspStaticBytes is the sum of byte lengths across cspPolicyParts.
	cspStaticBytes int

	// coepValue is the pre-allocated Cross-Origin-Embedder-Policy header value, or nil
	// when COEP is disabled.
	coepValue []string

	// coepPaths limits coepValue to requests whose path starts with one of these
	// prefixes; empty applies it to every request.
	coepPaths []string

	// staticHeaderCount tracks how many entries in staticHeaders are populated.
	staticHeaderCount int

	// forceHTTPS enables the HSTS header when set to true.
	forceHTTPS bool
}

// headerStripperWriter wraps http.ResponseWriter to remove sensitive headers before they
// reach the client. It intentionally omits http.Flusher so non-flushing engines are never
// masked; flush-capable writers are wrapped in headerStripperFlusherWriter.
type headerStripperWriter struct {
	http.ResponseWriter

	// stripServer controls whether to remove the Server header from responses.
	stripServer bool

	// stripPoweredBy controls whether to remove the X-Powered-By header.
	stripPoweredBy bool

	// wroteHeader indicates whether the HTTP headers have been written.
	wroteHeader bool
}

// headerStripperFlusherWriter extends headerStripperWriter with http.Flusher for
// underlying response writers that genuinely support flushing.
type headerStripperFlusherWriter struct {
	headerStripperWriter
}

// WriteHeader writes the HTTP status code after removing any headers that should be
// stripped. Later calls are ignored.
//
// Takes statusCode (int) which specifies the HTTP status code to write.
func (w *headerStripperWriter) WriteHeader(statusCode int) {
	if w.wroteHeader {
		return
	}
	if daemon_dto.IsInterimStatusCode(statusCode) {
		w.ResponseWriter.WriteHeader(statusCode)
		return
	}
	w.wroteHeader = true
	w.stripHeaders()
	w.ResponseWriter.WriteHeader(statusCode)
}

// Write calls WriteHeader before writing the body.
//
// Takes b ([]byte) which contains the data to write to the response.
//
// Returns int which is the number of bytes written.
// Returns error when the underlying writer fails.
func (w *headerStripperWriter) Write(b []byte) (int, error) {
	if !w.wroteHeader {
		w.WriteHeader(http.StatusOK)
	}
	return w.ResponseWriter.Write(b)
}

// WriteWholePage strips configured headers for zero or non-interim status codes and
// forwards a three-segment page write when the underlying writer supports it.
//
// Takes statusCode (int) which sets the HTTP status, or zero to use the writer's current
// status.
// Takes header ([]byte) which holds the leading page segment.
// Takes body ([]byte) which holds the rendered body segment.
// Takes footer ([]byte) which holds the trailing page segment.
//
// Returns error which reports the first write failure.
func (w *headerStripperWriter) WriteWholePage(statusCode int, header, body, footer []byte) error {
	if !w.wroteHeader && (statusCode == 0 || !daemon_dto.IsInterimStatusCode(statusCode)) {
		w.wroteHeader = true
		w.stripHeaders()
	}
	return daemon_dto.ForwardWholePage(w.ResponseWriter, statusCode, header, body, footer)
}

// Unwrap returns the underlying ResponseWriter for middleware that needs it.
//
// Returns http.ResponseWriter which is the wrapped response writer.
func (w *headerStripperWriter) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}

// stripHeaders removes the Server and X-Powered-By headers selected for stripping.
func (w *headerStripperWriter) stripHeaders() {
	if !w.stripServer && !w.stripPoweredBy {
		return
	}
	headers := w.Header()
	if w.stripServer {
		delete(headers, "Server")
	}
	if w.stripPoweredBy {
		delete(headers, "X-Powered-By")
	}
}

// Flush strips configured headers before forwarding the flush to the underlying writer so
// streaming responses cannot leak stripped headers on an implicit 200 commit.
func (w *headerStripperFlusherWriter) Flush() {
	if !w.wroteHeader {
		w.WriteHeader(http.StatusOK)
	}
	_ = http.NewResponseController(w.ResponseWriter).Flush()
}

// NewSecurityHeadersMiddleware creates a new security headers middleware instance.
//
// Takes config (SecurityHeadersValues) which specifies the security header settings to
// apply.
// Takes forceHTTPS (bool) which controls whether the Strict-Transport-Security header is
// included.
// Takes cspConfig (security_dto.CSPRuntimeConfig) which provides the computed CSP
// settings.
// Takes reportingValues (ReportingValues) which provides the pre-built
// Reporting-Endpoints header value.
//
// Returns *SecurityHeadersMiddleware which is configured and ready for use.
func NewSecurityHeadersMiddleware(config SecurityHeadersValues, forceHTTPS bool, cspConfig security_dto.CSPRuntimeConfig, reportingValues ReportingValues) *SecurityHeadersMiddleware {
	m := &SecurityHeadersMiddleware{
		config:            config,
		cspConfig:         cspConfig,
		forceHTTPS:        forceHTTPS,
		tokenGenerator:    generateSecureToken,
		cspHeaderName:     "",
		staticHeaders:     [maxStaticHeaders]staticHeader{},
		staticCSPValue:    nil,
		cspPolicyParts:    nil,
		cspStaticBytes:    0,
		staticHeaderCount: 0,
	}

	n := 0
	if config.XFrameOptions != "" {
		m.staticHeaders[n] = staticHeader{key: "X-Frame-Options", value: []string{config.XFrameOptions}}
		n++
	}
	if config.XContentTypeOptions != "" {
		m.staticHeaders[n] = staticHeader{key: "X-Content-Type-Options", value: []string{config.XContentTypeOptions}}
		n++
	}
	if config.ReferrerPolicy != "" {
		m.staticHeaders[n] = staticHeader{key: "Referrer-Policy", value: []string{config.ReferrerPolicy}}
		n++
	}
	if forceHTTPS && config.StrictTransportSecurity != "" {
		m.staticHeaders[n] = staticHeader{key: "Strict-Transport-Security", value: []string{config.StrictTransportSecurity}}
		n++
	}
	if config.CrossOriginOpenerPolicy != "" {
		m.staticHeaders[n] = staticHeader{key: "Cross-Origin-Opener-Policy", value: []string{config.CrossOriginOpenerPolicy}}
		n++
	}
	if config.CrossOriginResourcePolicy != "" {
		m.staticHeaders[n] = staticHeader{key: "Cross-Origin-Resource-Policy", value: []string{config.CrossOriginResourcePolicy}}
		n++
	}
	if config.PermissionsPolicy != "" {
		m.staticHeaders[n] = staticHeader{key: "Permissions-Policy", value: []string{config.PermissionsPolicy}}
		n++
	}
	if reportingValues.HeaderValue != "" {
		m.staticHeaders[n] = staticHeader{key: "Reporting-Endpoints", value: []string{reportingValues.HeaderValue}}
		n++
	}
	if config.CrossOriginEmbedderPolicy != "" {
		m.coepValue = []string{config.CrossOriginEmbedderPolicy}
		m.coepPaths = config.CrossOriginEmbedderPolicyPaths
	}
	m.staticHeaders[n] = staticHeader{key: "X-Xss-Protection", value: []string{"0"}}
	n++
	m.staticHeaderCount = n

	if cspConfig.Policy != "" {
		m.initCSPPolicy(cspConfig)
	}

	return m
}

// Handler returns the middleware handler function for use with chi or other routers.
//
// Takes next (http.Handler) which is the next handler in the chain.
//
// Returns http.Handler which wraps the next handler and adds security headers.
func (m *SecurityHeadersMiddleware) Handler(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		headers := w.Header()
		if m.config.StripServerHeader {
			delete(headers, "Server")
		}
		if m.config.StripPoweredByHeader {
			delete(headers, "X-Powered-By")
		}

		token := ""
		if m.cspConfig.UsesRequestTokens {
			if requestCarrier := daemon_dto.PikoRequestCtxFromContext(r.Context()); requestCarrier != nil {
				token = m.tokenGenerator()
				requestCarrier.CSPToken = token
			}
		}

		m.setSecurityHeadersWithToken(headers, r, token)

		if !m.config.StripServerHeader && !m.config.StripPoweredByHeader {
			next.ServeHTTP(w, r)
			return
		}

		wrapped := acquireHeaderStripperWriter(w, m.config.StripServerHeader, m.config.StripPoweredByHeader)
		defer releaseHeaderStripperWriter(wrapped)
		next.ServeHTTP(wrapped, r)
	})
}

// initCSPPolicy pre-computes static or pre-split dynamic CSP header parts at startup.
//
// Takes cspConfig (security_dto.CSPRuntimeConfig) which supplies the CSP settings.
func (m *SecurityHeadersMiddleware) initCSPPolicy(cspConfig security_dto.CSPRuntimeConfig) {
	m.cspHeaderName = "Content-Security-Policy"
	if cspConfig.ReportOnly {
		m.cspHeaderName = "Content-Security-Policy-Report-Only"
	}
	if !cspConfig.UsesRequestTokens {
		m.staticCSPValue = []string{cspConfig.Policy}
		return
	}
	parts := strings.Split(cspConfig.Policy, requestTokenPlaceholder)
	if len(parts) <= 1 {
		m.staticCSPValue = []string{cspConfig.Policy}
		return
	}
	m.cspPolicyParts = parts
	for _, part := range parts {
		m.cspStaticBytes += len(part)
	}
}

// setSecurityHeadersWithToken writes the configured static headers and CSP policy.
//
// Takes headers (http.Header) which receives the rendered security headers.
// Takes r (*http.Request) which supplies the incoming request.
// Takes token (string) which provides the request's CSP token.
func (m *SecurityHeadersMiddleware) setSecurityHeadersWithToken(headers http.Header, r *http.Request, token string) {
	for i := range m.staticHeaderCount {
		headers[m.staticHeaders[i].key] = m.staticHeaders[i].value
	}
	if m.coepValue != nil && m.coepAppliesTo(r.URL.Path) {
		headers["Cross-Origin-Embedder-Policy"] = m.coepValue
	}
	m.setCSPHeaderWithToken(headers, r, token)
}

// coepAppliesTo reports whether the Cross-Origin-Embedder-Policy header is sent for
// the request path. COEP forces every subresource to opt in through CORP or CORS, so
// it is opt-in per route: with no configured prefixes it applies everywhere, otherwise
// only to paths under one of the prefixes.
//
// Takes path (string) which is the request URL path.
//
// Returns bool which is true when the header should be set.
func (m *SecurityHeadersMiddleware) coepAppliesTo(path string) bool {
	if len(m.coepPaths) == 0 {
		return true
	}
	for _, prefix := range m.coepPaths {
		if strings.HasPrefix(path, prefix) {
			return true
		}
	}
	return false
}

// setCSPHeaderWithToken writes the configured CSP header.
//
// A dynamic policy uses the supplied token or the token from the request context. Without
// either token, the header is left alone.
//
// Takes headers (http.Header) which receives the CSP header.
// Takes r (*http.Request) which supplies the incoming request.
// Takes token (string) which provides the request's CSP token.
func (m *SecurityHeadersMiddleware) setCSPHeaderWithToken(headers http.Header, r *http.Request, token string) {
	if m.cspHeaderName == "" {
		return
	}

	if m.staticCSPValue != nil {
		headers[m.cspHeaderName] = m.staticCSPValue
		return
	}

	if token == "" {
		token = daemon_dto.CSPTokenFromContext(r.Context())
	}
	if token == "" {
		return
	}
	headers[m.cspHeaderName] = []string{m.buildDynamicCSP(token)}
}

// buildDynamicCSP stitches the pre-split CSP policy parts around the formatted token in a
// single sized allocation.
//
// Takes token (string) which provides the request's CSP token.
//
// Returns string which contains the CSP header value for the token.
func (m *SecurityHeadersMiddleware) buildDynamicCSP(token string) string {
	const tokenWrapperLen = len("'nonce-'")
	var builder strings.Builder
	builder.Grow(m.cspStaticBytes + (len(m.cspPolicyParts)-1)*(tokenWrapperLen+len(token)))
	builder.WriteString(m.cspPolicyParts[0])
	for _, part := range m.cspPolicyParts[1:] {
		builder.WriteString("'nonce-")
		builder.WriteString(token)
		builder.WriteByte('\'')
		builder.WriteString(part)
	}
	return builder.String()
}

// acquireHeaderStripperWriter takes a pooled wrapper for w, selecting the flush-capable
// variant only when w supports flushing.
//
// Takes w (http.ResponseWriter) which is the writer to wrap.
// Takes stripServer (bool) which removes the Server header.
// Takes stripPoweredBy (bool) which removes the X-Powered-By header.
//
// Returns http.ResponseWriter which is ready for one request.
func acquireHeaderStripperWriter(w http.ResponseWriter, stripServer, stripPoweredBy bool) http.ResponseWriter {
	if daemon_dto.SupportsFlushing(w) {
		wrapped, ok := headerStripperFlusherWriterPool.Get().(*headerStripperFlusherWriter)
		if !ok {
			wrapped = &headerStripperFlusherWriter{}
		}
		wrapped.ResponseWriter = w
		wrapped.stripServer = stripServer
		wrapped.stripPoweredBy = stripPoweredBy
		wrapped.wroteHeader = false
		return wrapped
	}
	wrapped, ok := headerStripperWriterPool.Get().(*headerStripperWriter)
	if !ok {
		wrapped = &headerStripperWriter{}
	}
	wrapped.ResponseWriter = w
	wrapped.stripServer = stripServer
	wrapped.stripPoweredBy = stripPoweredBy
	wrapped.wroteHeader = false
	return wrapped
}

// releaseHeaderStripperWriter clears a wrapper and returns it to its pool. It is called
// once the handler has returned, after which net/http forbids any use of the writer.
//
// Takes wrapped (http.ResponseWriter) which is the wrapper acquired for the request.
func releaseHeaderStripperWriter(wrapped http.ResponseWriter) {
	switch typed := wrapped.(type) {
	case *headerStripperFlusherWriter:
		typed.ResponseWriter = nil
		headerStripperFlusherWriterPool.Put(typed)
	case *headerStripperWriter:
		typed.ResponseWriter = nil
		headerStripperWriterPool.Put(typed)
	}
}

// generateSecureToken creates a random token for CSP using crypto/rand.Text, providing
// 128 bits of cryptographic entropy encoded in the URL-safe base32 alphabet.
//
// Returns string which is a random CSP token.
func generateSecureToken() string {
	return rand.Text()
}
