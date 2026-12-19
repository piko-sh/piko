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

package generation_budget_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"runtime/metrics"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"piko.sh/piko"
	"piko.sh/piko/components"
	"piko.sh/piko/internal/bootstrap"
	"piko.sh/piko/internal/testutil"
	"piko.sh/safedisk"
)

const (
	budgetEnableVariable       = "PIKO_GENERATION_BUDGET"
	budgetRecordVariable       = "PIKO_GENERATION_BUDGET_RECORD"
	budgetOutputVariable       = "PIKO_GENERATION_BUDGET_OUTPUT"
	fixtureDirectory           = "../../../../examples/scenarios/019_m3e_components/src"
	repositoryRootDirectory    = "../../../.."
	baselineFile               = "testdata/baseline.json"
	generatorSourceSandboxName = "generator-source"
	allocationGrowthLimit      = 1.25
	svgReadGrowthLimit         = 1.10
	wallTimeGrowthLimit        = 6.0
	heapSampleInterval         = 10 * time.Millisecond
)

type budgetMetrics struct {
	WallSeconds      float64 `json:"wall_seconds"`
	TotalAllocBytes  uint64  `json:"total_alloc_bytes"`
	Mallocs          uint64  `json:"mallocs"`
	PeakHeapBytes    uint64  `json:"peak_heap_bytes"`
	GCCycles         uint32  `json:"gc_cycles"`
	SVGFileOpens     int     `json:"svg_file_opens"`
	SVGDistinctFiles int     `json:"svg_distinct_files"`
	SourceWalks      int     `json:"source_walks"`
	DistFiles        int     `json:"dist_files"`
	DistBytes        int64   `json:"dist_bytes"`
}

type machineConditions struct {
	GoVersion  string `json:"go_version"`
	GOOS       string `json:"goos"`
	GOARCH     string `json:"goarch"`
	CPUModel   string `json:"cpu_model"`
	NumCPU     int    `json:"num_cpu"`
	GOMAXPROCS int    `json:"gomaxprocs"`
	GOMEMLIMIT string `json:"gomemlimit"`
	CI         string `json:"ci"`
	RecordedAt string `json:"recorded_at"`
}

type budgetRecord struct {
	Fixture string            `json:"fixture"`
	Machine machineConditions `json:"machine"`
	Metrics budgetMetrics     `json:"metrics"`
}

func TestGenerationBudget(t *testing.T) {
	if os.Getenv(budgetEnableVariable) != "1" {
		t.Skipf("set %s=1 to run the generation budget (see hack/test/generation-budget.sh)", budgetEnableVariable)
	}
	if testing.Short() {
		t.Skip("the generation budget does not run in short mode")
	}

	run := sharedGenerationRun(t)
	measurement := run.record

	report, err := json.MarshalIndent(measurement, "", "  ")
	require.NoError(t, err)
	t.Logf("generation budget measurement:\n%s", report)
	writeMeasurementOutput(t, report)

	if os.Getenv(budgetRecordVariable) == "1" {
		require.NoError(t, os.WriteFile(baselinePath, append(report, '\n'), 0o644))
		t.Logf("recorded a new baseline in %s", baselinePath)
		return
	}

	baseline := readBaseline(t)
	compareWithBaseline(t, baseline, measurement)
}

func TestGenerationBudget_SVGReadsScaleWithReferencesNotComponents(t *testing.T) {
	if os.Getenv(budgetEnableVariable) != "1" {
		t.Skipf("set %s=1 to run the generation budget (see hack/test/generation-budget.sh)", budgetEnableVariable)
	}
	if testing.Short() {
		t.Skip("the generation budget does not run in short mode")
	}

	run := sharedGenerationRun(t)
	opens := run.counter.svgOpensByPath()
	require.NotEmpty(t, opens, "the fixture's pages reference SVG icons, so the generator must read some")

	referencingComponents, err := svgReferenceCounts(run.projectDirectory)
	require.NoError(t, err)
	for path, count := range opens {
		references, referenced := referencingComponents[path]
		require.Truef(t, referenced, "%s was read %d times although no component references it; the generator must not scan the whole project for every component", path, count)
		require.LessOrEqualf(t, count, references,
			"%s was read %d times but only %d components reference it; SVG loading must scale with references, not with the component count",
			path, count, references)
	}
	t.Logf("%d SVG reads over %d distinct files", run.record.Metrics.SVGFileOpens, len(opens))
}

func svgReferenceCounts(projectDirectory string) (map[string]int, error) {
	counts := make(map[string]int)
	err := filepath.WalkDir(projectDirectory, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() || !strings.HasSuffix(path, ".pk") && !strings.HasSuffix(path, ".pkc") {
			return nil
		}
		content, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		seen := make(map[string]struct{})
		for _, match := range svgSourceAttribute.FindAllStringSubmatch(string(content), -1) {
			seen[match[1]] = struct{}{}
		}
		for svgPath := range seen {
			counts[svgPath]++
		}
		return nil
	})
	return counts, err
}

var (
	temporaryDirectories []string
	baselinePath         string
	svgSourceAttribute   = regexp.MustCompile(`<piko:svg[^>]*\bsrc="@/([^"]+\.svg)"`)
)

type generationRun struct {
	err              error
	counter          *sandboxCounter
	projectDirectory string
	record           budgetRecord
}

var (
	sharedRun     generationRun
	sharedRunOnce sync.Once
)

func sharedGenerationRun(t *testing.T) *generationRun {
	t.Helper()

	sharedRunOnce.Do(func() {
		sharedRun.err = makeGenerationRun(t, &sharedRun)
	})
	require.NoError(t, sharedRun.err, "the shared generation run failed")
	return &sharedRun
}

func makeGenerationRun(t *testing.T, run *generationRun) error {
	t.Helper()

	projectDirectory, err := prepareFixtureProject()
	if err != nil {
		return err
	}
	t.Chdir(projectDirectory)
	t.Setenv("GOWORK", "off")

	run.projectDirectory = projectDirectory
	run.counter = newSandboxCounter()
	run.record, err = measureGeneration(run.counter)
	if err != nil {
		return err
	}
	run.record.Metrics.DistFiles, run.record.Metrics.DistBytes, err = measureDirectory(filepath.Join(projectDirectory, "dist"))
	return err
}

func measureGeneration(counter *sandboxCounter) (budgetRecord, error) {
	server := piko.New(
		piko.WithCSSReset(piko.WithCSSResetComplete()),
		piko.WithComponents(components.M2()...),
		piko.WithComponents(components.M3E()...),
		bootstrap.WithSandboxFactory(counter.factory),
	)
	defer server.Close()

	sampler := startHeapSampler()
	runtime.GC()
	var before runtime.MemStats
	runtime.ReadMemStats(&before)
	started := time.Now()

	err := server.Generate(context.Background(), piko.GenerateModeAll)

	elapsed := time.Since(started)
	var after runtime.MemStats
	runtime.ReadMemStats(&after)
	peak := sampler.stop()
	if err != nil {
		return budgetRecord{}, fmt.Errorf("generating the fixture project: %w", err)
	}

	return budgetRecord{
		Fixture: filepath.Base(filepath.Dir(fixtureDirectory)),
		Machine: currentMachineConditions(),
		Metrics: budgetMetrics{
			WallSeconds:      elapsed.Seconds(),
			TotalAllocBytes:  after.TotalAlloc - before.TotalAlloc,
			Mallocs:          after.Mallocs - before.Mallocs,
			PeakHeapBytes:    peak,
			GCCycles:         after.NumGC - before.NumGC,
			SVGFileOpens:     counter.totalSVGOpens(),
			SVGDistinctFiles: len(counter.svgOpensByPath()),
			SourceWalks:      counter.totalWalks(),
			DistFiles:        0,
			DistBytes:        0,
		},
	}, nil
}

func compareWithBaseline(t *testing.T, baseline, measurement budgetRecord) {
	t.Helper()

	if baseline.Machine.CPUModel != measurement.Machine.CPUModel || baseline.Machine.NumCPU != measurement.Machine.NumCPU {
		t.Logf("the baseline was recorded on %q with %d CPUs and this run is on %q with %d CPUs; wall time is not comparable and is only checked against a %.0fx ceiling",
			baseline.Machine.CPUModel, baseline.Machine.NumCPU, measurement.Machine.CPUModel, measurement.Machine.NumCPU, wallTimeGrowthLimit)
	}

	checks := []struct {
		name     string
		baseline float64
		measured float64
		limit    float64
	}{
		{name: "allocated bytes", baseline: float64(baseline.Metrics.TotalAllocBytes), measured: float64(measurement.Metrics.TotalAllocBytes), limit: allocationGrowthLimit},
		{name: "allocation count", baseline: float64(baseline.Metrics.Mallocs), measured: float64(measurement.Metrics.Mallocs), limit: allocationGrowthLimit},
		{name: "SVG file opens", baseline: float64(baseline.Metrics.SVGFileOpens), measured: float64(measurement.Metrics.SVGFileOpens), limit: svgReadGrowthLimit},
		{name: "wall time", baseline: baseline.Metrics.WallSeconds, measured: measurement.Metrics.WallSeconds, limit: wallTimeGrowthLimit},
	}
	for _, check := range checks {
		if check.baseline <= 0 {
			t.Errorf("the baseline has no value for %s; re-record it with %s=1", check.name, budgetRecordVariable)
			continue
		}
		ratio := check.measured / check.baseline
		t.Logf("%-16s baseline %.4g, measured %.4g, ratio %.3f (limit %.2f)", check.name, check.baseline, check.measured, ratio, check.limit)
		if ratio > check.limit {
			t.Errorf("%s regressed: %.4g against a baseline of %.4g is %.2fx, above the %.2fx limit; if the increase is intended, re-record the baseline with %s=1",
				check.name, check.measured, check.baseline, ratio, check.limit, budgetRecordVariable)
		}
	}
}

func prepareFixtureProject() (string, error) {
	source, err := filepath.Abs(fixtureDirectory)
	if err != nil {
		return "", err
	}
	repositoryRoot, err := filepath.Abs(repositoryRootDirectory)
	if err != nil {
		return "", err
	}

	destination, err := os.MkdirTemp("", "piko-generation-budget-")
	if err != nil {
		return "", err
	}
	temporaryDirectories = append(temporaryDirectories, destination)
	if err := copyProject(source, destination); err != nil {
		return "", fmt.Errorf("copying the fixture: %w", err)
	}

	goModPath := filepath.Join(destination, "go.mod")
	goMod, err := os.ReadFile(goModPath)
	if err != nil {
		return "", err
	}
	if !strings.Contains(string(goMod), "piko.sh/piko => ../../../../") {
		return "", fmt.Errorf("the fixture's go.mod must replace piko.sh/piko with ../../../../")
	}
	rewritten := testutil.PinLocalReplaces(string(goMod), repositoryRoot)
	return destination, os.WriteFile(goModPath, []byte(rewritten), 0o644)
}

func copyProject(source, destination string) error {
	return filepath.WalkDir(source, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		relative, err := filepath.Rel(source, path)
		if err != nil {
			return err
		}
		if isSkippedFixturePath(relative, entry) {
			if entry.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		target := filepath.Join(destination, relative)
		if entry.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		content, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(target, content, 0o644)
	})
}

func isSkippedFixturePath(relative string, entry fs.DirEntry) bool {
	if entry.IsDir() {
		switch relative {
		case "dist", ".piko", "node_modules":
			return true
		}
		return false
	}
	switch relative {
	case "go.work", "go.work.sum", "server":
		return true
	}
	return false
}

func measureDirectory(directory string) (int, int64, error) {
	files := 0
	var size int64
	err := filepath.WalkDir(directory, func(_ string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() {
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		files++
		size += info.Size()
		return nil
	})
	return files, size, err
}

func readBaseline(t *testing.T) budgetRecord {
	t.Helper()

	content, err := os.ReadFile(baselinePath)
	require.NoErrorf(t, err, "reading %s; record one with %s=1", baselineFile, budgetRecordVariable)
	var baseline budgetRecord
	require.NoError(t, json.Unmarshal(content, &baseline))
	return baseline
}

func writeMeasurementOutput(t *testing.T, report []byte) {
	t.Helper()

	output := os.Getenv(budgetOutputVariable)
	if output == "" {
		return
	}
	require.NoError(t, os.MkdirAll(filepath.Dir(output), 0o755))
	require.NoError(t, os.WriteFile(output, append(report, '\n'), 0o644))
}

func currentMachineConditions() machineConditions {
	return machineConditions{
		GoVersion:  runtime.Version(),
		GOOS:       runtime.GOOS,
		GOARCH:     runtime.GOARCH,
		CPUModel:   cpuModel(),
		NumCPU:     runtime.NumCPU(),
		GOMAXPROCS: runtime.GOMAXPROCS(0),
		GOMEMLIMIT: os.Getenv("GOMEMLIMIT"),
		CI:         os.Getenv("CI"),
		RecordedAt: time.Now().UTC().Format(time.RFC3339),
	}
}

func cpuModel() string {
	content, err := os.ReadFile("/proc/cpuinfo")
	if err != nil {
		return "unknown"
	}
	for line := range strings.SplitSeq(string(content), "\n") {
		name, value, found := strings.Cut(line, ":")
		if found && strings.TrimSpace(name) == "model name" {
			return strings.TrimSpace(value)
		}
	}
	return "unknown"
}

type heapSampler struct {
	done     chan struct{}
	finished chan struct{}
	peak     uint64
}

func startHeapSampler() *heapSampler {
	sampler := &heapSampler{done: make(chan struct{}), finished: make(chan struct{}), peak: 0}
	go sampler.run()
	return sampler
}

func (s *heapSampler) run() {
	defer close(s.finished)
	samples := []metrics.Sample{{Name: "/memory/classes/heap/objects:bytes"}}
	ticker := time.NewTicker(heapSampleInterval)
	defer ticker.Stop()
	for {
		metrics.Read(samples)
		if samples[0].Value.Kind() == metrics.KindUint64 {
			s.peak = max(s.peak, samples[0].Value.Uint64())
		}
		select {
		case <-s.done:
			return
		case <-ticker.C:
		}
	}
}

func (s *heapSampler) stop() uint64 {
	close(s.done)
	<-s.finished
	return s.peak
}

type sandboxCounter struct {
	svgOpens map[string]int
	walks    int
	mu       sync.Mutex
}

func newSandboxCounter() *sandboxCounter {
	return &sandboxCounter{svgOpens: make(map[string]int), walks: 0}
}

func (c *sandboxCounter) factory(name, baseDirectory string, mode safedisk.Mode) (safedisk.Sandbox, error) {
	sandbox, err := safedisk.NewNoOpSandbox(baseDirectory, mode)
	if err != nil {
		return nil, fmt.Errorf("creating sandbox %q: %w", name, err)
	}
	if name != generatorSourceSandboxName {
		return sandbox, nil
	}
	return &countingSandbox{Sandbox: sandbox, counter: c}, nil
}

func (c *sandboxCounter) recordOpen(name string) {
	if !strings.EqualFold(filepath.Ext(name), ".svg") {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.svgOpens[filepath.ToSlash(name)]++
}

func (c *sandboxCounter) recordWalk() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.walks++
}

func (c *sandboxCounter) svgOpensByPath() map[string]int {
	c.mu.Lock()
	defer c.mu.Unlock()
	copied := make(map[string]int, len(c.svgOpens))
	maps.Copy(copied, c.svgOpens)
	return copied
}

func (c *sandboxCounter) totalSVGOpens() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	total := 0
	for _, count := range c.svgOpens {
		total += count
	}
	return total
}

func (c *sandboxCounter) totalWalks() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.walks
}

type countingSandbox struct {
	safedisk.Sandbox
	counter *sandboxCounter
}

func (s *countingSandbox) Open(name string) (safedisk.FileHandle, error) {
	s.counter.recordOpen(name)
	return s.Sandbox.Open(name)
}

func (s *countingSandbox) ReadFile(name string) ([]byte, error) {
	s.counter.recordOpen(name)
	return s.Sandbox.ReadFile(name)
}

func (s *countingSandbox) ReadFileLimit(name string, maxBytes int64) ([]byte, int64, error) {
	s.counter.recordOpen(name)
	return s.Sandbox.ReadFileLimit(name, maxBytes)
}

func (s *countingSandbox) WalkDir(root string, walkFunction fs.WalkDirFunc) error {
	s.counter.recordWalk()
	return s.Sandbox.WalkDir(root, walkFunction)
}
