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
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf16"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	maxSeriesPoints          = 600
	cycleSlopeFlagMebibytes  = 1.0
	soakSlopeFlagMebibytes   = 0.5
	soakEditKeystrokes       = 6
	soakSaveEvery            = 10
	profileFetchGrace        = 30 * time.Second
	heapProfileFetchTimeout  = 60 * time.Second
	idleTailFraction         = 10
	soakPagesHeldOpenPadding = 2
	sessionBoundSlack        = 5 * time.Minute
	idleReleaseSettle        = 2 * time.Second
	afterIdleReleaseWindow   = 3 * time.Second
	isolatedEditQuiet        = 250 * time.Millisecond
	instanceTestSteady       = 200 * bytesPerMebibyte
	instanceTestReleased     = 120 * bytesPerMebibyte
)

type sessionDefinition struct {
	run  func(*session) error
	name string
}

var (
	typingExpressions = []string{"{{ state.Title }} ", "{{ state.Shared.Label }} ", "{{ state.Count }} "}
	sessionTable      = []sessionDefinition{
		{name: "cold_open", run: runColdOpen},
		{name: "typing_burst", run: runTypingBurst},
		{name: "typing_cycles", run: runTypingCycles},
		{name: "script_edit", run: runScriptEdit},
		{name: "shared_go_save", run: runSharedGoSave},
		{name: "hover_definition_sweep", run: runHoverDefinitionSweep},
		{name: "idle", run: runIdle},
		{name: "idle_edit", run: runIdleEdit},
		{name: "many_instances", run: runManyInstances},
		{name: "soak", run: runSoak},
	}
)

func lookupSession(name string) (sessionDefinition, bool) {
	index := slices.IndexFunc(sessionTable, func(definition sessionDefinition) bool { return definition.name == name })
	if index < 0 {
		return sessionDefinition{}, false
	}
	return sessionTable[index], true
}

type monitoredServer struct {
	*serverProcess
	samples *periodicSampler[processSample]
	runtime *periodicSampler[runtimeSample]
}

type session struct {
	measureStart    time.Time
	ctx             context.Context
	t               *testing.T
	project         *benchProject
	result          *sessionResult
	profile         *profileCapture
	binary          string
	logDir          string
	config          benchConfig
	measureCPU      cpuTimes
	postOpenRSS     int64
	measureCPUKnown bool
	postOpenKnown   bool
}

func runSession(t *testing.T, config benchConfig, binary string, project *benchProject, definition sessionDefinition) *sessionResult {
	t.Helper()
	bound := sessionBound(config, definition.name)
	ctx, cancel := context.WithTimeoutCause(t.Context(), bound, fmt.Errorf("session %s on %s exceeded %s", definition.name, project.name, bound))
	defer cancel()
	current := &session{
		ctx:     ctx,
		t:       t,
		project: project,
		result:  newSessionResult(project, definition.name),
		binary:  binary,
		logDir:  t.TempDir(),
		config:  config,
	}
	started := time.Now()
	if err := definition.run(current); err != nil {
		current.result.Error = err.Error()
		t.Errorf("session %s on %s: %v", definition.name, project.name, err)
	}
	current.result.DurationMs = milliseconds(time.Since(started))
	return current.result
}

func sessionBound(config benchConfig, name string) time.Duration {
	bound := 4*config.analysisTimeout + config.idle + time.Duration(config.typingCycles+2)*config.settle + sessionBoundSlack
	switch name {
	case "soak":
		bound += config.soakDuration
	case "cold_open":
		bound += time.Duration(config.coldRepeats-1) * config.analysisTimeout
	case "shared_go_save":
		bound += time.Duration(config.saves-1) * config.analysisTimeout
	case "many_instances":
		bound += time.Duration(config.instances-1)*2*config.analysisTimeout + config.idleRelease + idleReleaseSettle + afterIdleReleaseWindow
	case "idle_edit":
		bound += config.idleRelease + idleReleaseSettle
	}
	return bound
}

func (s *session) launch() (*monitoredServer, error) {
	server := startServer(s.t, serverOptions{
		binary:      s.binary,
		workDir:     s.project.root,
		serverCPUs:  s.config.serverCPUs,
		goMemLimit:  s.config.goMemLimit,
		logDir:      s.logDir,
		pprof:       s.config.pprof,
		goplsBridge: s.config.goplsBridge,
		idleRelease: s.config.idleRelease,
	})
	monitored := &monitoredServer{serverProcess: server}
	monitored.samples = startPeriodicSampler(s.config.sampleInterval, func() (processSample, error) { return readProcessStatus(server.pid) })
	if server.pprof != nil {
		monitored.runtime = startPeriodicSampler(s.config.runtimeInterval, func() (runtimeSample, error) {
			return server.pprof.sampleRuntime(runtimeSampleLimit, false)
		})
	}
	s.t.Cleanup(monitored.stopSamplers)
	return monitored, nil
}

func (m *monitoredServer) stopSamplers() {
	m.samples.Stop()
	if m.runtime != nil {
		m.runtime.Stop()
	}
}

func (s *session) launchInitialised() (*monitoredServer, error) {
	server, err := s.launch()
	if err != nil {
		return nil, err
	}
	started := time.Now()
	ctx, cancel := context.WithTimeoutCause(s.ctx, s.config.requestTimeout, errors.New("initialise timed out"))
	defer cancel()
	if err := server.initialise(ctx, s.project.root); err != nil {
		return nil, s.withStderr(server, err)
	}
	s.result.setLatency("initialize", []time.Duration{time.Since(started)})
	return server, nil
}

func (s *session) withStderr(server *monitoredServer, err error) error {
	if errors.Is(err, errAnalysisTimeout) {
		s.recordGoroutineDump(server)
	}
	tail := server.stderrTail()
	if tail == "" {
		return err
	}
	return fmt.Errorf("%w\npikopls stderr tail:\n%s", err, tail)
}

func (s *session) recordGoroutineDump(server *monitoredServer) {
	destination := filepath.Join(s.config.outDir, fmt.Sprintf("stall-%s-%s-%s.log", s.project.name, s.result.Session, time.Now().UTC().Format("20060102T150405Z")))
	if err := server.dumpGoroutines(destination); err != nil {
		s.result.note("goroutine dump after the analysis timeout failed: %v", err)
		return
	}
	s.result.flag("analysis wait timed out; pikopls stderr with a SIGQUIT goroutine dump: %s", destination)
}

func (s *session) openAndAnalyse(server *monitoredServer, paths []string) error {
	for _, path := range paths {
		openedAt := time.Now()
		if err := server.openFile(s.ctx, path); err != nil {
			return err
		}
		if filepath.Ext(path) != ".pk" {
			continue
		}
		if err := server.waitAnalysed(s.ctx, s.config.analysisTimeout, path, 1, openedAt); err != nil {
			return s.withStderr(server, err)
		}
	}
	return nil
}

func (s *session) processCPU(server *monitoredServer) (cpuTimes, bool) {
	times, err := readCPUTimes(server.pid)
	if err != nil {
		s.result.note("pikopls CPU times unavailable: %v", err)
		return cpuTimes{}, false
	}
	return times, true
}

func (s *session) processStatus(server *monitoredServer) (processSample, bool) {
	sample, err := readProcessStatus(server.pid)
	if err != nil {
		s.result.note("pikopls process status unavailable: %v", err)
		return processSample{}, false
	}
	return sample, true
}

func (s *session) recordPostOpen(server *monitoredServer) {
	status, known := s.processStatus(server)
	s.postOpenRSS, s.postOpenKnown = status.rssBytes, known
	if known {
		s.result.setMebibytes("rss_post_open_mib", s.postOpenRSS)
	}
}

func (s *session) beginMeasure(server *monitoredServer) {
	s.measureStart = time.Now()
	s.measureCPU, s.measureCPUKnown = s.processCPU(server)
	s.recordPostOpen(server)
	if s.config.mode == modeProfile && server.pprof != nil {
		s.profile = startProfileCapture(s.config, server.pprof)
	}
}

func (s *session) endMeasure(server *monitoredServer) error {
	activityEnd := time.Now()
	if after, known := s.processCPU(server); known && s.measureCPUKnown {
		cpu := after.minus(s.measureCPU)
		s.result.setMetric("cpu_self_ms", "ms", classCPU, milliseconds(cpu.self))
		s.result.setMetric("cpu_children_ms", "ms", classCPU, milliseconds(cpu.children))
	}
	s.result.setMetric("active_seconds", "s", classInfo, activityEnd.Sub(s.measureStart).Seconds())

	if err := pause(s.ctx, s.config.settle); err != nil {
		return err
	}
	settleEnd := time.Now()
	samples, failures := server.samples.snapshot()
	if failures > 0 {
		s.result.note("%d /proc samples failed", failures)
	}
	if failedReplies, err := server.client.replyFailures(); failedReplies > 0 {
		s.result.note("%d replies to pikopls requests failed; the last: %v", failedReplies, err)
	}
	final, finalKnown := s.processStatus(server)
	steady := rssBetween(samples, activityEnd, settleEnd)
	if len(steady) == 0 && finalKnown {
		steady = []int64{final.rssBytes}
	}
	if len(steady) > 0 {
		steadyRSS := median(steady)
		s.result.setMebibytes("rss_steady_mib", steadyRSS)
		s.result.setMebibytes("rss_peak_sampled_mib", slices.Max(append(rssBetween(samples, s.measureStart, settleEnd), steadyRSS)))
		if s.postOpenKnown {
			s.result.setMebibytes("rss_settle_above_baseline_mib", steadyRSS-s.postOpenRSS)
		}
	}
	if finalKnown {
		s.result.setMebibytes("rss_peak_hwm_mib", final.hwmBytes)
		s.result.setMetric("threads", "count", classInfo, float64(final.threads))
		s.checkMemoryLimit(final.hwmBytes)
	}
	s.result.Series["rss_mib"] = downsample(rssSeries(samples, s.measureStart))
	s.finishProfile(server)
	return s.recordRuntime(server)
}

func (s *session) checkMemoryLimit(peak int64) {
	if s.config.goMemLimit == "" {
		return
	}
	limit, err := parseByteSize(s.config.goMemLimit)
	if err != nil {
		s.result.note("cannot parse GOMEMLIMIT %q: %v", s.config.goMemLimit, err)
		return
	}
	s.result.setMebibytes("gomemlimit_mib", limit)
	over := 0.0
	if peak > limit {
		over = 1
		s.result.flag("peak RSS %.1f MiB exceeded GOMEMLIMIT %s", float64(peak)/bytesPerMebibyte, s.config.goMemLimit)
	}
	s.result.setMetric("rss_peak_over_gomemlimit", "bool", classInfo, over)
}

func (s *session) recordRuntime(server *monitoredServer) error {
	if server.runtime == nil {
		return nil
	}
	samples, failures := server.runtime.snapshot()
	if failures > 0 {
		s.result.note("%d Go runtime samples failed", failures)
	}
	var peakHeap, peakGoroutines int64
	for _, sample := range samples {
		if sample.at.Before(s.measureStart) {
			continue
		}
		peakHeap = max(peakHeap, sample.heapInuse)
		peakGoroutines = max(peakGoroutines, sample.goroutines)
	}
	s.result.setMebibytes("go_heap_inuse_peak_mib", peakHeap)
	s.result.setMetric("goroutines_peak", "count", classInfo, float64(peakGoroutines))
	afterGC, err := server.pprof.sampleRuntime(runtimeSampleLimit, true)
	if err != nil {
		s.result.note("forced-GC heap sample failed: %v", err)
		return nil
	}
	s.result.setMebibytes("go_heap_inuse_after_gc_mib", afterGC.heapInuse)
	s.result.setMebibytes("go_heap_released_mib", afterGC.released)
	s.result.setMetric("goroutines_final", "count", classInfo, float64(afterGC.goroutines))
	return nil
}

func rssBetween(samples []processSample, from, until time.Time) []int64 {
	var values []int64
	for _, sample := range samples {
		if !sample.at.Before(from) && !sample.at.After(until) {
			values = append(values, sample.rssBytes)
		}
	}
	return values
}

func rssSeries(samples []processSample, origin time.Time) []timedValue {
	series := make([]timedValue, 0, len(samples))
	for _, sample := range samples {
		if sample.at.Before(origin) {
			continue
		}
		series = append(series, timedValue{OffsetSeconds: sample.at.Sub(origin).Seconds(), Value: float64(sample.rssBytes) / bytesPerMebibyte})
	}
	return series
}

func downsample(series []timedValue) []timedValue {
	if len(series) <= maxSeriesPoints {
		return series
	}
	reduced := make([]timedValue, 0, maxSeriesPoints)
	for index := range maxSeriesPoints {
		reduced = append(reduced, series[index*len(series)/maxSeriesPoints])
	}
	return reduced
}

func pause(ctx context.Context, duration time.Duration) error {
	if duration <= 0 {
		return nil
	}
	timer := time.NewTimer(duration)
	defer timer.Stop()
	select {
	case <-timer.C:
		return nil
	case <-ctx.Done():
		return context.Cause(ctx)
	}
}

func parseByteSize(raw string) (int64, error) {
	units := []struct {
		suffix     string
		multiplier int64
	}{{"GiB", 1 << 30}, {"MiB", 1 << 20}, {"KiB", 1 << 10}, {"B", 1}}
	for _, unit := range units {
		if number, found := strings.CutSuffix(raw, unit.suffix); found {
			parsed, err := strconv.ParseInt(strings.TrimSpace(number), 10, 64)
			if err != nil {
				return 0, fmt.Errorf("parsing %q: %w", raw, err)
			}
			return parsed * unit.multiplier, nil
		}
	}
	return strconv.ParseInt(raw, 10, 64)
}

type sentEdit struct {
	sentAt  time.Time
	version int32
}

type burstOutcome struct {
	edits              []sentEdit
	completions        []time.Duration
	cpu                cpuTimes
	completionFailures int
	cpuKnown           bool
}

func typingStream(count int) string {
	var builder strings.Builder
	for builder.Len() < count {
		for _, expression := range typingExpressions {
			builder.WriteString(expression)
		}
	}
	return builder.String()[:count]
}

func isIdentifierByte(character byte) bool {
	return character == '_' || (character >= 'a' && character <= 'z') || (character >= 'A' && character <= 'Z') || (character >= '0' && character <= '9')
}

func positionOf(text string, offset int) (int, int) {
	prefix := text[:offset]
	line := strings.Count(prefix, "\n")
	lineStart := strings.LastIndexByte(prefix, '\n') + 1
	return line, utf16Length(prefix[lineStart:])
}

func utf16Length(text string) int {
	length := 0
	for _, character := range text {
		length += len(utf16.Encode([]rune{character}))
	}
	return length
}

func (s *session) typingBurst(server *monitoredServer, path string, count int) (burstOutcome, error) {
	document, open := server.documents[path]
	if !open {
		return burstOutcome{}, fmt.Errorf("%s is not open", path)
	}
	text := document.text
	anchor := strings.Index(text, typingAnchor)
	if anchor < 0 {
		return burstOutcome{}, fmt.Errorf("typing anchor missing from %s", path)
	}
	cursor := anchor + len(typingAnchor)
	stream := typingStream(count)
	outcome := burstOutcome{edits: make([]sentEdit, 0, len(stream))}
	var completions sync.WaitGroup
	var completionMu sync.Mutex
	var completionLatencies []time.Duration
	completionFailures := 0
	defer completions.Wait()
	cpuBefore, cpuBeforeKnown := s.processCPU(server)
	for index := range len(stream) {
		character := stream[index]
		text = text[:cursor] + string(character) + text[cursor:]
		cursor++
		version, sentAt, err := server.replaceText(s.ctx, path, text)
		if err != nil {
			return outcome, err
		}
		outcome.edits = append(outcome.edits, sentEdit{sentAt: sentAt, version: version})
		if isIdentifierByte(character) || character == '.' {
			line, column := positionOf(text, cursor)
			completions.Go(func() {
				requestContext, cancel := context.WithTimeoutCause(s.ctx, s.config.requestTimeout, errors.New("completion request timed out"))
				defer cancel()
				requested := time.Now()
				_, requestErr := server.positionRequest(requestContext, "textDocument/completion", path, line, column)
				elapsed := time.Since(requested)
				completionMu.Lock()
				defer completionMu.Unlock()
				if requestErr != nil {
					completionFailures++
					return
				}
				completionLatencies = append(completionLatencies, elapsed)
			})
		}
		if index < len(stream)-1 {
			if err := pause(s.ctx, s.config.cadence); err != nil {
				return outcome, err
			}
		}
	}
	last := outcome.edits[len(outcome.edits)-1]
	if err := server.waitAnalysed(s.ctx, s.config.analysisTimeout, path, last.version, last.sentAt); err != nil {
		return outcome, s.withStderr(server, err)
	}
	completions.Wait()
	if cpuAfter, known := s.processCPU(server); known && cpuBeforeKnown {
		outcome.cpu, outcome.cpuKnown = cpuAfter.minus(cpuBefore), true
	}
	outcome.completions = completionLatencies
	outcome.completionFailures = completionFailures
	return outcome, nil
}

func (s *session) recordEdits(server *monitoredServer, path, prefix string, edits []sentEdit) {
	var toDiagnostics, toAnalysis, toFirstPublish []time.Duration
	missing := 0
	for _, edit := range edits {
		timing := server.events.timingFor(path, edit.version, edit.sentAt)
		if !timing.found {
			missing++
			continue
		}
		toDiagnostics = append(toDiagnostics, timing.toDiagnostics)
		toAnalysis = append(toAnalysis, timing.toAnalysis)
		if first, ok := server.events.firstPublishLatency(path, edit.sentAt); ok {
			toFirstPublish = append(toFirstPublish, first)
		}
	}
	s.result.setLatency(prefix+"_to_diagnostics", toDiagnostics)
	s.result.setLatency(prefix+"_to_analysis_complete", toAnalysis)
	s.result.setLatency(prefix+"_to_first_publish", toFirstPublish)
	if missing > 0 {
		s.result.note("%d %s edits had no matching analysis", missing, prefix)
	}
}

func (s *session) recordBurstEnds(server *monitoredServer, path, prefix string, bursts [][]sentEdit) {
	var toDiagnostics, toAnalysis, toVersioned []time.Duration
	missing := 0
	for _, burst := range bursts {
		if len(burst) == 0 {
			continue
		}
		last := burst[len(burst)-1]
		timing := server.events.timingFor(path, last.version, last.sentAt)
		if !timing.found {
			missing++
			continue
		}
		toDiagnostics = append(toDiagnostics, timing.toDiagnostics)
		toAnalysis = append(toAnalysis, timing.toAnalysis)
		if versioned, ok := server.events.firstVersionedPublish(path, last.version, last.sentAt); ok {
			toVersioned = append(toVersioned, versioned)
		}
	}
	s.result.setLatency(prefix+"_to_diagnostics", toDiagnostics)
	s.result.setLatency(prefix+"_to_analysis_complete", toAnalysis)
	s.result.setLatency(prefix+"_to_versioned_diagnostics", toVersioned)
	if missing > 0 {
		s.result.note("%d %s bursts had no analysis of their final version", missing, prefix)
	}
	if len(bursts) == 0 || len(bursts[0]) == 0 {
		return
	}
	if regressions, versioned := server.events.publishVersionRegressions(path, bursts[0][0].sentAt); versioned {
		s.result.setMetric(prefix+"_publish_version_regressions", "count", classInfo, float64(regressions))
		if regressions > 0 {
			s.result.flag("%d diagnostics publishes for %s carried an older version than one already published", regressions, filepath.Base(path))
		}
	}
}

func runColdOpen(s *session) error {
	var initialise, openToDiagnostics, startToDiagnostics, openToAnalysis []time.Duration
	var peak int64
	for repeat := range s.config.coldRepeats {
		server, err := s.launch()
		if err != nil {
			return err
		}
		if repeat == s.config.coldRepeats-1 {
			s.measureStart = server.startedAt
			s.measureCPU, s.measureCPUKnown = cpuTimes{}, true
		}
		requestContext, cancel := context.WithTimeoutCause(s.ctx, s.config.requestTimeout, errors.New("initialise timed out"))
		initialiseStarted := time.Now()
		err = server.initialise(requestContext, s.project.root)
		cancel()
		if err != nil {
			return s.withStderr(server, err)
		}
		initialise = append(initialise, time.Since(initialiseStarted))
		openedAt := time.Now()
		if err := server.openFile(s.ctx, s.project.coldPage); err != nil {
			return err
		}
		if err := server.waitAnalysed(s.ctx, s.config.analysisTimeout, s.project.coldPage, 1, openedAt); err != nil {
			return s.withStderr(server, err)
		}
		if first, ok := server.events.firstPublishLatency(s.project.coldPage, openedAt); ok {
			openToDiagnostics = append(openToDiagnostics, first)
			startToDiagnostics = append(startToDiagnostics, first+openedAt.Sub(server.startedAt))
		}
		openToAnalysis = append(openToAnalysis, server.events.timingFor(s.project.coldPage, 1, openedAt).toAnalysis)
		if status, known := s.processStatus(server); known {
			peak = max(peak, status.hwmBytes)
		}
		if repeat < s.config.coldRepeats-1 {
			server.stopSamplers()
			server.stop(s.t)
			continue
		}
		s.recordPostOpen(server)
		if err := s.endMeasure(server); err != nil {
			return err
		}
	}
	s.result.setLatency("initialize", initialise)
	s.result.setLatency("open_to_first_diagnostics", openToDiagnostics)
	s.result.setLatency("start_to_first_diagnostics", startToDiagnostics)
	s.result.setLatency("open_to_analysis_complete", openToAnalysis)
	s.result.setMebibytes("rss_peak_hwm_max_over_repeats_mib", peak)
	return nil
}

func runTypingBurst(s *session) error {
	server, err := s.launchInitialised()
	if err != nil {
		return err
	}
	if err := s.openAndAnalyse(server, []string{s.project.typingPage}); err != nil {
		return err
	}
	s.beginMeasure(server)
	outcome, err := s.typingBurst(server, s.project.typingPage, s.config.keystrokes)
	if err != nil {
		return err
	}
	s.recordEdits(server, s.project.typingPage, "keystroke", outcome.edits)
	s.recordBurstEnds(server, s.project.typingPage, "burst_end", [][]sentEdit{outcome.edits})
	s.result.setLatency("completion", outcome.completions)
	s.result.setMetric("completion_failures", "count", classInfo, float64(outcome.completionFailures))
	if outcome.cpuKnown {
		s.result.setMetric("cpu_per_keystroke_ms", "ms", classCPU, milliseconds(outcome.cpu.self)/float64(len(outcome.edits)))
	}
	s.result.setMetric("analyses_completed", "count", classInfo,
		float64(server.events.completionsBetween(s.project.typingPage, outcome.edits[0].sentAt, time.Now())))
	return s.endMeasure(server)
}

func runTypingCycles(s *session) error {
	server, err := s.launchInitialised()
	if err != nil {
		return err
	}
	path := s.project.typingPage
	if err := s.openAndAnalyse(server, []string{path}); err != nil {
		return err
	}
	original := server.documents[path].text
	s.beginMeasure(server)
	var allEdits []sentEdit
	var bursts [][]sentEdit
	var cycleRSS []timedValue
	for cycle := range s.config.typingCycles {
		outcome, err := s.typingBurst(server, path, s.config.keystrokes)
		if err != nil {
			return err
		}
		allEdits = append(allEdits, outcome.edits...)
		bursts = append(bursts, outcome.edits)
		version, sentAt, err := server.replaceText(s.ctx, path, original)
		if err != nil {
			return err
		}
		if err := server.waitAnalysed(s.ctx, s.config.analysisTimeout, path, version, sentAt); err != nil {
			return s.withStderr(server, err)
		}
		settleStart := time.Now()
		if err := pause(s.ctx, s.config.settle); err != nil {
			return err
		}
		samples, _ := server.samples.snapshot()
		settled := rssBetween(samples, settleStart, time.Now())
		if len(settled) == 0 {
			status, known := s.processStatus(server)
			if !known {
				continue
			}
			settled = []int64{status.rssBytes}
		}
		cycleRSS = append(cycleRSS, timedValue{OffsetSeconds: float64(cycle + 1), Value: float64(median(settled)) / bytesPerMebibyte})
	}
	s.recordEdits(server, path, "keystroke", allEdits)
	s.recordBurstEnds(server, path, "burst_end", bursts)
	s.result.Series["rss_after_cycle_mib"] = cycleRSS
	if len(cycleRSS) == 0 {
		return s.endMeasure(server)
	}
	slope := linearSlope(cycleRSS)
	s.result.setMetric("rss_cycle_slope_mib_per_cycle", "MiB", classMemory, slope)
	first, last := cycleRSS[0].Value, cycleRSS[len(cycleRSS)-1].Value
	s.result.setMetric("rss_cycle_growth_mib", "MiB", classMemory, last-first)
	if len(cycleRSS) > 1 && slope > cycleSlopeFlagMebibytes {
		s.result.flag("RSS rises %.2f MiB per typing cycle (%.1f -> %.1f MiB): possible leak or unbounded cache", slope, first, last)
	}
	return s.endMeasure(server)
}

func runScriptEdit(s *session) error {
	server, err := s.launchInitialised()
	if err != nil {
		return err
	}
	path := s.project.typingPage
	if err := s.openAndAnalyse(server, []string{path}); err != nil {
		return err
	}
	s.beginMeasure(server)
	text := server.documents[path].text
	cursor := strings.Index(text, scriptBodyAnchor)
	if cursor < 0 {
		return fmt.Errorf("script anchor missing from %s", path)
	}
	cursor += len(scriptBodyAnchor)
	bodyEdits := make([]sentEdit, 0, s.config.keystrokes)
	for index := range max(1, s.config.keystrokes/2) {
		text = text[:cursor] + "z" + text[cursor:]
		cursor++
		version, sentAt, err := server.replaceText(s.ctx, path, text)
		if err != nil {
			return err
		}
		bodyEdits = append(bodyEdits, sentEdit{sentAt: sentAt, version: version})
		if index < s.config.keystrokes/2-1 {
			if err := pause(s.ctx, s.config.cadence); err != nil {
				return err
			}
		}
	}
	last := bodyEdits[len(bodyEdits)-1]
	if err := server.waitAnalysed(s.ctx, s.config.analysisTimeout, path, last.version, last.sentAt); err != nil {
		return s.withStderr(server, err)
	}
	s.recordEdits(server, path, "script_body_keystroke", bodyEdits)
	s.recordBurstEnds(server, path, "script_burst_end", [][]sentEdit{bodyEdits})

	if err := pause(s.ctx, isolatedEditQuiet); err != nil {
		return err
	}
	text = text[:cursor] + "z" + text[cursor:]
	version, sentAt, err := server.replaceText(s.ctx, path, text)
	if err != nil {
		return err
	}
	if err := server.waitAnalysed(s.ctx, s.config.analysisTimeout, path, version, sentAt); err != nil {
		return s.withStderr(server, err)
	}
	s.recordEdits(server, path, "script_isolated_body_edit", []sentEdit{{sentAt: sentAt, version: version}})

	withField := strings.Replace(text, responseFieldsTail, "    Shared benchshared.Model\n    Subtitle string\n}", 1)
	withUse := strings.Replace(withField, typingAnchor+"</p>", typingAnchor+"</p>\n        <p>{{ state.Subtitle }}</p>", 1)
	withoutField := strings.Replace(withUse, "    Subtitle string\n", "", 1)
	steps := []string{withField, withUse, withoutField, withUse}
	surfaceEdits := make([]sentEdit, 0, len(steps))
	for _, step := range steps {
		version, sentAt, err := server.replaceText(s.ctx, path, step)
		if err != nil {
			return err
		}
		if err := server.waitAnalysed(s.ctx, s.config.analysisTimeout, path, version, sentAt); err != nil {
			return s.withStderr(server, err)
		}
		surfaceEdits = append(surfaceEdits, sentEdit{sentAt: sentAt, version: version})
	}
	s.recordEdits(server, path, "script_surface_change", surfaceEdits)
	broken := server.events.timingFor(path, surfaceEdits[2].version, surfaceEdits[2].sentAt)
	detected := 0.0
	if broken.errors > 0 {
		detected = 1
	}
	s.result.setMetric("surface_break_reported", "bool", classInfo, detected)
	if detected == 0 {
		s.result.note("removing a field the template uses published no error diagnostic")
	}
	return s.endMeasure(server)
}

func runSharedGoSave(s *session) error {
	server, err := s.launchInitialised()
	if err != nil {
		return err
	}
	pages := spreadPick(s.project.sharedImporters, s.config.openPages)
	if err := s.openAndAnalyse(server, pages); err != nil {
		return err
	}
	if err := server.openFile(s.ctx, s.project.sharedGoFile); err != nil {
		return err
	}
	original := server.documents[s.project.sharedGoFile].text
	s.beginMeasure(server)
	var perPage, allPages []time.Duration
	timeouts := 0
	for save := range s.config.saves {
		changed := original
		if save%2 == 0 {
			changed = strings.Replace(original, "\tTags  []string\n", "\tTags  []string\n\tExtra int\n", 1)
		}
		if _, _, err := server.replaceText(s.ctx, s.project.sharedGoFile, changed); err != nil {
			return err
		}
		savedAt := time.Now()
		if err := server.saveFile(s.ctx, s.project.sharedGoFile); err != nil {
			return err
		}
		waitErr := server.waitAllAnalysed(s.ctx, s.config.analysisTimeout, pages, savedAt)
		var slowest time.Duration
		missed := 0
		for _, page := range pages {
			timing := server.events.timingFor(page, 0, savedAt)
			if !timing.found {
				missed++
				continue
			}
			perPage = append(perPage, timing.toDiagnostics)
			slowest = max(slowest, timing.toDiagnostics)
		}
		if waitErr != nil {
			timeouts += missed
			s.result.note("save %d: %d of %d open pages not re-analysed: %v", save, missed, len(pages), waitErr)
			if !errors.Is(waitErr, errAnalysisTimeout) {
				return waitErr
			}
			s.recordGoroutineDump(server)
			break
		}
		allPages = append(allPages, slowest)
	}
	s.result.setLatency("save_to_page_republish", perPage)
	s.result.setLatency("save_to_all_pages_republished", allPages)
	s.result.setMetric("pages_open", "count", classInfo, float64(len(pages)))
	s.result.setMetric("republish_timeouts", "count", classInfo, float64(timeouts))
	if timeouts > 0 {
		s.result.flag("%d open pages were not re-analysed after a shared Go file save", timeouts)
		return fmt.Errorf("%w: %d open pages were not re-analysed after a shared Go file save", errAnalysisTimeout, timeouts)
	}
	return s.endMeasure(server)
}

func runHoverDefinitionSweep(s *session) error {
	server, err := s.launchInitialised()
	if err != nil {
		return err
	}
	if err := s.openAndAnalyse(server, s.project.sweepPages); err != nil {
		return err
	}
	var candidates []sweepPosition
	for _, path := range s.project.sweepPages {
		for _, position := range identifierPositions(path, server.documents[path].text) {
			position.goplsBridge = s.config.goplsBridge
			candidates = append(candidates, position)
		}
	}
	if len(candidates) > s.config.sweepPositions {
		reduced := make([]sweepPosition, 0, s.config.sweepPositions)
		for index := range s.config.sweepPositions {
			reduced = append(reduced, candidates[index*len(candidates)/s.config.sweepPositions])
		}
		candidates = reduced
	}
	if s.config.goplsBridge {
		if err := s.waitForGoplsBridge(server, candidates); err != nil {
			return err
		}
	}
	for index := range candidates {
		candidates[index].underError = server.events.underError(candidates[index].path, candidates[index].line, candidates[index].character)
	}
	s.beginMeasure(server)
	latencies := map[string][]time.Duration{}
	empty := map[string]int{}
	tally := newSweepTally()
	failures := 0
	for _, position := range candidates {
		tally.countPosition(position)
		for _, method := range []string{"textDocument/hover", "textDocument/definition"} {
			requestContext, cancel := context.WithTimeoutCause(s.ctx, s.config.requestTimeout, fmt.Errorf("%s timed out", method))
			started := time.Now()
			response, err := server.positionRequest(requestContext, method, position.path, position.line, position.character)
			elapsed := time.Since(started)
			cancel()
			if err != nil {
				failures++
				continue
			}
			name := strings.TrimPrefix(method, "textDocument/")
			latencies[name] = append(latencies[name], elapsed)
			if isEmptyResult(response) {
				empty[name]++
				tally.countEmpty(name, position)
			}
		}
	}
	for name, values := range latencies {
		s.result.setLatency(name, values)
	}
	s.result.setMetric("request_failures", "count", classInfo, float64(failures))
	for _, name := range []string{"hover", "definition"} {
		s.result.setMetric(name+"_empty_results", "count", classInfo, float64(empty[name]))
	}
	tally.record(s.result, []string{"hover", "definition"})
	return s.endMeasure(server)
}

func (s *session) waitForGoplsBridge(server *monitoredServer, candidates []sweepPosition) error {
	index := slices.IndexFunc(candidates, func(position sweepPosition) bool {
		return position.region == regionGoScript && position.shouldResolve()
	})
	if index < 0 {
		return nil
	}
	probe := candidates[index]
	started := time.Now()
	ctx, cancel := context.WithTimeoutCause(s.ctx, s.config.analysisTimeout, fmt.Errorf("%w: the gopls bridge never answered a Go script hover", errAnalysisTimeout))
	defer cancel()
	for {
		requestContext, cancelRequest := context.WithTimeoutCause(ctx, s.config.requestTimeout, errors.New("gopls bridge probe timed out"))
		response, err := server.positionRequest(requestContext, "textDocument/hover", probe.path, probe.line, probe.character)
		cancelRequest()
		if err == nil && !isEmptyResult(response) {
			s.result.setLatency("gopls_bridge_ready", []time.Duration{time.Since(started)})
			return nil
		}
		if err := pause(ctx, s.config.sampleInterval); err != nil {
			return err
		}
	}
}

func isEmptyResult(response []byte) bool {
	trimmed := strings.TrimSpace(string(response))
	return trimmed == "" || trimmed == "null" || trimmed == "[]" || trimmed == "{}"
}

func runIdle(s *session) error {
	server, err := s.launchInitialised()
	if err != nil {
		return err
	}
	pages := s.project.openPages[:min(len(s.project.openPages), s.config.openPages)]
	if err := s.openAndAnalyse(server, pages); err != nil {
		return err
	}
	s.beginMeasure(server)
	if err := pause(s.ctx, s.config.idle); err != nil {
		return err
	}
	samples, _ := server.samples.snapshot()
	idleEnd := time.Now()
	tail := rssBetween(samples, idleEnd.Add(-s.config.idle/idleTailFraction), idleEnd)
	if len(tail) == 0 {
		if status, known := s.processStatus(server); known {
			tail = []int64{status.rssBytes}
		}
	}
	if len(tail) > 0 {
		afterIdle := median(tail)
		s.result.setMebibytes("rss_after_idle_mib", afterIdle)
		if s.postOpenKnown {
			s.result.setMetric("rss_idle_drop_mib", "MiB", classInfo, float64(s.postOpenRSS-afterIdle)/bytesPerMebibyte)
		}
	}
	s.result.setMetric("pages_open", "count", classInfo, float64(len(pages)))
	return s.endMeasure(server)
}

func runIdleEdit(s *session) error {
	if s.config.idleRelease <= 0 {
		return errors.New("idle_edit needs a positive -lsp.idle-release")
	}
	server, err := s.launchInitialised()
	if err != nil {
		return err
	}
	path := s.project.typingPage
	if err := s.openAndAnalyse(server, []string{path}); err != nil {
		return err
	}
	s.beginMeasure(server)
	if err := pause(s.ctx, s.config.idleRelease+idleReleaseSettle); err != nil {
		return err
	}
	text := server.documents[path].text
	anchor := strings.Index(text, typingAnchor)
	if anchor < 0 {
		return fmt.Errorf("typing anchor missing from %s", path)
	}
	cursor := anchor + len(typingAnchor)
	for _, prefix := range []string{"first_edit_after_idle", "second_edit_after_idle"} {
		text = text[:cursor] + "z" + text[cursor:]
		cursor++
		version, sentAt, err := server.replaceText(s.ctx, path, text)
		if err != nil {
			return err
		}
		if err := server.waitAnalysed(s.ctx, s.config.analysisTimeout, path, version, sentAt); err != nil {
			return s.withStderr(server, err)
		}
		s.recordEdits(server, path, prefix, []sentEdit{{sentAt: sentAt, version: version}})
	}
	return s.endMeasure(server)
}

func runManyInstances(s *session) error {
	servers := make([]*monitoredServer, 0, s.config.instances)
	burstEnds := make([]time.Time, 0, s.config.instances)
	parent := s.t.TempDir()
	for instance := range s.config.instances {
		project := buildProject(s.t, s.config.repoRoot, s.project.name, filepath.Join(parent, "instance"+strconv.Itoa(instance)))
		instanceSession := *s
		instanceSession.project = project
		server, err := instanceSession.launchInitialised()
		if err != nil {
			return err
		}
		if err := instanceSession.openAndAnalyse(server, []string{project.typingPage}); err != nil {
			return err
		}
		outcome, err := instanceSession.typingBurst(server, project.typingPage, max(1, s.config.keystrokes/2))
		if err != nil {
			return err
		}
		burstEnds = append(burstEnds, time.Now())
		s.recordEdits(server, project.typingPage, "keystroke", outcome.edits)
		servers = append(servers, server)
	}
	plan := newInstancePhasePlan(burstEnds, s.config.settle, s.config.idleRelease)
	if err := pause(s.ctx, time.Until(plan.end)); err != nil {
		return err
	}
	readings := make([]instanceReading, 0, len(servers))
	var summedHWM int64
	everyHWMKnown := true
	for index, server := range servers {
		samples, failures := server.samples.snapshot()
		if failures > 0 {
			s.result.note("instance %d: %d /proc samples failed", index, failures)
		}
		status, known := s.processStatus(server)
		everyHWMKnown = everyHWMKnown && known
		summedHWM += status.hwmBytes
		reading := plan.read(index, samples, status.rssBytes)
		readings = append(readings, reading)
		if reading.steady > 0 {
			s.result.setMebibytes("instance_"+strconv.Itoa(index)+"_steady_same_phase_mib", reading.steady)
		}
		if reading.afterIdleRelease > 0 {
			s.result.setMebibytes("instance_"+strconv.Itoa(index)+"_after_idle_release_mib", reading.afterIdleRelease)
		}
	}
	summary := summariseInstances(readings)
	if !slices.ContainsFunc(readings, func(reading instanceReading) bool { return reading.steady <= 0 }) {
		s.result.setMebibytes("rss_summed_steady_same_phase_mib", summary.summedSteady)
		s.result.setMebibytes("rss_steady_mib", summary.summedSteady/int64(len(readings)))
	}
	if !slices.ContainsFunc(readings, func(reading instanceReading) bool { return reading.afterIdleRelease <= 0 }) {
		s.result.setMebibytes("rss_summed_after_idle_release_mib", summary.summedAfterIdleRelease)
	}
	if everyHWMKnown {
		s.result.setMebibytes("rss_summed_peak_hwm_mib", summedHWM)
	}
	s.result.setMetric("instances", "count", classInfo, float64(len(servers)))
	s.result.setMetric("instance_steady_window_seconds", "s", classInfo, plan.steadyWindow.Seconds())
	return nil
}

type instancePhasePlan struct {
	end                  time.Time
	afterIdleReleaseFrom time.Time
	burstEnds            []time.Time
	steadyWindow         time.Duration
}

type instanceReading struct {
	steady           int64
	afterIdleRelease int64
}

type instanceSummary struct {
	summedSteady           int64
	summedAfterIdleRelease int64
}

func newInstancePhasePlan(burstEnds []time.Time, settle, idleRelease time.Duration) instancePhasePlan {
	steadyWindow := settle
	if idleRelease > 0 {
		steadyWindow = min(settle, idleRelease/2)
	}
	lastEnd := slices.MaxFunc(burstEnds, func(left, right time.Time) int { return left.Compare(right) })
	afterIdleReleaseFrom := lastEnd.Add(max(steadyWindow, idleRelease+idleReleaseSettle))
	return instancePhasePlan{
		burstEnds:            burstEnds,
		steadyWindow:         steadyWindow,
		afterIdleReleaseFrom: afterIdleReleaseFrom,
		end:                  afterIdleReleaseFrom.Add(afterIdleReleaseWindow),
	}
}

func (p instancePhasePlan) read(index int, samples []processSample, current int64) instanceReading {
	return instanceReading{
		steady:           medianOr(rssBetween(samples, p.burstEnds[index], p.burstEnds[index].Add(p.steadyWindow)), current),
		afterIdleRelease: medianOr(rssBetween(samples, p.afterIdleReleaseFrom, p.end), current),
	}
}

func summariseInstances(readings []instanceReading) instanceSummary {
	var summary instanceSummary
	for _, reading := range readings {
		summary.summedSteady += reading.steady
		summary.summedAfterIdleRelease += reading.afterIdleRelease
	}
	return summary
}

func medianOr(values []int64, fallback int64) int64 {
	if len(values) == 0 {
		return fallback
	}
	return median(values)
}

func runSoak(s *session) error {
	server, err := s.launchInitialised()
	if err != nil {
		return err
	}
	pool := append(slices.Clone(s.project.sharedImporters), s.project.openPages...)
	held := min(len(pool), s.config.openPages)
	if err := s.openAndAnalyse(server, pool[:held]); err != nil {
		return err
	}
	if err := server.openFile(s.ctx, s.project.sharedGoFile); err != nil {
		return err
	}
	sharedOriginal := server.documents[s.project.sharedGoFile].text
	openOrder := slices.Clone(pool[:held])
	s.beginMeasure(server)
	deadline := time.Now().Add(s.config.soakDuration)
	var edits []time.Duration
	iterations, opens, closes, saves := 0, 0, 0, 0
	for time.Now().Before(deadline) {
		page := pool[iterations%len(pool)]
		iterations++
		if _, open := server.documents[page]; !open {
			if len(openOrder) >= held+soakPagesHeldOpenPadding {
				if err := server.closeFile(s.ctx, openOrder[0]); err != nil {
					return err
				}
				openOrder = openOrder[1:]
				closes++
			}
			if err := s.openAndAnalyse(server, []string{page}); err != nil {
				return err
			}
			openOrder = append(openOrder, page)
			opens++
		}
		original := server.documents[page].text
		if strings.Contains(original, typingAnchor) {
			outcome, err := s.typingBurst(server, page, soakEditKeystrokes)
			if err != nil {
				return err
			}
			for _, edit := range outcome.edits {
				if timing := server.events.timingFor(page, edit.version, edit.sentAt); timing.found {
					edits = append(edits, timing.toDiagnostics)
				}
			}
			version, sentAt, err := server.replaceText(s.ctx, page, original)
			if err != nil {
				return err
			}
			if err := server.waitAnalysed(s.ctx, s.config.analysisTimeout, page, version, sentAt); err != nil {
				return s.withStderr(server, err)
			}
		}
		if iterations%soakSaveEvery == 0 {
			changed := sharedOriginal
			if saves%2 == 0 {
				changed = strings.Replace(sharedOriginal, "\tTags  []string\n", "\tTags  []string\n\tSoak  int\n", 1)
			}
			if _, _, err := server.replaceText(s.ctx, s.project.sharedGoFile, changed); err != nil {
				return err
			}
			if err := server.saveFile(s.ctx, s.project.sharedGoFile); err != nil {
				return err
			}
			saves++
		}
		if err := pause(s.ctx, s.config.cadence*10); err != nil {
			return err
		}
	}
	s.result.setLatency("soak_keystroke_to_diagnostics", edits)
	s.result.setMetric("soak_iterations", "count", classInfo, float64(iterations))
	s.result.setMetric("soak_opens", "count", classInfo, float64(opens))
	s.result.setMetric("soak_closes", "count", classInfo, float64(closes))
	s.result.setMetric("soak_saves", "count", classInfo, float64(saves))
	samples, _ := server.samples.snapshot()
	series := rssSeries(samples, s.measureStart)
	perMinute := make([]timedValue, 0, len(series))
	for _, point := range series {
		perMinute = append(perMinute, timedValue{OffsetSeconds: point.OffsetSeconds / 60, Value: point.Value})
	}
	slope := linearSlope(perMinute)
	secondHalf := perMinute[len(perMinute)/2:]
	lateSlope := linearSlope(secondHalf)
	s.result.setMetric("rss_soak_slope_mib_per_min", "MiB", classMemory, slope)
	s.result.setMetric("rss_soak_late_slope_mib_per_min", "MiB", classMemory, lateSlope)
	if lateSlope > soakSlopeFlagMebibytes {
		s.result.flag("RSS still rising %.2f MiB/min in the second half of the soak", lateSlope)
	}
	return s.endMeasure(server)
}

type profileCapture struct {
	done    chan struct{}
	err     error
	cpu     []byte
	seconds int
}

func startProfileCapture(config benchConfig, endpoint *pprofEndpoint) *profileCapture {
	capture := &profileCapture{done: make(chan struct{}), seconds: config.profileSeconds}
	go func() {
		defer close(capture.done)
		timeout := time.Duration(config.profileSeconds)*time.Second + profileFetchGrace
		ctx, cancel := context.WithTimeoutCause(context.Background(), timeout, errors.New("CPU profile fetch timed out"))
		defer cancel()
		capture.cpu, capture.err = endpoint.fetch(ctx, "profile?seconds="+strconv.Itoa(config.profileSeconds), maxProfileBodyBytes)
	}()
	return capture
}

func (s *session) finishProfile(server *monitoredServer) {
	if s.profile == nil {
		return
	}
	if time.Since(s.measureStart) > time.Duration(s.profile.seconds)*time.Second {
		s.result.note("the measured phase outlasted the %ds CPU profile; raise lsp.profile-seconds", s.profile.seconds)
	}
	<-s.profile.done
	prefix := filepath.Join(s.config.outDir, fmt.Sprintf("profile-%s-%s-%s", s.project.name, s.result.Session, time.Now().UTC().Format("20060102T150405Z")))
	if s.profile.err != nil {
		s.result.note("CPU profile failed: %v", s.profile.err)
	} else {
		s.writeProfile(prefix, "cpu", s.profile.cpu)
	}
	ctx, cancel := context.WithTimeoutCause(context.Background(), heapProfileFetchTimeout, errors.New("heap profile fetch timed out"))
	defer cancel()
	for _, kind := range []string{"heap", "allocs", "goroutine"} {
		body, err := server.pprof.fetch(ctx, kind, maxProfileBodyBytes)
		if err != nil {
			s.result.note("%s profile failed: %v", kind, err)
			continue
		}
		s.writeProfile(prefix, kind, body)
	}
	s.profile = nil
}

func (s *session) writeProfile(prefix, kind string, body []byte) {
	destination := prefix + "-" + kind + ".pprof"
	if err := os.WriteFile(destination, body, 0o600); err != nil {
		s.result.note("writing %s profile: %v", kind, err)
		return
	}
	s.result.note("%s profile: %s", kind, destination)
}

func TestParseByteSize(t *testing.T) {
	size, err := parseByteSize("256MiB")
	require.NoError(t, err)
	assert.Equal(t, int64(256<<20), size)
	size, err = parseByteSize("1GiB")
	require.NoError(t, err)
	assert.Equal(t, int64(1<<30), size)
}

func TestPositionsAreUTF16(t *testing.T) {
	line, column := positionOf("ab\n£€x", len("ab\n£€"))
	assert.Equal(t, 1, line)
	assert.Equal(t, 2, column)
	positions := identifierPositions("page.pk", "{{ state.Title }}\n  é name")
	require.Len(t, positions, 3)
	assert.Equal(t, sweepPosition{path: "page.pk", token: "name", region: regionTemplateMarkup, line: 1, character: 4}, positions[2])
}

func TestSessionBoundCountsTheSoakOnlyForTheSoakSession(t *testing.T) {
	config := benchConfig{analysisTimeout: time.Minute, soakDuration: time.Hour, coldRepeats: 1, saves: 1, instances: 1}
	assert.Less(t, sessionBound(config, "typing_burst"), time.Hour)
	assert.Greater(t, sessionBound(config, "soak"), time.Hour)
	config.saves = 3
	assert.Equal(t, sessionBound(config, "typing_burst")+2*time.Minute, sessionBound(config, "shared_go_save"))
}

func TestIsEmptyResult(t *testing.T) {
	assert.True(t, isEmptyResult([]byte("null")))
	assert.True(t, isEmptyResult([]byte(" [] ")))
	assert.False(t, isEmptyResult([]byte(`{"contents":"x"}`)))
}

func TestBurstEndTimingUsesTheFinalVersion(t *testing.T) {
	events := newEventLog()
	path := "/tmp/page.pk"
	start := time.Now()
	notify := func(method string, payload map[string]any, offset time.Duration) {
		encoded, err := json.Marshal(payload)
		require.NoError(t, err)
		events.recordNotification(method, encoded, start.Add(offset))
	}
	notify(methodPublishDiagnosis, map[string]any{"uri": fileURI(path), "version": 1, "diagnostics": []any{}}, 5*time.Millisecond)
	notify(methodAnalysisComplete, map[string]any{"uri": fileURI(path), "version": 1}, 6*time.Millisecond)
	notify(methodPublishDiagnosis, map[string]any{"uri": fileURI(path), "version": 3, "diagnostics": []any{}}, 40*time.Millisecond)
	notify(methodPublishDiagnosis, map[string]any{"uri": fileURI(path), "version": 2, "diagnostics": []any{}}, 45*time.Millisecond)
	notify(methodPublishDiagnosis, map[string]any{"uri": fileURI(path), "version": 3, "diagnostics": []any{}}, 50*time.Millisecond)
	notify(methodAnalysisComplete, map[string]any{"uri": fileURI(path), "version": 3}, 52*time.Millisecond)

	server := &monitoredServer{serverProcess: &serverProcess{events: events}}
	current := &session{result: newSessionResult(&benchProject{name: "small"}, "typing_burst")}
	burst := []sentEdit{{sentAt: start, version: 1}, {sentAt: start.Add(10 * time.Millisecond), version: 2}, {sentAt: start.Add(20 * time.Millisecond), version: 3}}
	current.recordBurstEnds(server, path, "burst_end", [][]sentEdit{burst})

	assert.InDelta(t, 30, current.result.Latencies["burst_end_to_diagnostics"].P50Ms, 0.001)
	assert.InDelta(t, 32, current.result.Latencies["burst_end_to_analysis_complete"].P50Ms, 0.001)
	assert.InDelta(t, 20, current.result.Latencies["burst_end_to_versioned_diagnostics"].P50Ms, 0.001)
	assert.InDelta(t, 1, current.result.Metrics["burst_end_publish_version_regressions"].Value, 0)
	require.Len(t, current.result.Flags, 1)
}

func instanceSamples(burstEnd time.Time, idleRelease, until time.Duration) []processSample {
	var samples []processSample
	for offset := time.Duration(0); offset <= until; offset += 500 * time.Millisecond {
		rss := int64(instanceTestSteady)
		if offset > idleRelease {
			rss = instanceTestReleased
		}
		samples = append(samples, processSample{at: burstEnd.Add(offset), rssBytes: rss})
	}
	return samples
}

func TestInstancePhasePlanReadsEveryInstanceAtTheSamePhase(t *testing.T) {
	first := time.Unix(10_000, 0)
	second := first.Add(40 * time.Second)
	idleRelease := 30 * time.Second
	plan := newInstancePhasePlan([]time.Time{first, second}, 10*time.Second, idleRelease)
	samples := [][]processSample{
		instanceSamples(first, idleRelease, plan.end.Sub(first)),
		instanceSamples(second, idleRelease, plan.end.Sub(second)),
	}

	readings := []instanceReading{plan.read(0, samples[0], 0), plan.read(1, samples[1], 0)}
	summary := summariseInstances(readings)

	assert.Equal(t, int64(2*instanceTestSteady), summary.summedSteady, "both instances are read before their idle release, however long the session ran")
	assert.Equal(t, int64(2*instanceTestReleased), summary.summedAfterIdleRelease, "both instances are read after their idle release")
	assert.False(t, plan.afterIdleReleaseFrom.Before(second.Add(idleRelease)), "the after-idle window starts once the last instance has released")
	assert.Equal(t, afterIdleReleaseWindow, plan.end.Sub(plan.afterIdleReleaseFrom))
}

func TestInstancePhasePlanKeepsTheSteadyWindowBeforeTheIdleRelease(t *testing.T) {
	testCases := []struct {
		name        string
		settle      time.Duration
		idleRelease time.Duration
		want        time.Duration
	}{
		{name: "settle shorter than half the idle release", settle: 10 * time.Second, idleRelease: 30 * time.Second, want: 10 * time.Second},
		{name: "settle longer than the idle release", settle: time.Minute, idleRelease: 30 * time.Second, want: 15 * time.Second},
		{name: "idle release disabled", settle: time.Second, idleRelease: 0, want: time.Second},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			plan := newInstancePhasePlan([]time.Time{time.Unix(1, 0)}, testCase.settle, testCase.idleRelease)

			assert.Equal(t, testCase.want, plan.steadyWindow)
			assert.False(t, plan.end.Before(time.Unix(1, 0).Add(testCase.idleRelease)), "the session waits past the idle release")
		})
	}
}

func TestInstancePhasePlanFallsBackToTheCurrentReadingWithoutSamples(t *testing.T) {
	plan := newInstancePhasePlan([]time.Time{time.Unix(1, 0)}, time.Second, 30*time.Second)

	reading := plan.read(0, nil, 77)

	require.Equal(t, int64(77), reading.steady)
	assert.Equal(t, int64(77), reading.afterIdleRelease)
}

func TestSessionNotesAnUnreadableProcessInsteadOfRecordingZero(t *testing.T) {
	server := &monitoredServer{serverProcess: &serverProcess{pid: -1}}
	current := &session{result: newSessionResult(&benchProject{name: "small"}, "idle")}

	_, cpuKnown := current.processCPU(server)
	_, statusKnown := current.processStatus(server)
	current.recordPostOpen(server)

	assert.False(t, cpuKnown)
	assert.False(t, statusKnown)
	assert.False(t, current.postOpenKnown)
	assert.NotContains(t, current.result.Metrics, "rss_post_open_mib")
	require.Len(t, current.result.Notes, 3)
	assert.Contains(t, current.result.Notes[0], "CPU times unavailable")
	assert.Contains(t, current.result.Notes[1], "process status unavailable")
}

func TestWriteProfileNotesAWriteFailure(t *testing.T) {
	current := &session{result: newSessionResult(&benchProject{name: "small"}, "typing_burst")}
	prefix := filepath.Join(t.TempDir(), "missing", "profile")

	current.writeProfile(prefix, "heap", []byte("profile"))

	require.Len(t, current.result.Notes, 1)
	assert.Contains(t, current.result.Notes[0], "writing heap profile")
}

func TestWriteProfileNotesTheWrittenPath(t *testing.T) {
	current := &session{result: newSessionResult(&benchProject{name: "small"}, "typing_burst")}
	prefix := filepath.Join(t.TempDir(), "profile")

	current.writeProfile(prefix, "cpu", []byte("profile"))

	content, err := os.ReadFile(prefix + "-cpu.pprof")
	require.NoError(t, err)
	assert.Equal(t, "profile", string(content))
	require.Len(t, current.result.Notes, 1)
	assert.Equal(t, "cpu profile: "+prefix+"-cpu.pprof", current.result.Notes[0])
}
