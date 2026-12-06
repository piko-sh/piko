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

package lspbench_test

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	userHertz             = 100
	maxRetainedSamples    = 1 << 20
	maxProfileBodyBytes   = 256 << 20
	maxRuntimeSampleBytes = 64 << 20
	maxPprofDrainBytes    = 1 << 20
)

var (
	errMalformedStat  = errors.New("malformed /proc stat line")
	errPprofTruncated = errors.New("pprof response exceeds the size bound")
)

type processSample struct {
	at       time.Time
	rssBytes int64
	hwmBytes int64
	threads  int
}

type cpuTimes struct {
	self     time.Duration
	children time.Duration
}

func (c cpuTimes) minus(earlier cpuTimes) cpuTimes {
	return cpuTimes{self: c.self - earlier.self, children: c.children - earlier.children}
}

func readProcessStatus(pid int) (processSample, error) {
	content, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/status")
	if err != nil {
		return processSample{}, fmt.Errorf("reading process status: %w", err)
	}
	sample := processSample{at: time.Now()}
	scanner := bufio.NewScanner(bytes.NewReader(content))
	for scanner.Scan() {
		name, value, found := strings.Cut(scanner.Text(), ":")
		if !found {
			continue
		}
		fields := strings.Fields(value)
		if len(fields) == 0 {
			continue
		}
		parsed, parseErr := strconv.ParseInt(fields[0], 10, 64)
		if parseErr != nil {
			continue
		}
		switch name {
		case "VmRSS":
			sample.rssBytes = parsed * 1024
		case "VmHWM":
			sample.hwmBytes = parsed * 1024
		case "Threads":
			sample.threads = int(parsed)
		}
	}
	return sample, nil
}

func readCPUTimes(pid int) (cpuTimes, error) {
	content, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return cpuTimes{}, fmt.Errorf("reading process stat: %w", err)
	}
	return parseCPUTimes(string(content))
}

func parseCPUTimes(statLine string) (cpuTimes, error) {
	_, afterName, found := strings.CutLast(statLine, ")")
	if !found {
		return cpuTimes{}, errMalformedStat
	}
	fields := strings.Fields(afterName)
	if len(fields) < 15 {
		return cpuTimes{}, errMalformedStat
	}
	ticks := make([]int64, 4)
	for index := range ticks {
		parsed, err := strconv.ParseInt(fields[11+index], 10, 64)
		if err != nil {
			return cpuTimes{}, fmt.Errorf("%w: %w", errMalformedStat, err)
		}
		ticks[index] = parsed
	}
	tick := time.Second / userHertz
	return cpuTimes{
		self:     time.Duration(ticks[0]+ticks[1]) * tick,
		children: time.Duration(ticks[2]+ticks[3]) * tick,
	}, nil
}

type periodicSampler[T any] struct {
	collect  func() (T, error)
	stop     chan struct{}
	done     chan struct{}
	samples  []T
	interval time.Duration
	failures int
	mu       sync.Mutex
	stopOnce sync.Once
}

func startPeriodicSampler[T any](interval time.Duration, collect func() (T, error)) *periodicSampler[T] {
	sampler := &periodicSampler[T]{
		collect:  collect,
		stop:     make(chan struct{}),
		done:     make(chan struct{}),
		interval: interval,
	}
	go sampler.loop()
	return sampler
}

func (s *periodicSampler[T]) loop() {
	defer close(s.done)
	ticker := time.NewTicker(s.interval)
	defer ticker.Stop()
	s.collectOnce()
	for {
		select {
		case <-s.stop:
			return
		case <-ticker.C:
			s.collectOnce()
		}
	}
}

func (s *periodicSampler[T]) collectOnce() {
	sample, err := s.collect()
	s.mu.Lock()
	defer s.mu.Unlock()
	if err != nil {
		s.failures++
		return
	}
	if len(s.samples) < maxRetainedSamples {
		s.samples = append(s.samples, sample)
	}
}

func (s *periodicSampler[T]) Stop() {
	s.stopOnce.Do(func() { close(s.stop) })
	<-s.done
}

func (s *periodicSampler[T]) snapshot() ([]T, int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]T(nil), s.samples...), s.failures
}

type runtimeSample struct {
	at         time.Time
	heapAlloc  int64
	heapInuse  int64
	heapSys    int64
	heapIdle   int64
	released   int64
	numGC      int64
	goroutines int64
}

type pprofEndpoint struct {
	client  *http.Client
	baseURL string
}

func newPprofEndpoint(address string) *pprofEndpoint {
	transport := &http.Transport{DisableKeepAlives: true, Proxy: nil}
	return &pprofEndpoint{
		client:  &http.Client{Transport: transport},
		baseURL: "http://" + address + "/_piko/debug/pprof/",
	}
}

func (p *pprofEndpoint) fetch(ctx context.Context, path string, limit int64) ([]byte, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, p.baseURL+path, nil)
	if err != nil {
		return nil, fmt.Errorf("building pprof request: %w", err)
	}
	response, err := p.client.Do(request)
	if err != nil {
		return nil, fmt.Errorf("fetching pprof %s: %w", path, err)
	}
	defer func() {
		_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, maxPprofDrainBytes))
		_ = response.Body.Close()
	}()
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("pprof %s returned %d", path, response.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, limit+1))
	if err != nil {
		return nil, fmt.Errorf("reading pprof %s: %w", path, err)
	}
	if int64(len(body)) > limit {
		return nil, fmt.Errorf("%w: pprof %s is larger than %d bytes", errPprofTruncated, path, limit)
	}
	return body, nil
}

func (p *pprofEndpoint) sampleRuntime(timeout time.Duration, forceGC bool) (runtimeSample, error) {
	ctx, cancel := context.WithTimeoutCause(context.Background(), timeout, errors.New("pprof runtime sample timed out"))
	defer cancel()
	heapPath := "heap?debug=1"
	if forceGC {
		heapPath += "&gc=1"
	}
	heap, err := p.fetch(ctx, heapPath, maxRuntimeSampleBytes)
	if err != nil {
		return runtimeSample{}, err
	}
	goroutines, err := p.fetch(ctx, "goroutine?debug=1", maxRuntimeSampleBytes)
	if err != nil {
		return runtimeSample{}, err
	}
	sample := parseHeapMemStats(string(heap))
	sample.at = time.Now()
	sample.goroutines = parseGoroutineTotal(string(goroutines))
	return sample, nil
}

func parseHeapMemStats(text string) runtimeSample {
	var sample runtimeSample
	targets := map[string]*int64{
		"HeapAlloc":    &sample.heapAlloc,
		"HeapInuse":    &sample.heapInuse,
		"HeapSys":      &sample.heapSys,
		"HeapIdle":     &sample.heapIdle,
		"HeapReleased": &sample.released,
		"NumGC":        &sample.numGC,
	}
	for line := range strings.SplitSeq(text, "\n") {
		trimmed, isStat := strings.CutPrefix(line, "# ")
		if !isStat {
			continue
		}
		name, value, found := strings.Cut(trimmed, " = ")
		target, wanted := targets[name]
		if !found || !wanted {
			continue
		}
		if parsed, err := strconv.ParseInt(strings.TrimSpace(value), 10, 64); err == nil {
			*target = parsed
		}
	}
	return sample
}

func parseGoroutineTotal(text string) int64 {
	firstLine, _, _ := strings.Cut(text, "\n")
	_, total, found := strings.Cut(firstLine, "total ")
	if !found {
		return 0
	}
	parsed, err := strconv.ParseInt(strings.TrimSpace(total), 10, 64)
	if err != nil {
		return 0
	}
	return parsed
}

func TestParseCPUTimes(t *testing.T) {
	line := "1234 (pikopls (x)) S 1 1234 1234 0 -1 4194560 100 0 0 0 250 50 30 20 20 0 12 0 100 0 0"
	times, err := parseCPUTimes(line)
	require.NoError(t, err)
	assert.Equal(t, 3*time.Second, times.self)
	assert.Equal(t, 500*time.Millisecond, times.children)
	_, err = parseCPUTimes("garbage")
	require.ErrorIs(t, err, errMalformedStat)
}

func TestParseRuntimeSamples(t *testing.T) {
	heap := "heap profile: 1: 2 [3: 4] @ heap/1048576\n# runtime.MemStats\n# HeapAlloc = 1048576\n# HeapInuse = 2097152\n# HeapReleased = 512\n# NumGC = 7\n"
	sample := parseHeapMemStats(heap)
	assert.Equal(t, int64(1048576), sample.heapAlloc)
	assert.Equal(t, int64(2097152), sample.heapInuse)
	assert.Equal(t, int64(512), sample.released)
	assert.Equal(t, int64(7), sample.numGC)
	assert.Equal(t, int64(42), parseGoroutineTotal("goroutine profile: total 42\n1 @ 0x1\n"))
}

func TestPprofFetchRejectsABodyLargerThanTheLimit(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(writer, strings.Repeat("x", 16))
	}))
	defer server.Close()
	endpoint := newPprofEndpoint(strings.TrimPrefix(server.URL, "http://"))

	body, err := endpoint.fetch(t.Context(), "heap", 16)
	require.NoError(t, err)
	assert.Len(t, body, 16)

	_, err = endpoint.fetch(t.Context(), "heap", 15)
	require.ErrorIs(t, err, errPprofTruncated)
}

func TestPprofFetchReportsANonOKStatus(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		http.Error(writer, "missing", http.StatusNotFound)
	}))
	defer server.Close()
	endpoint := newPprofEndpoint(strings.TrimPrefix(server.URL, "http://"))

	_, err := endpoint.fetch(t.Context(), "heap", 1<<10)

	require.ErrorContains(t, err, "returned 404")
}
