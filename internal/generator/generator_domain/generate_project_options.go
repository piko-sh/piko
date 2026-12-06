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

package generator_domain

import (
	"piko.sh/piko/internal/annotator/annotator_dto"
)

// GenerateProjectOption configures one GenerateProject call.
type GenerateProjectOption func(*generateProjectOptions)

// generateProjectOptions holds the settings of one GenerateProject call.
type generateProjectOptions struct {
	// annotationReady receives the annotation result as soon as annotation finishes, or nil
	// to disable it.
	annotationReady func(result *annotator_dto.ProjectAnnotationResult)
}

// WithAnnotationReady hands the annotation result to ready as soon as annotation
// finishes, while component emission completes, so a caller can start work that needs
// only the annotation, such as the asset build.
//
// Takes ready (func(result *annotator_dto.ProjectAnnotationResult)) which receives the
// result once. It is not called when annotation fails.
//
// Returns GenerateProjectOption which sets the callback.
func WithAnnotationReady(ready func(result *annotator_dto.ProjectAnnotationResult)) GenerateProjectOption {
	return func(o *generateProjectOptions) {
		o.annotationReady = ready
	}
}

// newGenerateProjectOptions applies the options of one call.
//
// Takes opts ([]GenerateProjectOption) which are applied in order.
//
// Returns *generateProjectOptions which holds the settings.
func newGenerateProjectOptions(opts []GenerateProjectOption) *generateProjectOptions {
	options := &generateProjectOptions{annotationReady: nil}
	for _, opt := range opts {
		opt(options)
	}
	return options
}

// notifyAnnotationReady hands the annotation result to the caller's callback.
//
// Takes result (*annotator_dto.ProjectAnnotationResult) which is the annotation result.
func (o *generateProjectOptions) notifyAnnotationReady(result *annotator_dto.ProjectAnnotationResult) {
	if o.annotationReady != nil {
		o.annotationReady(result)
	}
}
