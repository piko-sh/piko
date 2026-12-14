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
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"piko.sh/piko/cmd/pikopls/internal/lsp/lsp_adapters"
	"piko.sh/piko/cmd/pikopls/internal/lsp/lsp_domain"
)

const (
	// driverStdio names the stdio transport.
	driverStdio = "stdio"

	// driverTCP names the TCP transport.
	driverTCP = "tcp"
)

var (
	// errInvalidFlag is returned when a command-line flag holds an out-of-range value.
	errInvalidFlag = errors.New("invalid flag value")
)

// options holds the language server's command-line settings.
type options struct {
	// host is the --host TCP bind address.
	host string

	// logFile is the --log-file path, or empty.
	logFile string

	// goplsPath is the --gopls-path override, or empty.
	goplsPath string

	// memoryLimit is the parsed --memory-limit setting.
	memoryLimit lsp_domain.MemoryLimitSetting

	// schemaLimits holds the --schema-check-timeout and --max-schema-* limits.
	schemaLimits lsp_domain.SchemaDocumentLimits

	// idleRelease is the --idle-release period.
	idleRelease time.Duration

	// editMaxWait is the --edit-max-wait bound.
	editMaxWait time.Duration

	// maxMessageBytes is the --max-message-bytes limit.
	maxMessageBytes int64

	// port is the --port TCP port.
	port int

	// pprofPort is the --pprof-port profiling port.
	pprofPort int

	// maxConnections is the --max-connections TCP cap.
	maxConnections int

	// maxPendingMessages is the --max-pending-messages cap per connection.
	maxPendingMessages int

	// goplsMaxChildren sets the child process limit and uses the default when zero.
	goplsMaxChildren int

	// goplsMaxOverlays sets the overlay limit per child and uses the default when zero.
	goplsMaxOverlays int

	// maxTypeSessions is the --max-type-sessions count.
	maxTypeSessions int

	// tcp is the --tcp switch.
	tcp bool

	// pprof is the --pprof switch.
	pprof bool

	// formatting is the --formatting switch.
	formatting bool

	// fileLogging is the --file-logging switch.
	fileLogging bool

	// version is the --version switch.
	version bool

	// goplsBridge is the --gopls-bridge switch.
	goplsBridge bool

	// goplsDisable is the --gopls-disable switch.
	goplsDisable bool

	// memoryLimitSet is true when --memory-limit was given explicitly.
	memoryLimitSet bool
}

// driver selects the transport and address from the --tcp flag or, when absent, the
// PIKO_LSP_DRIVER and PIKO_LSP_TCP_ADDR environment variables.
//
// Returns driverMode (string) which defaults to "stdio" when no transport is specified.
// Returns tcpAddr (string) which is the TCP address to listen on.
func (o *options) driver() (driverMode, tcpAddr string) {
	if o.tcp {
		return driverTCP, net.JoinHostPort(o.host, strconv.Itoa(o.port))
	}
	driverMode = os.Getenv("PIKO_LSP_DRIVER")
	if driverMode == "" {
		driverMode = driverStdio
	}
	tcpAddr = os.Getenv("PIKO_LSP_TCP_ADDR")
	if tcpAddr == "" {
		tcpAddr = net.JoinHostPort(defaultTCPHost, strconv.Itoa(defaultTCPPort))
	}
	return driverMode, tcpAddr
}

// parseOptions parses and validates the command line.
//
// Takes args ([]string) which are the arguments after the program name.
// Takes usage (io.Writer) which receives the usage text on -h and on a parse error.
//
// Returns options which holds the settings.
// Returns error when an argument is unknown or malformed, a value is out of range
// (wrapping errInvalidFlag), or help was asked for (flag.ErrHelp).
func parseOptions(args []string, usage io.Writer) (options, error) {
	var parsed options
	var memoryLimit string
	flags := flag.NewFlagSet("pikopls", flag.ContinueOnError)
	flags.SetOutput(usage)
	flags.BoolVar(&parsed.tcp, "tcp", false, "Use TCP mode instead of stdio")
	flags.IntVar(&parsed.port, "port", defaultTCPPort, "TCP port to listen on (used with --tcp)")
	flags.StringVar(&parsed.host, "host", defaultTCPHost, "TCP host to bind to (used with --tcp)")
	flags.BoolVar(&parsed.pprof, "pprof", false, "Enable pprof profiling server")
	flags.IntVar(&parsed.pprofPort, "pprof-port", defaultPprofPort, "Port for the pprof HTTP server (used with --pprof)")
	flags.BoolVar(&parsed.formatting, "formatting", false, "Enable document formatting capabilities")
	flags.BoolVar(&parsed.fileLogging, "file-logging", false, "Enable file logging to "+filepath.Join(os.TempDir(), "pikopls-<pid>.log")+" (or the --log-file path)")
	flags.StringVar(&parsed.logFile, "log-file", "", "Write debug logs to this file path (implies --file-logging)")
	flags.BoolVar(&parsed.version, "version", false, "Print the pikopls version and exit")
	flags.IntVar(&parsed.maxConnections, "max-connections", lsp_adapters.DefaultMaxConcurrentLSPConnections, "Maximum concurrent LSP connections in TCP mode (used with --tcp)")
	flags.IntVar(&parsed.maxPendingMessages, "max-pending-messages", lsp_adapters.DefaultMaxPendingMessages, "Maximum queued and running LSP messages per connection before the client is disconnected")
	flags.BoolVar(&parsed.goplsBridge, "gopls-bridge", false, "Delegate Go script blocks to a child gopls process for Go intelligence")
	flags.StringVar(&parsed.goplsPath, "gopls-path", "", "Path to the gopls executable (defaults to PATH and Go bin discovery)")
	flags.BoolVar(&parsed.goplsDisable, "gopls-disable", false, "Hard-disable the Go-block gopls bridge regardless of any client request")
	flags.IntVar(&parsed.goplsMaxChildren, "gopls-max-children", 0, "Maximum concurrent gopls child processes (0 uses the default); raise it for large multi-module workspaces")
	flags.IntVar(&parsed.goplsMaxOverlays, "gopls-max-overlays", 0, "Maximum open Go-block overlays per gopls child (0 uses the default)")
	flags.DurationVar(&parsed.idleRelease, "idle-release", lsp_domain.DefaultIdleReleasePeriod, "Return freed memory to the OS after each full analysis and once idle this long (0 disables)")
	flags.IntVar(&parsed.maxTypeSessions, "max-type-sessions", defaultMaxTypeSessions, "Modules that keep a resident Go type session between edits; sessions are released when idle")
	flags.StringVar(&memoryLimit, "memory-limit", "auto", "Go soft memory limit: auto (scaled to the workspace), off, or a size such as 1GiB; ignored when GOMEMLIMIT is set")
	flags.Int64Var(&parsed.maxMessageBytes, "max-message-bytes", lsp_adapters.DefaultMaxMessageBytes, "Largest LSP message body accepted from an editor, in bytes")
	flags.DurationVar(&parsed.editMaxWait, "edit-max-wait", lsp_domain.DefaultMaxEditAnalysisWait, "Longest a burst of edits holds back its analysis (negative leaves it unbounded)")
	flags.DurationVar(&parsed.schemaLimits.CheckTimeout, "schema-check-timeout", lsp_domain.DefaultSchemaCheckTimeout, "Longest one schema (.pwk) check and regeneration may run")
	flags.IntVar(&parsed.schemaLimits.MaxConcurrentChecks, "max-schema-checks", lsp_domain.DefaultMaxConcurrentSchemaChecks, "Maximum schema checks that run at the same time")
	flags.IntVar(&parsed.schemaLimits.MaxOpenDocuments, "max-schema-documents", lsp_domain.DefaultMaxOpenSchemaDocuments, "Maximum open schema documents kept in memory")
	flags.IntVar(&parsed.schemaLimits.MaxDocumentBytes, "max-schema-document-bytes", lsp_domain.DefaultMaxSchemaDocumentBytes, "Largest open schema document accepted, in bytes")
	flags.Int64Var(&parsed.schemaLimits.MaxTotalBytes, "max-schema-total-bytes", lsp_domain.DefaultMaxTotalSchemaDocumentBytes, "Largest combined size of all open schema documents, in bytes")

	if err := flags.Parse(args); err != nil {
		return options{}, fmt.Errorf("parsing the command line: %w", err)
	}
	if flags.NArg() > 0 {
		return options{}, fmt.Errorf("%w: unexpected argument %q", errInvalidFlag, flags.Arg(0))
	}
	flags.Visit(func(given *flag.Flag) {
		parsed.memoryLimitSet = parsed.memoryLimitSet || given.Name == "memory-limit"
	})
	var err error
	if parsed.memoryLimit, err = lsp_domain.ParseMemoryLimitSetting(memoryLimit); err != nil {
		return options{}, fmt.Errorf("%w: --memory-limit: %w", errInvalidFlag, err)
	}
	if err := validateNumericFlags(&parsed); err != nil {
		return options{}, err
	}
	return parsed, nil
}

// validateNumericFlags rejects the first out-of-range numeric flag.
//
// Takes parsed (*options) which holds the values to check.
//
// Returns error which wraps errInvalidFlag and names the offending flag.
func validateNumericFlags(parsed *options) error {
	checks := []struct {
		name  string
		value int64
		low   int64
		high  int64
	}{
		{name: "--port", value: int64(parsed.port), low: minPort, high: maxPort},
		{name: "--pprof-port", value: int64(parsed.pprofPort), low: minPort, high: maxPort},
		{name: "--max-connections", value: int64(parsed.maxConnections), low: 1, high: maxCount},
		{name: "--max-pending-messages", value: int64(parsed.maxPendingMessages), low: 1, high: maxCount},
		{name: "--max-type-sessions", value: int64(parsed.maxTypeSessions), low: 1, high: maxCount},
		{name: "--max-message-bytes", value: parsed.maxMessageBytes, low: 1, high: maxMessageBytes},
		{name: "--gopls-max-children", value: int64(parsed.goplsMaxChildren), low: 0, high: maxCount},
		{name: "--gopls-max-overlays", value: int64(parsed.goplsMaxOverlays), low: 0, high: maxCount},
		{name: "--schema-check-timeout", value: int64(parsed.schemaLimits.CheckTimeout), low: 1, high: int64(maxSchemaCheckTimeout)},
		{name: "--max-schema-checks", value: int64(parsed.schemaLimits.MaxConcurrentChecks), low: 1, high: maxCount},
		{name: "--max-schema-documents", value: int64(parsed.schemaLimits.MaxOpenDocuments), low: 1, high: maxCount},
		{name: "--max-schema-document-bytes", value: int64(parsed.schemaLimits.MaxDocumentBytes), low: 1, high: maxMessageBytes},
		{name: "--max-schema-total-bytes", value: parsed.schemaLimits.MaxTotalBytes, low: 1, high: maxSchemaTotalBytes},
	}
	for _, check := range checks {
		if check.value < check.low || check.value > check.high {
			return fmt.Errorf("%w: %s %d must be between %d and %d", errInvalidFlag, check.name, check.value, check.low, check.high)
		}
	}
	return nil
}
