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
	"time"

	"piko.sh/piko"
)

// ListenInput is empty - the listen stream takes no parameters.
type ListenInput struct{}

// ListenOutput is the non-streaming fallback response.
type ListenOutput struct {
	Active bool `json:"active"`
}

// chatStream delivers chat events and reports when a client disconnects.
type chatStream interface {
	// LastEventID reads the client's reconnection header.
	//
	// Returns string which contains the last event ID supplied by the client.
	LastEventID() string

	// Send writes an event without an ID.
	//
	// Takes event (string) which names the event.
	// Takes data (any) which supplies the payload.
	//
	// Returns error when the event cannot be sent.
	Send(event string, data any) error

	// SendWithID writes an event with an ID the client can use to resume the stream.
	//
	// Takes id (string) which identifies the event on reconnection.
	// Takes event (string) which names the event.
	// Takes data (any) which supplies the payload.
	//
	// Returns error when the event cannot be sent.
	SendWithID(id string, event string, data any) error

	// SendHeartbeat writes a keep-alive comment to the stream.
	//
	// Returns error when the heartbeat cannot be sent.
	SendHeartbeat() error

	// Done signals the end of the connection.
	//
	// Returns <-chan struct{} which closes when the client disconnects.
	Done() <-chan struct{}
}

// ListenAction streams chat messages to the client via SSE. It subscribes to the hub and
// forwards messages in real time.
type ListenAction struct {
	piko.ActionMetadata
}

// Call is the non-streaming fallback.
func (a *ListenAction) Call(_ ListenInput) (ListenOutput, error) {
	return ListenOutput{Active: true}, nil
}

// StreamProgress subscribes to the chat hub and streams messages. On connect, it replays
// recent message history. The stream stays open until the client disconnects.
func (a *ListenAction) StreamProgress(stream *piko.SSEStream) error {
	return streamChat(hub, stream)
}

// streamChat replays the history the client is missing and then forwards live messages
// until the client disconnects.
//
// Takes h (*chatHub) which supplies the history and live messages.
// Takes stream (chatStream) which receives the events.
//
// Returns error when an event cannot be written.
func streamChat(h *chatHub, stream chatStream) error {
	// Subscribe BEFORE reading history to avoid missing messages between the history read
	// and subscription.
	msgCh, unsubscribe := h.Subscribe()
	defer unsubscribe()

	lastSeenID := h.lastSeenID(stream.LastEventID())

	// Replay recent history (skip messages the client already has).
	for _, message := range h.History() {
		if message.ID <= lastSeenID {
			continue
		}
		if err := stream.SendWithID(eventID(message), "chat", message); err != nil {
			return err
		}
	}

	// Signal the client that the stream is ready (no event ID).
	if err := stream.Send("connected", map[string]string{"status": "ok"}); err != nil {
		return err
	}

	// Enter live mode: forward messages until the client disconnects.
	heartbeat := time.NewTicker(15 * time.Second)
	defer heartbeat.Stop()

	for {
		select {
		case <-stream.Done():
			return nil
		case message, ok := <-msgCh:
			if !ok {
				return nil
			}
			if err := stream.SendWithID(eventID(message), "chat", message); err != nil {
				return err
			}
		case <-heartbeat.C:
			if err := stream.SendHeartbeat(); err != nil {
				return err
			}
		}
	}
}
