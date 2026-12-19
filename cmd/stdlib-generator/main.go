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
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"piko.sh/piko/internal/inspector/inspector_adapters"
	"piko.sh/piko/internal/inspector/inspector_domain"
	"piko.sh/piko/internal/inspector/inspector_dto"
	"piko.sh/safedisk"
)

const (
	// filePermissions defines the permissions for the output file.
	filePermissions = 0o640

	// generationTimeout bounds the whole stdlib generation run.
	generationTimeout = 5 * time.Minute

	// bytesPerKilobyte converts a byte count to kilobytes for display.
	bytesPerKilobyte = 1024

	// defaultOutputPath is where the bundle is written when -output is not given.
	defaultOutputPath = "internal/wasm/wasm_data/stdlib.bin"
)

var (
	// errGenerationTimeout is the cause given when the run exceeds generationTimeout.
	errGenerationTimeout = errors.New("stdlib generation exceeded its time limit")

	// errUnexpectedArguments reports positional arguments, which the command does not take.
	errUnexpectedArguments = errors.New("unexpected arguments")

	// errEmptyOutputPath reports an empty -output flag.
	errEmptyOutputPath = errors.New("the output path must not be empty")

	// errNoTypeData reports a generator that returned no type data and no error.
	errNoTypeData = errors.New("the generator returned no type data")
)

// generatorOptions holds the parsed command-line options.
type generatorOptions struct {
	// outputPath is where the bundle is written.
	outputPath string

	// extraPackages lists packages to include on top of the default standard library set.
	extraPackages []string
}

// generatorDependencies supplies progress reporting, file access and type generation.
type generatorDependencies struct {
	// stdout receives progress messages.
	stdout io.Writer

	// sandboxFactory creates the sandbox the bundle is written through.
	sandboxFactory safedisk.Factory

	// generate builds the type data for a list of standard library packages.
	generate func(ctx context.Context, packages []string) (*inspector_dto.TypeData, error)
}

// main generates standard library type data and writes it to a Periwinkle bundle file.
func main() {
	if err := runMain(os.Args[1:]); err != nil {
		_, _ = fmt.Fprintf(os.Stderr, "%v\n", err)
		os.Exit(1)
	}
}

// runMain generates the bundle using the command-line options.
//
// Takes arguments ([]string) which are the command-line arguments after the program name.
//
// Returns error when the options are invalid or the generation fails.
func runMain(arguments []string) error {
	options, err := parseOptions(arguments, os.Stderr)
	if err != nil {
		return err
	}
	factory, err := safedisk.NewCLIFactory("")
	if err != nil {
		return fmt.Errorf("error creating sandbox factory: %w", err)
	}
	ctx, cancel := context.WithTimeoutCause(context.Background(), generationTimeout, errGenerationTimeout)
	defer cancel()
	return run(ctx, options, generatorDependencies{
		stdout:         os.Stdout,
		sandboxFactory: factory,
		generate: func(ctx context.Context, packages []string) (*inspector_dto.TypeData, error) {
			return inspector_domain.GenerateStdlibTypeDataWithPackages(ctx, packages, nil)
		},
	})
}

// parseOptions reads the command-line flags.
//
// Takes arguments ([]string) which are the command-line arguments after the program name.
// Takes stderr (io.Writer) which receives flag errors and usage text.
//
// Returns generatorOptions which holds the parsed options.
// Returns error when a flag is invalid, the output path is blank or positional arguments
// are present.
func parseOptions(arguments []string, stderr io.Writer) (generatorOptions, error) {
	flags := flag.NewFlagSet("stdlib-generator", flag.ContinueOnError)
	flags.SetOutput(stderr)
	outputPath := flags.String("output", defaultOutputPath, "Output path for the stdlib type data bundle")
	customPackages := flags.String("packages", "", "Comma-separated list of additional packages to include")
	if err := flags.Parse(arguments); err != nil {
		return generatorOptions{}, fmt.Errorf("parsing flags: %w", err)
	}
	if flags.NArg() > 0 {
		return generatorOptions{}, fmt.Errorf("%w: %s", errUnexpectedArguments, strings.Join(flags.Args(), " "))
	}
	if strings.TrimSpace(*outputPath) == "" {
		return generatorOptions{}, errEmptyOutputPath
	}
	return generatorOptions{outputPath: *outputPath, extraPackages: splitPackageList(*customPackages)}, nil
}

// splitPackageList splits a comma-separated package list, dropping empty entries.
//
// Takes list (string) which is the comma-separated list.
//
// Returns []string which holds the trimmed package paths, or nil when there are none.
func splitPackageList(list string) []string {
	var packages []string
	for entry := range strings.SplitSeq(list, ",") {
		if trimmed := strings.TrimSpace(entry); trimmed != "" {
			packages = append(packages, trimmed)
		}
	}
	return packages
}

// run generates the standard library type data and writes it as a bundle.
//
// Takes options (generatorOptions) which holds the output path and extra packages.
// Takes dependencies (generatorDependencies) which provides output, file access and type
// generation.
//
// Returns error when generation fails or yields no data, or when encoding, verifying
// or writing the bundle fails.
func run(ctx context.Context, options generatorOptions, dependencies generatorDependencies) error {
	stdout := dependencies.stdout
	_, _ = fmt.Fprintln(stdout, "Generating stdlib type data...")
	_, _ = fmt.Fprintf(stdout, "Output: %s\n", options.outputPath)

	packages := slices.Concat(inspector_domain.StdlibPackages, options.extraPackages)
	if len(options.extraPackages) > 0 {
		_, _ = fmt.Fprintf(stdout, "Custom packages: %s\n", strings.Join(options.extraPackages, ","))
	}
	_, _ = fmt.Fprintf(stdout, "Packages to process: %d\n", len(packages))

	typeData, err := dependencies.generate(ctx, packages)
	if err != nil {
		return fmt.Errorf("error generating stdlib data: %w", err)
	}
	if typeData == nil {
		return errNoTypeData
	}

	totalTypes := 0
	for _, pkg := range typeData.Packages {
		totalTypes += len(pkg.NamedTypes)
	}
	_, _ = fmt.Fprintf(stdout, "Generated type data for %d packages\n", len(typeData.Packages))
	_, _ = fmt.Fprintf(stdout, "Total named types: %d\n", totalTypes)

	bundle, err := encodeBundle(typeData, stdout)
	if err != nil {
		return err
	}
	if err := writeBundle(dependencies.sandboxFactory, options.outputPath, bundle); err != nil {
		return err
	}

	_, _ = fmt.Fprintln(stdout, "Done!")
	return nil
}

// writeBundle writes the bundle through a sandbox rooted at the output directory.
//
// Takes factory (safedisk.Factory) which creates the sandbox.
// Takes outputPath (string) which is where the bundle is written.
// Takes bundle ([]byte) which is the encoded bundle.
//
// Returns error when sandbox creation or writing fails, joined with any close error.
func writeBundle(factory safedisk.Factory, outputPath string, bundle []byte) (err error) {
	sandbox, err := factory.Create("stdlib-output", filepath.Dir(outputPath), safedisk.ModeReadWrite)
	if err != nil {
		return fmt.Errorf("error creating sandbox: %w", err)
	}
	defer func() {
		if closeErr := sandbox.Close(); closeErr != nil {
			err = errors.Join(err, fmt.Errorf("error closing sandbox: %w", closeErr))
		}
	}()

	if err := sandbox.WriteFileAtomic(filepath.Base(outputPath), bundle, filePermissions); err != nil {
		return fmt.Errorf("error writing output file: %w", err)
	}
	return nil
}

// encodeBundle compresses and verifies the standard library type data.
//
// Full verification lets the WASM binary use lighter checks when opening the bundle.
//
// Takes typeData (*inspector_dto.TypeData) which is the generated type data.
// Takes stdout (io.Writer) which receives the size report.
//
// Returns []byte which is the encoded bundle.
// Returns error when the type data cannot be encoded, compressed or verified.
func encodeBundle(typeData *inspector_dto.TypeData, stdout io.Writer) ([]byte, error) {
	frame, err := inspector_adapters.EncodeTypeData(typeData)
	if err != nil {
		return nil, fmt.Errorf("error encoding stdlib type data: %w", err)
	}
	bundle, err := inspector_adapters.CompressEmbeddedTypeData(frame)
	if err != nil {
		return nil, fmt.Errorf("error compressing stdlib type data: %w", err)
	}
	if err := inspector_adapters.VerifyEmbeddedTypeData(bundle); err != nil {
		return nil, fmt.Errorf("error verifying stdlib bundle: %w", err)
	}
	_, _ = fmt.Fprintf(stdout, "Bundle size: %d bytes (%.2f KB), frame %d bytes\n", len(bundle), float64(len(bundle))/bytesPerKilobyte, len(frame))
	return bundle, nil
}
