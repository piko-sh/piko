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

// TreeRetention says which annotated trees an annotation run keeps once each component's
// events have been delivered.
//
// A component whose tree is not kept still reports its diagnostics and facts through the
// annotated-component sinks and in the project result, whose entry for it is a copy
// without the tree and editor scopes (TreeReleased is set). The zero value keeps every
// tree.
type TreeRetention struct {
	// Keep reports whether the tree of the component at an absolute source path is kept, or
	// nil to keep every tree. It is called from annotation workers concurrently.
	Keep func(sourcePath string) bool
}

// KeepsEveryTree reports whether the retention keeps every tree.
//
// Returns bool which is true for the zero value.
func (r TreeRetention) KeepsEveryTree() bool {
	return r.Keep == nil
}

// Keeps reports whether the tree of the component at a source path is kept.
//
// Takes sourcePath (string) which is the component's absolute source path.
//
// Returns bool which is true when the tree is kept.
func (r TreeRetention) Keeps(sourcePath string) bool {
	return r.Keep == nil || r.Keep(sourcePath)
}

// ReleaseEveryTree releases each component's annotated tree after delivering its events.
//
// Returns TreeRetention which keeps nothing.
func ReleaseEveryTree() TreeRetention {
	return TreeRetention{Keep: keepNoTree}
}

// keepNoTree keeps no component's tree.
//
// Returns bool which is always false.
func keepNoTree(_ string) bool {
	return false
}
