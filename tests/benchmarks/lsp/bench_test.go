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
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestLSPBench(t *testing.T) {
	if *flagMode == "" {
		t.Skip("set -lsp.mode=smoke|full|soak|profile to run the pikopls benchmark")
	}
	config, err := loadConfig(*flagMode)
	require.NoError(t, err)
	require.NoError(t, os.MkdirAll(config.outDir, 0o750))
	for _, name := range config.sessions {
		_, known := lookupSession(name)
		require.True(t, known, "unknown session %q", name)
	}

	binary := buildServerBinary(t, config)
	results := &runResults{
		StartedAt:     time.Now().UTC(),
		Config:        config.describe(),
		Label:         firstNonEmpty(config.label, config.mode),
		Mode:          config.mode,
		Machine:       collectMachineInfo(config.repoRoot),
		Server:        collectServerInfo(binary, config),
		SchemaVersion: resultsSchemaVersion,
	}

	for _, projectName := range config.projects {
		for _, sessionName := range config.sessions {
			definition, _ := lookupSession(sessionName)
			t.Run(projectName+"/"+sessionName, func(t *testing.T) {
				project := buildProject(t, config.repoRoot, projectName, t.TempDir())
				results.Sessions = append(results.Sessions, runSession(t, config, binary, project, definition))
			})
		}
	}

	stamp := results.StartedAt.Format("20060102T150405Z")
	base := filepath.Join(config.outDir, fmt.Sprintf("lsp-%s-%s", sanitiseLabel(results.Label), stamp))
	require.NoError(t, writeResults(base+".json", results))
	var table bytes.Buffer
	renderTables(&table, results)
	require.NoError(t, os.WriteFile(base+".txt", table.Bytes(), 0o600))
	require.NoError(t, writeResults(filepath.Join(config.outDir, "latest.json"), results))
	fmt.Fprintf(os.Stdout, "\n%s\nresults: %s.json\n", table.String(), base)
}

func TestLSPBenchCompare(t *testing.T) {
	if *flagCompareBase == "" || *flagCompareHead == "" {
		t.Skip("set -lsp.compare-base and -lsp.compare-head to compare two results files")
	}
	base, err := readResults(*flagCompareBase)
	require.NoError(t, err)
	head, err := readResults(*flagCompareHead)
	require.NoError(t, err)
	limits := thresholds{memoryPct: *flagMemoryThreshold, latencyPct: *flagLatencyThresh}
	result := compareResults(base, head, limits)
	var report bytes.Buffer
	renderComparison(&report, base, head, result, limits)
	fmt.Fprintln(os.Stdout, report.String())
	if *flagOut != "" {
		require.NoError(t, os.MkdirAll(*flagOut, 0o750))
		path := filepath.Join(*flagOut, "compare-"+time.Now().UTC().Format("20060102T150405Z")+".txt")
		require.NoError(t, os.WriteFile(path, report.Bytes(), 0o600))
	}
	if *flagCompareFail {
		require.Zero(t, result.memoryRegressions, "memory regressions over %.1f%%", limits.memoryPct)
	}
	if *flagCompareFailLat {
		require.Zero(t, result.latencyRegressions, "latency or CPU regressions over %.1f%%", limits.latencyPct)
	}
}

func sanitiseLabel(label string) string {
	return strings.Map(func(character rune) rune {
		if character == '/' || character == ' ' || character == os.PathSeparator {
			return '_'
		}
		return character
	}, label)
}
