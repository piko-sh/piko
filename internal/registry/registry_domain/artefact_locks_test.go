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

package registry_domain

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestArtefactLockStripes_ReleaseLetsTheNextWriterIn(t *testing.T) {
	t.Parallel()

	stripes := newArtefactLockStripes()

	unlock, err := stripes.lock(t.Context(), "assets/a.svg")
	require.NoError(t, err)
	unlock()

	unlock, err = stripes.lock(t.Context(), "assets/a.svg")
	require.NoError(t, err, "a released stripe must be free to take again")
	unlock()
}

func TestArtefactLockStripes_CancelledWhileWaiting(t *testing.T) {
	t.Parallel()

	stripes := newArtefactLockStripes()
	unlock, err := stripes.lock(t.Context(), "assets/a.svg")
	require.NoError(t, err)
	defer unlock()

	cause := errors.New("request abandoned")
	ctx, cancel := context.WithCancelCause(t.Context())
	cancel(cause)

	waitingUnlock, err := stripes.lock(ctx, "assets/a.svg")

	require.Error(t, err)
	assert.ErrorIs(t, err, cause, "the error must carry the cause of the cancellation")
	assert.Contains(t, err.Error(), "assets/a.svg")
	assert.Nil(t, waitingUnlock)
}
