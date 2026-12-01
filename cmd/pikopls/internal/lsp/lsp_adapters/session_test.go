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

package lsp_adapters

import (
	"context"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	protocol "github.com/politepixels/golang-language-server"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.lsp.dev/jsonrpc2"
	"go.lsp.dev/uri"
)

func TestSessionDependenciesValidate(t *testing.T) {
	testCases := []struct {
		breakIt func(dependencies *SessionDependencies)
		wantErr error
		name    string
		message string
	}{
		{name: "complete dependencies are valid", breakIt: func(*SessionDependencies) {}},
		{name: "a missing coordinator", breakIt: func(d *SessionDependencies) { d.CoordinatorService = nil }, wantErr: errMissingSessionDependency, message: "coordinatorService"},
		{name: "missing component facts", breakIt: func(d *SessionDependencies) { d.ComponentFacts = nil }, wantErr: errMissingSessionDependency, message: "componentFacts"},
		{name: "a missing resolver", breakIt: func(d *SessionDependencies) { d.Resolver = nil }, wantErr: errMissingSessionDependency, message: "resolver"},
		{name: "a missing document cache", breakIt: func(d *SessionDependencies) { d.DocCache = nil }, wantErr: errMissingSessionDependency, message: "docCache"},
		{name: "a missing file reader", breakIt: func(d *SessionDependencies) { d.LSPReader = nil }, wantErr: errMissingSessionDependency, message: "lspReader"},
		{name: "missing path settings", breakIt: func(d *SessionDependencies) { d.PathsConfig = nil }, wantErr: errMissingSessionDependency, message: "pathsConfig"},
		{name: "a negative message limit", breakIt: func(d *SessionDependencies) { d.MaxMessageBytes = -1 }, wantErr: errNegativeMessageLimit},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			dependencies := validSessionDependencies(t)
			testCase.breakIt(&dependencies)

			err := dependencies.validate()

			if testCase.wantErr == nil {
				require.NoError(t, err)
				return
			}
			require.ErrorIs(t, err, testCase.wantErr)
			assert.Contains(t, err.Error(), testCase.message)
		})
	}
}

func TestSessionDependenciesMessageLimit(t *testing.T) {
	dependencies := validSessionDependencies(t)
	assert.Equal(t, DefaultMaxMessageBytes, dependencies.messageLimit(), "an unset limit is the default")

	dependencies.MaxMessageBytes = 4096
	assert.Equal(t, int64(4096), dependencies.messageLimit())
}

func editorClient(t *testing.T, conn io.ReadWriteCloser) jsonrpc2.Conn {
	t.Helper()
	client := jsonrpc2.NewConn(jsonrpc2.NewStream(conn))
	client.Go(t.Context(), func(ctx context.Context, reply jsonrpc2.Replier, _ jsonrpc2.Request) error {
		return reply(ctx, nil, nil)
	})
	return client
}

func initialiseSession(t *testing.T, client jsonrpc2.Conn) *protocol.InitializeResult {
	t.Helper()
	root := t.TempDir()
	params := &protocol.InitializeParams{}
	params.WorkspaceFolders = []protocol.WorkspaceFolder{{URI: string(uri.File(root)), Name: "project"}}
	var result protocol.InitializeResult
	_, err := client.Call(t.Context(), protocol.MethodInitialize, params, &result)
	require.NoError(t, err)
	var shutdown any
	_, err = client.Call(t.Context(), protocol.MethodShutdown, nil, &shutdown)
	require.NoError(t, err)
	return &result
}

func TestStdioAdapterRun_ServesASessionUntilTheEditorCloses(t *testing.T) {
	serverEnd, clientEnd := net.Pipe()
	dependencies := validStdioDependencies(t)
	dependencies.ProtocolLogPath = filepath.Join(t.TempDir(), "pikopls.log.protocol")
	dependencies.Session.ServerVersion = "9.8.7"
	adapter, err := NewStdioAdapter(dependencies)
	require.NoError(t, err)
	finished := make(chan error, 1)
	go func() { finished <- adapter.Run(t.Context(), serverEnd) }()
	client := editorClient(t, clientEnd)

	result := initialiseSession(t, client)
	require.NoError(t, client.Close())
	<-client.Done()

	require.NoError(t, <-finished, "the editor closing its end ends the session cleanly")
	require.NotNil(t, result.ServerInfo)
	assert.Equal(t, "9.8.7", result.ServerInfo.Version)
	logged, err := os.ReadFile(dependencies.ProtocolLogPath)
	require.NoError(t, err)
	assert.Contains(t, string(logged), protocol.MethodInitialize, "the protocol log records the session")
}

func TestStdioAdapterRun_ReportsAFailedStream(t *testing.T) {
	adapter, err := NewStdioAdapter(validStdioDependencies(t))
	require.NoError(t, err)
	broken := &bufferConn{Reader: strings.NewReader("Content-Length: 99999999999\r\n\r\n")}

	err = adapter.Run(t.Context(), broken)

	require.ErrorIs(t, err, errMessageTooLarge)
}

func TestTCPAdapterRun_ServesConnectionsUntilCancelled(t *testing.T) {
	listener, err := new(net.ListenConfig).Listen(t.Context(), "tcp", "127.0.0.1:0")
	require.NoError(t, err)
	dependencies := validTCPDependencies(t)
	dependencies.Listen = func(string, string) (net.Listener, error) { return listener, nil }
	adapter, err := NewTCPAdapter(dependencies)
	require.NoError(t, err)
	ctx, cancel := context.WithCancelCause(t.Context())
	finished := make(chan error, 1)
	go func() { finished <- adapter.Run(ctx, nil) }()

	connection, err := new(net.Dialer).DialContext(t.Context(), "tcp", listener.Addr().String())
	require.NoError(t, err)
	client := editorClient(t, connection)
	result := initialiseSession(t, client)
	require.NoError(t, client.Close())
	<-client.Done()
	cancel(errors.New("test finished"))

	require.NoError(t, <-finished)
	require.NotNil(t, result.ServerInfo)
	assert.Equal(t, "pikopls", result.ServerInfo.Name)
}

func TestTCPAdapterRun_ReportsAListenFailure(t *testing.T) {
	refused := errors.New("address in use")
	dependencies := validTCPDependencies(t)
	dependencies.Listen = func(string, string) (net.Listener, error) { return nil, refused }
	adapter, err := NewTCPAdapter(dependencies)
	require.NoError(t, err)

	require.ErrorIs(t, adapter.Run(t.Context(), nil), refused)
}
