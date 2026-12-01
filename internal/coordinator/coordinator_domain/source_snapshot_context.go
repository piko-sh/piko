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
	"context"

	"piko.sh/piko/internal/annotator/annotator_domain"
)

// buildSnapshotKey is the context key carrying the build's source snapshot.
type buildSnapshotKey struct{}

// buildSnapshot returns the build's snapshot from the context, or a fresh one when the
// context carries none.
//
// Returns *sourceSnapshot which the caller reads through.
func (s *coordinatorService) buildSnapshot(ctx context.Context) *sourceSnapshot {
	if snapshot, ok := ctx.Value(buildSnapshotKey{}).(*sourceSnapshot); ok && snapshot != nil {
		return snapshot
	}
	return newSourceSnapshot(s.fsReader, s.clock.Now())
}

// withBuildSnapshot returns a context carrying the build's source snapshot, so every
// stage of the build reads through it.
//
// Takes snapshot (*sourceSnapshot) which is the build's snapshot.
//
// Returns context.Context which carries the source snapshot.
func withBuildSnapshot(ctx context.Context, snapshot *sourceSnapshot) context.Context {
	return context.WithValue(ctx, buildSnapshotKey{}, snapshot)
}

// snapshotReaderOptions returns the annotator option that makes annotation read through
// the build's snapshot, or none when the context carries no snapshot.
//
// Returns []annotator_domain.AnnotationOption which holds at most the reader option.
func snapshotReaderOptions(ctx context.Context) []annotator_domain.AnnotationOption {
	snapshot, ok := ctx.Value(buildSnapshotKey{}).(*sourceSnapshot)
	if !ok || snapshot == nil {
		return nil
	}
	return []annotator_domain.AnnotationOption{annotator_domain.WithSourceReader(snapshot)}
}
