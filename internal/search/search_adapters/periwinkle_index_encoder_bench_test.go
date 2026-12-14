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

package search_adapters

import (
	"context"
	"testing"

	"piko.sh/piko/internal/search/search_domain"
	"piko.sh/piko/internal/testutil/searchcorpus"
)

func BenchmarkPeriwinkleIndexEncode(b *testing.B) {
	items := searchcorpus.Markdown(b)
	for _, mode := range testModes {
		capture := &capturingIndexEncoder{}
		config := search_domain.DefaultIndexBuildConfig()
		if _, err := search_domain.NewIndexBuilder(capture).BuildIndex(context.Background(), "bench", items, mode.mode, config); err != nil {
			b.Fatalf("building index: %v", err)
		}
		encoder := NewPeriwinkleIndexEncoder()
		b.Run(mode.name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				if _, err := encoder.EncodeIndex(capture.index); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
