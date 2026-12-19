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

package search_domain_test

import (
	"context"
	"testing"

	"piko.sh/piko/internal/search/search_adapters"
	"piko.sh/piko/internal/search/search_domain"
	"piko.sh/piko/internal/search/search_dto"
	"piko.sh/piko/internal/testutil/searchcorpus"
)

func BenchmarkSearchIndexEncode(b *testing.B) {
	items := searchcorpus.Markdown(b)
	builder := search_domain.NewIndexBuilder(search_adapters.NewPeriwinkleIndexEncoder())
	for _, mode := range []struct {
		name string
		mode search_dto.SearchMode
	}{{name: "fast", mode: search_dto.SearchModeFast}, {name: "smart", mode: search_dto.SearchModeSmart}} {
		config := search_domain.DefaultIndexBuildConfig()
		prepared, err := search_domain.PrepareIndex(context.Background(), "bench", items, mode.mode, config)
		if err != nil {
			b.Fatal(err)
		}
		b.Run(mode.name, func(b *testing.B) {
			b.ReportAllocs()
			var size int
			for b.Loop() {
				encoded, encodeErr := prepared.Encode(builder)
				if encodeErr != nil {
					b.Fatal(encodeErr)
				}
				size = len(encoded)
			}
			b.ReportMetric(float64(size), "index-B")
		})
	}
}
