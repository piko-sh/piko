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
	"flag"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/cmd/pikopls/internal/lsp/lsp_adapters"
	"piko.sh/piko/cmd/pikopls/internal/lsp/lsp_domain"
)

func TestParseOptions(t *testing.T) {
	testCases := []struct {
		check   func(t *testing.T, parsed options)
		wantErr error
		name    string
		args    []string
	}{
		{
			name: "no arguments give the defaults",
			check: func(t *testing.T, parsed options) {
				assert.Equal(t, defaultTCPPort, parsed.port)
				assert.Equal(t, defaultTCPHost, parsed.host)
				assert.Equal(t, defaultMaxTypeSessions, parsed.maxTypeSessions)
				assert.False(t, parsed.memoryLimitSet, "the memory limit was not given")
				assert.Equal(t, int64(64<<20), parsed.maxMessageBytes)
				assert.Equal(t, 400*time.Millisecond, parsed.editMaxWait)
				assert.Equal(t, lsp_adapters.DefaultMaxPendingMessages, parsed.maxPendingMessages)
			},
		},
		{
			name: "every flag is read",
			args: []string{"--tcp", "--port", "5000", "--host", "0.0.0.0", "--pprof", "--pprof-port", "6061", "--formatting",
				"--file-logging", "--log-file", "/tmp/pikopls.log", "--max-connections", "2", "--gopls-bridge", "--gopls-path", "/bin/gopls",
				"--gopls-disable", "--gopls-max-children", "3", "--gopls-max-overlays", "4", "--idle-release", "1m",
				"--max-type-sessions", "2", "--memory-limit", "1GiB", "--max-message-bytes", "1024", "--edit-max-wait", "250ms",
				"--max-pending-messages", "16", "--schema-check-timeout", "5s", "--max-schema-checks", "3",
				"--max-schema-documents", "8", "--max-schema-document-bytes", "2048", "--max-schema-total-bytes", "4096"},
			check: func(t *testing.T, parsed options) {
				assert.True(t, parsed.tcp)
				assert.Equal(t, 5000, parsed.port)
				assert.Equal(t, "0.0.0.0", parsed.host)
				assert.True(t, parsed.pprof)
				assert.Equal(t, 6061, parsed.pprofPort)
				assert.True(t, parsed.formatting)
				assert.True(t, parsed.fileLogging)
				assert.Equal(t, "/tmp/pikopls.log", parsed.logFile)
				assert.Equal(t, 2, parsed.maxConnections)
				assert.True(t, parsed.goplsBridge)
				assert.Equal(t, "/bin/gopls", parsed.goplsPath)
				assert.True(t, parsed.goplsDisable)
				assert.Equal(t, 3, parsed.goplsMaxChildren)
				assert.Equal(t, 4, parsed.goplsMaxOverlays)
				assert.Equal(t, time.Minute, parsed.idleRelease)
				assert.Equal(t, 2, parsed.maxTypeSessions)
				assert.True(t, parsed.memoryLimitSet)
				assert.Equal(t, int64(1024), parsed.maxMessageBytes)
				assert.Equal(t, 250*time.Millisecond, parsed.editMaxWait)
				assert.Equal(t, 16, parsed.maxPendingMessages)
				assert.Equal(t, lsp_domain.SchemaDocumentLimits{
					MaxTotalBytes:       4096,
					CheckTimeout:        5 * time.Second,
					MaxConcurrentChecks: 3,
					MaxOpenDocuments:    8,
					MaxDocumentBytes:    2048,
				}, parsed.schemaLimits)
			},
		},
		{name: "help is reported as help", args: []string{"-h"}, wantErr: flag.ErrHelp},
		{name: "an unknown flag is refused", args: []string{"--colour"}, wantErr: nil},
		{name: "a stray argument is refused", args: []string{"stray"}, wantErr: errInvalidFlag},
		{name: "an invalid memory limit is refused", args: []string{"--memory-limit", "lots"}, wantErr: errInvalidFlag},
		{name: "a port out of range is refused", args: []string{"--port", "0"}, wantErr: errInvalidFlag},
		{name: "a pprof port out of range is refused", args: []string{"--pprof-port", "70000"}, wantErr: errInvalidFlag},
		{name: "no connections are refused", args: []string{"--max-connections", "0"}, wantErr: errInvalidFlag},
		{name: "no pending messages are refused", args: []string{"--max-pending-messages", "0"}, wantErr: errInvalidFlag},
		{name: "no type sessions are refused", args: []string{"--max-type-sessions", "0"}, wantErr: errInvalidFlag},
		{name: "an empty message limit is refused", args: []string{"--max-message-bytes", "0"}, wantErr: errInvalidFlag},
		{name: "a message limit beyond a gibibyte is refused", args: []string{"--max-message-bytes", "2147483648"}, wantErr: errInvalidFlag},
		{name: "a negative child count is refused", args: []string{"--gopls-max-children", "-1"}, wantErr: errInvalidFlag},
		{name: "a zero schema check timeout is refused", args: []string{"--schema-check-timeout", "0s"}, wantErr: errInvalidFlag},
		{name: "no schema checks are refused", args: []string{"--max-schema-checks", "0"}, wantErr: errInvalidFlag},
		{name: "no schema documents are refused", args: []string{"--max-schema-documents", "0"}, wantErr: errInvalidFlag},
		{name: "an empty schema document limit is refused", args: []string{"--max-schema-document-bytes", "0"}, wantErr: errInvalidFlag},
		{name: "an empty schema memory limit is refused", args: []string{"--max-schema-total-bytes", "0"}, wantErr: errInvalidFlag},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			var usage bytes.Buffer

			parsed, err := parseOptions(testCase.args, &usage)

			if testCase.check != nil {
				require.NoError(t, err)
				testCase.check(t, parsed)
				return
			}
			require.Error(t, err)
			if testCase.wantErr != nil {
				assert.ErrorIs(t, err, testCase.wantErr)
			}
		})
	}
}

func TestOptionsDriver(t *testing.T) {
	testCases := []struct {
		environment map[string]string
		parsed      options
		name        string
		wantMode    string
		wantAddress string
	}{
		{name: "stdio by default", wantMode: driverStdio, wantAddress: "127.0.0.1:4389"},
		{name: "the tcp flag picks tcp on the flag address", parsed: options{tcp: true, host: "0.0.0.0", port: 5000}, wantMode: driverTCP, wantAddress: "0.0.0.0:5000"},
		{
			name:        "the environment picks the mode and address",
			environment: map[string]string{"PIKO_LSP_DRIVER": "tcp", "PIKO_LSP_TCP_ADDR": "localhost:9000"},
			wantMode:    driverTCP,
			wantAddress: "localhost:9000",
		},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			for _, key := range []string{"PIKO_LSP_DRIVER", "PIKO_LSP_TCP_ADDR"} {
				t.Setenv(key, testCase.environment[key])
			}

			mode, address := testCase.parsed.driver()

			assert.Equal(t, testCase.wantMode, mode)
			assert.Equal(t, testCase.wantAddress, address)
		})
	}
}
