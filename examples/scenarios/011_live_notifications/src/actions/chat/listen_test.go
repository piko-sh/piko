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
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// sentEvent is one event written to a fakeChatStream.
type sentEvent struct {
	data  any
	id    string
	event string
}

// fakeChatStream records the events written by streamChat.
type fakeChatStream struct {
	events      chan sentEvent
	done        chan struct{}
	sendErr     error
	lastEventID string
}

func (s *fakeChatStream) LastEventID() string { return s.lastEventID }

func (s *fakeChatStream) Send(event string, data any) error {
	s.events <- sentEvent{event: event, data: data}
	return nil
}

func (s *fakeChatStream) SendWithID(id string, event string, data any) error {
	if s.sendErr != nil {
		return s.sendErr
	}
	s.events <- sentEvent{id: id, event: event, data: data}
	return nil
}

func (s *fakeChatStream) SendHeartbeat() error { return nil }

func (s *fakeChatStream) Done() <-chan struct{} { return s.done }

func TestStreamChatReplaysMissingHistory(t *testing.T) {
	testCases := []struct {
		name        string
		lastEventID string
		wantIDs     []string
	}{
		{name: "first connection", lastEventID: "", wantIDs: []string{"run2-1", "run2-2", "run2-3"}},
		{name: "same run", lastEventID: "run2-2", wantIDs: []string{"run2-3"}},
		{name: "same run fully caught up", lastEventID: "run2-3", wantIDs: nil},
		{name: "earlier run", lastEventID: "run1-2", wantIDs: []string{"run2-1", "run2-2", "run2-3"}},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			h := newChatHub("run2")
			for _, text := range []string{"one", "two", "three"} {
				h.Broadcast(Message{Text: text})
			}
			stream := newFakeChatStream(tc.lastEventID)
			errs := runStreamChat(t, h, stream)

			var replayed []string
			for {
				event := <-stream.events
				if event.event == "connected" {
					break
				}
				assert.Equal(t, "chat", event.event)
				replayed = append(replayed, event.id)
			}
			assert.Equal(t, tc.wantIDs, replayed)

			close(stream.done)
			require.NoError(t, <-errs)
		})
	}
}

func TestStreamChatForwardsLiveMessages(t *testing.T) {
	h := newChatHub("run1")
	stream := newFakeChatStream("")
	errs := runStreamChat(t, h, stream)

	connected := <-stream.events
	require.Equal(t, "connected", connected.event)

	sent := h.Broadcast(Message{Username: "alice", Text: "hi"})
	live := <-stream.events
	assert.Equal(t, "chat", live.event)
	assert.Equal(t, "run1-1", live.id)
	assert.Equal(t, sent, live.data)

	close(stream.done)
	require.NoError(t, <-errs)
}

func TestStreamChatReturnsReplayError(t *testing.T) {
	h := newChatHub("run1")
	h.Broadcast(Message{Text: "hi"})
	stream := newFakeChatStream("")
	stream.sendErr = errors.New("client gone")

	err := streamChat(h, stream)

	require.ErrorIs(t, err, stream.sendErr)
}

// newFakeChatStream creates a stream that records sent events.
//
// Takes lastEventID (string) which supplies the simulated reconnection header.
//
// Returns *fakeChatStream which records events in send order.
func newFakeChatStream(lastEventID string) *fakeChatStream {
	return &fakeChatStream{
		events:      make(chan sentEvent, historySize+1),
		done:        make(chan struct{}),
		lastEventID: lastEventID,
	}
}

// runStreamChat starts the chat stream in a goroutine.
//
// Takes t (*testing.T) which marks the call as a test helper.
// Takes h (*chatHub) which supplies messages.
// Takes stream (*fakeChatStream) which records events.
//
// Returns <-chan error which receives the stream result once.
func runStreamChat(t *testing.T, h *chatHub, stream *fakeChatStream) <-chan error {
	t.Helper()
	errs := make(chan error, 1)
	go func() { errs <- streamChat(h, stream) }()
	return errs
}
