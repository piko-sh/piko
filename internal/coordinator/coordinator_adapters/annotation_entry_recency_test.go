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

package coordinator_adapters

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestEntryRecency_PopsTheLeastRecentlyUsedFirst(t *testing.T) {
	t.Parallel()

	type touch struct {
		key       string
		usedNanos int64
	}
	tests := []struct {
		name    string
		touches []touch
		want    []string
	}{
		{
			name:    "older uses come first",
			touches: []touch{{"0c", 30}, {"0a", 10}, {"0b", 20}},
			want:    []string{"0a", "0b", "0c"},
		},
		{
			name:    "equal uses come in key order",
			touches: []touch{{"0b", 10}, {"0c", 10}, {"0a", 10}},
			want:    []string{"0a", "0b", "0c"},
		},
		{
			name:    "a later use moves an entry to the back",
			touches: []touch{{"0a", 10}, {"0b", 20}, {"0c", 30}, {"0a", 40}},
			want:    []string{"0b", "0c", "0a"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			recency := newEntryRecency(0)
			for _, entry := range tc.touches {
				recency.touch(entry.key, entry.usedNanos)
			}

			var popped []string
			for recency.queue.Len() > 0 {
				popped = append(popped, recency.popOldest())
			}

			assert.Equal(t, tc.want, popped)
			assert.Empty(t, recency.items)
		})
	}
}
