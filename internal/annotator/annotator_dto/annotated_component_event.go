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

package annotator_dto

import (
	"piko.sh/piko/internal/ast/ast_domain"
)

// AnnotatedComponentEvent reports a component's completed annotation before project-wide
// checks.
//
// The event shares its read-only result and diagnostics with the final project result.
// Project-wide diagnostics and the asset manifest arrive with the final result.
type AnnotatedComponentEvent struct {
	// Result is the component's annotation result, or nil when annotation failed.
	Result *AnnotationResult

	// HashedName identifies the component in the virtual module.
	HashedName string

	// SourcePath is the absolute path of the component's source file.
	SourcePath string

	// EntryKey is the component's per-entry annotation key, which identifies every input of
	// its annotation. The coordinator stamps it from the build's entry plan and it is empty
	// when the build has no entry keys.
	EntryKey string

	// Diagnostics holds the component's own annotation diagnostics. They may refer to the
	// files of partials the component expanded.
	Diagnostics []*ast_domain.Diagnostic

	// Generation is the generation of the operation that supplied the sink.
	Generation uint64
}

// AnnotatedComponentSink receives an event for each annotated component of one annotation
// run.
//
// Deliver is called synchronously from the annotation workers, concurrently and in
// completion order. It must be safe for concurrent use and return promptly, since the
// worker waits for it. A panic in Deliver is recovered and logged, and neither the other
// sinks nor the annotation result are affected.
type AnnotatedComponentSink struct {
	// Deliver receives each event. A nil Deliver disables the sink.
	Deliver func(event *AnnotatedComponentEvent)

	// FirstSourcePath names the component to annotate first, or is empty for the default
	// order.
	FirstSourcePath string

	// Generation stamps every event delivered to this sink.
	Generation uint64
}
