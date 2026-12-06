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

package api

import (
	"piko.sh/piko"
)

type EchoInput struct {
	Message string `json:"message"`
}

type EchoOutput struct {
	Message string `json:"message"`
}

// EchoAction echoes a message and limits each client IP to three requests per minute.
type EchoAction struct {
	piko.ActionMetadata
}

func (a *EchoAction) Call(input EchoInput) (EchoOutput, error) {
	return EchoOutput{Message: input.Message}, nil
}

// RateLimit restricts this action to 3 requests/min per IP. Exceeding the limit returns
// HTTP 429 with Retry-After headers.
func (a *EchoAction) RateLimit() *piko.RateLimit {
	return &piko.RateLimit{
		KeyFunc:           piko.RateLimitByIP,
		RequestsPerMinute: 3,
		BurstSize:         3,
	}
}
