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
	"errors"
	"fmt"
)

var (
	// errNoBuildSnapshot reports a build step called without the build's source snapshot.
	errNoBuildSnapshot = errors.New("the build has no source snapshot")

	// ErrCacheMiss is returned by a CachePort's Get method when an item is not found.
	ErrCacheMiss = errors.New("coordinator cache: item not found")

	// ErrInvalidCacheEntry is returned when attempting to cache an invalid entry (e.g., nil
	// values, version mismatch, corrupted data).
	ErrInvalidCacheEntry = errors.New("coordinator cache: invalid cache entry")

	// errBuildInProgress indicates that a build is currently running but no previous
	// successful build is available.
	errBuildInProgress = errors.New("coordinator: a build is in progress, but no previous successful build is available")

	// errNilAnnotationResult reports an annotator that returned neither an annotation result
	// nor an error.
	errNilAnnotationResult = errors.New("coordinator: the annotator returned no annotation result and no error")

	// errNoBuildAvailable indicates that no build has been successfully completed.
	errNoBuildAvailable = errors.New("coordinator: no build result is available")

	// ErrBuildInvalidated reports a discarded build that callers should abandon without
	// retrying.
	ErrBuildInvalidated = errors.New("coordinator: pending build invalidated")

	// errNotEditorRequest reports an editor analysis asked for with a non-editor request.
	errNotEditorRequest = errors.New("coordinator: editor analysis needs an editor request")

	// errBuildAbandoned is the cause a running editor build is cancelled with once every
	// caller waiting for it has left.
	errBuildAbandoned = errors.New("coordinator: every caller waiting for the build has left")

	// errCoordinatorShuttingDown is the cause a running build is cancelled with at shutdown.
	// It is an abandonment, so the build publishes nothing.
	errCoordinatorShuttingDown = fmt.Errorf("coordinator: shutting down: %w", errBuildAbandoned)

	// errPersistDeadline is the cause the annotation persist writer is cancelled with when
	// it has not drained by the shutdown deadline.
	errPersistDeadline = errors.New("coordinator: annotation entries were not written by the shutdown deadline")

	// errBuildPanicked reports a build that panicked. Its waiters get it and the lane goes
	// on to its next build.
	errBuildPanicked = errors.New("coordinator: the build panicked")

	// errPersistWriterStopped releases the persist writer's context once it has drained.
	errPersistWriterStopped = errors.New("coordinator: annotation persist writer stopped")
)
