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
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"piko.sh/piko/cmd/piko/internal/cli"
	"piko.sh/piko/cmd/piko/internal/wizard"
	sonicjson "piko.sh/piko/wdk/json/json_provider_sonic"

	_ "piko.sh/piko/wdk/logger/logger_integration_otel_grpc"
	_ "piko.sh/piko/wdk/logger/logger_integration_otel_http"
	_ "piko.sh/piko/wdk/logger/logger_otel_sdk"
)

// main runs the requested subcommand or shows the welcome message.
//
// An interrupt or SIGTERM cancels commands that use the signal context, including
// child Go processes started by the build and generation commands.
func main() {
	sonicjson.New().Activate()

	if len(os.Args) < 2 {
		printMOTD()
		return
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	exitCode := runSubcommand(ctx, os.Args[1], os.Args[2:])
	stop()
	os.Exit(exitCode)
}

// runSubcommand dispatches a Piko command and prints usage for an unknown command.
//
// Takes subcommand (string) which names the subcommand.
// Takes arguments ([]string) which are the arguments after the subcommand.
//
// Returns int which is the process exit code.
func runSubcommand(ctx context.Context, subcommand string, arguments []string) int {
	switch subcommand {
	case "new":
		return wizard.Run()
	case "fmt":
		return cli.RunFmtWithIO(ctx, arguments, os.Stdout, os.Stderr)
	case "explain":
		return cli.RunExplain(arguments, os.Stdout, os.Stderr)
	case "agents":
		return cli.RunAgents(Version, arguments)
	case "extract":
		return cli.RunExtractWithIO(arguments, os.Stdout, os.Stderr)
	case "inspect":
		return cli.RunInspectWithIO(ctx, arguments, os.Stdout, os.Stderr)
	case "profile":
		return cli.RunProfileWithIO(arguments, os.Stdout, os.Stderr)
	case "generate":
		return cli.RunGenerateWithIO(ctx, arguments, os.Stdout, os.Stderr)
	case "build":
		return cli.RunBuildWithIO(ctx, arguments, os.Stdout, os.Stderr)
	case "dev":
		return cli.RunDevWithIO(ctx, arguments, os.Stdout, os.Stderr)
	case "dev-i":
		return cli.RunDevInterpretedWithIO(ctx, arguments, os.Stdout, os.Stderr)
	case "get", "describe", "info", "watch", "diagnostics", "tui", "profiling", "watchdog":
		return cli.RunCommandWithIO(ctx, subcommand, arguments, os.Stdout, os.Stderr)
	case "version", "--version":
		fmt.Printf("piko %s\n", Version)
		return 0
	case "help", "-h", "--help":
		printUsage()
		return 0
	default:
		_, _ = fmt.Fprintf(os.Stderr, "Unknown subcommand: %s\n\n", subcommand)
		printUsage()
		return 1
	}
}

// printMOTD writes a friendly welcome message with available commands.
func printMOTD() {
	fmt.Printf(`Piko %s - A framework for building server-rendered web applications in Go.

Getting Started:
  new           Create a new Piko project

Project Commands:
  fmt           Format Piko template (.pk) and schema (.pwk) files
  explain       Explain a diagnostic code, such as T141
  extract       Extract Go package symbols for the pipit interpreter (dev-i)
  inspect       Inspect compiled binary files and schema frames as JSON
  agents        Configure AI coding tools with Piko knowledge
  profile       Profile a live server under load (CPU, memory, mutex, blocking)

Monitoring Commands:
  get           Display resources from the monitoring server
  describe      Show detailed information (health, trace, task, workflow, artefact, dlq, resources, ratelimiter)
  info          Display system information (system, build, runtime, memory, gc, process)
  watch         Stream resource updates in real time
  profiling     Control on-demand runtime profiling (enable, disable, status, capture)
  watchdog      Manage watchdog diagnostic profiles (list, download, prune, status)
  diagnostics   Test connectivity to the monitoring server
  tui           Launch the interactive terminal UI

Run 'piko new' to create a project or 'piko help' for full usage details.
`, Version)
}

// printUsage writes detailed command line usage information to standard error.
func printUsage() {
	printUsageHeader()
	printUsageCommands()
	printUsageFlags()
	printUsageExamples()
}

// printUsageHeader writes the usage banner and syntax line.
func printUsageHeader() {
	_, _ = fmt.Fprintf(os.Stderr, `Piko CLI %s - A tool for creating and managing Piko projects

Usage:
  piko [subcommand] [flags]

`, Version)
}

// printUsageCommands writes the categorised command listing.
func printUsageCommands() {
	_, _ = fmt.Fprint(os.Stderr, `Project Commands:
  new           Create a new Piko project (interactive wizard)
  generate      Generate assets, the manifest, SQL and schema code (go run ./cmd/generator [mode])
                Modes: all (default), manifest, assets, sql, schemas
                --accept-breaking accepts a schema change that breaks its snapshot (all, schemas)
  build         Generate then compile a self-contained production binary (--no-embed for file-based,
                --accept-breaking to accept a breaking schema change, --native-aot to check the
                native AOT manifest)
  dev           Generate then run the dev server
  dev-i         Generate then run the dev server in interpreted mode
  fmt           Format Piko template (.pk) and Periwinkle schema (.pwk) files
  explain       Explain a diagnostic code from build output, such as T141 or S005 (piko explain T141)
  extract       Extract Go package symbols for the pipit interpreter (dev-i)
  inspect       Inspect compiled binary files as JSON (manifest, i18n, collection, search, artefact, bytecode, wal),
                or a frame of one of your schemas (--schema <schema>)
  agents        Configure AI tools with Piko knowledge (Claude Code, Codex, Cursor, etc.)
  profile       Profile a live server under load (CPU, memory, mutex, blocking)

Monitoring Commands:
  get           Display resources (health, tasks, workflows, artefacts, variants, metrics, traces, resources, dlq, ratelimiter)
  describe      Show detailed information (health, trace, task, workflow, artefact, dlq, resources, ratelimiter)
  info          Display system information (system, build, runtime, memory, gc, process) (CPU, memory, goroutines, GC)
  watch         Stream resource updates in real time
  profiling     Control on-demand runtime profiling (enable, disable, status, capture)
  watchdog      Manage watchdog diagnostic profiles (list, download, prune, status)
  diagnostics   Test connectivity to the monitoring server
  tui           Launch the interactive terminal UI

Other:
  version       Show the Piko CLI version
  help          Show this help message

`)
}

// printUsageFlags writes the global flags section.
func printUsageFlags() {
	_, _ = fmt.Fprint(os.Stderr, `Global Flags (monitoring commands):
  -e, --endpoint    gRPC monitoring server address (default: 127.0.0.1:9091)
  -o, --output      Output format: table, wide, json (default: table)
  -n, --limit       Maximum number of items to return
  -t, --timeout     Connection and request timeout (default: 5s)
      --no-colour   Disable coloured output
      --raw         Disable coloured output (alias for --no-colour)
      --no-headers  Omit table headers from output

`)
}

// printUsageExamples writes the examples and subcommand help hints.
func printUsageExamples() {
	_, _ = fmt.Fprint(os.Stderr, `Examples:
  piko new                                 # Create a new Piko project
  piko fmt -w -r ./components              # Format all .pk files recursively
  piko fmt -w -r ./schemas                 # Format all .pwk schema files recursively
  piko generate schemas                    # Generate Go packages from schemas/
  piko generate schemas --accept-breaking  # Accept a breaking schema change
  piko explain T141                        # Explain a diagnostic code
  piko explain P050                        # Find where a Periwinkle code is explained
  piko explain                             # List every diagnostic code
  piko get health                          # Show health status
  piko get health Liveness                 # Show only Liveness probe
  piko get tasks -n 10                     # Show 10 recent tasks
  piko get health -o wide                  # Show extra columns
  piko get health -o json                  # JSON output
  piko get tasks --no-headers              # Table without headers
  piko describe health                     # Detailed health info
  piko describe health Liveness            # Detail for one probe
  piko describe task <id>                  # Detailed task information
  piko get health --help                   # Resource-specific help
  piko info                                 # Show system info overview
  piko info memory                          # Show detailed memory stats
  piko watch health --interval 2s          # Stream health updates
  piko get dlq                             # Show dispatcher summaries
  piko get dlq email -n 10                 # Show email DLQ entries
  piko diagnostics                         # Test monitoring connectivity
  piko tui                                 # Launch the TUI

  piko agents install                       # Configure AI tools with Piko knowledge
  piko agents                               # Show available agents subcommands
  piko inspect dist/manifest.bin            # Inspect a binary, detecting its type
  piko inspect bytecode <dir>/compiled/bytecode-x.bin  # Inspect emitted bytecode
  piko inspect --schema schemas/order.pwk order.bin    # Decode a frame of your own schema

  piko profile http://localhost:8080/      # Profile a live server under load
  piko profile http://localhost:8080/ --focus "render"  # Focus on render functions

  piko profiling enable 30m               # Enable on-demand profiling for 30 minutes
  piko profiling status                   # Check profiling status
  piko profiling capture heap             # Capture a heap profile
  piko profiling capture cpu 30s          # Capture CPU profile for 30 seconds
  piko profiling disable                  # Disable profiling

  piko watchdog list                      # List captured profiles
  piko watchdog download --latest --type heap  # Download latest heap profile
  piko watchdog status                    # Show watchdog configuration
  piko watchdog prune                     # Remove all stored profiles

For subcommand-specific help:
  piko fmt -h
  piko explain -h
  piko inspect -h
  piko profile -h
  piko get health --help

`)
}
