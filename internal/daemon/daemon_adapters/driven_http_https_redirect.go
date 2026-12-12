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

package daemon_adapters

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"strings"

	"piko.sh/piko/internal/security/security_adapters"
	"piko.sh/piko/internal/security/security_domain"
)

const (
	// maxRedirectHostLength allows a 253-character DNS name followed by a colon and a
	// five-digit port.
	maxRedirectHostLength = 253 + 1 + 5

	// maxDNSNameLength is the longest DNS name accepted as a redirect host.
	maxDNSNameLength = 253

	// maxDNSLabelLength is the longest single label of a DNS name.
	maxDNSLabelLength = 63

	// ipv6OpenBracket opens a bracketed IPv6 address in a host.
	ipv6OpenBracket = "["

	// ipv6CloseBracket closes a bracketed IPv6 address in a host.
	ipv6CloseBracket = "]"
)

var (
	// errInvalidPublicDomain is returned when the configured public domain is not a valid
	// host or host:port.
	errInvalidPublicDomain = errors.New("public domain is not a valid host or host:port")
)

// httpsRedirect is the handler newHTTPSRedirectMiddleware wraps around the next handler.
type httpsRedirect struct {
	// next serves requests that already use HTTPS.
	next http.Handler

	// extractor decides whether the peer is a trusted proxy, or is nil to honour forwarding
	// headers from any peer.
	extractor security_domain.ClientIPExtractor

	// fixedHost is the host every redirect targets, or empty to use the request's Host.
	fixedHost string
}

// ServeHTTP passes HTTPS requests to the next handler and redirects the rest.
//
// Takes w (http.ResponseWriter) which receives the redirect or error.
// Takes r (*http.Request) which is the incoming request.
func (h *httpsRedirect) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if requestIsHTTPS(r, h.extractor) {
		h.next.ServeHTTP(w, r)
		return
	}

	host, ok := h.redirectHost(r)
	if !ok {
		http.Error(w, "invalid or missing Host header", http.StatusBadRequest)
		return
	}

	status := http.StatusPermanentRedirect
	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		status = http.StatusMovedPermanently
	}
	w.Header().Set("Location", "https://"+host+r.URL.RequestURI())
	w.WriteHeader(status)
}

// redirectHost picks the host a redirect targets.
//
// Takes r (*http.Request) which is the request being redirected.
//
// Returns string which is the configured public domain, or the request's Host when no
// public domain applies.
// Returns bool which is false when the request's Host is needed but is missing or
// malformed.
func (h *httpsRedirect) redirectHost(r *http.Request) (string, bool) {
	if h.fixedHost != "" {
		return h.fixedHost, true
	}
	if !isValidRedirectHost(r.Host) {
		return "", false
	}
	return r.Host, true
}

// newHTTPSRedirectMiddleware builds middleware that redirects plain HTTP requests to the
// same path over HTTPS.
//
// TLS or an HTTPS forwarding header identifies an HTTPS request. The middleware
// recognises X-Forwarded-Proto, Forwarded (proto=https) and X-Forwarded-Ssl: on. When
// trusted proxies are configured, only their headers count. Without that restriction,
// headers from any peer count. GET and HEAD receive HTTP 301. Other methods receive HTTP
// 308 to preserve the method and body.
//
// The redirect targets the public domain when one is configured and is not a loopback
// host, so a forged Host header cannot steer the cacheable redirect elsewhere. Otherwise
// it targets the request's Host, which must be a well-formed host or host:port. A plain
// HTTP request with no usable host receives 400 Bad Request and is never served.
//
// Takes trustedProxies ([]string) which lists the CIDR ranges or addresses of proxies
// whose forwarding headers are believed.
// Takes publicDomain (string) which is the configured public host or host:port, or empty.
//
// Returns func(http.Handler) http.Handler which wraps the next handler with the redirect.
// Returns error when a trusted proxy entry is not a valid CIDR or IP address, or the
// public domain is not a valid host or host:port.
func newHTTPSRedirectMiddleware(trustedProxies []string, publicDomain string) (func(http.Handler) http.Handler, error) {
	var extractor security_domain.ClientIPExtractor
	if len(trustedProxies) > 0 {
		var err error
		extractor, err = security_adapters.NewTrustedProxyIPExtractor(trustedProxies, false)
		if err != nil {
			return nil, fmt.Errorf("creating HTTPS redirect proxy check: %w", err)
		}
	}

	fixedHost, err := redirectHostFromPublicDomain(publicDomain)
	if err != nil {
		return nil, err
	}

	return func(next http.Handler) http.Handler {
		return &httpsRedirect{next: next, extractor: extractor, fixedHost: fixedHost}
	}, nil
}

// redirectHostFromPublicDomain returns the host that every redirect targets, taken from
// the configured public domain.
//
// A loopback public domain such as the built-in localhost default is ignored, because a
// redirect to it could never reach the server from another machine.
//
// Takes publicDomain (string) which is the configured public host or host:port, or empty.
//
// Returns string which is the redirect host, or empty when redirects use the request's
// Host.
// Returns error when the public domain is set but is not a valid host or host:port.
func redirectHostFromPublicDomain(publicDomain string) (string, error) {
	if publicDomain == "" {
		return "", nil
	}
	if !isValidRedirectHost(publicDomain) {
		return "", fmt.Errorf("%w: %q", errInvalidPublicDomain, publicDomain)
	}
	if isLoopbackHost(publicDomain) {
		return "", nil
	}
	return publicDomain, nil
}

// requestIsHTTPS reports whether the client reached the server over HTTPS, either
// directly or through a TLS-terminating reverse proxy.
//
// Takes r (*http.Request) which is the incoming request.
// Takes extractor (security_domain.ClientIPExtractor) which decides whether the peer is a
// trusted proxy, or nil to honour forwarding headers from any peer.
//
// Returns bool which is true when the original request used HTTPS.
func requestIsHTTPS(r *http.Request, extractor security_domain.ClientIPExtractor) bool {
	trustForwarding := true
	if extractor != nil {
		_, trustForwarding = extractor.ResolveClient(r)
	}
	return isHTTPSRequest(r, trustForwarding)
}

// isHTTPSRequest reports whether the client connected over HTTPS.
//
// The HTTPS redirect and canonical URL use the same rule. A request that reaches the
// server over TLS counts as HTTPS. For trusted proxies, X-Forwarded-Proto, the Forwarded
// proto= parameter and X-Forwarded-Ssl can also indicate HTTPS.
//
// Takes r (*http.Request) which is the incoming request.
// Takes trustForwarding (bool) which is true when forwarding headers come from a trusted
// proxy.
//
// Returns bool which is true when the original request used HTTPS.
func isHTTPSRequest(r *http.Request, trustForwarding bool) bool {
	if r.TLS != nil {
		return true
	}
	if !trustForwarding {
		return false
	}
	if proto := r.Header.Get("X-Forwarded-Proto"); proto != "" {
		first, _, _ := strings.Cut(proto, ",")
		return strings.EqualFold(strings.TrimSpace(first), "https")
	}
	if forwarded := r.Header.Get("Forwarded"); forwarded != "" {
		return forwardedProtoIsHTTPS(forwarded)
	}
	return strings.EqualFold(r.Header.Get("X-Forwarded-Ssl"), "on")
}

// forwardedProtoIsHTTPS reads the proto parameter of the first element of an RFC 7239
// Forwarded header.
//
// Takes forwarded (string) which is the Forwarded header value.
//
// Returns bool which is true when the first element carries proto=https.
func forwardedProtoIsHTTPS(forwarded string) bool {
	first, _, _ := strings.Cut(forwarded, ",")
	for pair := range strings.SplitSeq(first, ";") {
		key, value, ok := strings.Cut(strings.TrimSpace(pair), "=")
		if ok && strings.EqualFold(key, "proto") {
			return strings.EqualFold(strings.Trim(value, `"`), "https")
		}
	}
	return false
}

// isValidRedirectHost reports whether host is a well-formed host or host:port, where the
// host is a DNS name, an IPv4 address or a bracketed IPv6 address and the port is a
// decimal number from 1 to 65535.
//
// Takes host (string) which is the candidate host, such as a Host header value.
//
// Returns bool which is true when the host is safe to place in a redirect URL.
func isValidRedirectHost(host string) bool {
	if host == "" || len(host) > maxRedirectHostLength {
		return false
	}

	name, port, hasPort := splitRedirectHost(host)
	if hasPort && !isValidPort(port) {
		return false
	}

	if bracketed, isBracketed := strings.CutPrefix(name, ipv6OpenBracket); isBracketed {
		inner, ok := strings.CutSuffix(bracketed, ipv6CloseBracket)
		ip := net.ParseIP(inner)
		return ok && ip != nil && ip.To4() == nil
	}
	if ip := net.ParseIP(name); ip != nil {
		return ip.To4() != nil
	}
	return isValidDNSName(name)
}

// splitRedirectHost separates a host[:port] value into its host and port.
//
// Takes host (string) which is the host[:port] value.
//
// Returns name (string) which is the host part, keeping IPv6 brackets.
// Returns port (string) which is the port part, or empty.
// Returns hasPort (bool) which is true when a port separator was present.
func splitRedirectHost(host string) (name, port string, hasPort bool) {
	colon := strings.LastIndexByte(host, ':')
	if colon < 0 || strings.HasSuffix(host, ipv6CloseBracket) {
		return host, "", false
	}
	if strings.HasPrefix(host, ipv6OpenBracket) && !strings.HasSuffix(host[:colon], ipv6CloseBracket) {
		return host, "", false
	}
	return host[:colon], host[colon+1:], true
}

// isValidPort reports whether port is a decimal TCP port from 1 to 65535.
//
// Takes port (string) which is the candidate port.
//
// Returns bool which is true for a valid port.
func isValidPort(port string) bool {
	if port == "" || strings.TrimLeft(port, "0123456789") != "" {
		return false
	}
	value, err := strconv.ParseUint(port, 10, 16)
	return err == nil && value > 0
}

// isValidDNSName reports whether name is a DNS host name made of letters, digits, hyphens
// and underscores, with labels of 1 to 63 characters that neither start nor end with a
// hyphen.
//
// Takes name (string) which is the candidate host name.
//
// Returns bool which is true for a well-formed name.
func isValidDNSName(name string) bool {
	if name == "" || len(name) > maxDNSNameLength {
		return false
	}
	for label := range strings.SplitSeq(name, ".") {
		if label == "" || len(label) > maxDNSLabelLength ||
			label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for index := range len(label) {
			if !isDNSLabelByte(label[index]) {
				return false
			}
		}
	}
	return true
}

// isDNSLabelByte reports whether b may appear in a DNS label.
//
// Takes b (byte) which is the character to check.
//
// Returns bool which is true for an ASCII letter, digit, hyphen or underscore.
func isDNSLabelByte(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') ||
		(b >= '0' && b <= '9') || b == '-' || b == '_'
}

// isLoopbackHost reports whether a validated host[:port] names the local machine.
//
// Takes host (string) which is a host or host:port that passed isValidRedirectHost.
//
// Returns bool which is true for localhost, a *.localhost name or a loopback address.
func isLoopbackHost(host string) bool {
	name, _, _ := splitRedirectHost(host)
	name = strings.TrimSuffix(strings.TrimPrefix(name, ipv6OpenBracket), ipv6CloseBracket)
	lower := strings.ToLower(name)
	if lower == "localhost" || strings.HasSuffix(lower, ".localhost") {
		return true
	}
	ip := net.ParseIP(name)
	return ip != nil && ip.IsLoopback()
}
