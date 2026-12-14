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
	"fmt"
	"io"
	"slices"
	"strings"

	"piko.sh/piko/wdk/logger"
	pb "piko.sh/piko/wdk/monitoring/monitoring_api/gen"
	"piko.sh/safedisk"
)

// monitoringConnection abstracts the gRPC connection so that handlers can be tested with
// mock clients.
type monitoringConnection interface {
	// HealthClient returns the health service client for this connection.
	//
	// Returns pb.HealthServiceClient which provides access to health check operations.
	HealthClient() pb.HealthServiceClient

	// MetricsClient returns the gRPC client for the metrics service.
	//
	// Returns pb.MetricsServiceClient which provides access to metrics operations.
	MetricsClient() pb.MetricsServiceClient

	// OrchestratorClient returns the client for the orchestrator inspector service.
	//
	// Returns pb.OrchestratorInspectorServiceClient which provides access to the
	// orchestrator inspection API.
	OrchestratorClient() pb.OrchestratorInspectorServiceClient

	// RegistryClient returns the registry inspector service client.
	//
	// Returns pb.RegistryInspectorServiceClient which provides access to the registry
	// inspection API.
	RegistryClient() pb.RegistryInspectorServiceClient

	// DispatcherClient returns the client for the dispatcher inspector service.
	//
	// Returns pb.DispatcherInspectorServiceClient which provides access to dispatcher
	// inspection operations.
	DispatcherClient() pb.DispatcherInspectorServiceClient

	// RateLimiterClient returns the rate limiter inspector service client.
	//
	// Returns pb.RateLimiterInspectorServiceClient which provides access to rate limiter
	// inspection operations.
	RateLimiterClient() pb.RateLimiterInspectorServiceClient

	// ProviderInfoClient returns the client for accessing provider information.
	//
	// Returns pb.ProviderInfoServiceClient which provides access to provider info.
	ProviderInfoClient() pb.ProviderInfoServiceClient

	// ProfilingClient returns the client for controlling remote profiling.
	//
	// Returns pb.ProfilingServiceClient which provides access to profiling operations.
	ProfilingClient() pb.ProfilingServiceClient

	// WatchdogClient returns the client for the watchdog inspector service.
	//
	// Returns pb.WatchdogInspectorServiceClient which provides access to watchdog inspection
	// operations.
	WatchdogClient() pb.WatchdogInspectorServiceClient

	// Close releases any resources held by the source.
	//
	// Returns error when the source cannot be closed cleanly.
	Close() error
}

// CommandContext carries IO writers and shared state through the command chain.
type CommandContext struct {
	// Conn is the gRPC connection to the monitoring server; nil for commands that do not
	// require a connection.
	Conn monitoringConnection

	// Factory creates sandboxes for filesystem access.
	Factory safedisk.Factory

	// Opts holds the parsed global flags.
	Opts *GlobalOptions

	// Stdout is the writer for standard output.
	Stdout io.Writer

	// Stderr is the writer for error output.
	Stderr io.Writer
}

// command represents a single CLI subcommand.
type command struct {
	// run executes the command logic.
	run func(ctx context.Context, cc *CommandContext, arguments []string) error

	// name is the command identifier used in the CLI.
	name string

	// usage is a short usage line shown in help.
	usage string

	// description explains what the command does.
	description string

	// needsConnection indicates whether this command requires a gRPC connection.
	needsConnection bool

	// longRunning indicates the command runs indefinitely until interrupted. When true, the
	// context has no timeout deadline.
	longRunning bool
}

var (
	// commands maps command names to their definitions.
	commands = map[string]*command{
		"get": {
			name:            "get",
			usage:           "piko get <resource> [flags]",
			description:     "Display resources",
			needsConnection: true,
			run:             runGet,
			longRunning:     false,
		},
		"describe": {
			name:            "describe",
			usage:           "piko describe <resource> [id]",
			description:     "Show detailed information",
			needsConnection: true,
			run:             runDescribe,
			longRunning:     false,
		},
		"info": {
			name:            "info",
			usage:           "piko info [category] [flags]",
			description:     "Display system information",
			needsConnection: true,
			run:             runInfo,
			longRunning:     false,
		},
		"watch": {
			name:            "watch",
			usage:           "piko watch <resource> [flags]",
			description:     "Stream resource updates",
			needsConnection: true,
			longRunning:     true,
			run:             runWatch,
		},
		"diagnostics": {
			name:            "diagnostics",
			usage:           "piko diagnostics [flags]",
			description:     "Test connectivity to monitoring server",
			needsConnection: false,
			run:             runDiagnosticsCmd,
			longRunning:     false,
		},
		"tui": {
			name:            "tui",
			usage:           "piko tui [flags]",
			description:     "Launch the interactive terminal UI",
			needsConnection: false,
			longRunning:     true,
			run:             runTUICmd,
		},
		"profiling": {
			name:            "profiling",
			usage:           "piko profiling <subcommand> [flags]",
			description:     "Control runtime profiling",
			needsConnection: true,
			run:             runProfiling,
			longRunning:     false,
		},
		"watchdog": {
			name:            "watchdog",
			usage:           "piko watchdog <subcommand> [flags]",
			description:     "Manage watchdog diagnostic profiles",
			needsConnection: true,
			run:             runWatchdog,
			longRunning:     false,
		},
	}
)

// commandDependencies supplies the side effects of running a monitoring command.
type commandDependencies struct {
	// newFactory creates the sandbox factory for local file access.
	newFactory func(directory string) (safedisk.Factory, error)

	// connect opens the monitoring connection for commands that need one.
	connect func(factory safedisk.Factory, opts *GlobalOptions) (monitoringConnection, error)
}

// RunCommandWithIO runs a monitoring subcommand.
//
// Takes subcommand (string) which names the command, such as get or watchdog.
// Takes arguments ([]string) which are the arguments after the subcommand.
// Takes stdout (io.Writer) which receives the command output.
// Takes stderr (io.Writer) which receives errors.
//
// Returns int which is 0 on success or 1 on failure.
func RunCommandWithIO(ctx context.Context, subcommand string, arguments []string, stdout, stderr io.Writer) int {
	return runCommandWith(ctx, commandDependencies{
		newFactory: safedisk.NewCLIFactory,
		connect: func(factory safedisk.Factory, opts *GlobalOptions) (monitoringConnection, error) {
			return connect(factory, opts)
		},
	}, subcommand, arguments, stdout, stderr)
}

// runCommandWith runs a monitoring subcommand with the given dependencies.
//
// The --timeout flag limits only commands that are not long running.
//
// Takes dependencies (commandDependencies) which supplies file access and the connection.
// Takes subcommand (string) which names the command.
// Takes arguments ([]string) which are the arguments after the subcommand.
// Takes stdout (io.Writer) which receives the command output.
// Takes stderr (io.Writer) which receives errors.
//
// Returns int which is 0 on success or 1 on failure.
func runCommandWith(
	ctx context.Context,
	dependencies commandDependencies,
	subcommand string,
	arguments []string,
	stdout, stderr io.Writer,
) int {
	command, ok := commands[subcommand]
	if !ok {
		_, _ = fmt.Fprintf(stderr, "Unknown command: %s\n", subcommand)
		printCommandHelp(stderr)
		return 1
	}

	opts, remaining := parseGlobalFlags(arguments)

	var cleanup func()
	if command.longRunning {
		var cancel context.CancelCauseFunc
		ctx, cancel = context.WithCancelCause(ctx)
		cleanup = func() { cancel(errors.New("long-running command finished")) }
	} else {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeoutCause(ctx, opts.Timeout,
			fmt.Errorf("command exceeded %s timeout", opts.Timeout))
		cleanup = func() { cancel() }
	}
	defer cleanup()

	ctx, l := logger.From(ctx, log)

	factory, err := dependencies.newFactory(".")
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "Error: creating sandbox factory: %v\n", err)
		return 1
	}

	cc := &CommandContext{
		Factory: factory,
		Opts:    opts,
		Stdout:  stdout,
		Stderr:  stderr,
		Conn:    nil,
	}

	if command.needsConnection {
		conn, err := dependencies.connect(factory, opts)
		if err != nil {
			_, _ = fmt.Fprintf(stderr, "Error: %v\n", err)
			return 1
		}
		defer func() { _ = conn.Close() }()
		cc.Conn = conn
		l.Debug(ctx, "Connected to monitoring server",
			logger.String("endpoint", opts.Endpoint))
	}

	if err := command.run(ctx, cc, remaining); err != nil {
		_, _ = fmt.Fprintf(stderr, "Error: %v\n", err)
		return 1
	}

	return 0
}

// buildResourceList derives a sorted, comma-separated list of resource names from a
// dispatch map's keys.
//
// Takes m (map[string]V) which is the dispatch map to extract keys from.
//
// Returns string which is the sorted, comma-separated resource names.
func buildResourceList[V any](m map[string]V) string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return strings.Join(keys, ", ")
}

// printCommandHelp prints usage information for all available commands.
//
// Takes w (io.Writer) which receives the help text.
func printCommandHelp(w io.Writer) {
	_, _ = fmt.Fprintf(w, `
Monitoring Commands:
  get           Display resources (%s)
  describe      Show detailed information (%s)
  info          Display system information (system, build, runtime, memory, gc, process)
  watch         Stream resource updates (%s)
  profiling     Control on-demand runtime profiling (enable, disable, status, capture)
  watchdog      Manage watchdog diagnostic profiles (list, download, prune, status)
  diagnostics   Test connectivity to the monitoring server
  tui           Launch the interactive terminal UI

Global Flags:
  -e, --endpoint    gRPC monitoring server address (default: 127.0.0.1:9091)
  -o, --output      Output format: table, wide, json (default: table)
  -n, --limit       Maximum number of items to return
  -t, --timeout     Connection and request timeout (default: 5s)
      --no-colour   Disable coloured output
      --raw         Disable coloured output (alias for --no-colour)
      --no-headers  Omit table headers from output

Examples:
  piko get health                       # Show health status
  piko get health Liveness              # Show only Liveness probe
  piko get tasks -n 10                  # Show 10 recent tasks
  piko get health -o wide               # Show extra columns
  piko get health -o json               # JSON output
  piko get tasks --no-headers           # Table without headers (for scripting)
  piko describe health                  # Detailed health info for all probes
  piko describe health Liveness         # Detailed info for Liveness only
  piko describe task <id>               # Detailed task information
  piko get health --help                # Resource-specific help
  piko info                             # Show system info overview
  piko info memory                      # Show detailed memory stats
  piko info -o json                     # JSON output for all stats
  piko watch health --interval 2s       # Stream health updates
  piko diagnostics -e localhost:9091    # Test monitoring connectivity

`, getResourceList, describeResourceList, watchResourceList)
}
