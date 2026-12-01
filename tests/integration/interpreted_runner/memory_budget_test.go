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

package interpreted_test

import (
	"context"
	"crypto/sha256"
	"fmt"
	"math"
	"net/http"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"piko.sh/piko"
	"piko.sh/piko/internal/testutil/allocbudget"
)

const (
	memoryBudgetChildEnv                            = "PIKO_INTERPRETED_MEMORY_BUDGET_CHILD"
	memoryBudgetCase                                = "30_concurrent_large_struct_map"
	memoryBudgetHeapBytesBeforeTypePipeline         = 79_700_000
	memoryBudgetMeasuredResidentTypeDataGrowthBytes = 10_600_000
	memoryBudgetHeapBytes                           = memoryBudgetHeapBytesBeforeTypePipeline + memoryBudgetMeasuredResidentTypeDataGrowthBytes
	memoryBudgetHeadroomPercent                     = 10
	memoryBudgetCalibrationBytes                    = 16 << 20
	memoryBudgetCalibrationRounds                   = 3
	memoryBudgetLoadSlowdownThatJustifiesARetry     = 1.5
	memoryBudgetCalibrationHashesPerMeasurement     = 4
)

var (
	memoryBudgetReport = regexp.MustCompile(`heap_inuse_bytes=(\d+) build_ms=(\d+)`)
)

func TestInterpretedBuildMemoryBudget(t *testing.T) {
	if os.Getenv(memoryBudgetChildEnv) != "" {
		measureInterpretedBuild(t)
		return
	}
	if testing.Short() {
		t.Skip("skipping the interpreted build memory budget in short mode")
	}
	allocbudget.SkipIfUnmeasurable(t)
	limit := uint64(memoryBudgetHeapBytes) * (100 + memoryBudgetHeadroomPercent) / 100
	runMeasuredBuild(t, "priming")
	idleCalibration := measureCalibrationWorkload()
	heap := runMeasuredBuild(t, "measured")
	if heap <= limit {
		return
	}
	loadedCalibration := measureCalibrationWorkload()
	slowdown := float64(loadedCalibration) / float64(idleCalibration)
	t.Logf("first attempt measured %d bytes, over the %d-byte limit; calibration took %s before and %s after (%.2fx)",
		heap, limit, idleCalibration, loadedCalibration, slowdown)
	require.GreaterOrEqualf(t, slowdown, memoryBudgetLoadSlowdownThatJustifiesARetry,
		"the dev-i build keeps %d bytes in use, over the %d-byte budget plus %d%%, and the machine was not measurably loaded (calibration slowdown %.2fx), so the measurement stands",
		heap, memoryBudgetHeapBytes, memoryBudgetHeadroomPercent, slowdown)
	retried := runMeasuredBuild(t, "retried")
	require.LessOrEqualf(t, retried, limit,
		"the dev-i build keeps %d then %d bytes in use, over the %d-byte budget plus %d%%, on a retry granted for machine load",
		heap, retried, memoryBudgetHeapBytes, memoryBudgetHeadroomPercent)
}

func measureCalibrationWorkload() time.Duration {
	payload := make([]byte, memoryBudgetCalibrationBytes)
	for index := range payload {
		payload[index] = byte(index)
	}
	fastest := time.Duration(math.MaxInt64)
	for range memoryBudgetCalibrationRounds {
		started := time.Now()
		for range memoryBudgetCalibrationHashesPerMeasurement {
			sum := sha256.Sum256(payload)
			payload[0] = sum[0]
		}
		fastest = min(fastest, time.Since(started))
	}
	return fastest
}

func runMeasuredBuild(t *testing.T, purpose string) uint64 {
	t.Helper()
	command := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestInterpretedBuildMemoryBudget$", "-test.count=1", "-test.v")
	command.Env = append(os.Environ(), memoryBudgetChildEnv+"=1")
	output, err := command.CombinedOutput()
	require.NoError(t, err, "the %s build failed:\n%s", purpose, output)
	report := memoryBudgetReport.FindSubmatch(output)
	require.NotNil(t, report, "the %s build printed no report:\n%s", purpose, output)
	heap, err := strconv.ParseUint(string(report[1]), 10, 64)
	require.NoError(t, err)
	t.Logf("%s dev-i build of %s: heap in use %d bytes, built in %s ms", purpose, memoryBudgetCase, heap, report[2])
	return heap
}

func measureInterpretedBuild(t *testing.T) {
	t.Helper()
	resetGlobalStateForTestIsolation()
	tc := testCase{Name: memoryBudgetCase, Path: "testdata/" + memoryBudgetCase}
	spec := loadTestSpec(t, tc)
	server, _, cleanup := setupServer(t, tc, spec)
	defer cleanup()
	defer server.Close()

	started := time.Now()
	require.NoError(t, server.Generate(context.Background(), piko.RunModeDevInterpreted))
	built := time.Since(started)
	response := serveWithin(t, server.GetHandler(), spec.RequestURL, requestTimeout)
	_ = response.Body.Close()
	require.Equal(t, http.StatusOK, response.StatusCode)

	runtime.GC()
	runtime.GC()
	var stats runtime.MemStats
	runtime.ReadMemStats(&stats)
	fmt.Printf("heap_inuse_bytes=%d build_ms=%d\n", stats.HeapInuse, built.Milliseconds())
}
