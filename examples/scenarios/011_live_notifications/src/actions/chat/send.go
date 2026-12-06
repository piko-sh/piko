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

// SendInput defines the data submitted to send a chat message.
type SendInput struct {
	Username string `json:"username"`
	Message  string `json:"message"`
}

// SendResponse confirms the message was broadcast.
type SendResponse struct {
	ID uint64 `json:"id"`
}

// SendAction handles posting a new chat message. The message is broadcast to all active
// Listen streams via the hub.
type SendAction struct {
	piko.ActionMetadata
}

// Call broadcasts the message to all connected listeners.
func (a SendAction) Call(input SendInput) (SendResponse, error) {
	message := Message{
		Username: input.Username,
		Text:     input.Message,
		Time:     time.Now().Format("15:04:05"),
	}

	sent := hub.Broadcast(message)

	return SendResponse{ID: sent.ID}, nil
}
