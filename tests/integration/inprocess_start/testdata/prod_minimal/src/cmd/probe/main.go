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

// Command probe starts the generated fixture application in-process with
// SSRServer.Start, sends a few requests through the handler it returns, tears the server
// down and writes what it observed as JSON to the -out path. It asserts nothing itself:
// the inprocess_start integration test reads the report. It exits 1 only when it cannot
// produce the report or, without -cancel-start, Start fails.
//
// Without -cancel-start it gives the main HTTP server and the health probe ports it has
// just found free. After Start, and again after Close, it binds each port itself: an
// in-process Start starts no listener, so both binds must succeed. A bind that fails
// means piko is still listening there. The health adapter is built but never started,
// and Stop must still shut it down cleanly. It records any goroutine that outlives Close
// on this serving path too.
//
// With -shutdown it tears the server down with Shutdown instead of Stop and Close,
// records the response a request gets once Shutdown has returned, and then starts and
// shuts down a second server in the same process, which Shutdown must have made possible.
//
// With -cancel-start it passes Start a context that a lifecycle component ends while the
// server starts, the path a host takes when it is interrupted during startup: Start must
// stop whatever it has built and return an error that wraps the context's cause, and
// Close alone must then release everything.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"go.uber.org/goleak"
	"piko.sh/piko"
	"piko.sh/piko/wdk/json"

	_ "prod_minimal/dist"
	"prod_minimal/internal/app"
)

const (
	// loopbackAddress is the interface the probe gives every port it reserves.
	loopbackAddress = "127.0.0.1"

	// startBudget bounds the wait for the initial tasks inside Start.
	startBudget = 2 * time.Minute

	// shutdownBudget bounds each Shutdown.
	shutdownBudget = 30 * time.Second
)

var (
	// errStartBudget is the cause of the Start context ending when startBudget runs out.
	errStartBudget = errors.New("probe: Start exceeded its time budget")

	// errProbeInterrupted is the cause the probe gives the Start context it ends during
	// startup.
	errProbeInterrupted = errors.New("probe: startup interrupted")
)

// interruptingComponent is a lifecycle component that ends the Start context when it
// starts, as a host interrupted during startup would.
type interruptingComponent struct {
	// cancel ends the Start context.
	cancel context.CancelCauseFunc
}

// response records one response the probe received.
type response struct {
	ETag         string `json:"etag"`
	CacheControl string `json:"cacheControl"`
	ContentType  string `json:"contentType"`
	Status       int    `json:"status"`
	BodyBytes    int    `json:"bodyBytes"`
	HasCSRFToken bool   `json:"hasCSRFToken"`
}

// report is the JSON document the probe writes.
type report struct {
	StartError       string   `json:"startError"`
	StopError        string   `json:"stopError"`
	SecondStartError string   `json:"secondStartError"`
	OpenProjectFiles []string `json:"openProjectFiles"`
	Leaks            string   `json:"leaks"`
	HealthAddress    string   `json:"healthAddress"`
	HTTPAddress      string   `json:"httpAddress"`
	BoundAfterStart  []string `json:"boundAfterStart"`
	BoundAfterClose  []string `json:"boundAfterClose"`
	Index            response `json:"index"`
	Framework        response `json:"framework"`
	Theme            response `json:"theme"`
	ShutdownError    string   `json:"shutdownError"`
	NextStartError   string   `json:"nextStartError"`
	NextShutdownErr  string   `json:"nextShutdownError"`
	AfterShutdown    response `json:"afterShutdown"`
	StartCancelled   bool     `json:"startCancelled"`
	HandlerReturned  bool     `json:"handlerReturned"`
}

// OnStart ends the Start context with errProbeInterrupted.
//
// Returns error which is always nil.
func (c *interruptingComponent) OnStart(_ context.Context) error {
	c.cancel(errProbeInterrupted)
	return nil
}

// OnStop does nothing.
//
// Returns error which is always nil.
func (*interruptingComponent) OnStop(_ context.Context) error {
	return nil
}

// Name returns the component's name.
//
// Returns string which names the component.
func (*interruptingComponent) Name() string {
	return "probe-interrupter"
}

func main() {
	out := flag.String("out", "", "path of the JSON report to write")
	cancelStart := flag.Bool("cancel-start", false, "end the Start context while the server starts")
	useShutdown := flag.Bool("shutdown", false, "tear down with Shutdown and start a second server")
	flag.Parse()
	if *out == "" {
		fmt.Fprintln(os.Stderr, "probe: -out is required")
		os.Exit(2)
	}

	runProbe := run
	if *cancelStart {
		runProbe = runCancelled
	}
	if *useShutdown {
		runProbe = runShutdown
	}
	if err := runProbe(*out); err != nil {
		fmt.Fprintf(os.Stderr, "probe: %v\n", err)
		os.Exit(1)
	}
}

// runCancelled starts the application with a context that ends during startup, records
// the error, a second Start's error and any goroutine that outlives Close, and writes
// the report to out.
func runCancelled(out string) error {
	baseDir, err := os.Getwd()
	if err != nil {
		return fmt.Errorf("resolving the working directory: %w", err)
	}

	// Every goroutine running now belongs to the runtime or the probe; any other still
	// running once Close has returned was left behind by the server.
	before := goleak.IgnoreCurrent()

	var observed report
	ssr := piko.New(app.Options(baseDir)...)

	ctx, cancel := context.WithCancelCause(context.Background())
	defer cancel(nil)
	ssr.RegisterLifecycle(&interruptingComponent{cancel: cancel})
	handler, startErr := ssr.Start(ctx, piko.RunModeProd)
	if startErr != nil {
		observed.StartError = startErr.Error()
	}
	observed.StartCancelled = errors.Is(startErr, errProbeInterrupted)
	observed.HandlerReturned = handler != nil

	ssr.Close()

	observed.SecondStartError = secondStart(ssr)
	observed.Leaks = findLeaks(before)

	return write(out, &observed)
}

// run starts the application, records the responses, whether piko bound the HTTP or
// health ports, the teardown and any goroutine that outlives Close, and writes the
// report to out.
func run(out string) error {
	baseDir, err := os.Getwd()
	if err != nil {
		return fmt.Errorf("resolving the working directory: %w", err)
	}

	healthPort, err := freePort()
	if err != nil {
		return err
	}
	httpPort, err := freePort()
	if err != nil {
		return err
	}

	// Every goroutine running now belongs to the runtime or the probe; any other still
	// running once Close has returned was left behind by the server.
	before := goleak.IgnoreCurrent()

	observed := report{
		HealthAddress: net.JoinHostPort(loopbackAddress, strconv.Itoa(healthPort)),
		HTTPAddress:   net.JoinHostPort(loopbackAddress, strconv.Itoa(httpPort)),
	}
	ssr := piko.New(append(app.Options(baseDir),
		piko.WithBindAddress(loopbackAddress),
		piko.WithPort(httpPort),
		piko.WithAutoNextPort(false),
		piko.WithHealthEnabled(true),
		piko.WithHealthBindAddress(loopbackAddress),
		piko.WithHealthProbePort(healthPort),
		piko.WithHealthAutoNextPort(false),
	)...)

	startCtx, cancelStart := context.WithTimeoutCause(context.Background(), startBudget, errStartBudget)
	handler, err := ssr.Start(startCtx, piko.RunModeProd)
	cancelStart()
	if err != nil {
		observed.StartError = err.Error()
		ssr.Close()
		return errors.Join(fmt.Errorf("start: %w", err), write(out, &observed))
	}

	// /theme.css first: Start must have seeded it before returning.
	observed.Theme = get(handler, "/theme.css")
	observed.Index = get(handler, "/")
	observed.Framework = get(handler, "/_piko/dist/ppframework.core.es.js")
	observed.BoundAfterStart = boundAddresses(observed.HTTPAddress, observed.HealthAddress)

	if stopErr := ssr.Stop(); stopErr != nil {
		observed.StopError = stopErr.Error()
	}
	ssr.Close()
	observed.BoundAfterClose = boundAddresses(observed.HTTPAddress, observed.HealthAddress)

	observed.SecondStartError = secondStart(ssr)
	observed.Leaks = findLeaks(before)

	return write(out, &observed)
}

// runShutdown starts the application, serves one page, tears it down with Shutdown,
// records what a request gets afterwards, then starts and shuts down a second server in
// the same process, records any goroutine that outlives both and writes the report.
func runShutdown(out string) error {
	baseDir, err := os.Getwd()
	if err != nil {
		return fmt.Errorf("resolving the working directory: %w", err)
	}

	before := goleak.IgnoreCurrent()

	var observed report
	ssr := piko.New(app.Options(baseDir)...)
	var server piko.EmbeddedServer = ssr
	handler, err := startWithin(server)
	if err != nil {
		observed.StartError = err.Error()
		ssr.Close()
		return errors.Join(fmt.Errorf("start: %w", err), write(out, &observed))
	}
	observed.Index = get(handler, "/")

	observed.ShutdownError = shutdownWithin(server)
	observed.AfterShutdown = get(handler, "/")
	observed.SecondStartError = secondStart(ssr)

	next := piko.New(app.Options(baseDir)...)
	if _, err := startWithin(next); err != nil {
		observed.NextStartError = err.Error()
		next.Close()
	} else {
		observed.NextShutdownErr = shutdownWithin(next)
	}

	observed.Leaks = findLeaks(before)
	if runtime.GOOS == "linux" {
		descriptors, err := os.ReadDir("/proc/self/fd")
		if err != nil {
			return err
		}
		for _, fd := range descriptors {
			path, err := os.Readlink(filepath.Join("/proc/self/fd", fd.Name()))
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			if err != nil {
				return err
			}
			if path == baseDir || strings.HasPrefix(path, baseDir+string(os.PathSeparator)) {
				observed.OpenProjectFiles = append(observed.OpenProjectFiles, path)
			}
		}
	}

	return write(out, &observed)
}

// startWithin starts server in production mode within startBudget.
//
// Takes server (piko.EmbeddedServer) which is the server to start.
//
// Returns http.Handler which serves the application.
// Returns error when Start fails.
func startWithin(server piko.EmbeddedServer) (http.Handler, error) {
	ctx, cancel := context.WithTimeoutCause(context.Background(), startBudget, errStartBudget)
	defer cancel()
	return server.Start(ctx, piko.RunModeProd)
}

// shutdownWithin shuts server down within shutdownBudget.
//
// Takes server (piko.EmbeddedServer) which is the server to shut down.
//
// Returns string which is the error Shutdown returned, or empty.
func shutdownWithin(server piko.EmbeddedServer) string {
	ctx, cancel := context.WithTimeout(context.Background(), shutdownBudget)
	defer cancel()
	if err := server.Shutdown(ctx); err != nil {
		return err.Error()
	}
	return ""
}

// secondStart calls Start again on a server that has already been started.
//
// Takes ssr (*piko.SSRServer) which has been started and closed.
//
// Returns string which is the error Start returned, or empty when it returned none.
func secondStart(ssr *piko.SSRServer) string {
	ctx, cancel := context.WithTimeoutCause(context.Background(), startBudget, errStartBudget)
	defer cancel()

	if _, err := ssr.Start(ctx, piko.RunModeProd); err != nil {
		return err.Error()
	}
	return ""
}

// findLeaks reports the goroutines running now that were not running when before was
// taken. No goroutine is ignored by its top function, so an accept loop left blocked in
// the network poller is reported too.
//
// Takes before (goleak.Option) which ignores the goroutines that were running earlier.
//
// Returns string which describes the leaked goroutines, or empty when there are none.
func findLeaks(before goleak.Option) string {
	if err := goleak.Find(before); err != nil {
		return err.Error()
	}
	return ""
}

// freePort returns a TCP port on the loopback interface that was free a moment ago.
//
// Returns int which is the port.
// Returns error when no listener can be opened.
func freePort() (int, error) {
	listener, err := net.Listen("tcp", net.JoinHostPort(loopbackAddress, "0"))
	if err != nil {
		return 0, fmt.Errorf("finding a free port: %w", err)
	}
	address, ok := listener.Addr().(*net.TCPAddr)
	if !ok {
		_ = listener.Close()
		return 0, fmt.Errorf("listener address %v is not a TCP address", listener.Addr())
	}
	if err := listener.Close(); err != nil {
		return 0, fmt.Errorf("releasing port %d: %w", address.Port, err)
	}
	return address.Port, nil
}

// boundAddresses returns each address the probe cannot bind itself, which means
// something else, piko or another process, is listening there.
//
// Takes addresses (...string) which are the host:port pairs to bind.
//
// Returns []string which holds each address whose bind failed, with the error.
func boundAddresses(addresses ...string) []string {
	var bound []string
	for _, address := range addresses {
		listener, err := net.Listen("tcp", address)
		if err != nil {
			bound = append(bound, fmt.Sprintf("%s: %v", address, err))
			continue
		}
		if err := listener.Close(); err != nil {
			bound = append(bound, fmt.Sprintf("%s: releasing: %v", address, err))
		}
	}
	return bound
}

// get sends one GET request for path through handler and records the response.
func get(handler http.Handler, path string) response {
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, path, nil))

	body := recorder.Body.String()
	return response{
		Status:       recorder.Code,
		ETag:         recorder.Header().Get("ETag"),
		CacheControl: recorder.Header().Get("Cache-Control"),
		ContentType:  recorder.Header().Get("Content-Type"),
		BodyBytes:    len(body),
		HasCSRFToken: strings.Contains(body, `name="csrf-token"`),
	}
}

// write encodes observed as JSON to out.
func write(out string, observed *report) error {
	data, err := json.MarshalIndent(observed, "", "  ")
	if err != nil {
		return fmt.Errorf("encoding the report: %w", err)
	}
	if err := os.WriteFile(out, data, 0o600); err != nil {
		return fmt.Errorf("writing the report: %w", err)
	}
	return nil
}
