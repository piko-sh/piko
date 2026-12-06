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
	"strconv"
	"strings"
	"sync"
	"time"
)

// Message identifies a chat message by its server epoch and sequence number.
//
// Sequence numbers restart at 1 each time the server starts.
type Message struct {
	ID       uint64 `json:"id"`
	Epoch    string `json:"epoch"`
	Username string `json:"username"`
	Text     string `json:"text"`
	Time     string `json:"time"`
}

const historySize = 100

// eventIDSeparator joins the epoch and the message ID in an SSE event ID.
const eventIDSeparator = "-"

// chatHub manages chat subscribers and message history.
type chatHub struct {
	mu            sync.RWMutex
	subscribers   map[uint64]chan Message
	nextSubID     uint64
	nextMessageID uint64

	// epoch identifies the server run that assigned the message IDs.
	epoch string

	// Ring buffer for message history.
	history    [historySize]Message
	historyLen int // number of messages stored (max historySize)
	historyPos int // next write position
}

var hub = newChatHub(strconv.FormatInt(time.Now().UnixNano(), 36))

// Subscribe registers a new listener. Returns a receive channel and an unsubscribe
// function. The channel is buffered to absorb bursts.
func (h *chatHub) Subscribe() (<-chan Message, func()) {
	h.mu.Lock()
	defer h.mu.Unlock()

	id := h.nextSubID
	h.nextSubID++

	messageChannel := make(chan Message, 16)
	h.subscribers[id] = messageChannel

	unsubscribe := func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		if _, ok := h.subscribers[id]; ok {
			delete(h.subscribers, id)
			close(messageChannel)
		}
	}

	return messageChannel, unsubscribe
}

// Broadcast records a message and sends it to subscribers with room in their buffers.
//
// Takes message (Message) which supplies the message contents. The hub replaces its ID
// and Epoch.
//
// Returns Message which contains the assigned ID and epoch.
//
// Concurrency: concurrent calls record messages in ID order.
func (h *chatHub) Broadcast(message Message) Message {
	h.mu.Lock()
	defer h.mu.Unlock()

	h.nextMessageID++
	message.ID = h.nextMessageID
	message.Epoch = h.epoch

	// Add to ring buffer.
	h.history[h.historyPos] = message
	h.historyPos = (h.historyPos + 1) % historySize
	if h.historyLen < historySize {
		h.historyLen++
	}

	// Fan out to all subscribers (non-blocking).
	for _, subscriberChannel := range h.subscribers {
		select {
		case subscriberChannel <- message:
		default:
		}
	}

	return message
}

// History returns the buffered messages in chronological order.
func (h *chatHub) History() []Message {
	h.mu.RLock()
	defer h.mu.RUnlock()

	result := make([]Message, 0, h.historyLen)
	if h.historyLen < historySize {
		for i := range h.historyLen {
			result = append(result, h.history[i])
		}
	} else {
		for i := range historySize {
			index := (h.historyPos + i) % historySize
			result = append(result, h.history[index])
		}
	}
	return result
}

// lastSeenID reads the sequence number from a reconnecting client's Last-Event-ID header.
//
// Takes lastEventID (string) which contains the event ID sent by the client.
//
// Returns uint64 which is the sequence number, or zero for a missing, malformed or
// different-epoch ID.
func (h *chatHub) lastSeenID(lastEventID string) uint64 {
	epoch, rawID, found := strings.Cut(lastEventID, eventIDSeparator)
	if !found || epoch != h.epoch {
		return 0
	}
	id, err := strconv.ParseUint(rawID, 10, 64)
	if err != nil {
		return 0
	}
	return id
}

// newChatHub creates an empty hub for one server run.
//
// Takes epoch (string) which identifies the server run.
//
// Returns *chatHub which is ready to accept subscribers.
func newChatHub(epoch string) *chatHub {
	return &chatHub{
		subscribers: make(map[uint64]chan Message),
		epoch:       epoch,
	}
}

// eventID builds the SSE event ID for a message.
//
// Takes message (Message) which is the message being sent.
//
// Returns string which joins the message's epoch and ID, such as "m4k2x9-17".
func eventID(message Message) string {
	return message.Epoch + eventIDSeparator + strconv.FormatUint(message.ID, 10)
}
