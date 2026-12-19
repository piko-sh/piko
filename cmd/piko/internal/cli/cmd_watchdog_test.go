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

type scriptedWatchdogClient struct {
	pb.WatchdogInspectorServiceClient
	err        error
	list       *pb.ListProfilesResponse
	sidecar    *pb.DownloadSidecarResponse
	prune      *pb.PruneProfilesResponse
	status     *pb.GetWatchdogStatusResponse
	contention *pb.RunContentionDiagnosticResponse
	history    *pb.GetStartupHistoryResponse
	events     *pb.ListEventsResponse
	pruneType  string
	eventsType string
	downloaded string
	stream     []*pb.WatchdogEventMessage
	data       []byte
}

func (s *scriptedWatchdogClient) ListProfiles(context.Context, *pb.ListProfilesRequest, ...grpc.CallOption) (*pb.ListProfilesResponse, error) {
	return s.list, s.err
}

func (s *scriptedWatchdogClient) DownloadProfile(_ context.Context, in *pb.DownloadProfileRequest, _ ...grpc.CallOption) (grpc.ServerStreamingClient[pb.DownloadProfileChunk], error) {
	s.downloaded = in.GetFilename()
	if s.err != nil {
		return nil, s.err
	}
	return &mockStream[pb.DownloadProfileChunk]{items: []*pb.DownloadProfileChunk{{Data: s.data, IsLast: true}}}, nil
}

func (s *scriptedWatchdogClient) DownloadSidecar(context.Context, *pb.DownloadSidecarRequest, ...grpc.CallOption) (*pb.DownloadSidecarResponse, error) {
	return s.sidecar, s.err
}

func (s *scriptedWatchdogClient) PruneProfiles(_ context.Context, in *pb.PruneProfilesRequest, _ ...grpc.CallOption) (*pb.PruneProfilesResponse, error) {
	s.pruneType = in.GetProfileType()
	return s.prune, s.err
}

func (s *scriptedWatchdogClient) GetWatchdogStatus(context.Context, *pb.GetWatchdogStatusRequest, ...grpc.CallOption) (*pb.GetWatchdogStatusResponse, error) {
	return s.status, s.err
}

func (s *scriptedWatchdogClient) RunContentionDiagnostic(context.Context, *pb.RunContentionDiagnosticRequest, ...grpc.CallOption) (*pb.RunContentionDiagnosticResponse, error) {
	return s.contention, s.err
}

func (s *scriptedWatchdogClient) GetStartupHistory(context.Context, *pb.GetStartupHistoryRequest, ...grpc.CallOption) (*pb.GetStartupHistoryResponse, error) {
	return s.history, s.err
}

func (s *scriptedWatchdogClient) ListEvents(_ context.Context, in *pb.ListEventsRequest, _ ...grpc.CallOption) (*pb.ListEventsResponse, error) {
	s.eventsType = in.GetEventType()
	return s.events, s.err
}

func (s *scriptedWatchdogClient) WatchEvents(context.Context, *pb.WatchEventsRequest, ...grpc.CallOption) (grpc.ServerStreamingClient[pb.WatchdogEventMessage], error) {
	if s.err != nil {
		return nil, s.err
	}
	return &mockStream[pb.WatchdogEventMessage]{items: s.stream}, nil
}

func runWatchdogWith(t *testing.T, client *scriptedWatchdogClient, arguments ...string) (string, string, error) {
	t.Helper()
	cc, stdout, stderr := newTestCC(&mockConnection{watchdog: client})
	opts, remaining := parseGlobalFlags(arguments)
	cc.Opts = opts
	err := runWatchdog(t.Context(), cc, remaining)
	return stdout.String(), stderr.String(), err
}

func testWatchdogProfiles() *pb.ListProfilesResponse {
	return &pb.ListProfilesResponse{Profiles: []*pb.WatchdogProfileEntry{
		{Filename: "heap-2.pb.gz", Type: "heap", TimestampMs: 2000, SizeBytes: 2048},
		{Filename: "goroutine-1.pb.gz", Type: "goroutine", TimestampMs: 1000, SizeBytes: 10},
	}}
}

func TestRunWatchdog_Dispatch(t *testing.T) {
	t.Parallel()

	_, _, err := runWatchdogWith(t, &scriptedWatchdogClient{})
	require.ErrorContains(t, err, "missing subcommand")
	_, _, err = runWatchdogWith(t, &scriptedWatchdogClient{}, "bogus")
	require.ErrorContains(t, err, "unknown subcommand: bogus")
}

func TestWatchdogList(t *testing.T) {
	t.Parallel()

	stdout, _, err := runWatchdogWith(t, &scriptedWatchdogClient{list: testWatchdogProfiles()}, "list", "-o", "wide")
	require.NoError(t, err)
	assert.Contains(t, stdout, "heap-2.pb.gz")
	assert.Contains(t, stdout, "goroutine")

	stdout, _, err = runWatchdogWith(t, &scriptedWatchdogClient{list: testWatchdogProfiles()}, "list", "--type", "mutex")
	require.NoError(t, err)
	assert.Contains(t, stdout, "No watchdog profiles found.")

	stdout, _, err = runWatchdogWith(t, &scriptedWatchdogClient{list: testWatchdogProfiles()}, "list", "-o", "json")
	require.NoError(t, err)
	assert.Contains(t, stdout, `"filename"`)

	_, _, err = runWatchdogWith(t, &scriptedWatchdogClient{err: errors.New("down")}, "list")
	require.ErrorContains(t, err, "listing watchdog profiles")

	_, stderr, err := runWatchdogWith(t, &scriptedWatchdogClient{}, "list", "-h")
	require.NoError(t, err)
	assert.Contains(t, stderr, "Usage: piko watchdog list")
}

func TestWatchdogDownload_LatestWithSidecarAndTextOutput(t *testing.T) {
	t.Parallel()

	base := t.TempDir()
	factory, err := safedisk.NewCLIFactory(base)
	require.NoError(t, err)
	client := &scriptedWatchdogClient{
		list:    testWatchdogProfiles(),
		sidecar: &pb.DownloadSidecarResponse{Present: true, Data: []byte(`{"a":1}`)},
		data:    []byte("profile"),
	}
	cc, stdout, _ := newTestCC(&mockConnection{watchdog: client})
	cc.Factory = factory
	opts, remaining := parseGlobalFlags([]string{"--latest", "--type", "heap", "--dir", base})
	cc.Opts = opts

	require.NoError(t, watchdogDownload(t.Context(), cc, remaining))
	assert.Equal(t, "heap-2.pb.gz", client.downloaded)
	assert.Contains(t, stdout.String(), "Sidecar metadata saved to")
	assert.Contains(t, stdout.String(), "go tool pprof")
	sidecar, err := os.ReadFile(filepath.Join(base, "heap-2.json"))
	require.NoError(t, err)
	assert.JSONEq(t, `{"a":1}`, string(sidecar))
}

func TestWatchdogDownload_Errors(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		client    *scriptedWatchdogClient
		name      string
		want      string
		arguments []string
	}{
		{name: "latest without type", client: &scriptedWatchdogClient{}, arguments: []string{"--latest"}, want: "--type is required"},
		{name: "missing filename", client: &scriptedWatchdogClient{}, arguments: nil, want: "missing filename"},
		{name: "no profiles of the type", client: &scriptedWatchdogClient{list: testWatchdogProfiles()}, arguments: []string{"--latest", "--type", "mutex"}, want: "no mutex profiles"},
		{name: "list fails", client: &scriptedWatchdogClient{err: errors.New("down")}, arguments: []string{"--latest", "--type", "heap"}, want: "--latest lookup"},
		{name: "download fails", client: &scriptedWatchdogClient{err: errors.New("down")}, arguments: []string{"trace-1.out"}, want: "starting watchdog profile download"},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			cc, _, _ := newTestCC(&mockConnection{watchdog: testCase.client})
			opts, remaining := parseGlobalFlags(append(testCase.arguments, "--dir", t.TempDir()))
			cc.Opts = opts
			require.ErrorContains(t, watchdogDownload(t.Context(), cc, remaining), testCase.want)
		})
	}

	_, stderr, err := runWatchdogWith(t, &scriptedWatchdogClient{}, "download", "-h")
	require.NoError(t, err)
	assert.Contains(t, stderr, "Usage: piko watchdog download")
}

func TestWatchdogDownload_TraceWithoutSidecar(t *testing.T) {
	t.Parallel()

	base := t.TempDir()
	factory, err := safedisk.NewCLIFactory(base)
	require.NoError(t, err)
	client := &scriptedWatchdogClient{sidecar: &pb.DownloadSidecarResponse{Present: false}, data: []byte("t")}
	cc, stdout, _ := newTestCC(&mockConnection{watchdog: client})
	cc.Factory = factory
	opts, remaining := parseGlobalFlags([]string{"trace-1.out", "--dir", base})
	cc.Opts = opts

	require.NoError(t, watchdogDownload(t.Context(), cc, remaining))
	assert.Contains(t, stdout.String(), "go tool trace")
	assert.NotContains(t, stdout.String(), "Sidecar metadata")
}

func TestWatchdogPrune(t *testing.T) {
	t.Parallel()

	client := &scriptedWatchdogClient{prune: &pb.PruneProfilesResponse{DeletedCount: 3}}
	stdout, _, err := runWatchdogWith(t, client, "prune", "--type", "heap")
	require.NoError(t, err)
	assert.Equal(t, "heap", client.pruneType)
	assert.Contains(t, stdout, "Pruned 3 profiles.")

	stdout, _, err = runWatchdogWith(t, &scriptedWatchdogClient{prune: &pb.PruneProfilesResponse{}}, "prune")
	require.NoError(t, err)
	assert.Contains(t, stdout, "No profiles to prune.")

	stdout, _, err = runWatchdogWith(t, &scriptedWatchdogClient{prune: &pb.PruneProfilesResponse{DeletedCount: 1}}, "prune", "-o", "json")
	require.NoError(t, err)
	assert.Contains(t, stdout, `"deletedCount": 1`)

	_, _, err = runWatchdogWith(t, &scriptedWatchdogClient{err: errors.New("down")}, "prune")
	require.ErrorContains(t, err, "pruning watchdog profiles")

	_, stderr, err := runWatchdogWith(t, &scriptedWatchdogClient{}, "prune", "-h")
	require.NoError(t, err)
	assert.Contains(t, stderr, "Usage: piko watchdog prune")
}

func TestWatchdogStatus(t *testing.T) {
	t.Parallel()

	stdout, _, err := runWatchdogWith(t, &scriptedWatchdogClient{status: &pb.GetWatchdogStatusResponse{}}, "status")
	require.NoError(t, err)
	assert.Contains(t, stdout, "Lifecycle")

	stdout, _, err = runWatchdogWith(t, &scriptedWatchdogClient{status: &pb.GetWatchdogStatusResponse{}}, "status", "-o", "json")
	require.NoError(t, err)
	assert.Contains(t, stdout, "{")

	_, _, err = runWatchdogWith(t, &scriptedWatchdogClient{err: errors.New("down")}, "status")
	require.ErrorContains(t, err, "getting watchdog status")
}

func TestWatchdogContentionDiagnostic(t *testing.T) {
	t.Parallel()

	stdout, _, err := runWatchdogWith(t, &scriptedWatchdogClient{contention: &pb.RunContentionDiagnosticResponse{Started: true}}, "contention-diagnostic")
	require.NoError(t, err)
	assert.Contains(t, stdout, "Contention diagnostic completed.")

	_, _, err = runWatchdogWith(t, &scriptedWatchdogClient{contention: &pb.RunContentionDiagnosticResponse{Error: "busy"}}, "contention-diagnostic")
	require.ErrorContains(t, err, "did not run: busy")

	_, _, err = runWatchdogWith(t, &scriptedWatchdogClient{contention: &pb.RunContentionDiagnosticResponse{}}, "contention-diagnostic")
	require.ErrorContains(t, err, "unknown reason")

	stdout, _, err = runWatchdogWith(t, &scriptedWatchdogClient{contention: &pb.RunContentionDiagnosticResponse{Started: true}}, "contention-diagnostic", "-o", "json")
	require.NoError(t, err)
	assert.Contains(t, stdout, `"started": true`)

	_, _, err = runWatchdogWith(t, &scriptedWatchdogClient{err: errors.New("down")}, "contention-diagnostic")
	require.ErrorContains(t, err, "running contention diagnostic")

	_, stderr, err := runWatchdogWith(t, &scriptedWatchdogClient{}, "contention-diagnostic", "-h")
	require.NoError(t, err)
	assert.Contains(t, stderr, "Usage: piko watchdog contention-diagnostic")
}

func TestWatchdogHistory(t *testing.T) {
	t.Parallel()

	history := &pb.GetStartupHistoryResponse{Entries: []*pb.StartupHistoryEntry{
		{Pid: 42, StartedAtMs: 1000, StoppedAtMs: 2000, StopReason: "clean", Hostname: "box", Version: "v1"},
	}}
	stdout, _, err := runWatchdogWith(t, &scriptedWatchdogClient{history: history}, "history")
	require.NoError(t, err)
	assert.Contains(t, stdout, "42")
	assert.Contains(t, stdout, "box")

	stdout, _, err = runWatchdogWith(t, &scriptedWatchdogClient{history: history}, "history", "-o", "json")
	require.NoError(t, err)
	assert.Contains(t, stdout, "box")

	stdout, _, err = runWatchdogWith(t, &scriptedWatchdogClient{history: &pb.GetStartupHistoryResponse{}}, "history")
	require.NoError(t, err)
	assert.Contains(t, stdout, "No startup-history entries found.")

	_, _, err = runWatchdogWith(t, &scriptedWatchdogClient{err: errors.New("down")}, "history")
	require.ErrorContains(t, err, "startup history")

	_, stderr, err := runWatchdogWith(t, &scriptedWatchdogClient{}, "history", "-h")
	require.NoError(t, err)
	assert.Contains(t, stderr, "Usage: piko watchdog history")
}

func TestWatchdogEvents(t *testing.T) {
	t.Parallel()

	events := []*pb.WatchdogEventMessage{
		{EventType: "heap_threshold_exceeded", Priority: 2, Message: "heap high", EmittedAtMs: 1000},
		{EventType: "goroutine_threshold_exceeded", Priority: 1, Message: "many goroutines", EmittedAtMs: 2000},
	}

	client := &scriptedWatchdogClient{events: &pb.ListEventsResponse{Events: events}}
	stdout, _, err := runWatchdogWith(t, client, "events", "--since", "1h", "--type", "heap_threshold_exceeded")
	require.NoError(t, err)
	assert.Equal(t, "heap_threshold_exceeded", client.eventsType)
	assert.Contains(t, stdout, "heap high")

	stdout, _, err = runWatchdogWith(t, &scriptedWatchdogClient{events: &pb.ListEventsResponse{Events: events}}, "events", "-o", "json")
	require.NoError(t, err)
	assert.Contains(t, stdout, "many goroutines")

	stdout, _, err = runWatchdogWith(t, &scriptedWatchdogClient{events: &pb.ListEventsResponse{}}, "events")
	require.NoError(t, err)
	assert.Contains(t, stdout, "No matching watchdog events.")

	_, _, err = runWatchdogWith(t, &scriptedWatchdogClient{err: errors.New("down")}, "events")
	require.ErrorContains(t, err, "listing watchdog events")

	stdout, _, err = runWatchdogWith(t, &scriptedWatchdogClient{stream: events}, "events", "--tail", "--type", "goroutine_threshold_exceeded")
	require.NoError(t, err)
	assert.Contains(t, stdout, "many goroutines")
	assert.NotContains(t, stdout, "heap high")

	stdout, _, err = runWatchdogWith(t, &scriptedWatchdogClient{stream: events}, "events", "--tail", "--limit", "1", "-o", "json")
	require.NoError(t, err)
	assert.Contains(t, stdout, "heap high")
	assert.NotContains(t, stdout, "many goroutines")

	_, _, err = runWatchdogWith(t, &scriptedWatchdogClient{err: errors.New("down")}, "events", "--tail")
	require.ErrorContains(t, err, "starting watchdog event stream")

	_, stderr, err := runWatchdogWith(t, &scriptedWatchdogClient{}, "events", "-h")
	require.NoError(t, err)
	assert.Contains(t, stderr, "Usage: piko watchdog events")
}
