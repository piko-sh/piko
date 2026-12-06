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

package chat

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBroadcastReturnsAssignedIDAndEpoch(t *testing.T) {
	h := newChatHub("run1")

	first := h.Broadcast(Message{Username: "alice", Text: "hi"})
	second := h.Broadcast(Message{Username: "bob", Text: "hello"})

	assert.Equal(t, uint64(1), first.ID)
	assert.Equal(t, uint64(2), second.ID)
	assert.Equal(t, "run1", first.Epoch)
	assert.Equal(t, "run1", second.Epoch)

	history := h.History()
	require.Len(t, history, 2)
	assert.Equal(t, second, history[1])
}

func TestLastSeenID(t *testing.T) {
	h := newChatHub("run2")
	message := h.Broadcast(Message{Text: "hi"})

	testCases := []struct {
		name        string
		lastEventID string
		want        uint64
	}{
		{name: "empty header", lastEventID: "", want: 0},
		{name: "same run", lastEventID: eventID(message), want: 1},
		{name: "same run later ID", lastEventID: "run2-42", want: 42},
		{name: "earlier run", lastEventID: "run1-42", want: 0},
		{name: "bare ID from an old client", lastEventID: "42", want: 0},
		{name: "malformed ID", lastEventID: "run2-x", want: 0},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, h.lastSeenID(tc.lastEventID))
		})
	}
}
