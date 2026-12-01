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
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"piko.sh/safedisk"

	pb "piko.sh/piko/wdk/monitoring/monitoring_api/gen"
)

type mockWatchdogClient struct {
	pb.WatchdogInspectorServiceClient
	requested string
	data      []byte
}

func (m *mockWatchdogClient) DownloadProfile(_ context.Context, in *pb.DownloadProfileRequest, _ ...grpc.CallOption) (grpc.ServerStreamingClient[pb.DownloadProfileChunk], error) {
	m.requested = in.GetFilename()
	return &mockStream[pb.DownloadProfileChunk]{items: []*pb.DownloadProfileChunk{{Data: m.data, IsLast: true}}}, nil
}

func (*mockWatchdogClient) DownloadSidecar(context.Context, *pb.DownloadSidecarRequest, ...grpc.CallOption) (*pb.DownloadSidecarResponse, error) {
	return nil, errors.New("no sidecar stored")
}

func TestWatchdogDownload_WritesIntoTheChosenDirectory(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name       string
		arguments  func(directory string) []string
		wantOutput string
	}{
		{
			name:       "dir flag",
			arguments:  func(directory string) []string { return []string{"heap.pprof", "--dir", directory} },
			wantOutput: defaultOutputFormat,
		},
		{
			name:       "short dir flag with json output",
			arguments:  func(directory string) []string { return []string{"-o", "json", "heap.pprof", "-d", directory} },
			wantOutput: "json",
		},
		{
			name:       "directory given through the output flag",
			arguments:  func(directory string) []string { return []string{"heap.pprof", "--output", directory} },
			wantOutput: defaultOutputFormat,
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			base := t.TempDir()
			directory := filepath.Join(base, "pprof")
			require.NoError(t, os.Mkdir(directory, 0o750))
			factory, err := safedisk.NewCLIFactory(base)
			require.NoError(t, err)

			client := &mockWatchdogClient{data: []byte("profile bytes")}
			cc, _, _ := newTestCC(&mockConnection{watchdog: client})
			cc.Factory = factory
			opts, remaining := parseGlobalFlags(testCase.arguments(directory))
			cc.Opts = opts

			require.NoError(t, watchdogDownload(t.Context(), cc, remaining))

			assert.Equal(t, "heap.pprof", client.requested)
			assert.Equal(t, testCase.wantOutput, cc.Opts.Output, "a directory must not leak into the output format")
			written, err := os.ReadFile(filepath.Join(directory, "heap.pprof"))
			require.NoError(t, err)
			assert.Equal(t, "profile bytes", string(written))
		})
	}
}

func TestWatchdogDownload_RejectsAnUnsupportedFormat(t *testing.T) {
	t.Parallel()

	client := &mockWatchdogClient{}
	cc, _, _ := newTestCC(&mockConnection{watchdog: client})
	opts, remaining := parseGlobalFlags([]string{"heap.pprof", "--output", "yaml", "--dir", t.TempDir()})
	cc.Opts = opts

	err := watchdogDownload(t.Context(), cc, remaining)

	require.ErrorContains(t, err, "unsupported output format")
	assert.Empty(t, client.requested, "nothing is downloaded when the format is rejected")
}
