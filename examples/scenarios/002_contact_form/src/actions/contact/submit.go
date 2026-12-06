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

package contact

import "piko.sh/piko"

// SubmitAction handles contact form submissions. See
// https://piko.sh/docs/reference/server-actions
type SubmitAction struct {
	piko.ActionMetadata
}

// SubmitInput maps contact form fields to the action arguments.
//
// The registered validator checks the validate tags before Call runs. A failed check
// returns HTTP 422 with errors keyed by field.
type SubmitInput struct {
	Name    string `json:"name" validate:"required"`
	Email   string `json:"email" validate:"required,email"`
	Message string `json:"message" validate:"required"`
}

type SubmitResponse struct {
	Name    string `json:"name"`
	Email   string `json:"email"`
	Message string `json:"message"`
}

// Call receives the validated input and returns the response.
func (a SubmitAction) Call(input SubmitInput) (SubmitResponse, error) {
	return SubmitResponse{
		Name:    input.Name,
		Email:   input.Email,
		Message: input.Message,
	}, nil
}
