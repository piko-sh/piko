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
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"piko.sh/periwinkle"
	"piko.sh/periwinkle/wire"
	"piko.sh/piko/internal/schemagen/schemagen_domain"
	"piko.sh/piko/internal/schemagen/schemagen_dto"
	"piko.sh/safeconv"
	"piko.sh/safedisk"
)

const (
	// schemaInspectDefaultTimeout limits reading, parsing and inspecting when --timeout is
	// omitted.
	schemaInspectDefaultTimeout = 2 * time.Minute

	// schemaInspectMaxTimeout is the longest --timeout accepted.
	schemaInspectMaxTimeout = time.Hour

	// schemaInspectMaxFrameBytes sets the default frame limit to 256 MiB.
	schemaInspectMaxFrameBytes uint64 = 256 << 20

	// schemaInspectMaxJSONBytes sets the default JSON limit before indentation to 256 MiB.
	schemaInspectMaxJSONBytes uint64 = 256 << 20

	// openingFormat wraps an error from opening a directory.
	openingFormat = "opening %s: %w"

	// goModFileName is the name of the Go module file that marks the project root.
	goModFileName = "go.mod"

	// schemaInspectMaxParentDirectories limits the search for the project root.
	schemaInspectMaxParentDirectories = 64

	// schemasSourceDirectoryEnvironment names the variable that moves the project's schemas
	// directory, as in the project configuration.
	schemasSourceDirectoryEnvironment = "PIKO_SCHEMAS_SOURCE_DIR"
)

var (
	// errSchemaInspectPath reports a --schema path that is neither a schema file nor a
	// directory.
	errSchemaInspectPath = errors.New("the schema path must be a .pwk file, a lineage directory or a generated package directory")

	// errSchemaInspectNoSchema reports a directory with no schema for it.
	errSchemaInspectNoSchema = errors.New("no schema found for the directory")

	// errSchemaInspectAmbiguousDirectory reports a directory whose schema files do not form
	// a lineage.
	errSchemaInspectAmbiguousDirectory = errors.New("the directory holds several schema files that do not form a lineage; pass one .pwk file")

	// errSchemaInspectTooManyRevisions reports a lineage with more revisions than allowed.
	errSchemaInspectTooManyRevisions = errors.New("too many schema files in the directory")

	// errSchemaInspectInvalidSchema reports a schema that does not parse.
	errSchemaInspectInvalidSchema = errors.New("the schema has errors")

	// errSchemaInspectTimeout is the cause given when inspection runs too long.
	errSchemaInspectTimeout = errors.New("schema inspection timed out")
)

// schemaInspectRequest stores the inputs to piko inspect --schema.
type schemaInspectRequest struct {
	// limits bounds the frame, the JSON output and the frame's verification.
	limits schemaLimits

	// schemaPath is the schema file, lineage directory or generated package directory.
	schemaPath string

	// framePath is the frame to inspect.
	framePath string

	// root is the root record named with --root, or empty to take it from the frame.
	root string

	// importRoot is the directory imports resolve against, or empty to find the project's
	// schemas directory.
	importRoot string

	// salt is the fingerprint salt, or empty for none.
	salt []byte

	// timeout sets the inspection deadline, or is zero for the default.
	timeout time.Duration
}

// schemaRevision is one parsed schema file.
type schemaRevision struct {
	// schema is the parsed schema.
	schema *periwinkle.Schema

	// file is the schema path shown in messages.
	file string

	// version is the lineage revision number, or zero for a single schema.
	version uint32
}

// schemaFile names one schema file to parse.
type schemaFile struct {
	// absolute is the absolute path of the file.
	absolute string

	// display is the path shown in messages.
	display string

	// version is the lineage revision number, or zero for a single schema.
	version uint32
}

// schemaInspector decodes project frames with Periwinkle's runtime inspection.
type schemaInspector struct {
	// newSandbox opens sandboxed views of the file system.
	newSandbox sandboxOpener

	// schemasDirectory is the project's schemas directory, relative to the project root
	// unless absolute.
	schemasDirectory string
}

// inspect decodes a project frame as JSON.
//
// Inspection selects a compatible revision at run time without a generated package.
//
// Takes request (schemaInspectRequest) which names the schema, frame and root.
//
// Returns []byte which is the JSON inspection envelope.
// Returns error when reading, parsing, matching or verification fails, the JSON
// exceeds its limit, inspection panics or the context ends.
func (s *schemaInspector) inspect(ctx context.Context, request schemaInspectRequest) ([]byte, error) {
	ctx, cancel := context.WithTimeoutCause(ctx, cmp.Or(request.timeout, schemaInspectDefaultTimeout), errSchemaInspectTimeout)
	defer cancel()

	revisions, err := s.loadRevisions(ctx, request.schemaPath, request.importRoot)
	if err != nil {
		return nil, err
	}
	frame, err := s.readFrame(request.framePath, request.limits.frameLimit())
	if err != nil {
		return nil, err
	}
	header, err := wire.ParseHeader(frame)
	if err != nil {
		return nil, fmt.Errorf("reading the frame header: %w", err)
	}
	revision, err := selectRevision(revisions, &header, request.salt)
	if err != nil {
		return nil, err
	}
	if err := checkFrameRoot(revision.schema, &header, request.root); err != nil {
		return nil, fmt.Errorf("%s: %w", revision.file, err)
	}
	return inspectFrameJSON(ctx, revision.schema, frame, request.limits.verifyLimits(), request.limits.jsonLimit(),
		periwinkle.WithInspectSalt(request.salt))
}

// loadRevisions parses the schema files named by a --schema path.
//
// Takes schemaPath (string) which is a .pwk file, a lineage directory or a generated
// package directory.
// Takes importRoot (string) which overrides the default import directory when set.
//
// Returns []schemaRevision which holds the parsed schemas in ascending revision order.
// Returns error when the path names no schema, file access fails, a schema cannot
// be parsed or parsing is cancelled.
func (s *schemaInspector) loadRevisions(ctx context.Context, schemaPath, importRoot string) ([]schemaRevision, error) {
	absolute, err := filepath.Abs(schemaPath)
	if err != nil {
		return nil, fmt.Errorf("resolving %s: %w", schemaPath, err)
	}
	info, err := s.stat(absolute)
	if err != nil {
		return nil, err
	}
	var files []schemaFile
	switch {
	case info.IsDir():
		files, err = s.directorySchemas(absolute, filepath.Clean(schemaPath))
		if err != nil {
			return nil, err
		}
	case info.Mode().IsRegular() && schemagen_dto.IsSchemaFile(absolute):
		files = []schemaFile{{absolute: absolute, display: schemaPath, version: 0}}
	default:
		return nil, fmt.Errorf("%w: %s", errSchemaInspectPath, schemaPath)
	}
	loader, closeLoader, err := s.importLoader(filepath.Dir(files[0].absolute), importRoot)
	if err != nil {
		return nil, err
	}
	defer closeLoader()
	revisions := make([]schemaRevision, 0, len(files))
	for _, file := range files {
		parsed, err := s.parseSchema(ctx, file, loader)
		if err != nil {
			return nil, err
		}
		revisions = append(revisions, schemaRevision{schema: parsed, file: file.display, version: file.version})
	}
	return revisions, nil
}

// directorySchemas finds the schema files for a directory.
//
// A directory can contain one schema or a lineage of v<N>[_<label>].pwk files.
// A directory without schemas uses the .pwk file of the same name beside it.
//
// Takes absolute (string) which is the absolute directory.
// Takes display (string) which is the directory as given.
//
// Returns []schemaFile which lists the schema files in ascending revision order.
// Returns error when the directory cannot be read, names no schema, contains unrelated
// schemas or exceeds the revision limit.
func (s *schemaInspector) directorySchemas(absolute, display string) ([]schemaFile, error) {
	names, err := s.listSchemaFiles(absolute)
	if err != nil {
		return nil, err
	}
	if len(names) == 0 {
		return s.siblingSchema(absolute, display)
	}
	files := make([]schemaFile, 0, len(names))
	for _, name := range names {
		version, isRevision := parseRevisionFilename(name)
		if !isRevision && len(names) > 1 {
			return nil, fmt.Errorf("%w (%s)", errSchemaInspectAmbiguousDirectory, display)
		}
		files = append(files, schemaFile{
			absolute: filepath.Join(absolute, name),
			display:  filepath.Join(display, name),
			version:  version,
		})
	}
	sortSchemaFiles(files)
	return files, nil
}

// listSchemaFiles lists the regular schema files of a directory.
//
// Takes absolute (string) which is the absolute directory.
//
// Returns []string which holds the base names.
// Returns error when the directory cannot be read or holds too many schema files.
func (s *schemaInspector) listSchemaFiles(absolute string) ([]string, error) {
	sandbox, err := s.newSandbox(absolute, safedisk.ModeReadOnly)
	if err != nil {
		return nil, fmt.Errorf(openingFormat, absolute, err)
	}
	defer func() { _ = sandbox.Close() }()
	entries, err := sandbox.ReadDir(".")
	if err != nil {
		return nil, fmt.Errorf("listing %s: %w", absolute, err)
	}
	var names []string
	for _, entry := range entries {
		if !entry.Type().IsRegular() || !schemagen_dto.IsSchemaFile(entry.Name()) {
			continue
		}
		if len(names) == schemagen_dto.DefaultMaxRevisions {
			return nil, fmt.Errorf("%w: %s holds more than %d", errSchemaInspectTooManyRevisions, absolute, schemagen_dto.DefaultMaxRevisions)
		}
		names = append(names, entry.Name())
	}
	return names, nil
}

// siblingSchema finds the schema file a generated package directory was made from.
//
// Takes absolute (string) which is the absolute package directory.
// Takes display (string) which is the directory as given.
//
// Returns []schemaFile which holds the schema file named after the directory.
// Returns error when there is no such schema file.
func (s *schemaInspector) siblingSchema(absolute, display string) ([]schemaFile, error) {
	sibling := absolute + schemagen_dto.SchemaFileExtension
	info, err := s.stat(sibling)
	if err != nil || !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%w (%s has no .pwk file and there is no %s)", errSchemaInspectNoSchema,
			display, display+schemagen_dto.SchemaFileExtension)
	}
	return []schemaFile{{absolute: sibling, display: display + schemagen_dto.SchemaFileExtension, version: 0}}, nil
}

// importLoader opens the loader that resolves a schema's imports.
//
// If the default directory cannot be opened, schemas without imports can still load.
//
// Takes schemaDirectory (string) which is the absolute directory of the schema.
// Takes importRoot (string) which is the --import-root value, or empty.
//
// Returns *schemagen_domain.ImportLoader which reads imports below the import root.
// Returns func() which the caller must run after loading to close any open sandbox.
// Returns error when the root cannot be resolved or an explicit root cannot be opened.
func (s *schemaInspector) importLoader(schemaDirectory, importRoot string) (*schemagen_domain.ImportLoader, func(), error) {
	root := importRoot
	if root == "" {
		root = s.defaultImportRoot(schemaDirectory)
	}
	absolute, err := filepath.Abs(root)
	if err != nil {
		return nil, nil, fmt.Errorf("resolving %s: %w", root, err)
	}
	sandbox, err := s.newSandbox(absolute, safedisk.ModeReadOnly)
	if err != nil {
		if importRoot != "" {
			return nil, nil, fmt.Errorf(openingFormat, importRoot, err)
		}
		return schemagen_domain.NewImportLoader(nil), func() {}, nil
	}
	return schemagen_domain.NewImportLoader(sandbox), func() { _ = sandbox.Close() }, nil
}

// defaultImportRoot finds the base directory for imports without --import-root.
//
// The nearest go.mod identifies the project's schemas directory. Schemas outside that
// directory or without a module use their own directory.
//
// Takes schemaDirectory (string) which is the absolute directory of the schema.
//
// Returns string which is the absolute import root.
func (s *schemaInspector) defaultImportRoot(schemaDirectory string) string {
	current := schemaDirectory
	for range schemaInspectMaxParentDirectories {
		if info, err := s.stat(filepath.Join(current, goModFileName)); err == nil && info.Mode().IsRegular() {
			schemasRoot := s.schemasDirectory
			if !filepath.IsAbs(schemasRoot) {
				schemasRoot = filepath.Join(current, schemasRoot)
			}
			if relative, err := filepath.Rel(schemasRoot, schemaDirectory); err == nil && filepath.IsLocal(relative) {
				return schemasRoot
			}
			return schemaDirectory
		}
		parent := filepath.Dir(current)
		if parent == current {
			break
		}
		current = parent
	}
	return schemaDirectory
}

// parseSchema reads and parses one schema file within the schema size limit.
//
// Takes file (schemaFile) which names the file.
// Takes loader (periwinkle.SchemaLoader) which resolves imports.
//
// Returns *periwinkle.Schema which is the parsed schema.
// Returns error when the file cannot be read, parsing fails or the context ends.
func (s *schemaInspector) parseSchema(ctx context.Context, file schemaFile, loader periwinkle.SchemaLoader) (*periwinkle.Schema, error) {
	directory := filepath.Dir(file.absolute)
	sandbox, err := s.newSandbox(directory, safedisk.ModeReadOnly)
	if err != nil {
		return nil, fmt.Errorf(openingFormat, directory, err)
	}
	defer func() { _ = sandbox.Close() }()
	content, _, err := sandbox.ReadFileLimit(filepath.Base(file.absolute), int64(schemagen_dto.DefaultMaxSchemaBytes))
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", file.display, err)
	}
	parsed, err := periwinkle.ParseNamedContext(ctx, file.display, content,
		schemagen_domain.ParseOptions(schemagen_dto.Limits{}, loader)...)
	if err != nil {
		if cause := context.Cause(ctx); cause != nil {
			return nil, cause
		}
		return nil, fmt.Errorf("%w: %w", errSchemaInspectInvalidSchema, err)
	}
	return parsed, nil
}

// stat reads the file information of an absolute path through a sandbox of its parent.
//
// Takes absolute (string) which is the path.
//
// Returns fs.FileInfo which describes the path.
// Returns error when the path cannot be read.
func (s *schemaInspector) stat(absolute string) (fs.FileInfo, error) {
	sandbox, err := s.newSandbox(filepath.Dir(absolute), safedisk.ModeReadOnly)
	if err != nil {
		return nil, fmt.Errorf(openingFormat, filepath.Dir(absolute), err)
	}
	defer func() { _ = sandbox.Close() }()
	info, err := sandbox.Stat(filepath.Base(absolute))
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", absolute, err)
	}
	return info, nil
}

// readFrame reads the frame to inspect, refusing files over the frame limit.
//
// Takes framePath (string) which is the frame file.
// Takes maxBytes (uint64) which is the frame limit.
//
// Returns []byte which is the frame.
// Returns error when the file cannot be read or is too large.
func (s *schemaInspector) readFrame(framePath string, maxBytes uint64) ([]byte, error) {
	absolute, err := filepath.Abs(framePath)
	if err != nil {
		return nil, fmt.Errorf("resolving %s: %w", framePath, err)
	}
	sandbox, err := s.newSandbox(filepath.Dir(absolute), safedisk.ModeReadOnly)
	if err != nil {
		return nil, fmt.Errorf(openingFormat, filepath.Dir(absolute), err)
	}
	defer func() { _ = sandbox.Close() }()
	frame, _, err := sandbox.ReadFileLimit(filepath.Base(absolute), safeconv.Uint64ToInt64(maxBytes))
	if err != nil {
		return nil, fmt.Errorf("reading frame %s: %w", framePath, err)
	}
	return frame, nil
}

// runSchemaInspect validates --schema arguments and prints the decoded frame as JSON.
//
// Takes inspector (*schemaInspector) which decodes the frame.
// Takes flags (inspectFlags) which holds the parsed flags.
// Takes positional ([]string) which must hold only the frame path.
// Takes stdout (io.Writer) which receives the JSON.
// Takes stderr (io.Writer) which receives errors and usage.
//
// Returns int which is the exit code, zero on success.
func runSchemaInspect(
	ctx context.Context,
	inspector *schemaInspector,
	flags inspectFlags,
	positional []string,
	stdout, stderr io.Writer,
) int {
	switch {
	case flags.schemaPath == "":
		_, _ = fmt.Fprint(stderr, "--root, --salt, --limit, --import-root and --timeout are only valid with --schema\n\n")
		inspectUsage(stderr)
		return 1
	case flags.effective || flags.parseValues:
		_, _ = fmt.Fprint(stderr, "--effective and --parse-values are not valid with --schema\n\n")
		inspectUsage(stderr)
		return 1
	case len(positional) != 1:
		_, _ = fmt.Fprint(stderr, "--schema needs exactly one frame file\n\n")
		inspectUsage(stderr)
		return 1
	}
	output, err := inspector.inspect(ctx, schemaInspectRequest{
		schemaPath: flags.schemaPath,
		framePath:  positional[0],
		root:       flags.root,
		timeout:    flags.timeout,
		salt:       flags.salt,
		limits:     flags.limits,
		importRoot: flags.importRoot,
	})
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "Error inspecting %s: %v\n", positional[0], err)
		return 1
	}
	return marshalAndPrint(rawJSON(output), flags, stdout, stderr)
}

// newSchemaInspector creates a schemaInspector that uses the real file system.
//
// Returns *schemaInspector which is ready to inspect frames.
func newSchemaInspector() *schemaInspector {
	return &schemaInspector{
		newSandbox:       safedisk.NewSandbox,
		schemasDirectory: cmp.Or(os.Getenv(schemasSourceDirectoryEnvironment), schemagen_dto.DefaultSchemasDirectory),
	}
}
