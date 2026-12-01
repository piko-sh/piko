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

package recaptchapass

import "piko.sh/piko"

// SubmitAction handles form submissions verified by reCAPTCHA v3.
type SubmitAction struct {
	piko.ActionMetadata
}

// CaptchaConfig requires CAPTCHA verification.
//
// Returns *piko.CaptchaConfig which selects the recaptcha_pass provider.
func (SubmitAction) CaptchaConfig() *piko.CaptchaConfig {
	return &piko.CaptchaConfig{Provider: "recaptcha_pass"}
}

// SubmitInput defines the expected form fields.
type SubmitInput struct {
	// Name is the sender's name.
	Name string `json:"name" validate:"required"`
	// Email is the sender's email address.
	Email string `json:"email" validate:"required,email"`
	// Message is the text submitted by the sender.
	Message string `json:"message" validate:"required"`
}

// SubmitResponse is returned to the client on success.
type SubmitResponse struct {
	// Name echoes the submitted name.
	Name string `json:"name"`
	// Email echoes the submitted email address.
	Email string `json:"email"`
	// Message echoes the submitted message.
	Message string `json:"message"`
	// CaptchaScore is the verification score, or zero when unavailable.
	CaptchaScore float64 `json:"captchaScore"`
}

// Call echoes the submission and includes its CAPTCHA score.
//
// Calling without request metadata causes a panic.
//
// Takes input (SubmitInput) which holds the validated form fields.
//
// Returns SubmitResponse which contains the submitted fields and verification score.
// Returns error which is always nil.
func (a SubmitAction) Call(input SubmitInput) (SubmitResponse, error) {
	score := 0.0
	if s := a.Request().CaptchaScore; s != nil {
		score = *s
	}

	return SubmitResponse{
		Name:         input.Name,
		Email:        input.Email,
		Message:      input.Message,
		CaptchaScore: score,
	}, nil
}
