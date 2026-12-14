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

package cli

import (
	"bytes"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/safedisk"

	pb "piko.sh/piko/wdk/monitoring/monitoring_api/gen"
)

func TestCommands_AllRegistered(t *testing.T) {
	t.Parallel()

	expectedCommands := []string{"get", "describe", "info", "watch", "diagnostics", "tui"}

	for _, name := range expectedCommands {
		_, ok := commands[name]
		assert.True(t, ok, "expected command %q to be registered", name)
	}
}

func TestCommands_NeedsConnection(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name            string
		needsConnection bool
	}{
		{name: "get", needsConnection: true},
		{name: "describe", needsConnection: true},
		{name: "info", needsConnection: true},
		{name: "watch", needsConnection: true},
		{name: "diagnostics", needsConnection: false},
		{name: "tui", needsConnection: false},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			command, ok := commands[tc.name]
			require.True(t, ok, "command %q not found", tc.name)
			assert.Equal(t, tc.needsConnection, command.needsConnection, "command %q needsConnection = %v, want %v", tc.name, command.needsConnection, tc.needsConnection)
		})
	}
}

func TestRunCommandWithIO_UnknownCommand(t *testing.T) {
	t.Parallel()

	var stdout, stderr bytes.Buffer
	exitCode := RunCommandWithIO(t.Context(), "nonexistent", nil, &stdout, &stderr)

	assert.Equal(t, 1, exitCode, "exit code = %d, want 1", exitCode)
	got := stderr.String()
	assert.NotEmpty(t, got, "expected error output on stderr")
}

type fakeCommandConnection struct {
	mockConnection
	closed bool
}

func (f *fakeCommandConnection) Close() error {
	f.closed = true
	return nil
}

func fakeCommandDependencies(connection monitoringConnection, connectErr, factoryErr error) commandDependencies {
	return commandDependencies{
		newFactory: func(directory string) (safedisk.Factory, error) {
			if factoryErr != nil {
				return nil, factoryErr
			}
			return safedisk.NewCLIFactory(directory)
		},
		connect: func(safedisk.Factory, *GlobalOptions) (monitoringConnection, error) {
			return connection, connectErr
		},
	}
}

func TestRunCommandWith(t *testing.T) {
	t.Parallel()

	t.Run("runs a command over the injected connection and closes it", func(t *testing.T) {
		t.Parallel()
		connection := &fakeCommandConnection{
			mockConnection: mockConnection{profiling: &mockProfilingClient{disable: &pb.DisableProfilingResponse{WasEnabled: true}}},
		}
		var stdout, stderr bytes.Buffer
		code := runCommandWith(t.Context(), fakeCommandDependencies(connection, nil, nil), "profiling", []string{"disable"}, &stdout, &stderr)
		require.Equal(t, 0, code, stderr.String())
		assert.Contains(t, stdout.String(), "Profiling disabled.")
		assert.True(t, connection.closed)
	})

	t.Run("long-running command", func(t *testing.T) {
		t.Parallel()
		connection := &fakeCommandConnection{
			mockConnection: mockConnection{watchdog: &scriptedWatchdogClient{}},
		}
		var stdout, stderr bytes.Buffer
		code := runCommandWith(t.Context(), fakeCommandDependencies(connection, nil, nil), "watch", []string{"bogus"}, &stdout, &stderr)
		assert.Equal(t, 1, code)
		assert.Contains(t, stderr.String(), "Error:")
	})

	t.Run("command error", func(t *testing.T) {
		t.Parallel()
		connection := &fakeCommandConnection{mockConnection: mockConnection{profiling: &mockProfilingClient{}}}
		var stdout, stderr bytes.Buffer
		code := runCommandWith(t.Context(), fakeCommandDependencies(connection, nil, nil), "profiling", nil, &stdout, &stderr)
		assert.Equal(t, 1, code)
		assert.Contains(t, stderr.String(), "missing subcommand")
	})

	t.Run("connection failure", func(t *testing.T) {
		t.Parallel()
		var stdout, stderr bytes.Buffer
		code := runCommandWith(t.Context(), fakeCommandDependencies(nil, errors.New("refused"), nil), "profiling", []string{"status"}, &stdout, &stderr)
		assert.Equal(t, 1, code)
		assert.Contains(t, stderr.String(), "refused")
	})

	t.Run("sandbox failure", func(t *testing.T) {
		t.Parallel()
		var stdout, stderr bytes.Buffer
		code := runCommandWith(t.Context(), fakeCommandDependencies(nil, nil, errors.New("no disk")), "profiling", []string{"status"}, &stdout, &stderr)
		assert.Equal(t, 1, code)
		assert.Contains(t, stderr.String(), "creating sandbox factory")
	})
}

func TestConnect(t *testing.T) {
	t.Parallel()

	factory, err := safedisk.NewCLIFactory(t.TempDir())
	require.NoError(t, err)

	_, err = connect(factory, &GlobalOptions{Endpoint: "127.0.0.1:1", Timeout: 50 * time.Millisecond})
	require.ErrorContains(t, err, "piko.WithMonitoring()")

	_, err = connect(factory, &GlobalOptions{Endpoint: "127.0.0.1:1", Timeout: time.Second, CertsDir: filepath.Join(t.TempDir(), "missing")})
	require.ErrorContains(t, err, "loading TLS credentials")
}
