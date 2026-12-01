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

func TestSendActionReturnsRealID(t *testing.T) {
	previous := hub
	hub = newChatHub("run1")
	t.Cleanup(func() { hub = previous })

	hub.Broadcast(Message{Text: "earlier"})
	response, err := SendAction{}.Call(SendInput{Username: "alice", Message: "hi"})
	require.NoError(t, err)
	assert.Equal(t, uint64(2), response.ID)
}
