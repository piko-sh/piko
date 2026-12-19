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

package pwkframetest

import (
	"runtime"
	"runtime/debug"
	"testing"
)

const (
	// retainedHeapMetric is the unit reported by ReportRetainedHeap.
	retainedHeapMetric = "retained-B"
)

// ReportRetainedHeap reports the increase in live heap bytes as the retained-B metric.
//
// Call once outside the timed loop because measurement stops the timer. The result
// includes process-wide changes while the returned object remains reachable.
//
// Takes b (*testing.B) which receives the metric.
// Takes retain (func() any) which builds and returns the value to measure.
//
// Returns uint64 which is the retained byte count, or zero when the heap shrank.
func ReportRetainedHeap(b *testing.B, retain func() any) uint64 {
	b.Helper()
	b.StopTimer()
	defer b.StartTimer()

	retained := measureRetainedHeap(retain)
	b.ReportMetric(float64(retained), retainedHeapMetric)
	return retained
}

// measureRetainedHeap measures the change in live heap size while retaining an object.
//
// Allocations by other goroutines can affect the process-wide result.
//
// Takes retain (func() any) which builds and returns the value to measure.
//
// Returns uint64 which is the retained byte count, or zero when the heap shrank.
func measureRetainedHeap(retain func() any) uint64 {
	baseline := settledHeapAlloc()
	value := retain()
	after := settledHeapAlloc()
	runtime.KeepAlive(value)
	if after <= baseline {
		return 0
	}
	return after - baseline
}

// settledHeapAlloc frees unused memory twice and returns the live heap size.
//
// Each debug.FreeOSMemory call runs a full collection before it returns pages to the
// operating system, which leaves HeapAlloc unchanged. The second collection frees
// objects whose finalisers ran during the first.
//
// Returns uint64 which is HeapAlloc after both collections.
func settledHeapAlloc() uint64 {
	debug.FreeOSMemory()
	debug.FreeOSMemory()
	var stats runtime.MemStats
	runtime.ReadMemStats(&stats)
	return stats.HeapAlloc
}
