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
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	modeSmoke   = "smoke"
	modeFull    = "full"
	modeSoak    = "soak"
	modeProfile = "profile"
)

var (
	flagMode            = flag.String("lsp.mode", "", "benchmark mode: smoke, full, soak or profile (empty skips the benchmark)")
	flagBinary          = flag.String("lsp.binary", "", "prebuilt pikopls binary (default: build cmd/pikopls)")
	flagProjects        = flag.String("lsp.projects", "", "comma-separated projects: small, medium, large, two_module")
	flagSessions        = flag.String("lsp.sessions", "", "comma-separated sessions (default: every session for the mode)")
	flagOut             = flag.String("lsp.out", "", "directory for results (default: <repo>/.bench/lsp)")
	flagLabel           = flag.String("lsp.label", "", "label stored in the results file")
	flagCadence         = flag.Duration("lsp.cadence", 30*time.Millisecond, "delay between simulated keystrokes")
	flagKeystrokes      = flag.Int("lsp.keystrokes", 48, "keystrokes per typing burst")
	flagTypingCycles    = flag.Int("lsp.typing-cycles", 5, "typing bursts per typing_cycles session, with RSS read after each")
	flagIdle            = flag.Duration("lsp.idle", 60*time.Second, "idle period of the idle session")
	flagIdleRelease     = flag.Duration("lsp.idle-release", 30*time.Second, "idle period after which pikopls returns freed memory, passed as --idle-release; many_instances reads every instance before and after it")
	flagSettle          = flag.Duration("lsp.settle", 10*time.Second, "quiet period after each session's activity, used for steady-state RSS")
	flagSampleInterval  = flag.Duration("lsp.sample-interval", 100*time.Millisecond, "interval between /proc samples")
	flagPprof           = flag.Bool("lsp.pprof", false, "start pikopls with --pprof and sample Go heap and goroutines (perturbs timings)")
	flagGoplsBridge     = flag.Bool("lsp.gopls-bridge", false, "start pikopls with --gopls-bridge, so the sweep also expects Go script symbols to resolve (needs gopls on PATH)")
	flagRuntimeInterval = flag.Duration("lsp.runtime-interval", time.Second, "interval between Go heap samples when lsp.pprof is set")
	flagServerCPUs      = flag.String("lsp.server-cpus", "", "taskset CPU list for pikopls (empty: no pinning)")
	flagAnalysisTimeout = flag.Duration("lsp.analysis-timeout", 10*time.Minute, "bound on any wait for analysis")
	flagRequestTimeout  = flag.Duration("lsp.request-timeout", 30*time.Second, "bound on any single request")
	flagColdRepeats     = flag.Int("lsp.cold-repeats", 3, "fresh processes measured by the cold_open session")
	flagSweepPositions  = flag.Int("lsp.sweep-positions", 200, "positions visited by the hover and definition sweep")
	flagSaves           = flag.Int("lsp.saves", 3, "saves of the shared Go file")
	flagOpenPages       = flag.Int("lsp.open-pages", 8, "pages held open by the multi-document sessions")
	flagInstances       = flag.Int("lsp.instances", 4, "pikopls processes run side by side by the many_instances session")
	flagSoakDuration    = flag.Duration("lsp.soak-duration", 30*time.Minute, "length of the soak session")
	flagGoMemLimit      = flag.String("lsp.gomemlimit", "", "GOMEMLIMIT for pikopls, for example 256MiB (empty: unset)")
	flagProfileSeconds  = flag.Int("lsp.profile-seconds", 30, "CPU profile length in profile mode")
	flagCompareBase     = flag.String("lsp.compare-base", "", "base results file for TestLSPBenchCompare")
	flagCompareHead     = flag.String("lsp.compare-head", "", "head results file for TestLSPBenchCompare")
	flagMemoryThreshold = flag.Float64("lsp.compare-memory-threshold", 5, "percentage rise in a memory metric that counts as a regression")
	flagLatencyThresh   = flag.Float64("lsp.compare-latency-threshold", 10, "percentage rise in a latency or CPU metric that counts as a regression")
	flagCompareFail     = flag.Bool("lsp.compare-fail", false, "fail TestLSPBenchCompare when a memory regression is flagged")
	flagCompareFailLat  = flag.Bool("lsp.compare-fail-latency", false, "also fail TestLSPBenchCompare on latency and CPU regressions")
	defaultSessions     = "cold_open,typing_burst,typing_cycles,script_edit,shared_go_save,hover_definition_sweep,idle,many_instances"
	modeTable           = map[string]modeDefaults{
		modeSmoke: {
			projects: "small,medium",
			sessions: defaultSessions,
			values: map[string]string{
				"lsp.keystrokes": "16", "lsp.typing-cycles": "2", "lsp.idle": "3s", "lsp.settle": "1s",
				"lsp.cold-repeats": "1", "lsp.sweep-positions": "20", "lsp.saves": "1", "lsp.open-pages": "4",
				"lsp.instances": "2", "lsp.analysis-timeout": "90s",
			},
		},
		modeFull: {
			projects: "small,medium,large,two_module",
			sessions: defaultSessions,
			values:   map[string]string{},
		},
		modeSoak: {
			projects: "medium",
			sessions: "soak",
			values:   map[string]string{"lsp.sample-interval": "1s"},
		},
		modeProfile: {
			projects: "medium",
			sessions: "typing_burst",
			values:   map[string]string{"lsp.pprof": "true", "lsp.settle": "2s"},
		},
	}
)

type benchConfig struct {
	mode            string
	binary          string
	outDir          string
	label           string
	serverCPUs      string
	goMemLimit      string
	repoRoot        string
	projects        []string
	sessions        []string
	cadence         time.Duration
	idle            time.Duration
	idleRelease     time.Duration
	settle          time.Duration
	sampleInterval  time.Duration
	runtimeInterval time.Duration
	analysisTimeout time.Duration
	requestTimeout  time.Duration
	soakDuration    time.Duration
	keystrokes      int
	typingCycles    int
	coldRepeats     int
	sweepPositions  int
	saves           int
	openPages       int
	instances       int
	profileSeconds  int
	pprof           bool
	goplsBridge     bool
}

type modeDefaults struct {
	values   map[string]string
	projects string
	sessions string
}

func loadConfig(mode string) (benchConfig, error) {
	defaults, known := modeTable[mode]
	if !known {
		return benchConfig{}, fmt.Errorf("unknown lsp.mode %q", mode)
	}
	explicit := map[string]bool{}
	flag.Visit(func(set *flag.Flag) { explicit[set.Name] = true })
	for name, value := range defaults.values {
		if explicit[name] {
			continue
		}
		if err := flag.Set(name, value); err != nil {
			return benchConfig{}, fmt.Errorf("applying %s default %s=%s: %w", mode, name, value, err)
		}
	}

	repoRoot, err := findRepoRoot()
	if err != nil {
		return benchConfig{}, err
	}
	outDir := *flagOut
	if outDir == "" {
		outDir = filepath.Join(repoRoot, ".bench", "lsp")
	}
	config := benchConfig{
		mode:            mode,
		binary:          *flagBinary,
		outDir:          outDir,
		label:           *flagLabel,
		serverCPUs:      *flagServerCPUs,
		goMemLimit:      *flagGoMemLimit,
		repoRoot:        repoRoot,
		projects:        splitList(firstNonEmpty(*flagProjects, defaults.projects)),
		sessions:        splitList(firstNonEmpty(*flagSessions, defaults.sessions)),
		cadence:         *flagCadence,
		idle:            *flagIdle,
		idleRelease:     *flagIdleRelease,
		settle:          *flagSettle,
		sampleInterval:  *flagSampleInterval,
		runtimeInterval: *flagRuntimeInterval,
		analysisTimeout: *flagAnalysisTimeout,
		requestTimeout:  *flagRequestTimeout,
		soakDuration:    *flagSoakDuration,
		keystrokes:      *flagKeystrokes,
		typingCycles:    *flagTypingCycles,
		coldRepeats:     max(1, *flagColdRepeats),
		sweepPositions:  *flagSweepPositions,
		saves:           max(1, *flagSaves),
		openPages:       max(1, *flagOpenPages),
		instances:       max(1, *flagInstances),
		profileSeconds:  max(1, *flagProfileSeconds),
		pprof:           *flagPprof,
		goplsBridge:     *flagGoplsBridge,
	}
	return config, nil
}

func (c benchConfig) describe() map[string]string {
	return map[string]string{
		"mode":             c.mode,
		"projects":         strings.Join(c.projects, ","),
		"sessions":         strings.Join(c.sessions, ","),
		"cadence":          c.cadence.String(),
		"keystrokes":       fmt.Sprint(c.keystrokes),
		"typing_cycles":    fmt.Sprint(c.typingCycles),
		"idle":             c.idle.String(),
		"idle_release":     c.idleRelease.String(),
		"settle":           c.settle.String(),
		"sample_interval":  c.sampleInterval.String(),
		"runtime_interval": c.runtimeInterval.String(),
		"pprof":            fmt.Sprint(c.pprof),
		"gopls_bridge":     fmt.Sprint(c.goplsBridge),
		"server_cpus":      c.serverCPUs,
		"gomemlimit":       c.goMemLimit,
		"cold_repeats":     fmt.Sprint(c.coldRepeats),
		"sweep_positions":  fmt.Sprint(c.sweepPositions),
		"saves":            fmt.Sprint(c.saves),
		"open_pages":       fmt.Sprint(c.openPages),
		"instances":        fmt.Sprint(c.instances),
		"soak_duration":    c.soakDuration.String(),
	}
}

func findRepoRoot() (string, error) {
	candidate, err := filepath.Abs(filepath.Join("..", "..", ".."))
	if err != nil {
		return "", fmt.Errorf("resolving repository root: %w", err)
	}
	content, err := os.ReadFile(filepath.Join(candidate, "go.mod")) //nolint:gosec // repository go.mod
	if err != nil {
		return "", fmt.Errorf("reading repository go.mod: %w", err)
	}
	if !strings.Contains(string(content), "module piko.sh/piko\n") {
		return "", fmt.Errorf("%s is not the piko repository root", candidate)
	}
	return candidate, nil
}

func splitList(raw string) []string {
	var items []string
	for item := range strings.SplitSeq(raw, ",") {
		if trimmed := strings.TrimSpace(item); trimmed != "" {
			items = append(items, trimmed)
		}
	}
	return items
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}
