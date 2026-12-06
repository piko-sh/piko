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

package lsp_adapters

import (
	"runtime/metrics"
)

const (
	// liveHeapMetric is the runtime metric for the heap the last collection found live.
	liveHeapMetric = "/gc/heap/live:bytes"
)

// LiveHeap reads the heap the last garbage collection found live.
//
// Returns uint64 which is the live heap in bytes, or zero when the metric is unavailable.
func LiveHeap() uint64 {
	sample := []metrics.Sample{{Name: liveHeapMetric, Value: metrics.Value{}}}
	metrics.Read(sample)
	if sample[0].Value.Kind() != metrics.KindUint64 {
		return 0
	}
	return sample[0].Value.Uint64()
}
