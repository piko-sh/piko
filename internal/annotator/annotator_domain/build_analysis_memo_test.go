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

package annotator_domain

import (
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestOnceMemo_ComputesOncePerKey(t *testing.T) {
	var memo onceMemo[string, int]
	calls := 0
	compute := func() int {
		calls++
		return 42
	}

	value, computed, err := memo.get(t.Context(), "a", compute)
	require.NoError(t, err)
	assert.Equal(t, 42, value)
	assert.True(t, computed)

	value, computed, err = memo.get(t.Context(), "a", compute)
	require.NoError(t, err)
	assert.Equal(t, 42, value)
	assert.False(t, computed)
	assert.Equal(t, 1, calls)
}

func TestOnceMemo_PanickingComputationReturnsErrorToEveryCaller(t *testing.T) {
	var memo onceMemo[string, int]
	calls := 0
	compute := func() int {
		calls++
		panic("boom")
	}

	_, computed, err := memo.get(t.Context(), "a", compute)
	require.ErrorIs(t, err, errMemoisedComputationPanicked)
	assert.Contains(t, err.Error(), "boom")
	assert.True(t, computed)

	_, computed, err = memo.get(t.Context(), "a", compute)
	require.ErrorIs(t, err, errMemoisedComputationPanicked)
	assert.False(t, computed)
	assert.Equal(t, 1, calls)
}

func TestOnceMemo_ConcurrentCallersShareThePanicError(t *testing.T) {
	var memo onceMemo[string, int]
	release := make(chan struct{})
	compute := func() int {
		<-release
		panic("boom")
	}

	const callers = 8
	errs := make([]error, callers)
	var group sync.WaitGroup
	for index := range callers {
		group.Go(func() {
			_, _, errs[index] = memo.get(t.Context(), "a", compute)
		})
	}
	close(release)
	group.Wait()

	for _, err := range errs {
		require.ErrorIs(t, err, errMemoisedComputationPanicked)
	}
}
