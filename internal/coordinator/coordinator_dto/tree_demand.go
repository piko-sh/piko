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

package coordinator_dto

import (
	"piko.sh/piko/internal/annotator/annotator_dto"
)

// TreeDemand reports whether the consumer of a build needs a component's annotated tree.
//
// A single-use build loads just the annotation facts for a persisted entry whose tree the
// caller does not need. The result is marked TreeReleased.
//
// Takes entryKey (string) which is the component's per-entry annotation key.
// Takes component (*annotator_dto.VirtualComponent) which is the component.
//
// Returns bool which is true when the tree is needed.
type TreeDemand func(entryKey string, component *annotator_dto.VirtualComponent) bool
