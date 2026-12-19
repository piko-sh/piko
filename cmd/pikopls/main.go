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
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	sonicjson "piko.sh/piko/wdk/json/json_provider_sonic"

	"piko.sh/piko/internal/profiler"
	"piko.sh/piko/wdk/logger"
)

// stdrwc combines stdin and stdout into a single read-write-closer for JSON-RPC streams.
// It implements io.ReadWriteCloser.
type stdrwc struct {
	io.Reader

	io.WriteCloser
}

// deadlineWriteCloser limits writes to stdio output when the file supports deadlines.
// Writes to other files can block until they complete.
type deadlineWriteCloser struct {
	// file is the stdio output file the deadline is applied to before each write.
	file *os.File

	// timeout is the per-write deadline; a non-positive value disables the deadline.
	timeout time.Duration
}

const (
	// defaultTCPHost is the default host address for TCP connections.
	defaultTCPHost = "127.0.0.1"

	// defaultTCPPort is the default port number for TCP connections.
	defaultTCPPort = 4389

	// defaultPprofPort is the default port for the pprof HTTP server.
	defaultPprofPort = 6060

	// stdioWriteTimeout bounds a single write to the editor over stdio.
	stdioWriteTimeout = 15 * time.Second

	// minPort is the lowest valid TCP port.
	minPort = 1

	// maxPort is the highest valid TCP port.
	maxPort = 65535

	// maxCount bounds the number of child processes, overlays or type sessions requested on
	// the command line.
	maxCount = 1 << 20

	// maxMessageBytes limits the --max-message-bytes setting to 1 GiB.
	maxMessageBytes = 1 << 30

	// maxSchemaTotalBytes limits the --max-schema-total-bytes setting to 16 GiB.
	maxSchemaTotalBytes = 16 << 30

	// maxSchemaCheckTimeout limits the --schema-check-timeout setting to one hour.
	maxSchemaCheckTimeout = time.Hour

	// exitOK is the exit status of a clean run.
	exitOK = 0

	// exitFailure is the exit status of a run that failed.
	exitFailure = 1

	// exitUsage is the exit status of a malformed command line.
	exitUsage = 2
)

// Close closes the output, then closes the input if it implements io.Closer.
//
// Returns error which joins the failures to close either side.
func (s *stdrwc) Close() error {
	closeErr := s.WriteCloser.Close()
	if closer, ok := s.Reader.(io.Closer); ok {
		closeErr = errors.Join(closeErr, closer.Close())
	}
	return closeErr
}

// Write sets the write deadline before delegating to the underlying file.
//
// Takes payload ([]byte) which holds the bytes to write.
//
// Returns int which is the number of bytes written.
// Returns error when the write fails.
func (d *deadlineWriteCloser) Write(payload []byte) (int, error) {
	if d.timeout > 0 {
		_ = d.file.SetWriteDeadline(time.Now().Add(d.timeout))
	}
	return d.file.Write(payload)
}

// Close closes the underlying file.
//
// Returns error when closing the file fails.
func (d *deadlineWriteCloser) Close() error {
	return d.file.Close()
}

// main starts the Piko LSP server and stops it cleanly on an interrupt or termination
// signal.
func main() {
	sonicjson.New().Activate()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	status := run(ctx, os.Args[1:], &stdrwc{Reader: os.Stdin, WriteCloser: &deadlineWriteCloser{file: os.Stdout, timeout: stdioWriteTimeout}}, os.Stderr)
	stop()
	os.Exit(status)
}

// run runs the language server until its transport ends.
//
// Takes args ([]string) which are the command-line arguments after the program name.
// Takes stdio (io.ReadWriteCloser) which carries the editor's messages in stdio mode.
// Takes console (io.Writer) which receives the version, usage and fatal errors.
//
// Returns int which is the process exit status.
func run(ctx context.Context, args []string, stdio io.ReadWriteCloser, console io.Writer) int {
	parsed, err := parseOptions(args, console)
	if errors.Is(err, flag.ErrHelp) {
		return exitOK
	}
	if err != nil {
		_, _ = fmt.Fprintln(console, err)
		return exitUsage
	}
	version := resolveVersion()
	if parsed.version {
		_, _ = fmt.Fprintf(console, "pikopls %s\n", version)
		return exitOK
	}
	if err := serve(ctx, &parsed, version, stdio); err != nil {
		getLog().Error(ctx, "Piko LSP server failed", logger.Error(err))
		_, _ = fmt.Fprintln(console, err)
		return exitFailure
	}
	return exitOK
}

// serve configures logging, builds the services and runs the transport.
//
// Takes parsed (*options) which holds the command-line settings.
// Takes version (string) which is the server version reported to clients.
// Takes stdio (io.ReadWriteCloser) which carries the editor's messages in stdio mode.
//
// Returns error when the services or the transport cannot be created, or the transport
// ends with an error.
func serve(ctx context.Context, parsed *options, version string, stdio io.ReadWriteCloser) error {
	driverMode, tcpAddr := parsed.driver()
	protocolLogPath, logFileAttribute := configureFileLogging(ctx, parsed)
	getLog().Info(ctx, "Piko LSP server starting...",
		logger.String("version", version),
		logger.String("driver", driverMode),
		logger.String("tcpAddr", tcpAddr),
		logger.String("logFile", logFileAttribute))

	if parsed.pprof {
		startPprofServer(ctx, parsed.pprofPort)
	}

	limiter, err := newMemoryLimiter(ctx, parsed.memoryLimit, parsed.memoryLimitSet, driverMode != driverTCP)
	if err != nil {
		return err
	}
	services, err := initialiseLSP(ctx, parsed, limiter)
	if err != nil {
		return err
	}
	defer services.Close(ctx)

	driver, err := createDriver(ctx, driverMode, tcpAddr, version, protocolLogPath, parsed, services)
	if err != nil {
		return err
	}
	getLog().Info(ctx, "Starting Piko LSP server...")
	var stream io.ReadWriteCloser
	if driverMode == driverStdio {
		stream = stdio
	}
	if err := driver.Run(ctx, stream); err != nil {
		return fmt.Errorf("running the language server: %w", err)
	}
	getLog().Info(ctx, "Piko LSP server stopped gracefully.")
	return nil
}

// configureFileLogging adds the debug log file when file logging is enabled.
//
// Takes parsed (*options) which holds the logging flags.
//
// Returns protocolLogPath (string) which is the protocol log path, or empty.
// Returns logFileAttribute (string) which names the log file for the start-up log.
func configureFileLogging(ctx context.Context, parsed *options) (protocolLogPath, logFileAttribute string) {
	logFile, enabled := resolveLogFile(parsed.fileLogging, parsed.logFile)
	if !enabled {
		return "", "disabled"
	}
	if parsed.logFile == "" {
		removeStaleLSPLogs(ctx, os.TempDir(), time.Now().Add(-staleLogMaxAge))
	}
	logger.AddFileOutputOnly(ctx, "lsp-log", logFile, logger.WithLevel(slog.LevelDebug), logger.WithJSON())
	return protocolLogPathFor(logFile), logFile
}

// startPprofServer serves profiling endpoints under /_piko/debug/pprof/ on a background
// goroutine.
//
// Takes port (int) which specifies the port number to listen on.
func startPprofServer(ctx context.Context, port int) {
	profilerConfig := profiler.Config{}
	profilerConfig.Port = port
	profilerConfig.BindAddress = profiler.DefaultBindAddress
	profilerConfig.BlockProfileRate = profiler.DefaultBlockProfileRate
	profilerConfig.MutexProfileFraction = profiler.DefaultMutexProfileFraction

	profiler.SetRuntimeRates(profilerConfig)

	if warning := profiler.CheckBuildFlags(); warning != "" {
		getLog().Warn(ctx, warning)
	}

	server, err := profiler.StartServer(ctx, profilerConfig)
	if err != nil {
		getLog().Error(ctx, "Failed to start pprof server", logger.Error(err))
		return
	}
	server.SetErrorHandler(func(err error) {
		getLog().Error(ctx, "Pprof server error", logger.Error(err))
	})

	getLog().Info(ctx, "Starting pprof server", logger.String("address", fmt.Sprintf("http://%s%s/debug/pprof/", server.Address(), profiler.BasePath)))
}
