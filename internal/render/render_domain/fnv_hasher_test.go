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

package render_domain

import (
	"hash/fnv"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestFNVHasher_MatchesTheStandardLibrary(t *testing.T) {
	t.Parallel()

	inputs := [][]string{{}, {""}, {"a"}, {"fill", "\x00", "#fff", "\x00"}, {"日本語", "αβγ"}}
	for _, parts := range inputs {
		reference := fnv.New64a()
		hasher := newFNVHasher()
		for _, part := range parts {
			_, _ = reference.Write([]byte(part))
			_, _ = hasher.Write([]byte(part))
		}

		assert.Equal(t, reference.Sum64(), hasher.Sum64(), "parts %q", parts)
	}
}

func BenchmarkFNVHasher_AttributeKey(b *testing.B) {
	name, value := []byte("stroke-width"), []byte("1.5")
	b.ReportAllocs()
	for b.Loop() {
		hasher := newFNVHasher()
		_, _ = hasher.Write(name)
		_, _ = hasher.Write(nullSeparator)
		_, _ = hasher.Write(value)
		_ = hasher.Sum64()
	}
}
