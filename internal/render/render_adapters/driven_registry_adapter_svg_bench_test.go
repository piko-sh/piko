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

package render_adapters

import (
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"piko.sh/piko/internal/render/render_domain"
	"piko.sh/piko/wdk/clock"
)

func BenchmarkGetAssetRawSVG_Hit(b *testing.B) {
	config := &DataLoaderAdapterConfig{
		ComponentCacheCapacity: 10,
		ComponentCacheTTL:      time.Minute,
		SVGCacheCapacity:       128,
		SVGCacheTTL:            time.Minute,
	}
	componentCache, svgCache := createCaches(config)
	b.Cleanup(func() {
		componentCache.StopAllGoroutines()
		svgCache.StopAllGoroutines()
	})
	adapter := &DataLoaderRegistryAdapter{componentCache: componentCache, svgCache: svgCache, clock: clock.RealClock()}
	ids := make([]string, 32)
	for index := range ids {
		ids[index] = "icons/icon-" + strconv.Itoa(index) + ".svg"
		svgCache.Set(ids[index], &render_domain.ParsedSvgData{})
	}
	ctx := b.Context()
	for _, id := range ids {
		_, err := adapter.GetAssetRawSVG(ctx, id)
		require.NoError(b, err)
	}

	b.Run("serial", func(b *testing.B) {
		b.ReportAllocs()
		index := 0
		for b.Loop() {
			_, _ = adapter.GetAssetRawSVG(ctx, ids[index&31])
			index++
		}
	})
	b.Run("parallel", func(b *testing.B) {
		b.ReportAllocs()
		b.RunParallel(func(pb *testing.PB) {
			index := 0
			for pb.Next() {
				_, _ = adapter.GetAssetRawSVG(ctx, ids[index&31])
				index++
			}
		})
	})
}
