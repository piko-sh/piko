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
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"piko.sh/safedisk"

	pb "piko.sh/piko/wdk/monitoring/monitoring_api/gen"
)

type mockProfilingClient struct {
	pb.ProfilingServiceClient
	enableErr     error
	disableErr    error
	statusErr     error
	captureErr    error
	enable        *pb.EnableProfilingResponse
	disable       *pb.DisableProfilingResponse
	status        *pb.GetProfilingStatusResponse
	enableRequest *pb.EnableProfilingRequest
	captureType   string
	chunks        []*pb.CaptureProfileChunk
}

func (m *mockProfilingClient) EnableProfiling(_ context.Context, in *pb.EnableProfilingRequest, _ ...grpc.CallOption) (*pb.EnableProfilingResponse, error) {
	m.enableRequest = in
	return m.enable, m.enableErr
}

func (m *mockProfilingClient) DisableProfiling(context.Context, *pb.DisableProfilingRequest, ...grpc.CallOption) (*pb.DisableProfilingResponse, error) {
	return m.disable, m.disableErr
}

func (m *mockProfilingClient) GetProfilingStatus(context.Context, *pb.GetProfilingStatusRequest, ...grpc.CallOption) (*pb.GetProfilingStatusResponse, error) {
	return m.status, m.statusErr
}

func (m *mockProfilingClient) CaptureProfile(_ context.Context, in *pb.CaptureProfileRequest, _ ...grpc.CallOption) (grpc.ServerStreamingClient[pb.CaptureProfileChunk], error) {
	m.captureType = in.GetProfileType()
	if m.captureErr != nil {
		return nil, m.captureErr
	}
	return &mockStream[pb.CaptureProfileChunk]{items: m.chunks}, nil
}

func newProfilingCC(t *testing.T, client *mockProfilingClient, arguments ...string) (*CommandContext, []string, *bytesBuffers) {
	t.Helper()
	cc, stdout, stderr := newTestCC(&mockConnection{profiling: client})
	opts, remaining := parseGlobalFlags(arguments)
	cc.Opts = opts
	return cc, remaining, &bytesBuffers{stdout: stdout.String, stderr: stderr.String}
}

type bytesBuffers struct {
	stdout func() string
	stderr func() string
}

func TestRunProfiling_Dispatch(t *testing.T) {
	t.Parallel()

	cc, _, _ := newProfilingCC(t, &mockProfilingClient{})
	require.ErrorContains(t, runProfiling(t.Context(), cc, nil), "missing subcommand")
	require.ErrorContains(t, runProfiling(t.Context(), cc, []string{"bogus"}), "unknown subcommand: bogus")
}

func TestProfilingEnable(t *testing.T) {
	t.Parallel()

	response := &pb.EnableProfilingResponse{
		ExpiresAtMs:          time.Now().Add(time.Hour).UnixMilli(),
		Port:                 6060,
		PprofBaseUrl:         "http://localhost:6060/debug/pprof/",
		BlockProfileRate:     1000,
		MutexProfileFraction: 10,
		MemProfileRate:       4096,
	}

	t.Run("table output", func(t *testing.T) {
		t.Parallel()
		client := &mockProfilingClient{enable: response}
		cc, remaining, output := newProfilingCC(t, client, "--port", "6061", "--block-rate", "5", "--mutex-fraction", "3", "30m")
		require.NoError(t, runProfiling(t.Context(), cc, append([]string{"enable"}, remaining...)))
		assert.Equal(t, int64(30*time.Minute/time.Millisecond), client.enableRequest.GetDurationMs())
		assert.Equal(t, int32(6061), client.enableRequest.GetPort())
		assert.Equal(t, int32(5), client.enableRequest.GetBlockProfileRate())
		assert.Equal(t, int32(3), client.enableRequest.GetMutexProfileFraction())
		assert.Contains(t, output.stdout(), "Profiling enabled.")
		assert.Contains(t, output.stdout(), "http://localhost:6060/debug/pprof/")
		assert.Contains(t, output.stdout(), "4 KiB")
	})

	t.Run("extended session as json", func(t *testing.T) {
		t.Parallel()
		extended := &pb.EnableProfilingResponse{AlreadyEnabled: true, Port: 6060}
		cc, remaining, output := newProfilingCC(t, &mockProfilingClient{enable: extended}, "1h", "-o", "json")
		require.NoError(t, profilingEnable(t.Context(), cc, remaining))
		assert.Contains(t, output.stdout(), "Profiling session extended.")
		assert.Contains(t, output.stdout(), `"already_enabled"`)
	})

	testCases := []struct {
		name      string
		want      string
		arguments []string
	}{
		{name: "missing duration", arguments: nil, want: "missing duration argument"},
		{name: "invalid duration", arguments: []string{"soon"}, want: "invalid duration"},
		{name: "negative duration", arguments: []string{"-5m"}, want: ""},
		{name: "zero duration", arguments: []string{"0s"}, want: "duration must be positive"},
		{name: "too long", arguments: []string{"48h"}, want: "exceeds maximum"},
		{name: "bad flag", arguments: []string{"--port", "x", "1h"}, want: "invalid value"},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			cc, _, _ := newProfilingCC(t, &mockProfilingClient{enable: response})
			err := profilingEnable(t.Context(), cc, testCase.arguments)
			require.Error(t, err)
			assert.Contains(t, err.Error(), testCase.want)
		})
	}

	t.Run("server error", func(t *testing.T) {
		t.Parallel()
		cc, _, _ := newProfilingCC(t, &mockProfilingClient{enableErr: errors.New("refused")})
		require.ErrorContains(t, profilingEnable(t.Context(), cc, []string{"1h"}), "enabling profiling")
	})

	t.Run("help", func(t *testing.T) {
		t.Parallel()
		cc, _, output := newProfilingCC(t, &mockProfilingClient{})
		require.NoError(t, profilingEnable(t.Context(), cc, []string{"-h"}))
		assert.Contains(t, output.stderr(), "Usage: piko profiling enable")
	})
}

func TestProfilingDisable(t *testing.T) {
	t.Parallel()

	for _, wasEnabled := range []bool{true, false} {
		cc, _, output := newProfilingCC(t, &mockProfilingClient{disable: &pb.DisableProfilingResponse{WasEnabled: wasEnabled}})
		require.NoError(t, runProfiling(t.Context(), cc, []string{"disable"}))
		if wasEnabled {
			assert.Contains(t, output.stdout(), "Profiling disabled.")
		} else {
			assert.Contains(t, output.stdout(), "Profiling was not enabled.")
		}
	}

	cc, _, _ := newProfilingCC(t, &mockProfilingClient{disableErr: errors.New("down")})
	require.ErrorContains(t, profilingDisable(t.Context(), cc, nil), "disabling profiling")
}

func TestProfilingStatus(t *testing.T) {
	t.Parallel()

	enabled := &pb.GetProfilingStatusResponse{
		Enabled:           true,
		Port:              6060,
		ExpiresAtMs:       time.Now().Add(time.Hour).UnixMilli(),
		RemainingMs:       90_000,
		PprofBaseUrl:      "http://localhost:6060/debug/pprof/",
		MemProfileRate:    2 * bytesPerMiB,
		AvailableProfiles: []string{"heap", "cpu"},
	}

	cc, _, output := newProfilingCC(t, &mockProfilingClient{status: enabled})
	require.NoError(t, runProfiling(t.Context(), cc, []string{"status"}))
	assert.Contains(t, output.stdout(), "heap, cpu")
	assert.Contains(t, output.stdout(), "2 MiB")

	cc, _, output = newProfilingCC(t, &mockProfilingClient{status: &pb.GetProfilingStatusResponse{}})
	require.NoError(t, profilingStatus(t.Context(), cc, nil))
	assert.Contains(t, output.stdout(), "disabled")
	assert.Contains(t, output.stdout(), "piko profiling enable 30m")

	cc, _, output = newProfilingCC(t, &mockProfilingClient{status: enabled}, "-o", "json")
	require.NoError(t, profilingStatus(t.Context(), cc, nil))
	assert.Contains(t, output.stdout(), `"enabled"`)

	cc, _, _ = newProfilingCC(t, &mockProfilingClient{statusErr: errors.New("down")})
	require.ErrorContains(t, profilingStatus(t.Context(), cc, nil), "getting profiling status")
}

func TestProfilingCapture(t *testing.T) {
	t.Parallel()

	captureInto := func(t *testing.T, client *mockProfilingClient, arguments ...string) (string, *bytesBuffers, error) {
		t.Helper()
		base := t.TempDir()
		factory, err := safedisk.NewCLIFactory(base)
		require.NoError(t, err)
		cc, remaining, output := newProfilingCC(t, client, append(arguments, "--dir", base)...)
		cc.Factory = factory
		return base, output, profilingCapture(t.Context(), cc, remaining)
	}

	t.Run("heap snapshot", func(t *testing.T) {
		t.Parallel()
		client := &mockProfilingClient{chunks: []*pb.CaptureProfileChunk{{Data: []byte("abc")}, {Data: []byte("def"), IsLast: true}}}
		base, output, err := captureInto(t, client, "heap")
		require.NoError(t, err)
		assert.Equal(t, "heap", client.captureType)
		assert.Contains(t, output.stdout(), "go tool pprof")
		matches, globErr := filepath.Glob(filepath.Join(base, "heap-*.pprof"))
		require.NoError(t, globErr)
		require.Len(t, matches, 1)
		content, readErr := os.ReadFile(matches[0])
		require.NoError(t, readErr)
		assert.Equal(t, "abcdef", string(content))
	})

	t.Run("trace with warning as json", func(t *testing.T) {
		t.Parallel()
		client := &mockProfilingClient{chunks: []*pb.CaptureProfileChunk{{Data: []byte("t"), Warning: "slow"}}}
		base, output, err := captureInto(t, client, "trace", "2s", "-o", "json")
		require.NoError(t, err)
		assert.Contains(t, output.stdout(), "for 2s")
		assert.Contains(t, output.stdout(), `"warning": "slow"`)
		assert.Contains(t, output.stderr(), "Warning: slow")
		matches, globErr := filepath.Glob(filepath.Join(base, "trace-*.trace"))
		require.NoError(t, globErr)
		assert.Len(t, matches, 1)
	})

	t.Run("trace text output", func(t *testing.T) {
		t.Parallel()
		client := &mockProfilingClient{chunks: []*pb.CaptureProfileChunk{{Data: []byte("t"), IsLast: true}}}
		_, output, err := captureInto(t, client, "trace")
		require.NoError(t, err)
		assert.Contains(t, output.stdout(), "go tool trace")
	})

	testCases := []struct {
		client    *mockProfilingClient
		name      string
		want      string
		arguments []string
	}{
		{name: "missing type", client: &mockProfilingClient{}, arguments: nil, want: "missing profile type"},
		{name: "unknown type", client: &mockProfilingClient{}, arguments: []string{"disk"}, want: "unknown profile type"},
		{name: "bad duration", client: &mockProfilingClient{}, arguments: []string{"cpu", "soon"}, want: "invalid capture duration"},
		{name: "zero duration", client: &mockProfilingClient{}, arguments: []string{"cpu", "0s"}, want: "must be positive"},
		{name: "duration too long", client: &mockProfilingClient{}, arguments: []string{"cpu", "10m"}, want: "exceeds maximum"},
		{name: "stream fails to start", client: &mockProfilingClient{captureErr: errors.New("busy")}, arguments: []string{"heap"}, want: "starting heap capture"},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			_, _, err := captureInto(t, testCase.client, testCase.arguments...)
			require.ErrorContains(t, err, testCase.want)
		})
	}

	t.Run("help", func(t *testing.T) {
		t.Parallel()
		cc, _, output := newProfilingCC(t, &mockProfilingClient{})
		require.NoError(t, profilingCapture(t.Context(), cc, []string{"-h"}))
		assert.Contains(t, output.stderr(), "Usage: piko profiling capture")
	})

	t.Run("unwritable directory", func(t *testing.T) {
		t.Parallel()
		factory, err := safedisk.NewCLIFactory(t.TempDir())
		require.NoError(t, err)
		client := &mockProfilingClient{chunks: []*pb.CaptureProfileChunk{{Data: []byte("x"), IsLast: true}}}
		cc, remaining, _ := newProfilingCC(t, client, "heap", "--dir", filepath.Join(t.TempDir(), "missing"))
		cc.Factory = factory
		require.Error(t, profilingCapture(t.Context(), cc, remaining))
	})
}

func TestReadProfileStream_Errors(t *testing.T) {
	t.Parallel()

	oversized := make([]byte, maxClientProfileBytes+1)
	cc, _, _ := newProfilingCC(t, &mockProfilingClient{chunks: []*pb.CaptureProfileChunk{{Data: oversized}}})
	_, _, err := readProfileStream(t.Context(), cc, "heap", 0)
	require.ErrorContains(t, err, "client limit")

	failing := &failingProfileStream{err: errors.New("reset")}
	cc, _, _ = newProfilingCC(t, &mockProfilingClient{})
	cc.Conn = &mockConnection{profiling: &streamProfilingClient{stream: failing}}
	_, _, err = readProfileStream(t.Context(), cc, "heap", 0)
	require.ErrorContains(t, err, "receiving profile data")
}

type streamProfilingClient struct {
	pb.ProfilingServiceClient
	stream grpc.ServerStreamingClient[pb.CaptureProfileChunk]
}

func (s *streamProfilingClient) CaptureProfile(context.Context, *pb.CaptureProfileRequest, ...grpc.CallOption) (grpc.ServerStreamingClient[pb.CaptureProfileChunk], error) {
	return s.stream, nil
}

type failingProfileStream struct {
	grpc.ServerStreamingClient[pb.CaptureProfileChunk]
	err error
}

func (f *failingProfileStream) Recv() (*pb.CaptureProfileChunk, error) {
	return nil, f.err
}

func TestFormatMemProfileRate(t *testing.T) {
	t.Parallel()

	assert.Equal(t, "512 KiB (runtime default)", formatMemProfileRate(0))
	assert.Equal(t, "3 MiB", formatMemProfileRate(3*bytesPerMiB))
	assert.Equal(t, "2 KiB", formatMemProfileRate(2*bytesPerKiB))
	assert.Equal(t, "100 bytes", formatMemProfileRate(100))
}
