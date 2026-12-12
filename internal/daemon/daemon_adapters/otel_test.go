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

package daemon_adapters

import (
	"fmt"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/metric"
)

func TestCachedAddOptions_ReusesTheOptionForAPathAndMethod(t *testing.T) {
	t.Parallel()

	first := cachedAddOptions("/otel-test/reuse", "GET")
	second := cachedAddOptions("/otel-test/reuse", "GET")
	other := cachedAddOptions("/otel-test/reuse", "POST")

	require.Len(t, first, 1)
	require.Len(t, other, 1)
	assert.Same(t, &first[0], &second[0], "the same path and method must share one option slice")
	assert.NotSame(t, &first[0], &other[0], "a different method must get its own option slice")
}

func TestCachedAddOptions_IsSafeForConcurrentUse(t *testing.T) {
	t.Parallel()

	const workers = 16

	var waitGroup sync.WaitGroup
	for range workers {
		waitGroup.Go(func() {
			assert.NotEmpty(t, cachedAddOptions("/otel-test/concurrent", "GET"))
		})
	}
	waitGroup.Wait()

	cache := metricAttrCache.Load()
	require.NotNil(t, cache)
	assert.Contains(t, *cache, metricAttrKey{path: "/otel-test/concurrent", method: "GET"})
}

func TestCachedAddOptions_ConcurrentWritersNeverLoseEntries(t *testing.T) {
	t.Parallel()

	const workers = 32

	options := make([][]metric.AddOption, workers)
	var waitGroup sync.WaitGroup
	for index := range workers {
		waitGroup.Go(func() {
			options[index] = cachedAddOptions(fmt.Sprintf("/otel-test/writer-%d", index), "POST")
		})
	}
	waitGroup.Wait()

	cache := metricAttrCache.Load()
	require.NotNil(t, cache)
	for index := range workers {
		key := metricAttrKey{path: fmt.Sprintf("/otel-test/writer-%d", index), method: "POST"}
		require.Contains(t, *cache, key, "a concurrent copy-on-write update must not drop another writer's entry")
		assert.Same(t, &options[index][0], &(*cache)[key][0], "the published options must be the ones returned to the writer")
	}
}

func TestMetricInstrumentsAreRegistered(t *testing.T) {
	t.Parallel()

	assert.NotNil(t, httpResponseSize)
	assert.NotNil(t, pageRequestCount)
	assert.NotNil(t, actionRequestCount)
	assert.NotNil(t, serverStartupDuration)
	assert.NotNil(t, serverShutdownDuration)
	assert.NotNil(t, tlsCertificateReloadErrorCount)
}

func TestCachedAddOptions_FallsBackToUncachedPastCap(t *testing.T) {
	metricAttrWriteMu.Lock()
	previous := metricAttrCache.Load()
	full := make(map[metricAttrKey][]metric.AddOption, maxMetricAttrCacheEntries)
	for index := range maxMetricAttrCacheEntries {
		key := metricAttrKey{path: fmt.Sprintf("/cap/%d", index), method: "GET"}
		full[key] = buildAddOptions(key.path, key.method)
	}
	metricAttrCache.Store(&full)
	metricAttrWriteMu.Unlock()

	t.Cleanup(func() {
		metricAttrWriteMu.Lock()
		metricAttrCache.Store(previous)
		metricAttrWriteMu.Unlock()
	})

	existingFirst := cachedAddOptions("/cap/0", "GET")
	existingSecond := cachedAddOptions("/cap/0", "GET")
	assert.Same(t, &existingFirst[0], &existingSecond[0], "cached entries must still be reused when at cap")

	overflowFirst := cachedAddOptions("/cap/overflow", "GET")
	overflowSecond := cachedAddOptions("/cap/overflow", "GET")
	require.Len(t, overflowFirst, 1)
	require.Len(t, overflowSecond, 1)
	assert.NotSame(t, &overflowFirst[0], &overflowSecond[0], "overflow entries must not be inserted into the cache")

	cache := metricAttrCache.Load()
	require.NotNil(t, cache)
	assert.Len(t, *cache, maxMetricAttrCacheEntries)
	assert.NotContains(t, *cache, metricAttrKey{path: "/cap/overflow", method: "GET"})
}

func BenchmarkCachedAddOptions_Parallel(b *testing.B) {
	paths := []string{"/bench/a", "/bench/b", "/bench/c", "/bench/d"}
	for _, path := range paths {
		cachedAddOptions(path, "GET")
	}

	b.ReportAllocs()
	b.RunParallel(func(pb *testing.PB) {
		index := 0
		for pb.Next() {
			_ = cachedAddOptions(paths[index&3], "GET")
			index++
		}
	})
}
