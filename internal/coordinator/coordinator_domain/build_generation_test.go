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
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/coordinator/coordinator_dto"
)

func TestBuildGeneration_BuildsAreNumberedInStartOrder(t *testing.T) {
	h := newTestHarness(t)
	defer h.service.Shutdown(context.Background())
	notifications, unsubscribe := h.service.Subscribe("generation-test")
	defer unsubscribe()

	h.cache.getError = ErrCacheMiss
	first, err := h.service.GetOrBuildGeneration(t.Context(), coordinator_dto.NewFullBuild(h.entryPoints, "first"))
	require.NoError(t, err)
	h.fsReader.setFile("/project/pages/index.pk", []byte("edited"))
	h.sandbox.AddFile("pages/index.pk", []byte("edited"))
	second, err := h.service.GetOrBuildGeneration(t.Context(), coordinator_dto.NewFullBuild(h.entryPoints, "second"))
	require.NoError(t, err)

	require.False(t, first.Generation.IsZero())
	assert.True(t, second.Generation.NewerThan(first.Generation), "a later build has a higher generation")
	assert.Equal(t, coordinator_dto.RequestFull, second.Generation.Kind)

	for _, want := range []coordinator_dto.BuildGeneration{first.Generation, second.Generation} {
		select {
		case notification := <-notifications:
			assert.Equal(t, want, notification.Generation, "the notification carries the generation its waiter received")
		case <-time.After(5 * time.Second):
			t.Fatal("no build notification")
		}
	}
}

func TestBuildGeneration_TargetedKindAndCoverage(t *testing.T) {
	t.Parallel()

	full := coordinator_dto.BuildGeneration{Seq: 3, Kind: coordinator_dto.RequestFull}
	targeted := coordinator_dto.BuildGeneration{Seq: 4, Kind: coordinator_dto.RequestTargeted}

	assert.True(t, full.Kind.CoversProject())
	assert.False(t, targeted.Kind.CoversProject())
	assert.True(t, targeted.NewerThan(full))
	assert.False(t, full.NewerThan(targeted))
	assert.True(t, coordinator_dto.BuildGeneration{}.IsZero())
}

func TestBuildGeneration_NumbersFollowWhenSourcesWereRead(t *testing.T) {
	h := newTestHarness(t)
	defer h.service.Shutdown(context.Background())
	request := coordinator_dto.NewFullBuild(h.entryPoints, "").BuildRequest()

	readFirst, err := h.service.prepareSources(t.Context(), request)
	require.NoError(t, err)
	readSecond, err := h.service.prepareSources(t.Context(), request)
	require.NoError(t, err)

	assert.True(t, readSecond.generation.NewerThan(readFirst.generation),
		"sources read later carry the newer generation, whichever build runs first")
}
