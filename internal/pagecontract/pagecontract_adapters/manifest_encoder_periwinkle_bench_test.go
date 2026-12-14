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

package pagecontract_adapters

import (
	"fmt"
	"testing"

	"piko.sh/piko/internal/pagecontract/pagecontract_dto"
	"piko.sh/piko/internal/pwkframe/pwkframetest"
)

type manifestBenchmarkFormat struct {
	encode func(tb testing.TB, manifest *pagecontract_dto.Manifest) []byte
	load   func(tb testing.TB, data []byte) *pagecontract_dto.Manifest
	name   string
}

var (
	manifestBenchmarkFormats = []manifestBenchmarkFormat{
		{
			name:   "Periwinkle",
			encode: mustEncodeManifest,
			load: func(tb testing.TB, data []byte) *pagecontract_dto.Manifest {
				manifest, err := NewPeriwinkleManifestProviderFromBytes(data).Load(tb.Context())
				if err != nil {
					tb.Fatal(err)
				}
				return manifest
			},
		},
	}
)

var (
	manifestBenchmarkPageCounts = []int{50, 2000}
)

func BenchmarkManifestEncode(b *testing.B) {
	for _, pageCount := range manifestBenchmarkPageCounts {
		manifest := syntheticManifest(pageCount)
		for _, format := range manifestBenchmarkFormats {
			b.Run(fmt.Sprintf("pages=%d/format=%s", pageCount, format.name), func(b *testing.B) {
				b.ReportAllocs()
				var size int
				for b.Loop() {
					size = len(format.encode(b, manifest))
				}
				b.ReportMetric(float64(size), "file-B")
			})
		}
	}
}

func BenchmarkManifestLoad(b *testing.B) {
	for _, pageCount := range manifestBenchmarkPageCounts {
		manifest := syntheticManifest(pageCount)
		for _, format := range manifestBenchmarkFormats {
			data := format.encode(b, manifest)
			b.Run(fmt.Sprintf("pages=%d/format=%s", pageCount, format.name), func(b *testing.B) {
				b.ReportAllocs()
				for b.Loop() {
					_ = format.load(b, data)
				}
				pwkframetest.ReportRetainedHeap(b, func() any {
					copied := append([]byte(nil), data...)
					return format.load(b, copied)
				})
			})
		}
	}
}
