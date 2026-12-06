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

// ParseRetention selects additional parsed templates to keep after annotation.
//
// Imported components keep their templates for expansion. A released template retains its
// facts and is parsed again when a later run annotates its component.
type ParseRetention struct {
	// Keep reports whether the template of the component at an absolute source path is kept,
	// such as a document open in the editor, or nil to keep none beyond the imported
	// components. It is called from one goroutine at a time.
	Keep func(sourcePath string) bool
}

// Keeps reports whether the template of the component at a source path is kept.
//
// Takes sourcePath (string) which is the component's absolute source path.
//
// Returns bool which is true when Keep accepts the path.
func (r ParseRetention) Keeps(sourcePath string) bool {
	return r.Keep != nil && r.Keep(sourcePath)
}
