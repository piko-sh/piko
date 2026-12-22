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

package linkguard

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	// budgetFile is the recorded budget, beside this file.
	budgetFile = "budget.json"

	// initRuns is how many times the web-only program is run under inittrace; the run
	// with the fewest piko.sh/* bytes is kept, as measure.sh does.
	initRuns = 5

	// initSlack is the fraction the piko.sh/* initialisation may exceed its budget by.
	initSlack = 0.03

	// sizeSlack is the fraction the stripped binary may exceed its budget by.
	sizeSlack = 0.01

	// commandBudget bounds one go list, go build or run of a built program.
	commandBudget = 10 * time.Minute
)

var (
	// update rewrites budget.json from this run instead of checking it.
	update = flag.Bool("update", false, "rewrite budget.json for the Go toolchain in use")

	// initLine matches one line of GODEBUG=inittrace=1 output.
	initLine = regexp.MustCompile(`^init (\S+) @.* ([0-9]+) bytes, ([0-9]+) allocs$`)

	// deniedWebOnlyPackages may never be linked by a web-only program: the public native
	// AOT contract and its opt-in producer, which only a generator that imports them pays
	// for.
	deniedWebOnlyPackages = []string{
		"piko.sh/piko/aot",
		"piko.sh/piko/aot/aotgen",
	}

	// nativePackagePattern selects the packages that exist for native AOT builds or for
	// debugging, which a web server should not need.
	nativePackagePattern = regexp.MustCompile(
		`^piko\.sh/piko/(internal/(aottypes|aotmanifest|sourcedebug|sourcemapenc|buildcapture|monitoringview)|aot(/.*)?|debugging|monitoringview)$`)

	// stillLinkedNativePackages records each native-build package a web-only program still
	// links, and why. The guard fails when one is added and when one is no longer linked,
	// so this list only shrinks, deliberately: remove an entry once the step that frees it
	// lands.
	stillLinkedNativePackages = map[string]string{
		"piko.sh/piko/debugging": "internal/profiler serves its pprof and capture handlers from it, and " +
			"WithProfiling is a web feature; its initialisation allocates nothing",
		"piko.sh/piko/internal/sourcemapenc": "the Source Map v3 encoders (VLQ, line index, document) the " +
			"compiler's capture path uses; no initialisation, and it stays shared with aot/aotgen",
		"piko.sh/piko/internal/buildcapture": "the capture port itself: interfaces and a context key, no " +
			"initialisation; it stays",
	}

	// zeroAllocationPackages must allocate nothing during package initialisation.
	zeroAllocationPackages = []string{
		"piko.sh/piko/debugging",
		"piko.sh/piko/internal/daemon/daemon_frontend",
	}
)

// budget is what budget.json holds for one Go minor version.
type budget struct {
	// Source says where the numbers came from.
	Source string `json:"source"`

	// StrippedBytes is the size of the web-only program built with -trimpath -s -w.
	StrippedBytes int64 `json:"stripped_bytes"`

	// InitPikoBytes is the bytes the piko.sh/* packages allocate while initialising.
	InitPikoBytes int64 `json:"init_piko_bytes"`

	// InitPikoAllocs is the allocations the piko.sh/* packages make while initialising.
	InitPikoAllocs int64 `json:"init_piko_allocs"`
}

// initCost is the initialisation cost of one package.
type initCost struct {
	// bytes is the bytes allocated.
	bytes int64

	// allocs is the allocations made.
	allocs int64
}

// TestWebOnly_LinksNoNativeProducer checks the web-only program's dependency list: no
// denied package, and exactly the recorded native-build packages.
func TestWebOnly_LinksNoNativeProducer(t *testing.T) {
	deps := listDeps(t, "./cmd/webonly")

	for _, denied := range deniedWebOnlyPackages {
		assert.NotContains(t, deps, denied, "a web-only program must not link %s", denied)
	}

	var linked []string
	for _, dep := range deps {
		if nativePackagePattern.MatchString(dep) {
			linked = append(linked, dep)
		}
	}
	var recorded []string
	for name := range stillLinkedNativePackages {
		recorded = append(recorded, name)
	}
	slices.Sort(linked)
	slices.Sort(recorded)
	assert.Equal(t, recorded, linked,
		"the native-build packages a web-only program links changed: remove an entry from "+
			"stillLinkedNativePackages once it is freed, and never add one without a reason")
}

// TestGenerator_LinksTheNativeProducer is the positive control: a generator that turns
// native AOT outputs on does link the producer, so the web-only check above proves
// something.
func TestGenerator_LinksTheNativeProducer(t *testing.T) {
	deps := listDeps(t, "./cmd/generator")

	assert.Contains(t, deps, "piko.sh/piko/aot/aotgen/internal/aotmanifest")
	assert.Contains(t, deps, "piko.sh/piko/aot/aotgen/internal/aottypes")
}

// TestWebOnly_StartupBudget checks the web-only program's package initialisation and
// stripped size against budget.json, or rewrites it with -update.
func TestWebOnly_StartupBudget(t *testing.T) {
	binary := filepath.Join(t.TempDir(), "webonly")
	runGo(t, "build", "-trimpath", "-ldflags=-s -w", "-o", binary, "./cmd/webonly")
	info, err := os.Stat(binary)
	require.NoError(t, err)

	costs := bestInitCosts(t, binary)
	pikoBytes, pikoAllocs := pikoTotals(costs)
	minor := goMinor(t)
	t.Logf("%s: stripped %d bytes; piko.sh/* init %d bytes, %d allocs", minor, info.Size(), pikoBytes, pikoAllocs)

	// inittrace reports only packages with initialisation work, so a package it does not
	// mention costs nothing; the dependency list proves the package is linked at all.
	deps := listDeps(t, "./cmd/webonly")
	for _, name := range zeroAllocationPackages {
		require.Contains(t, deps, name, "%s is not linked by the web-only program; update zeroAllocationPackages", name)
		cost := costs[name]
		assert.Zero(t, cost.allocs, "%s must allocate nothing at initialisation (%d bytes)", name, cost.bytes)
	}

	budgets := readBudgets(t)
	if *update {
		budgets[minor] = budget{
			Source:         fmt.Sprintf("measured by go test -update on %s", time.Now().UTC().Format(time.DateOnly)),
			StrippedBytes:  info.Size(),
			InitPikoBytes:  pikoBytes,
			InitPikoAllocs: pikoAllocs,
		}
		writeBudgets(t, budgets)
		return
	}

	recorded, ok := budgets[minor]
	require.True(t, ok, "budget.json has no entry for %s: run make linkguard-update", minor)
	assert.LessOrEqual(t, float64(pikoBytes), float64(recorded.InitPikoBytes)*(1+initSlack),
		"piko.sh/* initialisation allocates %d bytes, budget %d (+%.0f%%)", pikoBytes, recorded.InitPikoBytes, initSlack*100)
	assert.LessOrEqual(t, float64(pikoAllocs), float64(recorded.InitPikoAllocs)*(1+initSlack),
		"piko.sh/* initialisation makes %d allocations, budget %d (+%.0f%%)", pikoAllocs, recorded.InitPikoAllocs, initSlack*100)
	assert.LessOrEqual(t, float64(info.Size()), float64(recorded.StrippedBytes)*(1+sizeSlack),
		"the stripped web-only program is %d bytes, budget %d (+%.0f%%)", info.Size(), recorded.StrippedBytes, sizeSlack*100)
}

// listDeps returns the import paths pattern links.
//
// Takes pattern (string) which is the package to list.
//
// Returns []string which holds every dependency, the package included.
func listDeps(t *testing.T, pattern string) []string {
	t.Helper()

	output := runGo(t, "list", "-deps", pattern)
	return strings.Fields(output)
}

// bestInitCosts runs binary under GODEBUG=inittrace=1 initRuns times and keeps the run
// with the fewest piko.sh/* bytes, so a stray runtime allocation does not fail the guard.
//
// Takes binary (string) which is the built web-only program.
//
// Returns map[string]initCost which maps each initialised package to its cost.
func bestInitCosts(t *testing.T, binary string) map[string]initCost {
	t.Helper()

	var best map[string]initCost
	bestBytes := int64(-1)
	for range initRuns {
		costs := initCosts(t, binary)
		pikoBytes, _ := pikoTotals(costs)
		if bestBytes < 0 || pikoBytes < bestBytes {
			best, bestBytes = costs, pikoBytes
		}
	}
	return best
}

// initCosts runs binary once under GODEBUG=inittrace=1 and parses what it reports.
//
// Takes binary (string) which is the built web-only program.
//
// Returns map[string]initCost which maps each initialised package to its cost.
func initCosts(t *testing.T, binary string) map[string]initCost {
	t.Helper()

	ctx, cancel := context.WithTimeout(t.Context(), commandBudget)
	defer cancel()
	command := exec.CommandContext(ctx, binary)
	command.Env = append(os.Environ(), "GODEBUG=inittrace=1")
	var stderr bytes.Buffer
	command.Stderr = &stderr
	require.NoError(t, command.Run(), "running the web-only program: %s", stderr.String())

	costs := make(map[string]initCost)
	scanner := bufio.NewScanner(&stderr)
	for scanner.Scan() {
		match := initLine.FindStringSubmatch(scanner.Text())
		if match == nil {
			continue
		}
		allocatedBytes, bytesErr := strconv.ParseInt(match[2], 10, 64)
		allocations, allocsErr := strconv.ParseInt(match[3], 10, 64)
		require.NoError(t, errors.Join(bytesErr, allocsErr), "parsing %q", scanner.Text())
		previous := costs[match[1]]
		costs[match[1]] = initCost{bytes: previous.bytes + allocatedBytes, allocs: previous.allocs + allocations}
	}
	require.NoError(t, scanner.Err())
	require.NotEmpty(t, costs, "the web-only program reported no package initialisation")
	return costs
}

// pikoTotals sums the cost of the piko.sh/* packages.
//
// Takes costs (map[string]initCost) which maps packages to their cost.
//
// Returns int64 which is the bytes allocated.
// Returns int64 which is the allocations made.
func pikoTotals(costs map[string]initCost) (int64, int64) {
	var totalBytes, totalAllocs int64
	for name, cost := range costs {
		if strings.HasPrefix(name, "piko.sh/") {
			totalBytes += cost.bytes
			totalAllocs += cost.allocs
		}
	}
	return totalBytes, totalAllocs
}

// goMinor returns the Go minor version the programs are built with, such as "go1.27".
//
// Returns string which is the budget key.
func goMinor(t *testing.T) string {
	t.Helper()

	version := strings.TrimSpace(runGo(t, "env", "GOVERSION"))
	parts := strings.SplitN(version, ".", 3)
	require.GreaterOrEqual(t, len(parts), 2, "unexpected GOVERSION %q", version)
	return parts[0] + "." + parts[1]
}

// readBudgets reads budget.json.
//
// Returns map[string]budget which maps a Go minor version to its budget.
func readBudgets(t *testing.T) map[string]budget {
	t.Helper()

	data, err := os.ReadFile(budgetFile)
	if errors.Is(err, os.ErrNotExist) && *update {
		return make(map[string]budget)
	}
	require.NoError(t, err)
	budgets := make(map[string]budget)
	require.NoError(t, json.Unmarshal(data, &budgets))
	return budgets
}

// writeBudgets rewrites budget.json.
//
// Takes budgets (map[string]budget) which is the new content.
func writeBudgets(t *testing.T, budgets map[string]budget) {
	t.Helper()

	data, err := json.MarshalIndent(budgets, "", "  ")
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(budgetFile, append(data, '\n'), 0o600))
	t.Logf("rewrote %s", budgetFile)
}

// runGo runs the go command in this module with GOWORK=off, so the programs build from
// this module's go.mod alone, as a user's module would.
//
// Takes args (...string) which are the go command's arguments.
//
// Returns string which is the standard output.
func runGo(t *testing.T, args ...string) string {
	t.Helper()

	ctx, cancel := context.WithTimeout(t.Context(), commandBudget)
	defer cancel()
	command := exec.CommandContext(ctx, "go", args...)
	command.Env = append(os.Environ(), "GOWORK=off")
	var stdout, stderr bytes.Buffer
	command.Stdout = &stdout
	command.Stderr = &stderr
	require.NoError(t, command.Run(), "go %s: %s", strings.Join(args, " "), stderr.String())
	return stdout.String()
}
