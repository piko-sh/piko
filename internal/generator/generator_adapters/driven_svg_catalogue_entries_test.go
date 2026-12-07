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

package generator_adapters

import (
	"sync"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/svgasset"
)

func TestSVGWarningRecord_LogsEachKeyOnce(t *testing.T) {
	t.Parallel()

	record := newSVGWarningRecord()
	assert.True(t, record.firstTime("a"))
	assert.False(t, record.firstTime("a"))
	assert.True(t, record.firstTime("b"))

	var nilRecord *svgWarningRecord
	assert.True(t, nilRecord.firstTime("a"))
	assert.True(t, nilRecord.firstTime("a"), "a nil record keeps nothing, so every warning is logged")
}

func TestParseSVGEntry_APanickingBuildGivesAnInvalidEntryThatIsNotCached(t *testing.T) {
	t.Parallel()

	adapter, err := NewSVGCatalogueAdapter(openTestReadOnlySandbox(t, t.TempDir()))
	require.NoError(t, err)
	var parseCalls atomic.Int64
	adapter.parseFunc = func(_ []byte, _ ...svgasset.ParseOption) (*svgasset.ParsedSVG, error) {
		parseCalls.Add(1)
		panic("parser failed")
	}
	raw := []byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24"><path d="M0 0"/></svg>`)

	entry := adapter.parseSVGEntry(t.Context(), "icons/broken", "icons/broken.svg", raw, "digest-1")

	assert.False(t, entry.Valid, "a panicked build falls back to the runtime lookup")
	assert.Equal(t, "icons/broken", entry.AssetID)
	assert.Equal(t, int64(1), parseCalls.Load())

	adapter.parseFunc = nil
	entry = adapter.parseSVGEntry(t.Context(), "icons/broken", "icons/broken.svg", raw, "digest-1")

	assert.True(t, entry.Valid, "an entry from a panicked build is not cached, so the next load builds again")
}

func TestParseSVGEntry_EveryWaiterOfAPanickingSharedBuildGetsAnInvalidEntry(t *testing.T) {
	t.Parallel()

	adapter, err := NewSVGCatalogueAdapter(openTestReadOnlySandbox(t, t.TempDir()))
	require.NoError(t, err)
	release := make(chan struct{})
	adapter.parseFunc = func(_ []byte, _ ...svgasset.ParseOption) (*svgasset.ParsedSVG, error) {
		<-release
		panic("parser failed")
	}
	raw := []byte(`<svg xmlns="http://www.w3.org/2000/svg"><path d="M0 0"/></svg>`)

	const waiters = 8
	results := make(chan bool, waiters)
	var group sync.WaitGroup
	for range waiters {
		group.Go(func() {
			entry := adapter.parseSVGEntry(t.Context(), "icons/shared", "icons/shared.svg", raw, "digest-2")
			results <- entry.Valid
		})
	}
	close(release)
	group.Wait()
	close(results)

	count := 0
	for valid := range results {
		assert.False(t, valid)
		count++
	}
	assert.Equal(t, waiters, count, "no waiter is lost to the panic")
}
