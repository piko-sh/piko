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

package lspbench_test

import (
	"bufio"
	"context"
	"debug/buildinfo"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"math"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"strings"
	"testing"
	"text/tabwriter"
	"time"

	"github.com/stretchr/testify/assert"
)

const (
	resultsSchemaVersion = 1
	classMemory          = "memory"
	classLatency         = "latency"
	classCPU             = "cpu"
	classInfo            = "info"
	bytesPerMebibyte     = 1 << 20
	gitTimeout           = 30 * time.Second
)

type latencySummary struct {
	Count  int     `json:"count"`
	P50Ms  float64 `json:"p50_ms"`
	P95Ms  float64 `json:"p95_ms"`
	P99Ms  float64 `json:"p99_ms"`
	MaxMs  float64 `json:"max_ms"`
	MeanMs float64 `json:"mean_ms"`
}

type metricValue struct {
	Unit  string  `json:"unit"`
	Class string  `json:"class"`
	Value float64 `json:"value"`
}

type timedValue struct {
	OffsetSeconds float64 `json:"offset_s"`
	Value         float64 `json:"value"`
}

type sessionResult struct {
	Latencies  map[string]latencySummary `json:"latencies"`
	Metrics    map[string]metricValue    `json:"metrics"`
	Series     map[string][]timedValue   `json:"series,omitempty"`
	Project    string                    `json:"project"`
	Session    string                    `json:"session"`
	Error      string                    `json:"error,omitempty"`
	Notes      []string                  `json:"notes,omitempty"`
	Flags      []string                  `json:"flags,omitempty"`
	DurationMs float64                   `json:"duration_ms"`
	PageCount  int                       `json:"page_count"`
}

func newSessionResult(project *benchProject, session string) *sessionResult {
	return &sessionResult{
		Latencies: map[string]latencySummary{},
		Metrics:   map[string]metricValue{},
		Series:    map[string][]timedValue{},
		Project:   project.name,
		Session:   session,
		PageCount: project.pageCount,
	}
}

func (r *sessionResult) setMetric(name, unit, class string, value float64) {
	r.Metrics[name] = metricValue{Unit: unit, Class: class, Value: value}
}

func (r *sessionResult) setMebibytes(name string, bytes int64) {
	r.setMetric(name, "MiB", classMemory, float64(bytes)/bytesPerMebibyte)
}

func (r *sessionResult) setLatency(name string, values []time.Duration) {
	if len(values) == 0 {
		return
	}
	r.Latencies[name] = summarise(values)
}

func (r *sessionResult) note(format string, arguments ...any) {
	r.Notes = append(r.Notes, fmt.Sprintf(format, arguments...))
}

func (r *sessionResult) flag(format string, arguments ...any) {
	r.Flags = append(r.Flags, fmt.Sprintf(format, arguments...))
}

func summarise(values []time.Duration) latencySummary {
	sorted := slices.Clone(values)
	slices.Sort(sorted)
	var total time.Duration
	for _, value := range sorted {
		total += value
	}
	return latencySummary{
		Count:  len(sorted),
		P50Ms:  milliseconds(nearestRank(sorted, 50)),
		P95Ms:  milliseconds(nearestRank(sorted, 95)),
		P99Ms:  milliseconds(nearestRank(sorted, 99)),
		MaxMs:  milliseconds(sorted[len(sorted)-1]),
		MeanMs: milliseconds(total / time.Duration(len(sorted))),
	}
}

func nearestRank(sorted []time.Duration, percentile float64) time.Duration {
	rank := int(math.Ceil(percentile / 100 * float64(len(sorted))))
	return sorted[min(max(rank, 1), len(sorted))-1]
}

func milliseconds(duration time.Duration) float64 {
	return math.Round(float64(duration)/float64(time.Microsecond)) / 1000
}

func median(values []int64) int64 {
	if len(values) == 0 {
		return 0
	}
	sorted := slices.Clone(values)
	slices.Sort(sorted)
	return sorted[len(sorted)/2]
}

func linearSlope(points []timedValue) float64 {
	if len(points) < 2 {
		return 0
	}
	var sumX, sumY, sumXY, sumXX float64
	for _, point := range points {
		sumX += point.OffsetSeconds
		sumY += point.Value
		sumXY += point.OffsetSeconds * point.Value
		sumXX += point.OffsetSeconds * point.OffsetSeconds
	}
	count := float64(len(points))
	denominator := count*sumXX - sumX*sumX
	if denominator == 0 {
		return 0
	}
	return (count*sumXY - sumX*sumY) / denominator
}

type machineInfo struct {
	CPUModel   string `json:"cpu_model"`
	GoVersion  string `json:"go_version"`
	GitCommit  string `json:"git_commit"`
	Kernel     string `json:"kernel"`
	OS         string `json:"os"`
	Arch       string `json:"arch"`
	CPUs       int    `json:"cpus"`
	GitDirty   bool   `json:"git_dirty"`
	ClientPins string `json:"client_affinity"`
}

type serverInfo struct {
	Binary      string `json:"binary"`
	GoVersion   string `json:"go_version"`
	VCSRevision string `json:"vcs_revision"`
	CPUs        string `json:"cpus"`
	GoMemLimit  string `json:"gomemlimit"`
	VCSModified bool   `json:"vcs_modified"`
	Pprof       bool   `json:"pprof"`
}

type runResults struct {
	StartedAt     time.Time         `json:"started_at"`
	Config        map[string]string `json:"config"`
	Label         string            `json:"label"`
	Mode          string            `json:"mode"`
	Machine       machineInfo       `json:"machine"`
	Server        serverInfo        `json:"server"`
	Sessions      []*sessionResult  `json:"sessions"`
	SchemaVersion int               `json:"schema_version"`
}

func collectMachineInfo(repoRoot string) machineInfo {
	info := machineInfo{
		CPUModel:   cpuModel(),
		GoVersion:  runtime.Version(),
		OS:         runtime.GOOS,
		Arch:       runtime.GOARCH,
		CPUs:       runtime.NumCPU(),
		Kernel:     strings.TrimSpace(readSmallFile("/proc/sys/kernel/osrelease")),
		ClientPins: affinityOf("self"),
	}
	info.GitCommit = strings.TrimSpace(runGit(repoRoot, "rev-parse", "HEAD"))
	info.GitDirty = strings.TrimSpace(runGit(repoRoot, "status", "--porcelain", "--untracked-files=no")) != ""
	return info
}

func collectServerInfo(binary string, config benchConfig) serverInfo {
	info := serverInfo{Binary: binary, CPUs: config.serverCPUs, GoMemLimit: config.goMemLimit, Pprof: config.pprof}
	build, err := buildinfo.ReadFile(binary)
	if err != nil {
		return info
	}
	info.GoVersion = build.GoVersion
	for _, setting := range build.Settings {
		switch setting.Key {
		case "vcs.revision":
			info.VCSRevision = setting.Value
		case "vcs.modified":
			info.VCSModified = setting.Value == "true"
		}
	}
	return info
}

func cpuModel() string {
	file, err := os.Open("/proc/cpuinfo")
	if err != nil {
		return "unknown"
	}
	defer func() { _ = file.Close() }()
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		name, value, found := strings.Cut(scanner.Text(), ":")
		if found && strings.TrimSpace(name) == "model name" {
			return strings.TrimSpace(value)
		}
	}
	return "unknown"
}

func affinityOf(pid string) string {
	for line := range strings.SplitSeq(readSmallFile("/proc/"+pid+"/status"), "\n") {
		if value, found := strings.CutPrefix(line, "Cpus_allowed_list:"); found {
			return strings.TrimSpace(value)
		}
	}
	return ""
}

func readSmallFile(path string) string {
	file, err := os.Open(path) //nolint:gosec // fixed /proc paths
	if err != nil {
		return ""
	}
	defer func() { _ = file.Close() }()
	content, err := io.ReadAll(io.LimitReader(file, 1<<20))
	if err != nil {
		return ""
	}
	return string(content)
}

func runGit(repoRoot string, arguments ...string) string {
	ctx, cancel := context.WithTimeoutCause(context.Background(), gitTimeout, errors.New("git query timed out"))
	defer cancel()
	command := exec.CommandContext(ctx, "git", append([]string{"-C", repoRoot}, arguments...)...)
	output, err := command.Output()
	if err != nil {
		return ""
	}
	return string(output)
}

func writeResults(path string, results *runResults) error {
	encoded, err := json.MarshalIndent(results, "", "  ")
	if err != nil {
		return fmt.Errorf("encoding results: %w", err)
	}
	return os.WriteFile(path, append(encoded, '\n'), 0o600)
}

func readResults(path string) (*runResults, error) {
	content, err := os.ReadFile(path) //nolint:gosec // results file named by the caller
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", path, err)
	}
	var results runResults
	if err := json.Unmarshal(content, &results); err != nil {
		return nil, fmt.Errorf("decoding %s: %w", path, err)
	}
	return &results, nil
}

var (
	headlineMemoryMetrics = []string{
		"rss_post_open_mib", "rss_steady_mib", "rss_peak_hwm_mib", "rss_after_idle_mib", "rss_settle_above_baseline_mib", "rss_cycle_slope_mib_per_cycle",
		"rss_summed_steady_same_phase_mib", "rss_summed_after_idle_release_mib",
	}
)

func renderTables(writer io.Writer, results *runResults) {
	fmt.Fprintf(writer, "pikopls benchmark %s (%s) commit %s dirty=%t cpu=%q server-cpus=%q gomemlimit=%q pprof=%t\n\n",
		results.Label, results.Mode, shortCommit(results.Machine.GitCommit), results.Machine.GitDirty,
		results.Machine.CPUModel, results.Server.CPUs, results.Server.GoMemLimit, results.Server.Pprof)

	memory := tabwriter.NewWriter(writer, 0, 4, 2, ' ', tabwriter.AlignRight)
	fmt.Fprintln(memory, "project\tsession\tpost-open MiB\tsteady MiB\tpeak(HWM) MiB\tafter-idle MiB\tsettle-above MiB\tcycle slope MiB\tsummed same-phase MiB\tsummed after-idle-release MiB\tcpu ms\t")
	for _, session := range results.Sessions {
		fmt.Fprintf(memory, "%s\t%s\t", session.Project, session.Session)
		for _, name := range headlineMemoryMetrics {
			fmt.Fprintf(memory, "%s\t", formatMetric(session.Metrics, name))
		}
		fmt.Fprintf(memory, "%s\t\n", formatMetric(session.Metrics, "cpu_self_ms"))
	}
	_ = memory.Flush()
	fmt.Fprintln(writer)

	latency := tabwriter.NewWriter(writer, 0, 4, 2, ' ', tabwriter.AlignRight)
	fmt.Fprintln(latency, "project\tsession\tseries\tcount\tp50 ms\tp95 ms\tp99 ms\tmax ms\t")
	for _, session := range results.Sessions {
		for _, name := range slices.Sorted(maps.Keys(session.Latencies)) {
			summary := session.Latencies[name]
			fmt.Fprintf(latency, "%s\t%s\t%s\t%d\t%.1f\t%.1f\t%.1f\t%.1f\t\n", session.Project, session.Session, name,
				summary.Count, summary.P50Ms, summary.P95Ms, summary.P99Ms, summary.MaxMs)
		}
	}
	_ = latency.Flush()

	for _, session := range results.Sessions {
		for _, flagged := range session.Flags {
			fmt.Fprintf(writer, "FLAG %s/%s: %s\n", session.Project, session.Session, flagged)
		}
		if session.Error != "" {
			fmt.Fprintf(writer, "ERROR %s/%s: %s\n", session.Project, session.Session, session.Error)
		}
	}
}

func formatMetric(metrics map[string]metricValue, name string) string {
	value, ok := metrics[name]
	if !ok {
		return "-"
	}
	return fmt.Sprintf("%.1f", value.Value)
}

func shortCommit(commit string) string {
	if len(commit) > 12 {
		return commit[:12]
	}
	return commit
}

func TestSummarise(t *testing.T) {
	values := make([]time.Duration, 0, 100)
	for index := 100; index >= 1; index-- {
		values = append(values, time.Duration(index)*time.Millisecond)
	}
	summary := summarise(values)
	assert.Equal(t, 100, summary.Count)
	assert.InDelta(t, 50, summary.P50Ms, 0.001)
	assert.InDelta(t, 95, summary.P95Ms, 0.001)
	assert.InDelta(t, 99, summary.P99Ms, 0.001)
	assert.InDelta(t, 100, summary.MaxMs, 0.001)
}

func TestLinearSlope(t *testing.T) {
	points := []timedValue{{OffsetSeconds: 1, Value: 10}, {OffsetSeconds: 2, Value: 12}, {OffsetSeconds: 3, Value: 14}}
	assert.InDelta(t, 2, linearSlope(points), 1e-9)
	assert.Zero(t, linearSlope(points[:1]))
}
