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

package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"os"
	"strconv"
	"testing"
	"time"

	protocol "github.com/politepixels/golang-language-server"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.lsp.dev/jsonrpc2"
	"go.lsp.dev/uri"
)

func TestRunWithoutAServer(t *testing.T) {
	testCases := []struct {
		name       string
		wantOutput string
		args       []string
		wantExit   int
	}{
		{name: "version prints the version", args: []string{"--version"}, wantExit: exitOK, wantOutput: "pikopls "},
		{name: "help prints the usage", args: []string{"-h"}, wantExit: exitOK, wantOutput: "-max-message-bytes"},
		{name: "a malformed command line is a usage error", args: []string{"--port", "0"}, wantExit: exitUsage, wantOutput: "--port 0"},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			var console bytes.Buffer

			exit := run(t.Context(), testCase.args, nil, &console)

			assert.Equal(t, testCase.wantExit, exit)
			assert.Contains(t, console.String(), testCase.wantOutput)
		})
	}
}

func prepareServerProcess(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	t.Chdir(root)
	t.Setenv("GOGC", "100")
	t.Setenv("GOMEMLIMIT", "8GiB")
	t.Setenv("PIKO_LSP_DRIVER", "")
	t.Setenv("PIKO_LSP_TCP_ADDR", "")
	return root
}

func serveOneEditor(t *testing.T, conn io.ReadWriteCloser, root string) *protocol.InitializeResult {
	t.Helper()
	client := jsonrpc2.NewConn(jsonrpc2.NewStream(conn))
	client.Go(t.Context(), func(ctx context.Context, reply jsonrpc2.Replier, _ jsonrpc2.Request) error {
		return reply(ctx, nil, nil)
	})
	params := &protocol.InitializeParams{}
	params.WorkspaceFolders = []protocol.WorkspaceFolder{{URI: string(uri.File(root)), Name: "project"}}
	var result protocol.InitializeResult
	_, err := client.Call(t.Context(), protocol.MethodInitialize, params, &result)
	require.NoError(t, err)
	var shutdown any
	_, err = client.Call(t.Context(), protocol.MethodShutdown, nil, &shutdown)
	require.NoError(t, err)
	require.NoError(t, client.Close())
	<-client.Done()
	return &result
}

func TestRunServesAnEditorOverStdio(t *testing.T) {
	root := prepareServerProcess(t)
	serverEnd, clientEnd := net.Pipe()
	var console bytes.Buffer
	exit := make(chan int, 1)
	go func() { exit <- run(t.Context(), []string{"--idle-release", "0"}, serverEnd, &console) }()

	result := serveOneEditor(t, clientEnd, root)

	assert.Equal(t, exitOK, <-exit, console.String())
	require.NotNil(t, result.ServerInfo)
	assert.Equal(t, "pikopls", result.ServerInfo.Name)
}

func TestRunServesEditorsOverTCPUntilStopped(t *testing.T) {
	root := prepareServerProcess(t)
	probe, err := new(net.ListenConfig).Listen(t.Context(), "tcp", "127.0.0.1:0")
	require.NoError(t, err)
	port := probe.Addr().(*net.TCPAddr).Port
	require.NoError(t, probe.Close())
	ctx, stop := context.WithCancelCause(t.Context())
	var console bytes.Buffer
	exit := make(chan int, 1)
	go func() {
		exit <- run(ctx, []string{"--tcp", "--port", strconv.Itoa(port), "--idle-release", "0"}, nil, &console)
	}()

	var connection net.Conn
	require.Eventually(t, func() bool {
		connection, err = new(net.Dialer).DialContext(t.Context(), "tcp", net.JoinHostPort(defaultTCPHost, strconv.Itoa(port)))
		return err == nil
	}, 30*time.Second, 10*time.Millisecond, "the server listens on the port")
	result := serveOneEditor(t, connection, root)
	stop(errors.New("test finished"))

	assert.Equal(t, exitOK, <-exit, console.String())
	require.NotNil(t, result.ServerInfo)
}

func TestRunRefusesAnUnknownDriver(t *testing.T) {
	prepareServerProcess(t)
	t.Setenv("PIKO_LSP_DRIVER", "carrier-pigeon")
	var console bytes.Buffer

	exit := run(t.Context(), []string{"--idle-release", "0"}, nil, &console)

	assert.Equal(t, exitFailure, exit)
	assert.Contains(t, console.String(), "unknown driver mode")
}

func TestDeadlineWriteCloser(t *testing.T) {
	reader, writer, err := os.Pipe()
	require.NoError(t, err)
	t.Cleanup(func() { _ = reader.Close() })
	output := &deadlineWriteCloser{file: writer, timeout: time.Second}

	written, err := output.Write([]byte("hello"))
	require.NoError(t, err)
	require.NoError(t, output.Close())
	received, err := io.ReadAll(reader)

	require.NoError(t, err)
	assert.Equal(t, 5, written)
	assert.Equal(t, "hello", string(received))
}
