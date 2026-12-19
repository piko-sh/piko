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

package collection_domain

import (
	"fmt"
	"testing"
)

type benchmarkPost struct {
	Title  string
	Slug   string
	Tags   []string
	Weight int
}

func BenchmarkDecodeCollectionBlob(b *testing.B) {
	for _, size := range benchmarkBlobSizes {
		blob, _ := encodeBenchmarkBlob(b, size)
		b.Run(fmt.Sprintf("items=%d", size), func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				posts, err := DecodeCollectionBlob[benchmarkPost](b.Context(), blob)
				if err != nil {
					b.Fatal(err)
				}
				if len(posts) != size {
					b.Fatalf("decoded %d posts, want %d", len(posts), size)
				}
			}
		})
	}
}
