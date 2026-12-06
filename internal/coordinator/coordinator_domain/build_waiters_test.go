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

package coordinator_domain

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBuildWaiters_CountsWaitersPerSignature(t *testing.T) {
	t.Parallel()

	var waiters buildWaiters
	first := &buildWaiter{signature: "home"}
	second := &buildWaiter{signature: "home"}
	waiters.add("home-1", first)
	waiters.add("home-2", second)

	assert.True(t, waiters.hasSignature("home"))
	assert.False(t, waiters.hasSignature("about"))

	assert.True(t, waiters.removeIfCurrent("home-1", first))
	assert.True(t, waiters.hasSignature("home"), "another waiter still has the signature")

	assert.True(t, waiters.removeIfCurrent("home-2", second))
	assert.False(t, waiters.hasSignature("home"))
	assert.Empty(t, waiters.signatures)
}

func TestBuildWaiters_RemoveIfCurrentKeepsAReplacement(t *testing.T) {
	t.Parallel()

	var waiters buildWaiters
	original := &buildWaiter{signature: "home"}
	replacement := &buildWaiter{signature: "about"}
	waiters.add("hash", original)
	waiters.add("hash", replacement)

	assert.False(t, waiters.removeIfCurrent("hash", original))
	assert.False(t, waiters.hasSignature("home"))
	assert.True(t, waiters.hasSignature("about"))

	stored, ok := waiters.get("hash")
	require.True(t, ok)
	assert.Same(t, replacement, stored)
}

func TestBuildWaiters_TakeMatchingTakesEachWaiterOnce(t *testing.T) {
	t.Parallel()

	var waiters buildWaiters
	waiters.add("home-1", &buildWaiter{signature: "home"})
	waiters.add("home-2", &buildWaiter{signature: "home"})
	waiters.add("about-1", &buildWaiter{signature: "about"})

	taken := waiters.takeMatching(func(waiter *buildWaiter) bool { return waiter.signature == "home" })

	assert.Len(t, taken, 2)
	assert.False(t, waiters.hasSignature("home"))
	assert.Empty(t, waiters.takeMatching(func(waiter *buildWaiter) bool { return waiter.signature == "home" }))
	_, aboutKept := waiters.get("about-1")
	assert.True(t, aboutKept)
}

func TestBuildWaiters_ZeroValueAnswersLookups(t *testing.T) {
	t.Parallel()

	var waiters buildWaiters

	_, ok := waiters.get("missing")
	assert.False(t, ok)
	assert.False(t, waiters.hasSignature("missing"))
	assert.False(t, waiters.removeIfCurrent("missing", &buildWaiter{}))
	assert.Empty(t, waiters.takeMatching(func(*buildWaiter) bool { return true }))
}
