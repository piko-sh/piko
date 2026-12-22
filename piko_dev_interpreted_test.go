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

package piko

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/bootstrap"
)

type stoppableDaemon struct {
	stopErr error
	stops   int
}

func (*stoppableDaemon) RunDev(context.Context) error { return nil }

func (*stoppableDaemon) RunProd(context.Context) error { return nil }

func (d *stoppableDaemon) Stop(context.Context) error {
	d.stops++
	return d.stopErr
}

func (*stoppableDaemon) GetHandler() http.Handler { return http.NotFoundHandler() }

func (*stoppableDaemon) InProcessHandler(context.Context) http.Handler { return http.NotFoundHandler() }

func TestStopPreviousDaemon_KeepsEverythingWhenTheDaemonFailsToStop(t *testing.T) {
	t.Parallel()

	stopErr := errors.New("server would not stop")
	daemon := &stoppableDaemon{stopErr: stopErr}
	hookCalls := 0
	server := &SSRServer{PreBuildHook: func() { hookCalls++ }}
	server.daemon.Store(newDaemonHandle(daemon))

	err := server.stopPreviousDaemon(t.Context(), bootstrap.NewContainer())

	require.ErrorIs(t, err, stopErr, "a failed stop aborts the rebuild")
	assert.Same(t, daemon, server.currentDaemon(), "the daemon that may still run is not forgotten")
	assert.Zero(t, hookCalls, "nothing is reset while its services may be in use")
}

func TestStopPreviousDaemon_ResetsAfterAStoppedDaemon(t *testing.T) {
	t.Parallel()

	daemon := &stoppableDaemon{}
	hookCalls := 0
	server := &SSRServer{PreBuildHook: func() { hookCalls++ }}
	server.daemon.Store(newDaemonHandle(daemon))

	require.NoError(t, server.stopPreviousDaemon(t.Context(), bootstrap.NewContainer()))

	assert.Equal(t, 1, daemon.stops)
	assert.Nil(t, server.currentDaemon())
	assert.Equal(t, 1, hookCalls)
}

func TestStopPreviousDaemon_ResetsBeforeTheFirstDaemonToo(t *testing.T) {
	t.Parallel()

	hookCalls := 0
	server := &SSRServer{PreBuildHook: func() { hookCalls++ }}

	require.NoError(t, server.stopPreviousDaemon(t.Context(), bootstrap.NewContainer()))

	assert.Equal(t, 1, hookCalls, "a failed first build leaves no cached error behind")
}
