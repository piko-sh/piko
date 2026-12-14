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

package analytics_collector_grpcpwk

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strconv"
	"strings"

	"google.golang.org/grpc"

	"piko.sh/piko/wdk/analytics"
	"piko.sh/piko/wdk/telemetry/telemetry_grpcpwk"
	"piko.sh/piko/wdk/useragent"
	"piko.sh/safeconv"
)

const (
	// collectorName identifies the collector in piko's analytics fan-out diagnostics.
	collectorName = "grpcpwk"

	// maxProperties bounds how many custom event properties travel per event, so attacker or
	// app influenced cardinality cannot exhaust the frame budget.
	maxProperties = 128

	// maxPropertyValueLen bounds each custom property value, so an oversized value cannot
	// exhaust the frame budget.
	maxPropertyValueLen = 1024

	// clientClassPrefix namespaces the properties derived from the User-Agent.
	clientClassPrefix = "client."

	// clientBrowserKey carries the browser family, e.g. "Chrome".
	clientBrowserKey = clientClassPrefix + "browser"

	// clientBrowserMajorKey carries the browser major version as a decimal string.
	clientBrowserMajorKey = clientClassPrefix + "browser_major"

	// clientOSKey carries the operating-system family, e.g. "macOS".
	clientOSKey = clientClassPrefix + "os"

	// clientDeviceKey carries the form factor: desktop, mobile, tablet or bot.
	clientDeviceKey = clientClassPrefix + "device"

	// propertiesDroppedKey marks an event whose properties hit the count cap; its value is
	// the number that were not sent.
	propertiesDroppedKey = clientClassPrefix + "properties_dropped"

	// propertiesTruncatedKey marks an event carrying at least one property value clipped to
	// maxPropertyValueLen; its value is the number of values shortened.
	propertiesTruncatedKey = clientClassPrefix + "properties_truncated"

	// propertiesReservedKey reports how many caller properties were dropped for naming the
	// framework's reserved prefix.
	propertiesReservedKey = clientClassPrefix + "properties_reserved"

	// maxPropertyMarkers is how many marker entries cappedProperties may append, and so how
	// many slots it holds back from the cap.
	maxPropertyMarkers = 3

	// clientBotKey marks a self-identified crawler.
	clientBotKey = clientClassPrefix + "bot"

	// maxClientClassProps is the largest number of properties userAgentClass can emit. It
	// sizes the slice; the caller's budget is reduced by the number actually derived.
	maxClientClassProps = 5
)

var (
	_ analytics.Collector = (*Collector)(nil)
)

// privacyPolicy controls how client-identifying fields are anonymised before streaming
// off-box. The default hashes the client IP and user agent, strips URL query strings, and
// omits the raw user id, mirroring the framework's GA4 collector.
type privacyPolicy struct {
	// hashClientIP reports whether the client IP is SHA-256 hashed before streaming.
	hashClientIP bool

	// hashUserAgent reports whether the user agent is SHA-256 hashed before streaming.
	hashUserAgent bool

	// stripURLQuery reports whether URL and referrer query strings are stripped off.
	stripURLQuery bool

	// sendUserID reports whether the raw user id is streamed rather than omitted.
	sendUserID bool

	// classifyUserAgent reports whether coarse client families are derived from the
	// User-Agent and shipped as reserved properties.
	classifyUserAgent bool
}

// Collector queues analytics events for the telemetry client.
type Collector struct {
	// client queues analytics events for delivery.
	client *telemetry_grpcpwk.Client

	// privacy is the anonymisation policy applied to each event before streaming.
	privacy privacyPolicy

	// ownsClient reports whether Close should drain and close client rather than flush.
	ownsClient bool
}

// Option configures a Collector's privacy policy.
type Option func(*Collector)

// Name reports the collector's identity.
//
// Returns string which is the collector name used in fan-out diagnostics.
func (*Collector) Name() string { return collectorName }

// Start enables streaming once and does nothing if the collector or client is nil.
func (c *Collector) Start(ctx context.Context) {
	if c == nil || c.client == nil {
		return
	}
	c.client.Start(ctx)
}

// Collect applies the privacy policy and queues a copy of the event without waiting.
//
// Takes e (*analytics.Event) which supplies the event and is never retained.
//
// Returns error which is always nil, even when the event is dropped.
func (c *Collector) Collect(ctx context.Context, e *analytics.Event) error {
	if c == nil || c.client == nil || e == nil {
		return nil
	}
	url, referrer := e.URL, e.Referrer
	if c.privacy.stripURLQuery {
		url, referrer = stripQuery(url), stripQuery(referrer)
	}
	userAgent := e.UserAgent
	if c.privacy.hashUserAgent {
		userAgent = hashPII(userAgent)
	}
	clientIP := e.ClientIP
	if c.privacy.hashClientIP {
		clientIP = hashPII(clientIP)
	}
	userID := ""
	if c.privacy.sendUserID {
		userID = e.UserID
	}
	ev := telemetry_grpcpwk.AnalyticsEvent{
		Kind:                  analyticsKind(e.Type),
		TimestampMilliseconds: e.Timestamp.UnixMilli(),
		Hostname:              e.Hostname,
		URL:                   url,
		Path:                  e.Path,
		MatchedPattern:        e.MatchedPattern,
		Method:                e.Method,
		StatusCode:            safeconv.IntToInt32(e.StatusCode),
		DurationMilliseconds:  e.Duration.Milliseconds(),
		Referrer:              referrer,
		UserAgent:             userAgent,
		ClientIP:              clientIP,
		Locale:                e.Locale,
		UserID:                userID,
		ActionName:            e.ActionName,
		EventName:             e.EventName,
		RevenueAmount:         "",
		RevenueCurrency:       "",
		Properties:            nil,
	}
	if e.Revenue != nil {
		if code, err := e.Revenue.CurrencyCode(); err == nil {
			if num, err := e.Revenue.Number(); err == nil {
				ev.RevenueAmount = num
				ev.RevenueCurrency = code
			}
		}
	}

	derived := c.userAgentClass(e.UserAgent)
	ev.Properties = append(cappedProperties(e.Properties, maxProperties-len(derived)), derived...)
	c.client.AddAnalytics(ctx, ev)
	return nil
}

// Flush queues the current partial batch.
//
// Returns error which wraps any failure from the underlying client flush.
func (c *Collector) Flush(ctx context.Context) error {
	if c == nil || c.client == nil {
		return nil
	}
	if err := c.client.Flush(ctx); err != nil {
		return fmt.Errorf("analytics_collector_grpcpwk: flush: %w", err)
	}
	return nil
}

// Close drains and closes an owned client or flushes a shared client.
//
// Returns error which wraps any failure to close or flush the client.
func (c *Collector) Close(ctx context.Context) error {
	if c == nil || c.client == nil {
		return nil
	}
	if c.ownsClient {
		if err := c.client.Close(ctx); err != nil {
			return fmt.Errorf("analytics_collector_grpcpwk: close: %w", err)
		}
		return nil
	}
	if err := c.client.Flush(ctx); err != nil {
		return fmt.Errorf("analytics_collector_grpcpwk: flush on close: %w", err)
	}
	return nil
}

// userAgentClass derives browser, operating system, device and bot properties.
//
// Takes rawUserAgent (string) which supplies the unhashed User-Agent header.
//
// Returns []telemetry_grpcpwk.KeyValue which holds the available properties, or nil when
// classification is disabled or yields no details.
func (c *Collector) userAgentClass(rawUserAgent string) []telemetry_grpcpwk.KeyValue {
	if !c.privacy.classifyUserAgent || rawUserAgent == "" {
		return nil
	}
	class := useragent.Classify(rawUserAgent)
	out := make([]telemetry_grpcpwk.KeyValue, 0, maxClientClassProps)

	for _, candidate := range [...]telemetry_grpcpwk.KeyValue{
		{Key: clientBrowserKey, Value: class.Browser},
		{Key: clientBrowserMajorKey, Value: class.BrowserMajor},
		{Key: clientOSKey, Value: class.OS},
		{Key: clientDeviceKey, Value: class.Device},
	} {
		if candidate.Value == "" {
			continue
		}
		value, _ := telemetry_grpcpwk.TruncateUTF8(candidate.Value, maxPropertyValueLen)
		out = append(out, telemetry_grpcpwk.KeyValue{Key: candidate.Key, Value: value})
	}
	if class.Bot {
		out = append(out, telemetry_grpcpwk.KeyValue{Key: clientBotKey, Value: "true"})
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// WithRawClientIP includes the original client IP in analytics events.
//
// Returns Option which disables the default SHA-256 hashing of client IPs.
func WithRawClientIP() Option { return func(c *Collector) { c.privacy.hashClientIP = false } }

// WithRawUserAgent includes the original User-Agent header in analytics events.
//
// Returns Option which disables the default SHA-256 hashing of user agents.
func WithRawUserAgent() Option { return func(c *Collector) { c.privacy.hashUserAgent = false } }

// WithURLQuery keeps query strings and fragments in event URLs and referrers.
//
// These fields can contain personal information or access tokens.
//
// Returns Option which disables URL and referrer stripping.
func WithURLQuery() Option { return func(c *Collector) { c.privacy.stripURLQuery = false } }

// WithUserID includes the raw user ID in analytics events.
//
// Returns Option which enables a field omitted by default.
func WithUserID() Option { return func(c *Collector) { c.privacy.sendUserID = true } }

// WithoutUserAgentClass disables browser, operating system, device and bot
// classification.
//
// Returns Option which omits the derived "client." properties.
func WithoutUserAgentClass() Option {
	return func(c *Collector) { c.privacy.classifyUserAgent = false }
}

// New creates an analytics collector that flushes the shared client on Close.
//
// Takes client (*telemetry_grpcpwk.Client) which the caller owns and closes.
// Takes opts (...Option) which override the default privacy policy.
//
// Returns *Collector which forwards events through client.
func New(client *telemetry_grpcpwk.Client, opts ...Option) *Collector {
	c := &Collector{client: client, privacy: defaultPrivacy(), ownsClient: false}
	for _, opt := range opts {
		if opt != nil {
			opt(c)
		}
	}
	return c
}

// Dial creates an analytics collector with the default privacy policy.
//
// Takes target (string) which identifies the telemetry endpoint.
// Takes config (telemetry_grpcpwk.Config) which configures the telemetry client.
// Takes dialOpts (...grpc.DialOption) which configure the gRPC connection.
//
// Returns *Collector which drains and closes its own client on Close.
// Returns error which wraps the client creation failure.
func Dial(target string, config telemetry_grpcpwk.Config, dialOpts ...grpc.DialOption) (*Collector, error) {
	client, err := telemetry_grpcpwk.Dial(target, config, dialOpts...)
	if err != nil {
		return nil, fmt.Errorf("analytics_collector_grpcpwk: dial %q: %w", target, err)
	}
	return &Collector{client: client, privacy: defaultPrivacy(), ownsClient: true}, nil
}

// defaultPrivacy selects the fields sent by default in analytics events.
//
// Returns privacyPolicy which hashes IPs and user agents, omits user IDs, strips URL
// queries and fragments, and includes client classifications.
func defaultPrivacy() privacyPolicy {
	return privacyPolicy{
		hashClientIP:      true,
		hashUserAgent:     true,
		stripURLQuery:     true,
		sendUserID:        false,
		classifyUserAgent: true,
	}
}

// hashPII derives a stable identifier for an IP address or User-Agent header.
//
// Takes s (string) which contains the original IP address or header.
//
// Returns string which is the hexadecimal SHA-256 digest, or "" when s is empty.
func hashPII(s string) string {
	if s == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// stripQuery drops the query string and fragment from a URL, keeping the path.
//
// Takes u (string) which is the URL to strip.
//
// Returns string which is the URL with any query string and fragment removed.
func stripQuery(u string) string {
	if i := strings.IndexAny(u, "?#"); i >= 0 {
		return u[:i]
	}
	return u
}

// cappedProperties limits custom event properties and counts omissions.
//
// Keys starting with "client." are reserved. Map order determines which other properties
// fit. Values are shortened at rune boundaries to maxPropertyValueLen.
//
// Takes properties (map[string]string) which supplies the event properties.
// Takes limit (int) which includes three slots for counts of dropped, truncated and
// reserved properties.
//
// Returns []telemetry_grpcpwk.KeyValue which holds properties and nonzero counts, or nil
// when properties is empty or limit is non-positive.
func cappedProperties(properties map[string]string, limit int) []telemetry_grpcpwk.KeyValue {
	if len(properties) == 0 || limit <= 0 {
		return nil
	}
	out := make([]telemetry_grpcpwk.KeyValue, 0, min(len(properties), limit))
	dropped, truncated, reserved := 0, 0, 0

	for key, value := range properties {
		if strings.HasPrefix(key, clientClassPrefix) {
			reserved++

			continue
		}

		if len(out) >= limit-maxPropertyMarkers {
			dropped++

			continue
		}

		clipped, wasTruncated := telemetry_grpcpwk.TruncateUTF8(value, maxPropertyValueLen)
		if wasTruncated {
			truncated++
		}
		out = append(out, telemetry_grpcpwk.KeyValue{Key: key, Value: clipped})
	}

	if dropped > 0 {
		out = append(out, telemetry_grpcpwk.KeyValue{
			Key: propertiesDroppedKey, Value: strconv.Itoa(dropped),
		})
	}
	if truncated > 0 {
		out = append(out, telemetry_grpcpwk.KeyValue{
			Key: propertiesTruncatedKey, Value: strconv.Itoa(truncated),
		})
	}

	if reserved > 0 {
		out = append(out, telemetry_grpcpwk.KeyValue{
			Key: propertiesReservedKey, Value: strconv.Itoa(reserved),
		})
	}

	return out
}

// analyticsKind maps an analytics event type to the wire event kind.
//
// Takes eventType (analytics.EventType) which is the event type to map.
//
// Returns telemetry_grpcpwk.AnalyticsKind which is the matching kind, or
// AnalyticsKindUnspecified for an unknown type.
func analyticsKind(eventType analytics.EventType) telemetry_grpcpwk.AnalyticsKind {
	switch eventType {
	case analytics.EventPageView:
		return telemetry_grpcpwk.AnalyticsKindPageView
	case analytics.EventAction:
		return telemetry_grpcpwk.AnalyticsKindAction
	case analytics.EventCustom:
		return telemetry_grpcpwk.AnalyticsKindCustom
	default:
		return telemetry_grpcpwk.AnalyticsKindUnspecified
	}
}
