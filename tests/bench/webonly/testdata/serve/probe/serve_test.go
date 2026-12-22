// Copyright 2026 PolitePixels Limited
// SPDX-License-Identifier: Apache-2.0

package probe

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httptrace"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"go.uber.org/goleak"
	"piko.sh/piko"
	_ "prod_minimal/dist"
	"prod_minimal/internal/app"
)

// A fresh test process supplies one cold startup. The same binary also runs on
// historical Piko revisions with only the TCP Run and Stop APIs.
type starter interface {
	Start(context.Context, string) (http.Handler, error)
}
type shutdowner interface{ Shutdown(context.Context) error }

const budget = 40 * time.Second

func newApp(t testing.TB) (*piko.SSRServer, string) {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := listener.Addr().(*net.TCPAddr)
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	server := piko.New(append(app.Options(dir), piko.WithBindAddress("127.0.0.1"), piko.WithPort(addr.Port), piko.WithAutoNextPort(false), piko.WithHealthEnabled(false), piko.WithStartupBanner(false), piko.WithLogLevel("ERROR"))...)
	return server, "http://" + addr.String()
}

func stop(t testing.TB, server *piko.SSRServer) time.Duration {
	t.Helper()
	start := time.Now()
	if s, ok := any(server).(shutdowner); ok {
		ctx, cancel := context.WithTimeout(context.Background(), budget)
		defer cancel()
		if err := s.Shutdown(ctx); err != nil {
			t.Fatal(err)
		}
	} else {
		if err := server.Stop(); err != nil {
			t.Fatal(err)
		}
		server.Close()
	}
	return time.Since(start)
}

// firstPage retries connection refusals while Run brings up the TCP listener.
// A completed HTTP response must be a successful render of the fixture.
func firstPage(t testing.TB, origin string, started time.Time, done <-chan error) (time.Duration, time.Duration) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), budget)
	defer cancel()
	transport := &http.Transport{DisableKeepAlives: true}
	defer transport.CloseIdleConnections()
	client := http.Client{Transport: transport}
	var firstByte time.Duration
	ctx = httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{GotFirstResponseByte: func() { firstByte = time.Since(started) }})
	for {
		select {
		case err := <-done:
			t.Fatalf("Run exited before serving the page: %v", err)
		default:
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, origin+"/", nil)
		if err != nil {
			t.Fatal(err)
		}
		response, err := client.Do(req)
		if err == nil {
			body, readErr := io.ReadAll(response.Body)
			response.Body.Close()
			if readErr != nil || response.StatusCode != http.StatusOK || !strings.Contains(string(body), "In-process production") {
				t.Fatalf("first page: HTTP %d, %v", response.StatusCode, readErr)
			}
			return firstByte, time.Since(started)
		}
		if ctx.Err() != nil {
			t.Fatal(err)
		}
		time.Sleep(time.Millisecond)
	}
}

func run(t testing.TB, server *piko.SSRServer, origin string) (http.Handler, time.Duration, time.Duration) {
	t.Helper()
	done := make(chan error, 1)
	started := time.Now()
	go func() { done <- server.Run(piko.RunModeProd) }()
	first, complete := firstPage(t, origin, started, done)
	return server.GetHandler(), first, complete
}

func TestNetworkTTFB(t *testing.T) {
	server, origin := newApp(t)
	_, first, complete := run(t, server, origin)
	t.Logf("network_ttfb_ns=%d network_first_page_ns=%d", first, complete)
	stop(t, server)
}

func openFDs(t *testing.T) []string {
	t.Helper()
	entries, err := os.ReadDir("/proc/self/fd")
	if err != nil {
		t.Skipf("Linux /proc file descriptors unavailable: %v", err)
	}
	var paths []string
	for _, entry := range entries {
		name, err := os.Readlink(filepath.Join("/proc/self/fd", entry.Name()))
		if os.IsNotExist(err) {
			// ReadDir already closed its own descriptor.
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		paths = append(paths, name)
	}
	slices.Sort(paths)
	return paths
}

func TestEmbeddedLifecycle(t *testing.T) {
	// Initialise Go's netpoller before recording the process baseline.
	server, _ := newApp(t)
	s, ok := any(server).(starter)
	if !ok {
		t.Skip("revision predates Start")
	}
	before := goleak.IgnoreCurrent()
	beforeFD := openFDs(t)
	start := time.Now()
	h, err := s.Start(t.Context(), piko.RunModeProd)
	if err != nil {
		t.Fatal(err)
	}
	ready := time.Since(start)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	first := time.Since(start)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "In-process production") {
		t.Fatal("fixture page did not render", rec.Code)
	}
	shutdown := stop(t, server)
	leaks := goleak.Find(before)
	afterFD := openFDs(t)
	fdDelta := len(afterFD) - len(beforeFD)
	t.Logf("handler_ready_ns=%d embedded_first_page_ns=%d shutdown_ns=%d fd_delta=%d goroutine_leak=%t", ready, first, shutdown, fdDelta, leaks != nil)
	if leaks != nil {
		t.Error(leaks)
	}
	if fdDelta > 0 {
		t.Logf("before shutdown: %v; after: %v", beforeFD, afterFD)
		t.Errorf("shutdown left %d file descriptors open", fdDelta)
	}
}

// countWriter discards payload bytes as a network writer would after flushing.
// Checks outside the timed loop also verify each route returns the expected body.
type countWriter struct {
	header http.Header
	status int
	size   int
}

func (w *countWriter) Header() http.Header         { return w.header }
func (w *countWriter) WriteHeader(status int)      { w.status = status }
func (w *countWriter) Write(p []byte) (int, error) { w.size += len(p); return len(p), nil }

func BenchmarkServe(b *testing.B) {
	server, origin := newApp(b)
	// Compare the ordinary web router at every revision, including those that
	// predate Start. The lifecycle probe separately exercises the embedding gate.
	h, _, _ := run(b, server, origin)
	defer stop(b, server)
	cases := []struct{ name, method, path, body, marker string }{
		{"page", http.MethodGet, "/", "", "In-process production"},
		{"asset", http.MethodGet, "/_piko/dist/ppframework.core.es.js", "", "export"},
		{"action", http.MethodPost, "/_piko/actions/bench.Echo", `{"value":"bench-result"}`, "bench-result"},
	}
	for _, tc := range cases {
		b.Run(tc.name, func(b *testing.B) {
			request := func() *http.Request {
				r := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
				if tc.body != "" {
					r.Header.Set("Content-Type", "application/json")
				}
				return r
			}
			probe := httptest.NewRecorder()
			h.ServeHTTP(probe, request())
			if probe.Code != http.StatusOK || !strings.Contains(probe.Body.String(), tc.marker) {
				b.Fatalf("%s: HTTP %d: %.350s", tc.path, probe.Code, probe.Body.Bytes())
			}
			b.ReportAllocs()
			for b.Loop() {
				w := &countWriter{header: make(http.Header), status: http.StatusOK}
				h.ServeHTTP(w, request())
				if w.status != http.StatusOK || w.size == 0 {
					b.Fatalf("HTTP %d, %d bytes", w.status, w.size)
				}
				b.SetBytes(int64(w.size))
			}
		})
	}
}
