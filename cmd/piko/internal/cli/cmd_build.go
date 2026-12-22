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
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"piko.sh/piko/aot"
)

const (
	// goRunSubcommand is the `go` subcommand used to run a project entry point.
	goRunSubcommand = "run"

	// embedBuildTag is the build tag `piko build` sets so the generated dist/embed_gen.go
	// (and its embedded runtime payload) compiles into the binary, making it self-contained.
	embedBuildTag = "piko_embed"

	// acceptBreakingFlag names the flag that accepts breaking schema changes.
	acceptBreakingFlag = "accept-breaking"

	// schemasCompatibilityEnvironment names the variable that sets the default schema
	// compatibility mode.
	schemasCompatibilityEnvironment = "PIKO_SCHEMAS_COMPATIBILITY"

	// schemasCompatibilityOverrideEnvironment names the variable that gives the CLI
	// compatibility flag precedence over project settings.
	schemasCompatibilityOverrideEnvironment = "PIKO_SCHEMAS_COMPATIBILITY_OVERRIDE"

	// schemasAcceptBreaking accepts breaking changes and updates the snapshot.
	schemasAcceptBreaking = "accept-breaking"

	// schemasWarn warns about breaking changes without updating the snapshot.
	schemasWarn = "warn"
)

// goInvocation describes one run of the Go toolchain.
type goInvocation struct {
	// stdout receives the toolchain standard output.
	stdout io.Writer

	// stderr receives the toolchain error output.
	stderr io.Writer

	// arguments lists the Go subcommand and its arguments.
	arguments []string

	// environment holds extra KEY=value variables added to the inherited environment.
	environment []string
}

// goRunner runs a Go command.
//
// Takes invocation (goInvocation) which holds the streams, arguments and environment.
//
// Returns int which is the process exit code.
type goRunner func(ctx context.Context, invocation goInvocation) int

var (
	// errUnknownGenerateArgument reports an argument the generate command does not take.
	errUnknownGenerateArgument = errors.New("unknown argument")

	// errUnknownGenerateMode reports a generate mode the project generator does not accept.
	errUnknownGenerateMode = errors.New("unknown mode")

	// errAcceptBreakingMode reports --accept-breaking given for a mode that does not
	// generate schemas.
	errAcceptBreakingMode = errors.New("--" + acceptBreakingFlag + " does not apply to mode")

	// runGoCommand is the goRunner used by the build, generate, and dev commands; tests
	// replace it to capture the invoked argument vector without running the real toolchain.
	runGoCommand goRunner = runGo

	// generateModes lists the modes the project generator accepts.
	generateModes = []string{"all", "manifest", "assets", "sql", "schemas"}

	// schemaGenerateModes lists the modes that accept --accept-breaking.
	schemaGenerateModes = []string{"all", "schemas"}

	// requiredProjectDirs are the scaffold entry points a build/generate/dev command needs.
	// Their presence is the signal that the cwd is a Piko project.
	requiredProjectDirs = []string{"cmd/generator", "cmd/main"}
)

// RunGenerateWithIO validates the arguments and runs the project generator.
//
// The default mode is "all". Native generation uses the VCS stamping policy of the
// production server.
//
// Takes arguments ([]string) which may specify a mode and the --accept-breaking flag.
// Takes stdout (io.Writer) which receives generator standard output.
// Takes stderr (io.Writer) which receives generator error output.
//
// Returns int which is the process exit code.
func RunGenerateWithIO(ctx context.Context, arguments []string, stdout, stderr io.Writer) int {
	mode, acceptBreaking, err := parseGenerateArguments(arguments)
	if err != nil {
		fmt.Fprintf(stderr, "piko generate: %v\n", err)
		return 1
	}
	if code := ensurePikoProject(stderr); code != 0 {
		return code
	}
	return runProjectGenerator(ctx, goInvocation{
		stdout:      stdout,
		stderr:      stderr,
		arguments:   []string{goRunSubcommand, "./cmd/generator", mode},
		environment: acceptBreakingEnvironment(acceptBreaking),
	}, false)
}

// parseGenerateArguments reads the generate mode and the --accept-breaking flag.
//
// Takes arguments ([]string) which may list the mode and flag in either order.
//
// Returns mode (string) which is the requested mode or "all" by default.
// Returns acceptBreaking (bool) which is true when --accept-breaking was given.
// Returns err (error) when a mode is unknown, an argument is unexpected, or the flag is
// given for a mode that does not generate schemas.
func parseGenerateArguments(arguments []string) (mode string, acceptBreaking bool, err error) {
	for _, argument := range arguments {
		switch {
		case argument == "--"+acceptBreakingFlag || argument == "-"+acceptBreakingFlag:
			acceptBreaking = true
		case argument == "":
		case mode == "" && !strings.HasPrefix(argument, "-"):
			mode = argument
		default:
			return "", false, fmt.Errorf("%w %q", errUnknownGenerateArgument, argument)
		}
	}
	if mode == "" {
		mode = "all"
	}
	if err := validateGenerateMode(mode, acceptBreaking); err != nil {
		return "", false, err
	}
	return mode, acceptBreaking, nil
}

// RunBuildWithIO runs the project generator and builds the server binary.
//
// The default build runs the all mode and writes a self-contained binary to bin/app. With
// --no-embed, the server reads dist/ and .piko/ from disk. With --native-aot the build
// fails unless the generator, run with --mode all and aotgen.Option(), wrote a fresh
// dist/aot/manifest.json. The --help flag works outside a project and exits successfully.
//
// Takes arguments ([]string) which supply the build flags.
// Takes stdout (io.Writer) which receives build standard output.
// Takes stderr (io.Writer) which receives build error output.
//
// Returns int which is the process exit code.
func RunBuildWithIO(ctx context.Context, arguments []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("piko build", flag.ContinueOnError)
	flags.SetOutput(stderr)
	output := flags.String("output", "bin/app", "path of the binary to produce")
	flags.StringVar(output, "o", "bin/app", "path of the binary to produce (shorthand)")
	mode := flags.String("mode", "all", "generate mode: all, manifest, assets, sql, or schemas")
	noEmbed := flags.Bool("no-embed", false, "build without the embedded runtime payload")
	acceptBreaking := flags.Bool(acceptBreakingFlag, false, "accept a schema change that breaks the compatibility snapshot")
	nativeAOT := flags.Bool("native-aot", false,
		"check that the generator wrote dist/aot/manifest.json for a native build (needs --mode all and aotgen.Option() in the generator)")
	flags.Usage = buildUsage(flags, stdout)

	if err := flags.Parse(arguments); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 1
	}
	if extra := flags.Args(); len(extra) > 0 {
		fmt.Fprintf(stderr, "piko build: unknown argument %q\n", extra[0])
		return 1
	}
	if err := validateGenerateMode(*mode, *acceptBreaking); err != nil {
		fmt.Fprintf(stderr, "piko build: %v\n", err)
		return 1
	}
	if code := ensurePikoProject(stderr); code != 0 {
		return code
	}

	if *nativeAOT && *mode != nativeAOTMode {
		fmt.Fprintf(stderr, "piko build: %v (got %q)\n", errNativeAOTMode, *mode)
		return 1
	}

	generate := goInvocation{
		stdout:      stdout,
		stderr:      stderr,
		arguments:   []string{goRunSubcommand, "./cmd/generator", *mode},
		environment: acceptBreakingEnvironment(*acceptBreaking),
	}
	buildStart := time.Now()
	if code := runProjectGenerator(ctx, generate, *nativeAOT); code != 0 {
		return code
	}
	if *nativeAOT {
		if err := verifyAOTManifest(distDirectory, buildStart); err != nil {
			fmt.Fprintf(stderr, "piko build: --native-aot: %v\n", err)
			return 1
		}
	}

	buildArgs := []string{"build"}
	if !*noEmbed {
		buildArgs = append(buildArgs, "-tags", embedBuildTag)
	}
	buildArgs = append(buildArgs, "-o", *output, "./cmd/main")
	return runGoCommand(ctx, goInvocation{stdout: stdout, stderr: stderr, arguments: buildArgs, environment: nil})
}

// runProjectGenerator runs the project generator.
//
// A native-output generator is built with the same VCS stamping policy as the
// production server: the Go tool omits automatic VCS stamps from go run, which would give
// the manifest a different release in a Git checkout. Other generations use go run.
//
// Takes invocation (goInvocation) which runs ./cmd/generator with go run; its last
// argument is the generate mode.
// Takes native (bool) which requests native output.
//
// Returns int which is the generator's exit code.
func runProjectGenerator(ctx context.Context, invocation goInvocation, native bool) int {
	if !native && os.Getenv(aot.EnvRequest) != "1" {
		return runGoCommand(ctx, invocation)
	}
	dir, err := os.MkdirTemp(os.Getenv("GOTMPDIR"), "piko-generator-*")
	if err != nil {
		fmt.Fprintf(invocation.stderr, "piko: preparing the native generator: %v\n", err)
		return 1
	}
	defer func() { _ = os.RemoveAll(dir) }()

	program := filepath.Join(dir, "generator.exe")
	// The generator runs here even when the server targets a different platform.
	build := goInvocation{
		stdout:      invocation.stdout,
		stderr:      invocation.stderr,
		arguments:   []string{"build", "-o", program, "./cmd/generator"},
		environment: []string{"GOOS=" + runtime.GOOS, "GOARCH=" + runtime.GOARCH},
	}
	if code := runGoCommand(ctx, build); code != 0 {
		return code
	}
	mode := invocation.arguments[len(invocation.arguments)-1]
	environment := append(slices.Clone(invocation.environment), aot.EnvRequest+"=1")
	return runProcess(ctx, invocation.stdout, invocation.stderr, environment, program, mode)
}

// RunDevWithIO generates the project and starts the compiled development server.
//
// Takes arguments ([]string) which must be empty.
// Takes stdout (io.Writer) which receives dev-server standard output.
// Takes stderr (io.Writer) which receives dev-server error output.
//
// Returns int which is the process exit code.
func RunDevWithIO(ctx context.Context, arguments []string, stdout, stderr io.Writer) int {
	return runDevMode(ctx, "dev", arguments, stdout, stderr)
}

// RunDevInterpretedWithIO generates the project and starts the interpreted server.
//
// Takes arguments ([]string) which must be empty.
// Takes stdout (io.Writer) which receives dev-server standard output.
// Takes stderr (io.Writer) which receives dev-server error output.
//
// Returns int which is the process exit code.
func RunDevInterpretedWithIO(ctx context.Context, arguments []string, stdout, stderr io.Writer) int {
	return runDevMode(ctx, "dev-i", arguments, stdout, stderr)
}

// runDevMode runs the generator in all mode and starts the development server.
//
// The generator receives PIKO_SCHEMAS_COMPATIBILITY=warn only if the variable is unset.
//
// Takes mode (string) which is the run mode passed to the project binary.
// Takes arguments ([]string) which must be empty.
// Takes stdout (io.Writer) which receives dev-server standard output.
// Takes stderr (io.Writer) which receives dev-server error output.
//
// Returns int which is the process exit code.
func runDevMode(ctx context.Context, mode string, arguments []string, stdout, stderr io.Writer) int {
	if len(arguments) > 0 {
		fmt.Fprintf(stderr, "piko %s: unknown argument %q\n", mode, arguments[0])
		return 1
	}
	if code := ensurePikoProject(stderr); code != 0 {
		return code
	}
	var environment []string
	if _, set := os.LookupEnv(schemasCompatibilityEnvironment); !set {
		environment = []string{schemasCompatibilityEnvironment + "=" + schemasWarn}
	}
	generate := goInvocation{
		stdout:      stdout,
		stderr:      stderr,
		arguments:   []string{goRunSubcommand, "./cmd/generator", "all"},
		environment: environment,
	}
	if code := runGoCommand(ctx, generate); code != 0 {
		return code
	}
	return runGoCommand(ctx, goInvocation{
		stdout:      stdout,
		stderr:      stderr,
		arguments:   []string{goRunSubcommand, "./cmd/main", mode},
		environment: nil,
	})
}

// ensurePikoProject verifies the cwd looks like a Piko project.
//
// It checks for the scaffold's cmd/generator and cmd/main entry points.
//
// Takes stderr (io.Writer) which receives guidance when the check fails.
//
// Returns int which is 0 when valid, or 1 after printing guidance.
func ensurePikoProject(stderr io.Writer) int {
	for _, directory := range requiredProjectDirs {
		info, err := os.Stat(directory)
		if err != nil || !info.IsDir() {
			fmt.Fprintf(stderr,
				"piko: this does not look like a Piko project (missing %s/). "+
					"Run from the project root, or scaffold one with `piko new`.\n", directory)
			return 1
		}
	}
	return 0
}

// buildUsage returns the usage function for the piko build flag set.
//
// It renders help to stdout, so `piko build --help` prints to standard output and exits
// zero even outside a Piko project, while flag parse errors still go to stderr.
//
// Takes flags (*flag.FlagSet) which supplies the registered flags for the defaults
// listing.
// Takes stdout (io.Writer) which receives the usage text.
//
// Returns func() which prints the usage text when invoked.
func buildUsage(flags *flag.FlagSet, stdout io.Writer) func() {
	return func() {
		_, _ = fmt.Fprint(stdout, `Usage: piko build [flags]

Generate assets then compile a self-contained production binary.

Flags:
`)
		flags.SetOutput(stdout)
		flags.PrintDefaults()
	}
}

// runGo runs the Go toolchain in the current directory, streaming output.
//
// The command inherits the environment plus the invocation's extra variables. Failures
// include the command arguments in the message written to stderr.
//
// Takes invocation (goInvocation) which holds the streams, arguments and environment.
//
// Returns int which is the child exit code, or 1 when no numeric code is available.
func runGo(ctx context.Context, invocation goInvocation) int {
	return runProcess(ctx, invocation.stdout, invocation.stderr, invocation.environment, "go", invocation.arguments...)
}

// runProcess starts the toolchain or the freshly built project generator.
//
// Takes stdout (io.Writer) which receives the process standard output.
// Takes stderr (io.Writer) which receives the process error output.
// Takes env ([]string) which holds extra KEY=value variables added to the inherited
// environment.
// Takes program (string) which is the program to run.
// Takes args (...string) which are its arguments.
//
// Returns int which is the child exit code, or 1 when no numeric code is available.
func runProcess(ctx context.Context, stdout, stderr io.Writer, env []string, program string, args ...string) int {
	cmd := exec.CommandContext(ctx, program, args...) //nolint:gosec // toolchain or locally built generator, no shell
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	cmd.Stdin = os.Stdin
	if len(env) != 0 {
		cmd.Env = append(cmd.Environ(), env...)
	}
	if err := cmd.Run(); err != nil {
		fmt.Fprintf(stderr, "piko: `%s %s` failed: %v\n", program, strings.Join(args, " "), err)
		if exitErr, ok := errors.AsType[*exec.ExitError](err); ok {
			if code := exitErr.ExitCode(); code >= 0 {
				return code
			}
		}
		return 1
	}
	return 0
}

// validateGenerateMode checks a generate mode and the --accept-breaking flag together.
//
// Takes mode (string) which is the generate mode.
// Takes acceptBreaking (bool) which is true when --accept-breaking was given.
//
// Returns error which wraps errUnknownGenerateMode for an unknown mode or
// errAcceptBreakingMode for a flag used with a mode that skips schemas.
func validateGenerateMode(mode string, acceptBreaking bool) error {
	if !slices.Contains(generateModes, mode) {
		return fmt.Errorf("%w %q (want one of %v)", errUnknownGenerateMode, mode, generateModes)
	}
	if acceptBreaking && !slices.Contains(schemaGenerateModes, mode) {
		return fmt.Errorf("%w %q (want one of %v)", errAcceptBreakingMode, mode, schemaGenerateModes)
	}
	return nil
}

// acceptBreakingEnvironment returns the extra variables that make the generator accept
// breaking schema changes.
//
// Takes acceptBreaking (bool) which is true when --accept-breaking was given.
//
// Returns []string which holds the override variable, or nil when the flag is not given.
func acceptBreakingEnvironment(acceptBreaking bool) []string {
	if !acceptBreaking {
		return nil
	}
	return []string{schemasCompatibilityOverrideEnvironment + "=" + schemasAcceptBreaking}
}
