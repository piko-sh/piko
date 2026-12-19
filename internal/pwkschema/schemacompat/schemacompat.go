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
	"path"
	"path/filepath"
	"strings"

	"piko.sh/periwinkle"
	"piko.sh/safedisk"
)

const (
	// exitCompatible reports that the new schema keeps the published contract.
	exitCompatible = 0

	// exitIncompatible reports a breaking change or a schema that fails to vet.
	exitIncompatible = 1

	// exitError reports a check that could not run.
	exitError = 2

	// schemaExtension is the file extension of a Periwinkle schema.
	schemaExtension = ".pwk"

	// sharedPrefix marks a directory of shared schemas.
	sharedPrefix = "_"
)

var (
	// errUsage reports missing or invalid command-line arguments.
	errUsage = errors.New("usage: schemacompat -base <revision> -root <repository> -old <path> -new <path>")

	// errInvalidPath reports a schema path that is not a clean relative .pwk path.
	errInvalidPath = errors.New("schema path must be a clean relative .pwk path")

	// errTooManySharedFiles reports that the base revision exceeds the shared file limit.
	errTooManySharedFiles = errors.New("too many shared schema files at the base revision")
)

// baseSource reads files from the base revision.
type baseSource interface {
	// ReadFile reads one file from the base revision.
	//
	// Takes name (string) which is the slash-separated repository path.
	// Takes maxBytes (int64) which limits the file size in bytes.
	//
	// Returns []byte which holds the file contents.
	// Returns error when the file cannot be read or exceeds maxBytes.
	ReadFile(ctx context.Context, name string, maxBytes int64) ([]byte, error)

	// ListSchemaFiles lists the schemas in the base revision.
	//
	// Returns []string which holds their slash-separated repository paths.
	// Returns error when the listing fails.
	ListSchemaFiles(ctx context.Context) ([]string, error)
}

// options holds the parsed command-line arguments.
type options struct {
	// base is the Git revision that holds the published schema.
	base string

	// root is the absolute repository root that import paths start at.
	root string

	// oldPath is the schema path at the base revision, relative to root.
	oldPath string

	// newPath is the schema path in the working tree, relative to root.
	newPath string
}

// run reports schema compatibility findings and errors to stderr.
//
// Takes arguments ([]string) which are the command-line arguments.
// Takes stderr (io.Writer) which receives findings and errors.
// Takes newSource (func(root, base string) baseSource) which opens the base revision.
//
// Returns int which is exitCompatible, exitIncompatible or exitError.
func run(ctx context.Context, arguments []string, stderr io.Writer, newSource func(root, base string) baseSource) int {
	parsed, err := parseArguments(arguments, stderr)
	if err != nil {
		_, _ = fmt.Fprintln(stderr, "schemacompat:", err)
		return exitError
	}
	findings, err := compare(ctx, parsed, newSource(parsed.root, parsed.base))
	if err != nil {
		_, _ = fmt.Fprintln(stderr, "schemacompat:", err)
		return exitError
	}
	for _, finding := range findings {
		_, _ = fmt.Fprintln(stderr, finding)
	}
	if len(findings) > 0 {
		return exitIncompatible
	}
	return exitCompatible
}

// parseArguments reads and validates the command-line arguments.
//
// Takes arguments ([]string) which are the command-line arguments.
// Takes stderr (io.Writer) which receives flag errors.
//
// Returns options which holds the validated arguments.
// Returns error when an argument is missing or invalid.
func parseArguments(arguments []string, stderr io.Writer) (options, error) {
	flags := flag.NewFlagSet("schemacompat", flag.ContinueOnError)
	flags.SetOutput(stderr)
	var parsed options
	flags.StringVar(&parsed.base, "base", "", "git revision that holds the published schema")
	flags.StringVar(&parsed.root, "root", "", "absolute repository root that import paths start at")
	flags.StringVar(&parsed.oldPath, "old", "", "schema path at the base revision, relative to the root")
	flags.StringVar(&parsed.newPath, "new", "", "schema path in the working tree, relative to the root")
	if err := flags.Parse(arguments); err != nil {
		return options{}, fmt.Errorf("%w: %w", errUsage, err)
	}
	if flags.NArg() != 0 || parsed.base == "" || parsed.root == "" || parsed.oldPath == "" || parsed.newPath == "" {
		return options{}, errUsage
	}
	if strings.HasPrefix(parsed.base, "-") {
		return options{}, fmt.Errorf("%w: invalid revision %q", errUsage, parsed.base)
	}
	if !filepath.IsAbs(parsed.root) {
		return options{}, fmt.Errorf("%w: -root must be absolute", errUsage)
	}
	for _, schemaPath := range []string{parsed.oldPath, parsed.newPath} {
		if !validSchemaPath(schemaPath) {
			return options{}, fmt.Errorf("%w: %w: %q", errUsage, errInvalidPath, schemaPath)
		}
	}
	return parsed, nil
}

// compare checks whether the working schema is compatible with the base schema.
//
// Vet errors from either schema prevent the compatibility check.
//
// Takes parsed (options) which names the schemas.
// Takes source (baseSource) which reads the base revision.
//
// Returns []string which lists vet errors or breaking changes in reporting order.
// Returns error when a schema cannot be read or parsed, or a check fails to run.
func compare(ctx context.Context, parsed options, source baseSource) ([]string, error) {
	oldSchema, err := parseBaseSchema(ctx, parsed.oldPath, source)
	if err != nil {
		return nil, err
	}
	newSchema, err := parseWorkingSchema(ctx, parsed.root, parsed.newPath)
	if err != nil {
		return nil, err
	}
	var findings []string
	for _, side := range []struct {
		schema *periwinkle.Schema
		label  string
	}{{schema: oldSchema, label: "base"}, {schema: newSchema, label: "working tree"}} {
		diagnostics, err := periwinkle.VetContext(ctx, side.schema)
		if err != nil {
			return nil, fmt.Errorf("vetting the %s schema: %w", side.label, err)
		}
		for _, diagnostic := range diagnostics {
			if diagnostic.Severity == periwinkle.SeverityError {
				findings = append(findings, fmt.Sprintf("%s: %s", side.label, diagnostic.String()))
			}
		}
	}
	if len(findings) > 0 {
		return findings, nil
	}
	issues, err := periwinkle.CheckCompatibilityContext(ctx, oldSchema, newSchema)
	if err != nil {
		return nil, fmt.Errorf("checking compatibility: %w", err)
	}
	for _, issue := range issues {
		findings = append(findings, issue.String())
	}
	return findings, nil
}

// parseBaseSchema resolves a schema and its shared imports at the base revision.
//
// Every shared schema at that revision counts towards the import limit, even if the
// schema being checked does not import it.
//
// Takes schemaPath (string) which is the schema path relative to the repository root.
// Takes source (baseSource) which reads the base revision.
//
// Returns *periwinkle.Schema which is the parsed schema.
// Returns error when reading, loading imports or parsing the schema fails.
func parseBaseSchema(ctx context.Context, schemaPath string, source baseSource) (*periwinkle.Schema, error) {
	content, err := source.ReadFile(ctx, schemaPath, periwinkle.DefaultMaxSchemaBytes)
	if err != nil {
		return nil, fmt.Errorf("reading %s at the base revision: %w", schemaPath, err)
	}
	names, err := source.ListSchemaFiles(ctx)
	if err != nil {
		return nil, fmt.Errorf("listing schema files at the base revision: %w", err)
	}
	files := make(map[string][]byte)
	for _, name := range names {
		if !isSharedSchemaFile(name) {
			continue
		}
		if len(files) == periwinkle.DefaultMaxImportedFiles {
			return nil, fmt.Errorf("%w: more than %d", errTooManySharedFiles, periwinkle.DefaultMaxImportedFiles)
		}
		shared, err := source.ReadFile(ctx, name, periwinkle.DefaultMaxSchemaBytes)
		if err != nil {
			return nil, fmt.Errorf("reading %s at the base revision: %w", name, err)
		}
		files[name] = shared
	}
	loader, err := periwinkle.NewMapLoader(files)
	if err != nil {
		return nil, fmt.Errorf("loading the base shared schema files: %w", err)
	}
	parsed, err := periwinkle.ParseNamedContext(ctx, schemaPath, content, periwinkle.WithImportLoader(loader))
	if err != nil {
		return nil, fmt.Errorf("parsing %s at the base revision: %w", schemaPath, err)
	}
	return parsed, nil
}

// parseWorkingSchema parses a working tree schema with imports rooted at the repository.
//
// Takes root (string) which is the absolute repository root.
// Takes schemaPath (string) which is the schema path relative to root.
//
// Returns *periwinkle.Schema which is the parsed schema.
// Returns error when opening, reading or closing files fails or the schema is invalid.
func parseWorkingSchema(ctx context.Context, root, schemaPath string) (schema *periwinkle.Schema, err error) {
	sandbox, err := safedisk.NewSandbox(root, safedisk.ModeReadOnly)
	if err != nil {
		return nil, fmt.Errorf("opening %s: %w", root, err)
	}
	defer func() { err = errors.Join(err, sandbox.Close()) }()
	content, _, err := sandbox.ReadFileLimit(filepath.FromSlash(schemaPath), periwinkle.DefaultMaxSchemaBytes)
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", schemaPath, err)
	}
	importRoot, err := os.OpenRoot(root)
	if err != nil {
		return nil, fmt.Errorf("opening %s: %w", root, err)
	}
	defer func() { err = errors.Join(err, importRoot.Close()) }()
	parsed, err := periwinkle.ParseNamedContext(ctx, schemaPath, content,
		periwinkle.WithImportLoader(periwinkle.NewRootLoader(importRoot)))
	if err != nil {
		return nil, fmt.Errorf("parsing %s: %w", schemaPath, err)
	}
	return parsed, nil
}

// validSchemaPath reports whether a path is a clean, relative, slash-separated .pwk path
// that stays inside the repository.
//
// Takes schemaPath (string) which is the path to check.
//
// Returns bool which is true for a valid path.
func validSchemaPath(schemaPath string) bool {
	return strings.HasSuffix(schemaPath, schemaExtension) &&
		path.Clean(schemaPath) == schemaPath &&
		filepath.IsLocal(schemaPath) &&
		!strings.Contains(schemaPath, "\\")
}

// isSharedSchemaFile reports whether a repository path is a schema file inside a
// directory whose name starts with an underscore.
//
// Takes name (string) which is the slash-separated repository path.
//
// Returns bool which is true for a shared schema file.
func isSharedSchemaFile(name string) bool {
	if !validSchemaPath(name) {
		return false
	}
	for directory := range strings.SplitSeq(path.Dir(name), "/") {
		if strings.HasPrefix(directory, sharedPrefix) {
			return true
		}
	}
	return false
}
