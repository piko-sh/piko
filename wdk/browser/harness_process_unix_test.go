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

//go:build unix

package browser

import (
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestStartServer_ReportsWhyTheServerNeverListened runs server commands that
// never accept a connection and checks that the harness says why, with the
// server's own output. Port 0 is never listened on, so no test here opens a
// socket; the commands are plain shell processes.
func TestStartServer_ReportsWhyTheServerNeverListened(t *testing.T) {
	testCases := []struct {
		name         string
		script       string
		wantErr      []string
		readyTimeout time.Duration
	}{
		{
			name:         "a server that exits is reported at once, with its exit status and output",
			script:       `echo 'HTTP server port in use' >&2; exit 3`,
			readyTimeout: time.Minute,
			wantErr:      []string{"server process exited before port 0 accepted connections", "exit status 3", "HTTP server port in use"},
		},
		{
			name:         "a server that never listens times out, with its output",
			script:       `echo 'still compiling'; exec sleep 60`,
			readyTimeout: 300 * time.Millisecond,
			wantErr:      []string{"timed out after 300ms waiting for the server to accept connections on port 0", "still compiling"},
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			options := defaultHarnessOptions()
			options.serverCommand = []string{"sh", "-c", testCase.script}
			options.serverReadyTimeout = testCase.readyTimeout
			h := &Harness{opts: options}

			began := time.Now()
			err := h.startServer(t.TempDir())

			require.Error(t, err)
			for _, want := range testCase.wantErr {
				assert.ErrorContains(t, err, want)
			}
			assert.Less(t, time.Since(began), testCase.readyTimeout+10*time.Second,
				"the harness must not wait past the readiness timeout")
			select {
			case <-h.serverExited:
			default:
				assert.Fail(t, "startServer must leave no server process behind")
			}
			h.stopServer() // a second stop after a failed start is a no-op
		})
	}
}

func TestStartServer_FollowsTheServerToAnAlternativePort(t *testing.T) {
	taken := listenLoopback(t)
	moved := listenLoopback(t)

	options := defaultHarnessOptions()
	options.serverCommand = []string{"sh", "-c",
		fmt.Sprintf(`echo 'msg="HTTP server using alternative port" port=%d'; exec sleep 60`, moved)}
	options.serverReadyTimeout = time.Minute
	h := &Harness{opts: options, serverPort: taken}
	t.Cleanup(h.stopServer)

	require.NoError(t, h.startServer(t.TempDir()))
	assert.Equal(t, moved, h.serverPort)
	assert.Equal(t, fmt.Sprintf("http://localhost:%d", moved), h.ServerURL())
}

func TestStartServer_DoesNotTrustATakenPortWithoutAMove(t *testing.T) {
	taken := listenLoopback(t)

	options := defaultHarnessOptions()
	options.serverCommand = []string{"sh", "-c", `echo 'starting'; exec sleep 60`}
	options.serverReadyTimeout = 300 * time.Millisecond
	h := &Harness{opts: options, serverPort: taken}

	err := h.startServer(t.TempDir())

	require.Error(t, err)
	assert.ErrorContains(t, err, "timed out after 300ms")
	assert.ErrorContains(t, err, fmt.Sprintf("port %d was already in use", taken))
	assert.Equal(t, taken, h.serverPort)
}

func TestStopServer_StopsTheServerOnce(t *testing.T) {
	taken := listenLoopback(t)
	moved := listenLoopback(t)

	options := defaultHarnessOptions()
	options.serverCommand = []string{"sh", "-c",
		fmt.Sprintf(`echo 'msg="HTTP server using alternative port" port=%d'; exec sleep 60`, moved)}
	options.serverReadyTimeout = time.Minute
	h := &Harness{opts: options, serverPort: taken}

	require.NoError(t, h.startServer(t.TempDir()))
	h.stopServer()

	select {
	case <-h.serverExited:
	default:
		assert.Fail(t, "stopServer must wait for the server to be reaped")
	}
	assert.True(t, h.serverStopped.Load())
	h.serverTreeMu.Lock()
	reaped := h.serverReaped
	h.serverTreeMu.Unlock()
	assert.True(t, reaped, "the reap marks the process tree as gone")
	h.stopServer()
}

func TestStopServer_KillsTheGroupAfterTheServerExited(t *testing.T) {
	options := defaultHarnessOptions()
	options.serverCommand = []string{"sh", "-c", `sleep 60 >/dev/null 2>&1 & echo "child=$!"; exit 0`}
	options.serverReadyTimeout = time.Minute
	h := &Harness{opts: options}

	err := h.startServer(t.TempDir())

	require.Error(t, err)
	assert.ErrorContains(t, err, "exited with status 0")
	childText, found := strings.CutPrefix(strings.TrimSpace(lastLine(h.serverOutput.report(nil))), "child=")
	require.True(t, found, "the script must print its child's pid")
	childPid, convErr := strconv.Atoi(childText)
	require.NoError(t, convErr)

	require.Eventually(t, func() bool {
		return errors.Is(syscall.Kill(childPid, 0), syscall.ESRCH)
	}, 10*time.Second, 20*time.Millisecond, "the server's child must not outlive it")
}

func TestKillServerProcessTree_WithoutAProcessGroup(t *testing.T) {
	options := defaultHarnessOptions()
	options.serverCommand = []string{"sh", "-c", `exit 4`}
	options.serverReadyTimeout = time.Minute
	h := &Harness{opts: options}

	require.Error(t, h.startServer(t.TempDir()))
	h.serverCommand.SysProcAttr = nil
	assert.NoError(t, killServerProcessTree(h.serverCommand), "a finished process needs no kill")
}

func TestStartServer_ChoosesTheDefaultServerCommand(t *testing.T) {
	testCases := []struct {
		prepare func(t *testing.T, directory string)
		name    string
		want    string
	}{
		{
			name:    "go run when the project has no server binary",
			prepare: func(*testing.T, string) {},
			want:    `"go" "run" "./cmd/main"`,
		},
		{
			name: "the server binary when the project has one",
			prepare: func(t *testing.T, directory string) {
				t.Helper()
				script := []byte("#!/bin/sh\necho 'prebuilt server'\nexit 7\n")
				require.NoError(t, os.WriteFile(filepath.Join(directory, "server"), script, 0o700))
			},
			want: "prebuilt server",
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			directory := t.TempDir()
			testCase.prepare(t, directory)
			options := defaultHarnessOptions()
			options.serverReadyTimeout = time.Minute
			harness := &Harness{opts: options, serverPort: freeLoopbackPort(t)}

			err := harness.startServer(directory)

			require.Error(t, err)
			assert.ErrorContains(t, err, testCase.want)
		})
	}
}

// listenLoopback opens a listener on a free loopback port that accepts connections until
// the test ends, and returns its port.
func listenLoopback(t *testing.T) int {
	t.Helper()

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { _ = listener.Close() })

	address, ok := listener.Addr().(*net.TCPAddr)
	require.True(t, ok, "a TCP listener must have a TCP address")
	return address.Port
}

// lastLine returns the last non-empty line of text.
func lastLine(text string) string {
	lines := strings.Split(strings.TrimRight(text, "\n"), "\n")
	return lines[len(lines)-1]
}
