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

package coordinator_domain

import (
	"piko.sh/piko/internal/annotator/annotator_domain"
)

// snapshotReaderOptions returns the annotator options that make annotation read through
// the build's snapshot and reuse the type universe key computed for the request, or none
// without a snapshot.
//
// Takes snapshot (*sourceSnapshot) which is the build's snapshot, or nil.
//
// Returns []annotator_domain.AnnotationOption which holds the reader option and, when
// recorded, the universe key and the discovered Go sources.
func snapshotReaderOptions(snapshot *sourceSnapshot) []annotator_domain.AnnotationOption {
	if snapshot == nil {
		return nil
	}
	options := []annotator_domain.AnnotationOption{annotator_domain.WithSourceReader(snapshot)}
	if universe, recorded := snapshot.universeKey(); recorded {
		options = append(options, annotator_domain.WithTypeUniverse(universe))
	}
	if sources, recorded := snapshot.projectSources(); recorded {
		options = append(options, annotator_domain.WithGoSourcePaths(sources.goFiles))
	}
	return options
}
