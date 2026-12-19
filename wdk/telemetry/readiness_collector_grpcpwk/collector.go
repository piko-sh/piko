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

package readiness_collector_grpcpwk

import (
	"cmp"
	"context"
	"fmt"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"time"

	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/piko/wdk/clock"
	"piko.sh/piko/wdk/telemetry/readiness"
	"piko.sh/piko/wdk/telemetry/telemetry_grpcpwk"
)

const (
	// DefaultInterval is the sampling cadence when none is supplied.
	DefaultInterval = 15 * time.Second

	// kindDependency identifies readiness samples in the metric stream.
	kindDependency = telemetry_grpcpwk.MetricKindDependency

	// unitMilliseconds is the latency unit every dependency sample carries.
	unitMilliseconds = "ms"

	// labelStatus is the label key carrying the normalised health status.
	labelStatus = "status"

	// labelMessage is the label key carrying the dependency's human-readable message.
	labelMessage = "message"

	// labelIcon is the label key carrying the derived icon hint.
	labelIcon = "icon"

	// statusHealthy is the normalised status for a healthy dependency.
	statusHealthy = "healthy"

	// statusDegraded is the normalised status for a degraded dependency.
	statusDegraded = "degraded"

	// statusDown is the normalised status for an unhealthy (or unrecognised) dependency.
	// piko's UNHEALTHY maps here deliberately: the sink keys on healthy/degraded/down.
	statusDown = "down"

	// maxDependencies limits the number of dependencies emitted in one readiness sample.
	maxDependencies = 256

	// maxStringLen bounds the Name and message label bytes per sample so off-box strings
	// stay within the wire frame's per-string budget.
	maxStringLen = 1024

	// defaultIcon is used when a dependency name matches no known icon hint.
	defaultIcon = "box"

	// maxInfoEntriesPerDep caps how many provider info labels one dependency contributes per
	// sample.
	//
	// With the 3 reserved labels (status/message/icon) this keeps a dependency at ~19
	// labels, well under the downstream sink's maxAttrPairs cap, so its order-dependent
	// truncation never severs an info subset we meant to keep. dep.Info is sorted BEFORE
	// this cap, so the kept subset is stable tick to tick.
	maxInfoEntriesPerDep = 16

	// maxInfoValueLen bounds each info label value's bytes (UTF-8 safe) so a verbose
	// provider value cannot blow the wire frame's per-string budget.
	maxInfoValueLen = 256

	// labelInfoPrefix is the key prefix every provider info label carries, namespacing it as
	// "info.<section>.<key>" so the sink can separate provider detail from reserved labels.
	labelInfoPrefix = "info."

	// labelInfoDropped is the label key carrying the number of provider info entries dropped
	// when a dependency's info exceeds maxInfoEntriesPerDep, so the truncation is observable
	// downstream rather than silent.
	labelInfoDropped = "info.dropped"
)

var (
	// iconHints lists dependency name fragments in order of precedence for icon selection.
	iconHints = []iconHint{
		{substring: "database", icon: "database"},
		{substring: "postgres", icon: "database"},
		{substring: "sql", icon: "database"},
		{substring: "db", icon: "database"},
		{substring: "redis", icon: "zap"},
		{substring: "cache", icon: "zap"},
		{substring: "http", icon: "globe"},
		{substring: "api", icon: "globe"},
	}
)

// Runtime samples Piko's readiness tree and queues one metric per sampled dependency.
type Runtime struct {
	// client queues readiness samples for delivery.
	client *telemetry_grpcpwk.Client

	// probe is the public readiness seam sampled on each tick.
	probe readiness.Probe

	// clock supplies timestamps and the sampling ticker for deterministic testing.
	clock clock.Clock

	// interval is the cadence between successive samples.
	interval time.Duration
}

// Option configures a Runtime.
type Option func(*Runtime)

// iconHint maps a lowercase fragment of a dependency name to an icon.
type iconHint struct {
	// substring is the lowercase dependency-name fragment that triggers this hint.
	substring string

	// icon is the icon emitted when substring is found in a dependency's name.
	icon string
}

// NewReadiness creates a collector for a shared telemetry client.
//
// Cancel the context passed to Run to stop sampling. Close neither flushes nor closes the
// shared client.
//
// Takes client (*telemetry_grpcpwk.Client) which the caller owns and closes.
// Takes probe (readiness.Probe) which supplies dependency health.
// Takes interval (time.Duration) which defaults to 15 seconds when non-positive.
// Takes opts (...Option) which configure the collector.
//
// Returns *Runtime which samples readiness when Run is called.
func NewReadiness(client *telemetry_grpcpwk.Client, probe readiness.Probe, interval time.Duration, opts ...Option) *Runtime {
	if interval <= 0 {
		interval = DefaultInterval
	}
	r := &Runtime{client: client, probe: probe, clock: clock.RealClock(), interval: interval}
	for _, opt := range opts {
		if opt != nil {
			opt(r)
		}
	}
	return r
}

// Run samples immediately and then at each interval until cancellation.
//
// Sampling queues metrics without waiting for delivery. The client may drop batches when
// the queue is full.
func (r *Runtime) Run(ctx context.Context) {
	if r == nil || r.client == nil || r.probe == nil {
		return
	}
	r.collect(ctx)
	t := r.clock.NewTicker(r.interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C():
			if ctx.Err() != nil {
				return
			}
			r.collect(ctx)
		}
	}
}

// Close leaves the shared client open without flushing it.
//
// Cancel the context passed to Run to stop sampling.
//
// Returns error which is always nil.
func (*Runtime) Close(context.Context) error {
	return nil
}

// collect emits one metric point per sampled dependency up to maxDependencies.
//
// A panic in the probe or client ends the sample and leaves the sampling loop running.
func (r *Runtime) collect(ctx context.Context) {
	ctx, l := logger_domain.From(ctx, log)
	defer func() {
		if rec := recover(); rec != nil {
			l.Warn(ctx, "recovered from panic in readiness collect",
				logger_domain.String("panic", fmt.Sprint(rec)),
				logger_domain.String("stack", string(debug.Stack())))
		}
	}()

	snapshot := r.probe.CheckReadiness(ctx)
	nowMilliseconds := r.clock.Now().UnixMilli()

	dependencies := snapshot.Dependencies
	if len(dependencies) > maxDependencies {
		l.Warn(ctx, "readiness dependencies exceed cap, truncating sample",
			logger_domain.Int("total", len(dependencies)),
			logger_domain.Int("cap", maxDependencies))
	}
	dependencies = dependencies[:min(len(dependencies), maxDependencies)]
	for i := range dependencies {
		r.emit(ctx, &dependencies[i], nowMilliseconds)
	}
}

// emit reports one dependency's check latency and health labels.
//
// Status, message and icon precede provider details and do not count towards the limit on
// provider labels.
//
// Takes dep (*readiness.Dependency) which supplies the check result.
// Takes nowMilliseconds (int64) which is the sample timestamp in Unix milliseconds.
func (r *Runtime) emit(ctx context.Context, dep *readiness.Dependency, nowMilliseconds int64) {
	name, _ := telemetry_grpcpwk.TruncateUTF8(dep.Name, maxStringLen)
	message, _ := telemetry_grpcpwk.TruncateUTF8(dep.Message, maxStringLen)
	labels := []telemetry_grpcpwk.KeyValue{
		{Key: labelStatus, Value: mapState(dep.State)},
		{Key: labelMessage, Value: message},
		{Key: labelIcon, Value: iconFor(dep)},
	}
	labels = appendInfoLabels(labels, dep.Info)
	r.client.AddMetric(ctx, telemetry_grpcpwk.MetricPoint{
		Name:                  name,
		Kind:                  kindDependency,
		Unit:                  unitMilliseconds,
		Value:                 latencyMilliseconds(dep.Duration),
		TimestampMilliseconds: nowMilliseconds,
		Labels:                labels,
	})
}

// WithClock selects the clock for timestamps and sampling intervals.
//
// Takes c (clock.Clock) which overrides the default system clock.
//
// Returns Option which leaves the current clock unchanged if c is nil.
func WithClock(c clock.Clock) Option {
	return func(r *Runtime) {
		if c != nil {
			r.clock = c
		}
	}
}

// appendInfoLabels adds provider details as "info.<section>.<key>" labels.
//
// Sorting a copy by section, key and value keeps the same first 16 entries across
// samples. Keys and values are limited to 1024 and 256 bytes respectively. The
// info.dropped label counts any omitted entries.
//
// Takes labels ([]telemetry_grpcpwk.KeyValue) which supplies the existing labels.
// Takes info ([]readiness.InfoEntry) which supplies the provider details.
//
// Returns []telemetry_grpcpwk.KeyValue which may reuse the backing array of labels.
func appendInfoLabels(labels []telemetry_grpcpwk.KeyValue, info []readiness.InfoEntry) []telemetry_grpcpwk.KeyValue {
	if len(info) == 0 {
		return labels
	}
	sorted := slices.Clone(info)
	slices.SortFunc(sorted, func(a, b readiness.InfoEntry) int {
		if c := cmp.Compare(a.Section, b.Section); c != 0 {
			return c
		}
		if c := cmp.Compare(a.Key, b.Key); c != 0 {
			return c
		}
		return cmp.Compare(a.Value, b.Value)
	})
	dropped := len(sorted) - min(len(sorted), maxInfoEntriesPerDep)
	sorted = sorted[:min(len(sorted), maxInfoEntriesPerDep)]
	for i := range sorted {
		key, _ := telemetry_grpcpwk.TruncateUTF8(infoLabelKey(sorted[i].Section, sorted[i].Key), maxStringLen)
		value, _ := telemetry_grpcpwk.TruncateUTF8(sorted[i].Value, maxInfoValueLen)
		labels = append(labels, telemetry_grpcpwk.KeyValue{Key: key, Value: value})
	}
	if dropped > 0 {
		labels = append(labels, telemetry_grpcpwk.KeyValue{Key: labelInfoDropped, Value: strconv.Itoa(dropped)})
	}
	return labels
}

// infoLabelKey builds the "info.<section>.<key>" label key for a provider info entry,
// lower casing the section and key so the namespace is stable regardless of the
// descriptor's display casing.
//
// Takes section (string) which is the provider info section title.
// Takes key (string) which is the provider info entry key.
//
// Returns string which is the namespaced "info.<section>.<key>" label key.
func infoLabelKey(section, key string) string {
	return labelInfoPrefix + strings.ToLower(section) + "." + strings.ToLower(key)
}

// mapState normalises piko's readiness state enum to the exact lowercase literals the
// sink keys on. UNHEALTHY (and any unrecognised state) maps to "down".
//
// Takes state (readiness.State) which is the readiness state to normalise.
//
// Returns string which is the normalised "healthy", "degraded" or "down" literal.
func mapState(state readiness.State) string {
	switch state {
	case readiness.StateHealthy:
		return statusHealthy
	case readiness.StateDegraded:
		return statusDegraded
	default:
		return statusDown
	}
}

// latencyMilliseconds parses a Go duration string (e.g. "1.2ms", "500us", "0s") into milliseconds.
//
// Takes duration (string) which is the Go duration text to parse.
//
// Returns float64 which is the duration in milliseconds, 0 when empty or unparseable.
func latencyMilliseconds(duration string) float64 {
	if duration == "" {
		return 0
	}
	d, err := time.ParseDuration(duration)
	if err != nil {
		return 0
	}
	return float64(d) / float64(time.Millisecond)
}

// iconFor derives an icon for a dependency from its name, falling back to defaultIcon
// when no hint matches.
//
// Takes dep (*readiness.Dependency) which is the dependency to derive an icon for.
//
// Returns string which is the matched icon, or defaultIcon when no hint matches.
func iconFor(dep *readiness.Dependency) string {
	name := strings.ToLower(dep.Name)
	for _, hint := range iconHints {
		if strings.Contains(name, hint.substring) {
			return hint.icon
		}
	}
	return defaultIcon
}
