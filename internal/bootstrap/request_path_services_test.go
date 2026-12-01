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

package bootstrap

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/cache/cache_domain"
	"piko.sh/piko/internal/registry/registry_dto"
)

type closeRecordingCache[V any] struct {
	cache_domain.Cache[string, V]
	closeErr error
	closes   int
}

func (c *closeRecordingCache[V]) Close(context.Context) error {
	c.closes++
	return c.closeErr
}

func TestRequestPathServicesClose_EndsSubscriptionsAndClosesItsCaches(t *testing.T) {
	t.Parallel()

	artefactCache := &closeRecordingCache[*registry_dto.ArtefactMeta]{}
	actionCache := &closeRecordingCache[[]byte]{closeErr: errors.New("flush failed")}
	subscriptionCtx, stop := context.WithCancelCause(t.Context())
	services := &requestPathServices{artefactCache: artefactCache, actionResponseCache: actionCache, stopSubscriptions: stop}

	err := services.Close(t.Context())

	require.ErrorIs(t, err, actionCache.closeErr, "a failure is returned")
	assert.Equal(t, 1, artefactCache.closes, "and does not stop the other cache closing")
	assert.Equal(t, 1, actionCache.closes)
	assert.ErrorIs(t, context.Cause(subscriptionCtx), errRequestPathServicesClosed, "the invalidation subscription ends")
}

func TestRequestPathServicesClose_ToleratesMissingCaches(t *testing.T) {
	t.Parallel()

	assert.NoError(t, (&requestPathServices{}).Close(t.Context()))
}
