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
	"fmt"
	"time"

	"piko.sh/periwinkle/wire"
)

func fullBatch() *Batch {
	return &Batch{
		SiteID:             "site-42",
		APIKey:             "delivery-key",
		Source:             "pod-7",
		SentAtMilliseconds: 1_700_000_000_000,
		Sequence:           9,
		Analytics: []AnalyticsEvent{{
			Kind:                  AnalyticsKindPageView,
			TimestampMilliseconds: 1_700_000_000_111,
			Hostname:              "example.com",
			URL:                   "https://example.com/blog/post?utm=x",
			Path:                  "/blog/post",
			MatchedPattern:        "/blog/{slug}",
			Method:                "GET",
			StatusCode:            200,
			DurationMilliseconds:  37,
			Referrer:              "https://news.example",
			UserAgent:             "Mozilla/5.0",
			ClientIP:              "203.0.113.9",
			Locale:                "en-GB",
			UserID:                "u-1",
			ActionName:            "view",
			EventName:             "page_view",
			RevenueAmount:         "29.99",
			RevenueCurrency:       "GBP",
			Properties:            []KeyValue{{Key: "plan", Value: "pro"}, {Key: "ref", Value: "twitter"}},
		}},
		Watchdog: []WatchdogEvent{{
			EventType:             "heap_threshold_exceeded",
			Priority:              3,
			Message:               "heap above threshold",
			TimestampMilliseconds: 1_700_000_000_222,
			Fields:                []Field{{Key: "heap_bytes", Value: new(wire.IntValue(1048576))}},
		}},
		Logs: []LogLine{{
			TimestampMilliseconds: 1_700_000_000_333,
			Level:                 LogLevelError,
			Logger:                "http",
			Message:               "request failed",
			TraceID:               "trace-1",
			SpanID:                "span-1",
			Fields:                []Field{{Key: "status", Value: new(wire.IntValue(500))}, {Key: "request", Value: new(wire.MapValue(map[string]wire.Value{"method": wire.StringValue("GET"), "slow": wire.BoolValue(true)}))}, {Key: "absent"}},
		}},
		Spans: []Span{{
			TraceID:              "trace-1",
			SpanID:               "span-2",
			ParentID:             "span-1",
			Service:              "api",
			Operation:            "GET /blog",
			Kind:                 SpanKindServer,
			StartMilliseconds:    1_700_000_000_444,
			DurationMicroseconds: 12_345,
			Status:               OutcomeOk,
			Attributes:           []Field{{Key: "http.method", Value: new(wire.StringValue("GET"))}, {Key: "http.ratio", Value: new(wire.FloatValue(0.5))}, {Key: "started", Value: new(wire.TimeValue(time.UnixMilli(1_700_000_000_000).In(time.FixedZone("", 3600))))}},
		}},
		Metrics: []MetricPoint{{
			Name:                  "request.duration",
			Kind:                  MetricKindHistogram,
			TimestampMilliseconds: 1_700_000_000_555,
			Value:                 42.5,
			Unit:                  "ms",
			Labels:                []KeyValue{{Key: "route", Value: "/blog"}},
		}},
		Errors: []ErrorEvent{{
			Fingerprint:           "fp-abc",
			Type:                  "panic",
			Value:                 "nil pointer dereference",
			Culprit:               "handlers.Blog",
			Level:                 LogLevelError,
			LevelName:             "ERROR+4",
			TimestampMilliseconds: 1_700_000_000_666,
			Release:               "v1.2.3",
			Environment:           "production",
			UserID:                "u-1",
			Handled:               true,
			Stack:                 []string{"main.main()", "\t/app/main.go:12 +0x1d"},
			Breadcrumbs:           []Breadcrumb{{TimestampMilliseconds: 1_700_000_000_000, Category: "ui", Message: "clicked", Level: LogLevelInfo}},
			Context:               []Field{{Key: "feature", Value: new(wire.StringValue("blog"))}, {Key: "feature", Value: new(wire.ListValue(wire.IntValue(1), wire.IntValue(2)))}},
		}},
		Profiles: []ProfileMetadata{{
			ProfileType:           "heap",
			TimestampMilliseconds: 1_700_000_000_777,
			Reason:                "threshold",
			SizeBytes:             6,
			ContentEncoding:       "gzip",
			BlobReference:         "s3://bucket/profiles/heap-1",
			Fields:                []KeyValue{{Key: "goroutines", Value: "120"}},
			Blob:                  []byte{0x1f, 0x8b, 0x08, 0x00, 0x01, 0x02},
		}},
		Workers: []WorkerEvent{{
			EventID:               "we-1",
			RunID:                 "run-9",
			ParentID:              "chain-3",
			Category:              "attempt",
			Queue:                 "emails",
			Worker:                "worker-2",
			Status:                WorkerStatusFailed,
			Attempt:               2,
			TimestampMilliseconds: 1_700_000_000_888,
			DurationMilliseconds:  1_234,
			Error:                 "smtp: connection refused",
			Attributes:            []KeyValue{{Key: "job", Value: "send_welcome"}, {Key: "payload_bytes", Value: "512"}},
		}},
		QueryStatistics: []QueryStatistic{{
			Connection:            "primary",
			Statement:             "SELECT * FROM users WHERE id = ?",
			Operation:             "select",
			Status:                OutcomeError,
			Error:                 "context deadline exceeded",
			TimestampMilliseconds: 1_700_000_000_999,
			DurationMilliseconds:  87,
			Rows:                  3,
			Calls:                 5,
			Attributes:            []KeyValue{{Key: "table", Value: "users"}, {Key: "index", Value: "users_pkey"}},
		}},
		Emails: []EmailEvent{{
			MessageID:             "msg-77",
			Provider:              "ses",
			Template:              "welcome",
			Recipient:             "user@example.com",
			Subject:               "Welcome aboard",
			Event:                 "bounced",
			Status:                OutcomeError,
			Error:                 "550 mailbox unavailable",
			TimestampMilliseconds: 1_700_000_001_000,
			Attributes:            []KeyValue{{Key: "bounce_type", Value: "hard"}, {Key: "smtp_code", Value: "550"}},
		}},
	}
}

func hexID(prefix string, n, width int) string {
	return fmt.Sprintf("%s%0*x", prefix, width, n*2654435761)
}

func benchBatch(logs, spans, metrics, analytics, queries, errs, workers, emails, profiles int, blobBytes int) *Batch {
	const t0 = int64(1765500000000)
	routes := []string{"/", "/blog/{slug}", "/products/{id}", "/api/cart", "/account/settings", "/search"}
	operations := []string{"http.request", "render.page", "db.query", "cache.get", "action.call"}
	loggers := []string{"piko/http", "piko/render", "piko/registry", "app/orders", "app/cart"}
	levels := []LogLevel{LogLevelInfo, LogLevelInfo, LogLevelInfo, LogLevelDebug, LogLevelWarn, LogLevelError}
	bt := &Batch{
		SiteID: "site_01JFZ8K3V9Q2", APIKey: "pk_live_5f2b9c1e0a7d4e3b8c6a1f0e9d8c7b6a", Source: "piko",
		InstanceID: "web-7c9f8d6b5-x2kqz", Hostname: "ip-10-0-12-34.eu-west-2.compute.internal",
		ServiceName: "storefront", ServiceVersion: "v1.42.0-0.20261201123456-abcdef123456",
		Environment: "production", Region: "eu-west-2", SentAtMilliseconds: t0, Sequence: 1234, StartedAtMilliseconds: t0 - 86400000, PID: 4242,
	}
	for i := range logs {
		r := routes[i%len(routes)]
		bt.Logs = append(bt.Logs, LogLine{
			TimestampMilliseconds: t0 + int64(i), Level: levels[i%len(levels)], Logger: loggers[i%len(loggers)],
			Message: fmt.Sprintf("handled request %s in %dms for user %d", r, 3+i%40, 1000+i),
			TraceID: hexID("", i/4, 32), SpanID: hexID("", i, 16),
			Fields: []Field{StringField("route", r), {Key: "status", Value: new(wire.IntValue(200))}, StringField("request_id", hexID("req_", i, 12))},
		})
	}
	for i := range spans {
		bt.Spans = append(bt.Spans, Span{
			TraceID: hexID("", i/4, 32), SpanID: hexID("", i+1, 16), ParentID: hexID("", i/4, 16),
			Service: "storefront", Operation: operations[i%len(operations)], Kind: SpanKindServer, StartMilliseconds: t0 + int64(i),
			DurationMicroseconds: int64(150 + i*37%9000), Status: OutcomeOk,
			Attributes: []Field{StringField("http.route", routes[i%len(routes)]), StringField("http.method", "GET"), {Key: "http.status_code", Value: new(wire.IntValue(200))}},
		})
	}
	for i := range metrics {
		bt.Metrics = append(bt.Metrics, MetricPoint{
			Name: []string{"http.server.duration", "db.client.connections", "runtime.go.mem.heap_alloc", "cache.hits"}[i%4],
			Kind: MetricKindGauge, TimestampMilliseconds: t0, Value: float64(i) * 1.25, Unit: "ms",
			Labels: []KeyValue{{Key: "service", Value: "storefront"}, {Key: "route", Value: routes[i%len(routes)]}},
		})
	}
	for i := range analytics {
		bt.Analytics = append(bt.Analytics, AnalyticsEvent{
			Kind: AnalyticsKindPageView, TimestampMilliseconds: t0 + int64(i), Hostname: "shop.example.com",
			URL: "https://shop.example.com" + routes[i%len(routes)] + "?utm_source=newsletter", Path: routes[i%len(routes)],
			MatchedPattern: routes[i%len(routes)], Method: "GET", StatusCode: 200, DurationMilliseconds: int64(12 + i%50),
			Referrer: "https://www.google.com/", UserAgent: "Mozilla/5.0 (Macintosh; Intel Mac OS X 14_5) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.5 Safari/605.1.15",
			ClientIP: hexID("h_", i%17, 16), Locale: "en-GB", UserID: hexID("u_", i%9, 8),
			Properties: []KeyValue{{Key: "ab_bucket", Value: "control"}},
		})
	}
	for i := range queries {
		bt.QueryStatistics = append(bt.QueryStatistics, QueryStatistic{
			Connection: "primary", Statement: "SELECT id, name, price_minor, currency FROM products WHERE category_id = $1 ORDER BY name LIMIT $2",
			Operation: "SELECT", Status: OutcomeOk, TimestampMilliseconds: t0, DurationMilliseconds: int64(i % 30), Rows: int64(i * 3), Calls: int64(1 + i%5),
			Attributes: []KeyValue{{Key: "db.system", Value: "postgresql"}},
		})
	}
	for i := range errs {
		bt.Errors = append(bt.Errors, ErrorEvent{
			Fingerprint: hexID("", i%3, 16), Type: "*errors.errorString", Value: "context deadline exceeded",
			Culprit: "app/orders.(*Service).Checkout", Level: LogLevelError, TimestampMilliseconds: t0, Release: "v1.42.0",
			Environment: "production", Handled: true,
			Stack:       []string{"app/orders.(*Service).Checkout()", "\torders/service.go:212", "piko.sh/piko/internal/action.(*Dispatcher).Call()", "\taction/dispatcher.go:98"},
			Breadcrumbs: []Breadcrumb{{TimestampMilliseconds: t0, Category: "http", Message: "POST /api/cart", Level: LogLevelInfo}},
			Context:     []Field{StringField("route", "/api/cart")},
		})
	}
	for i := range workers {
		bt.Workers = append(bt.Workers, WorkerEvent{
			EventID: hexID("ev_", i, 12), RunID: hexID("run_", i/2, 12), Category: "job", Queue: "default", Worker: "send_receipt",
			Status: WorkerStatusComplete, Attempt: 1, TimestampMilliseconds: t0, DurationMilliseconds: 88, Attributes: []KeyValue{{Key: "priority", Value: "normal"}},
		})
	}
	for i := range emails {
		bt.Emails = append(bt.Emails, EmailEvent{
			MessageID: hexID("msg_", i, 16), Provider: "ses", Template: "order_receipt", Recipient: hexID("r_", i, 12),
			Subject: "Your order has shipped", Event: "delivered", Status: OutcomeOk, TimestampMilliseconds: t0,
			Attributes: []KeyValue{{Key: "region", Value: "eu-west-2"}},
		})
	}
	for i := range profiles {
		blob := make([]byte, blobBytes)
		for j := range blob {
			blob[j] = byte(j*31 + i)
		}
		bt.Profiles = append(bt.Profiles, ProfileMetadata{
			ProfileType: "heap", TimestampMilliseconds: t0, Reason: "watchdog.heap_threshold", SizeBytes: int64(blobBytes),
			ContentEncoding: "gzip", Fields: []KeyValue{{Key: "heap_inuse", Value: "734003200"}}, Blob: blob,
		})
	}
	return bt
}

type telemetryCase struct {
	batch *Batch
	name  string
}

func telemetryCases() []telemetryCase {
	return []telemetryCase{
		{name: "Small8", batch: benchBatch(4, 2, 2, 0, 0, 0, 0, 0, 0, 0)},
		{name: "Mixed256", batch: benchBatch(100, 80, 40, 20, 8, 4, 2, 2, 0, 0)},
		{name: "Profile256KiB", batch: benchBatch(10, 10, 4, 0, 0, 0, 0, 0, 1, 256<<10)},
	}
}
