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

package inspector_domain

import (
	"context"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/inspector/inspector_dto"
)

func TestToolchainProbeSharesOneGoEnvRunAmongConcurrentCallers(t *testing.T) {
	t.Parallel()

	var runs atomic.Int32
	entered := make(chan struct{})
	release := make(chan struct{})
	markEntered := sync.OnceFunc(func() { close(entered) })
	probe := newToolchainProbe()
	probe.lookPath = func(string) (string, error) { return "/no/such/go", nil }
	probe.run = func(context.Context, string, string, []string) ([]byte, error) {
		runs.Add(1)
		markEntered()
		<-release
		return []byte(`{"GOVERSION":"go1.27","GOROOT":"/goroot","GOFLAGS":"","GOEXPERIMENT":""}`), nil
	}
	config := inspector_dto.Config{BaseDir: t.TempDir()}

	identities := make(chan string, 4)
	var group sync.WaitGroup
	for range 4 {
		group.Go(func() {
			identity, err := probe.identity(t.Context(), config, []byte("module m\n"))
			assert.NoError(t, err)
			identities <- identity
		})
	}
	<-entered
	close(release)
	group.Wait()
	close(identities)

	assert.Equal(t, int32(1), runs.Load())
	for identity := range identities {
		assert.Contains(t, identity, "GOVERSION=go1.27")
	}
}

func TestToolchainProbeReportsTheTimeoutCause(t *testing.T) {
	t.Parallel()

	probe := newToolchainProbe()
	probe.timeout = time.Millisecond
	probe.lookPath = func(string) (string, error) { return "/no/such/go", nil }
	probe.run = func(ctx context.Context, _ string, _ string, _ []string) ([]byte, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	}

	_, err := probe.identity(t.Context(), inspector_dto.Config{BaseDir: t.TempDir()}, nil)

	require.ErrorIs(t, err, errToolchainProbeTimeout)
	require.ErrorIs(t, err, context.DeadlineExceeded)
}

func TestToolchainProbeFallsBackToTheRunningVersionWithoutAGoCommand(t *testing.T) {
	t.Parallel()

	probe := newToolchainProbe()
	probe.lookPath = func(string) (string, error) { return "", exec.ErrNotFound }

	for range 2 {
		identity, err := probe.identity(t.Context(), inspector_dto.Config{BaseDir: t.TempDir()}, nil)
		require.NoError(t, err)
		assert.Equal(t, toolchainUnavailablePrefix+runtime.Version(), identity)
	}
}

func TestToolchainProbeReusesTheGoCommandLookup(t *testing.T) {
	t.Parallel()

	var lookups atomic.Int32
	probe := newToolchainProbe()
	probe.lookPath = func(string) (string, error) {
		lookups.Add(1)
		return "/usr/local/go/bin/go", nil
	}

	for range 3 {
		binary, err := probe.goCommand()
		require.NoError(t, err)
		assert.Equal(t, "/usr/local/go/bin/go", binary)
	}

	assert.Equal(t, int32(1), lookups.Load())
}

func TestToolchainProbeRetriesAFailedGoCommandLookup(t *testing.T) {
	t.Parallel()

	var lookups atomic.Int32
	probe := newToolchainProbe()
	probe.lookPath = func(string) (string, error) {
		lookups.Add(1)
		return "", exec.ErrNotFound
	}

	for range 2 {
		_, err := probe.goCommand()
		require.ErrorIs(t, err, exec.ErrNotFound)
	}

	assert.Equal(t, int32(2), lookups.Load())
}

func TestBoundedOutputKeepsTheFirstBytesAndNotesTheTruncation(t *testing.T) {
	t.Parallel()

	output := &boundedOutput{limit: 8}
	written, err := output.Write([]byte("0123456789"))
	require.NoError(t, err)
	_, err = output.Write([]byte("more"))
	require.NoError(t, err)

	assert.Equal(t, 10, written)
	assert.True(t, strings.HasPrefix(output.String(), "01234567"))
	assert.Contains(t, output.String(), "truncated")

	short := &boundedOutput{limit: 8}
	_, err = short.Write([]byte(" ok \n"))
	require.NoError(t, err)
	assert.Equal(t, "ok", short.String())
}

func TestFormatToolchainIdentityRejectsMalformedOutput(t *testing.T) {
	t.Parallel()

	_, err := formatToolchainIdentity([]byte("not json"))
	require.Error(t, err)
	identity, err := formatToolchainIdentity([]byte(`{"GOVERSION":"go1.27"}`))
	require.NoError(t, err)
	assert.Equal(t, "GOEXPERIMENT=\x1fGOFLAGS=\x1fGOROOT=\x1fGOVERSION=go1.27\x1f", identity)
}
