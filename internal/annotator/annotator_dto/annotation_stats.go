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

// AnnotationStats counts work performed over the lifetime of an annotator service.
type AnnotationStats struct {
	// ParsePKCalls is the number of .pk parses, cached or not.
	ParsePKCalls uint64

	// Phase1ProjectionComputations counts component interface and introspection digests
	// computed on cache misses.
	Phase1ProjectionComputations uint64

	// ComponentsVirtualised is the number of components a full virtualisation produced.
	ComponentsVirtualised uint64

	// EditorScopeFramesRecorded is the number of editor scope frames recorded.
	EditorScopeFramesRecorded uint64

	// TypeResolverBuilds is the number of type resolvers built from prepared types.
	TypeResolverBuilds uint64

	// Phase2Entries counts the components annotated during the run.
	Phase2Entries uint64
}
