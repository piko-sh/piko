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
	"bytes"
	"cmp"
	"fmt"
	"io"
	"math"
	"path"
	"slices"
	"strings"
	"testing"
	"text/tabwriter"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	memoryNoiseFloorMebibytes = 1.0
	latencyNoiseFloorMs       = 1.0
	unmeasuredBaseReason      = "the base reading is zero or negative, so a change has no percentage to gate"
)

type comparedMetric struct {
	key        string
	class      string
	unit       string
	noiseNote  string
	base       float64
	head       float64
	deltaPct   float64
	regression bool
	noise      bool
}

type memoryGateExclusionRule struct {
	matches func(name string) bool
	reason  string
}

var (
	memoryGateExclusionRules = []memoryGateExclusionRule{
		{
			matches: func(name string) bool { return strings.HasSuffix(name, "_settle_above_baseline_mib") },
			reason:  "difference of two single readings, often negative, so a small absolute change is a large percentage",
		},
		{
			matches: func(name string) bool { return name == "rss_peak_sampled_mib" },
			reason:  "one /proc sample per run, so it reports whether a sample landed on the peak; rss_peak_hwm_mib gates the peak",
		},
		{
			matches: func(name string) bool { return name == "rss_cycle_growth_mib" },
			reason: "last cycle minus first cycle, two single readings: seen from -24.5 to +20.1 MiB on one tree; " +
				"rss_cycle_slope_mib_per_cycle gates the trend over every cycle",
		},
		{
			matches: func(name string) bool { return strings.HasPrefix(name, "instance_") },
			reason:  "one instance of several racing for the same CPUs; the rss_summed_* rows gate the instances together",
		},
	}
)

func memoryGateExclusion(key string) (string, bool) {
	name := path.Base(key)
	for _, rule := range memoryGateExclusionRules {
		if rule.matches(name) {
			return rule.reason, true
		}
	}
	return "", false
}

type comparison struct {
	rows               []comparedMetric
	onlyBase           []string
	onlyHead           []string
	memoryRegressions  int
	latencyRegressions int
}

type thresholds struct {
	memoryPct  float64
	latencyPct float64
}

func flattenResults(results *runResults) map[string]metricValue {
	flat := map[string]metricValue{}
	for _, session := range results.Sessions {
		prefix := session.Project + "/" + session.Session + "/"
		for name, value := range session.Metrics {
			flat[prefix+name] = value
		}
		for name, summary := range session.Latencies {
			flat[prefix+name+".p50_ms"] = metricValue{Unit: "ms", Class: classLatency, Value: summary.P50Ms}
			flat[prefix+name+".p95_ms"] = metricValue{Unit: "ms", Class: classLatency, Value: summary.P95Ms}
			flat[prefix+name+".p99_ms"] = metricValue{Unit: "ms", Class: classInfo, Value: summary.P99Ms}
			flat[prefix+name+".max_ms"] = metricValue{Unit: "ms", Class: classInfo, Value: summary.MaxMs}
		}
	}
	return flat
}

func compareResults(base, head *runResults, limits thresholds) comparison {
	baseMetrics := flattenResults(base)
	headMetrics := flattenResults(head)
	var result comparison
	for key, baseValue := range baseMetrics {
		headValue, present := headMetrics[key]
		if !present {
			result.onlyBase = append(result.onlyBase, key)
			continue
		}
		row := comparedMetric{key: key, class: baseValue.Class, unit: baseValue.Unit, base: baseValue.Value, head: headValue.Value}
		if baseValue.Value != 0 {
			row.deltaPct = (headValue.Value - baseValue.Value) / math.Abs(baseValue.Value) * 100
		}
		absolute := headValue.Value - baseValue.Value
		switch baseValue.Class {
		case classMemory:
			exceeded := absolute > memoryNoiseFloorMebibytes && row.deltaPct > limits.memoryPct
			if reason, excluded := memoryGateExclusion(key); excluded {
				row.noise, row.noiseNote = exceeded, reason
				break
			}
			if baseValue.Value <= 0 {
				row.noise, row.noiseNote = absolute > memoryNoiseFloorMebibytes, unmeasuredBaseReason
				break
			}
			row.regression = exceeded
			if row.regression {
				result.memoryRegressions++
			}
		case classLatency, classCPU:
			if baseValue.Value <= 0 {
				row.noise, row.noiseNote = absolute > latencyNoiseFloorMs, unmeasuredBaseReason
				break
			}
			row.regression = absolute > latencyNoiseFloorMs && row.deltaPct > limits.latencyPct
			if row.regression {
				result.latencyRegressions++
			}
		}
		result.rows = append(result.rows, row)
	}
	for key := range headMetrics {
		if _, present := baseMetrics[key]; !present {
			result.onlyHead = append(result.onlyHead, key)
		}
	}
	slices.SortFunc(result.rows, func(left, right comparedMetric) int {
		return cmp.Or(cmp.Compare(classRank(left.class), classRank(right.class)), cmp.Compare(left.key, right.key))
	})
	slices.Sort(result.onlyBase)
	slices.Sort(result.onlyHead)
	return result
}

func classRank(class string) int {
	switch class {
	case classMemory:
		return 0
	case classLatency:
		return 1
	case classCPU:
		return 2
	}
	return 3
}

func renderComparison(writer io.Writer, base, head *runResults, result comparison, limits thresholds) {
	fmt.Fprintf(writer, "base %s (%s, commit %s) vs head %s (%s, commit %s)\n", base.Label, base.Server.Binary, shortCommit(base.Server.VCSRevision),
		head.Label, head.Server.Binary, shortCommit(head.Server.VCSRevision))
	fmt.Fprintf(writer, "memory gate: +%.1f%% (primary); latency and CPU: +%.1f%%\n\n", limits.memoryPct, limits.latencyPct)
	table := tabwriter.NewWriter(writer, 0, 4, 2, ' ', tabwriter.AlignRight)
	fmt.Fprintln(table, "class\tmetric\tbase\thead\tdelta\tunit\t\t")
	for _, row := range result.rows {
		if row.class == classInfo {
			continue
		}
		marker := ""
		if row.noise {
			marker = "NOISE"
		}
		if row.regression {
			marker = "REGRESSION"
			if row.class != classMemory {
				marker = "WARN"
			}
		}
		fmt.Fprintf(table, "%s\t%s\t%.2f\t%.2f\t%+.1f%%\t%s\t%s\t\n", row.class, row.key, row.base, row.head, row.deltaPct, row.unit, marker)
	}
	_ = table.Flush()
	renderNoiseNotes(writer, result.rows)
	for _, key := range result.onlyBase {
		fmt.Fprintf(writer, "only in base: %s\n", key)
	}
	for _, key := range result.onlyHead {
		fmt.Fprintf(writer, "only in head: %s\n", key)
	}
	fmt.Fprintf(writer, "\nmemory regressions: %d, latency/CPU regressions: %d\n", result.memoryRegressions, result.latencyRegressions)
}

func renderNoiseNotes(writer io.Writer, rows []comparedMetric) {
	printed := map[string]bool{}
	for _, row := range rows {
		if !row.noise || printed[row.noiseNote] {
			continue
		}
		printed[row.noiseNote] = true
		fmt.Fprintf(writer, "NOISE rows are outside the gate: %s\n", row.noiseNote)
	}
}

func TestCompareResultsGatesMemoryFirst(t *testing.T) {
	session := func(steady, p50 float64) *sessionResult {
		return &sessionResult{
			Project:   "small",
			Session:   "typing_burst",
			Metrics:   map[string]metricValue{"rss_steady_mib": {Unit: "MiB", Class: classMemory, Value: steady}},
			Latencies: map[string]latencySummary{"keystroke_to_diagnostics": {Count: 1, P50Ms: p50, P95Ms: p50}},
		}
	}
	base := &runResults{Sessions: []*sessionResult{session(100, 50)}}
	head := &runResults{Sessions: []*sessionResult{session(106, 52)}}
	result := compareResults(base, head, thresholds{memoryPct: 5, latencyPct: 10})
	assert.Equal(t, 1, result.memoryRegressions)
	assert.Zero(t, result.latencyRegressions)
	require.NotEmpty(t, result.rows)
	assert.Equal(t, classMemory, result.rows[0].class)
	var report bytes.Buffer
	renderComparison(&report, base, head, result, thresholds{memoryPct: 5, latencyPct: 10})
	assert.Contains(t, report.String(), "REGRESSION")
}

func TestCompareResultsLeavesNoiseByConstructionOutOfTheMemoryGate(t *testing.T) {
	session := func(scale float64) *sessionResult {
		return &sessionResult{
			Project: "medium",
			Session: "many_instances",
			Metrics: map[string]metricValue{
				"rss_settle_above_baseline_mib":     {Unit: "MiB", Class: classMemory, Value: -40 * scale},
				"rss_peak_sampled_mib":              {Unit: "MiB", Class: classMemory, Value: 200 * scale},
				"instance_0_steady_same_phase_mib":  {Unit: "MiB", Class: classMemory, Value: 150 * scale},
				"instance_1_after_idle_release_mib": {Unit: "MiB", Class: classMemory, Value: 120 * scale},
				"rss_summed_steady_same_phase_mib":  {Unit: "MiB", Class: classMemory, Value: 300},
			},
		}
	}
	base := &runResults{Sessions: []*sessionResult{session(1)}}
	head := &runResults{Sessions: []*sessionResult{session(0.5)}}
	head.Sessions[0].Metrics["rss_settle_above_baseline_mib"] = metricValue{Unit: "MiB", Class: classMemory, Value: -10}
	head.Sessions[0].Metrics["rss_peak_sampled_mib"] = metricValue{Unit: "MiB", Class: classMemory, Value: 260}
	head.Sessions[0].Metrics["instance_0_steady_same_phase_mib"] = metricValue{Unit: "MiB", Class: classMemory, Value: 190}
	head.Sessions[0].Metrics["instance_1_after_idle_release_mib"] = metricValue{Unit: "MiB", Class: classMemory, Value: 160}

	result := compareResults(base, head, thresholds{memoryPct: 5, latencyPct: 10})

	assert.Zero(t, result.memoryRegressions)
	noisy := 0
	for _, row := range result.rows {
		if row.noise {
			noisy++
			assert.False(t, row.regression, row.key)
		}
	}
	assert.Equal(t, 4, noisy)
	var report bytes.Buffer
	renderComparison(&report, base, head, result, thresholds{memoryPct: 5, latencyPct: 10})
	assert.Contains(t, report.String(), "NOISE")
	assert.NotContains(t, report.String(), "REGRESSION")
}

func TestMemoryGateExclusionNamesEachNoiseByConstructionMetric(t *testing.T) {
	testCases := []struct {
		key      string
		excluded bool
	}{
		{key: "large/cold_open/rss_settle_above_baseline_mib", excluded: true},
		{key: "large/script_edit/rss_peak_sampled_mib", excluded: true},
		{key: "large/many_instances/instance_3_steady_same_phase_mib", excluded: true},
		{key: "large/many_instances/instance_0_after_idle_release_mib", excluded: true},
		{key: "large/typing_cycles/rss_cycle_growth_mib", excluded: true},
		{key: "large/typing_cycles/rss_cycle_slope_mib_per_cycle", excluded: false},
		{key: "large/many_instances/rss_summed_steady_same_phase_mib", excluded: false},
		{key: "large/script_edit/rss_peak_hwm_mib", excluded: false},
		{key: "large/typing_burst/rss_steady_mib", excluded: false},
	}
	for _, testCase := range testCases {
		_, excluded := memoryGateExclusion(testCase.key)
		assert.Equal(t, testCase.excluded, excluded, testCase.key)
	}
}

func TestCompareResultsDoesNotGateAMetricWithoutAPositiveBase(t *testing.T) {
	session := func(rss, cpu float64) *sessionResult {
		return &sessionResult{
			Project: "small",
			Session: "typing_burst",
			Metrics: map[string]metricValue{
				"rss_steady_mib": {Unit: "MiB", Class: classMemory, Value: rss},
				"cpu_self_ms":    {Unit: "ms", Class: classCPU, Value: cpu},
			},
		}
	}
	base := &runResults{Sessions: []*sessionResult{session(0, 0)}}
	head := &runResults{Sessions: []*sessionResult{session(120, 400)}}

	result := compareResults(base, head, thresholds{memoryPct: 5, latencyPct: 10})

	assert.Zero(t, result.memoryRegressions)
	assert.Zero(t, result.latencyRegressions)
	require.Len(t, result.rows, 2)
	for _, row := range result.rows {
		assert.True(t, row.noise, row.key)
		assert.Equal(t, unmeasuredBaseReason, row.noiseNote, row.key)
	}
}

func TestCompareResultsListsAMetricMissingFromOneRun(t *testing.T) {
	base := &runResults{Sessions: []*sessionResult{{
		Project: "small",
		Session: "idle",
		Metrics: map[string]metricValue{"rss_steady_mib": {Unit: "MiB", Class: classMemory, Value: 100}},
	}}}
	head := &runResults{Sessions: []*sessionResult{{Project: "small", Session: "idle", Metrics: map[string]metricValue{}}}}

	result := compareResults(base, head, thresholds{memoryPct: 5, latencyPct: 10})

	assert.Zero(t, result.memoryRegressions)
	assert.Equal(t, []string{"small/idle/rss_steady_mib"}, result.onlyBase)
}
