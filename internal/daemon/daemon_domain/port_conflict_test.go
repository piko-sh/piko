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

package daemon_domain

import (
	"context"
	"net"
	"os"
	"runtime"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/trace"
)

func TestPortConflictNamesTheHolderAndTheRemedy(t *testing.T) {
	held, err := new(net.ListenConfig).Listen(t.Context(), "tcp", "127.0.0.1:0")
	require.NoError(t, err)
	defer func() { _ = held.Close() }()
	addr := held.Addr().String()

	_, listenErr := new(net.ListenConfig).Listen(t.Context(), "tcp", addr)
	require.Error(t, listenErr)

	ctx := context.Background()
	err = (&daemonService{}).handleServerPortInUse(ctx, trace.SpanFromContext(ctx), listenErr, addr, false, 0, serverKindMain)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "PIKO_AUTO_PORT", "the error names how to take the next free port")
	assert.Contains(t, err.Error(), "PIKO_PORT", "the error names how to choose another port")
	if runtime.GOOS == "linux" {
		assert.Contains(t, err.Error(), "by pid "+strconv.Itoa(os.Getpid()), "the error names what holds the port")
	}
}
