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

// ClientScriptFacts records which components behind an annotated template have a client
// script, so the generator can decide event handler emission without scanning the virtual
// module.
//
// The annotator builds the facts once per annotation from the source paths the annotated
// nodes and event directives carry. They travel with the annotation result, so a result
// served from the persisted per-entry annotation store carries the facts it was annotated
// with.
type ClientScriptFacts struct {
	// SourcePathHasClientScript maps each source path carried by an annotated node or event
	// directive to whether its component has a client script. Paths of files outside the
	// virtual module are absent.
	SourcePathHasClientScript map[string]bool

	// HasClientScript reports whether the entry-point component has a client script. It
	// applies to nodes and directives whose source path is not recorded.
	HasClientScript bool
}
