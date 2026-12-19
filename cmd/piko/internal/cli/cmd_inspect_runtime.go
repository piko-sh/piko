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
	"sync"

	"piko.sh/periwinkle"
	"piko.sh/periwinkle/wire"
)

var (
	// errInspectPanicked reports a panic while inspecting a frame.
	errInspectPanicked = errors.New("inspection panicked")

	// errInspectNoEmbeddedSchema reports an embedded schema with no revisions.
	errInspectNoEmbeddedSchema = errors.New("the embedded schema has no revisions")

	// errInspectNoRootLimits reports a frame root with no registered reader limits.
	errInspectNoRootLimits = errors.New("no reader limits are registered for the frame root")
)

// anyRoot is the rootLimits key whose limits apply to every root without its own entry.
const anyRoot = ""

// rootLimits maps each root record name of a built-in schema to the function that returns
// the runtime reader's registered limits for that root.
type rootLimits map[string]func(...wire.VerifyOption) *wire.VerifyLimits

// builtinSchema is a Piko schema embedded in the binary for run-time inspection.
type builtinSchema struct {
	// parse parses the embedded schema revisions once.
	parse func() ([]schemaRevision, error)

	// limits holds the verification limits of the runtime reader for each root.
	limits rootLimits
}

// matches reports whether a frame header belongs to the schema.
//
// The compatibility ID of a revision must match and the root section must be a root
// record of that revision.
//
// Takes header (*wire.Header) which is the frame header.
//
// Returns bool which is true when the frame belongs to the schema.
// Returns error when the embedded schema does not parse.
func (b *builtinSchema) matches(header *wire.Header) (bool, error) {
	revisions, err := b.parse()
	if err != nil {
		return false, err
	}
	for index := range revisions {
		parsed := revisions[index].schema
		if parsed.CompatibilityID() != header.SchemaCompatibilityID {
			continue
		}
		for _, sectionID := range rootSectionsOf(parsed) {
			if sectionID == header.RootSectionID {
				return true, nil
			}
		}
	}
	return false, nil
}

// inspect verifies a frame against the schema and returns its JSON inspection.
//
// Takes data ([]byte) which is the frame.
//
// Returns any which is a rawJSON holding the inspection envelope.
// Returns error when the schema or header is invalid, no revision or root limits
// match, verification fails, the JSON exceeds its limit, inspection panics or the
// context ends.
func (b *builtinSchema) inspect(ctx context.Context, data []byte) (any, error) {
	revisions, err := b.parse()
	if err != nil {
		return nil, err
	}
	header, err := wire.ParseHeader(data)
	if err != nil {
		return nil, fmt.Errorf("reading the frame header: %w", err)
	}
	revision, err := selectRevision(revisions, &header, nil)
	if err != nil {
		return nil, err
	}
	limits := b.limits.forRoot(rootNameOf(revision.schema, header.RootSectionID))
	if limits == nil {
		return nil, fmt.Errorf("%w (root section %d)", errInspectNoRootLimits, header.RootSectionID)
	}
	output, err := inspectFrameJSON(ctx, revision.schema, data, inspectionLimits(limits), inspectMaxJSONBytes)
	if err != nil {
		return nil, err
	}
	return rawJSON(output), nil
}

// newBuiltinSchema creates a builtinSchema for one embedded schema text.
//
// Takes name (string) which is the schema file name shown in parse errors.
// Takes source (string) which is the schema text.
// Takes limits (rootLimits) which returns the reader's limits for each root.
//
// Returns *builtinSchema which parses the text on first use.
func newBuiltinSchema(name, source string, limits rootLimits) *builtinSchema {
	return newBuiltinSchemaWithImports(name, source, nil, limits)
}

// newBuiltinSchemaWithImports creates a builtinSchema for one embedded schema text that
// imports other embedded schema files.
//
// Takes name (string) which is the schema file name shown in parse errors.
// Takes source (string) which is the schema text.
// Takes imports (func() (map[string]string, error)) which returns the imported texts
// keyed by import path, or is nil when the schema imports nothing.
// Takes limits (rootLimits) which returns the reader's limits for each root.
//
// Returns *builtinSchema which parses the text on first use.
func newBuiltinSchemaWithImports(
	name, source string,
	imports func() (map[string]string, error),
	limits rootLimits,
) *builtinSchema {
	revisions := func() (map[string]string, error) {
		return map[string]string{name: source}, nil
	}
	return &builtinSchema{
		parse: sync.OnceValues(func() ([]schemaRevision, error) {
			return parseBuiltinRevisions(revisions, imports)
		}),
		limits: limits,
	}
}

// newBuiltinLineage creates a builtinSchema for embedded schema revisions.
//
// Takes revisions (func() (map[string]string, error)) which returns the revision texts
// keyed by file name, such as v1_init.pwk.
// Takes limits (rootLimits) which returns the reader's limits for each root.
//
// Returns *builtinSchema which parses the revisions on first use.
func newBuiltinLineage(revisions func() (map[string]string, error), limits rootLimits) *builtinSchema {
	return &builtinSchema{
		parse: sync.OnceValues(func() ([]schemaRevision, error) {
			return parseBuiltinRevisions(revisions, nil)
		}),
		limits: limits,
	}
}

// parseBuiltinRevisions parses embedded schema revisions in ascending revision order.
//
// Takes revisions (func() (map[string]string, error)) which returns the revision texts
// keyed by file name.
// Takes imports (func() (map[string]string, error)) which returns the imported texts
// keyed by import path, or is nil when the revisions import nothing.
//
// Returns []schemaRevision which holds the parsed revisions.
// Returns error when no revisions exist, a file or import cannot be loaded or a
// revision fails to parse.
func parseBuiltinRevisions(revisions, imports func() (map[string]string, error)) ([]schemaRevision, error) {
	texts, err := revisions()
	if err != nil {
		return nil, fmt.Errorf("reading the embedded schema: %w", err)
	}
	if len(texts) == 0 {
		return nil, errInspectNoEmbeddedSchema
	}
	loader, err := builtinImportLoader(imports)
	if err != nil {
		return nil, err
	}
	files := make([]schemaFile, 0, len(texts))
	for name := range texts {
		version, _ := parseRevisionFilename(name)
		files = append(files, schemaFile{absolute: name, display: name, version: version})
	}
	sortSchemaFiles(files)
	parsed := make([]schemaRevision, 0, len(files))
	for _, file := range files {
		schema, err := periwinkle.ParseNamed(file.display, []byte(texts[file.display]), periwinkle.WithImportLoader(loader))
		if err != nil {
			return nil, fmt.Errorf("parsing the embedded schema %s: %w", file.display, err)
		}
		parsed = append(parsed, schemaRevision{schema: schema, file: file.display, version: file.version})
	}
	return parsed, nil
}

// builtinImportLoader builds an in-memory loader for the files an embedded schema
// imports.
//
// Takes imports (func() (map[string]string, error)) which returns the imported texts
// keyed by import path, or is nil when the schema imports nothing.
//
// Returns periwinkle.SchemaLoader which serves only the given files, so any other import
// fails to resolve.
// Returns error when the imported texts cannot be read or hold an invalid path.
func builtinImportLoader(imports func() (map[string]string, error)) (periwinkle.SchemaLoader, error) {
	var texts map[string]string
	if imports != nil {
		var err error
		texts, err = imports()
		if err != nil {
			return nil, fmt.Errorf("reading the embedded schema imports: %w", err)
		}
	}
	files := make(map[string][]byte, len(texts))
	for importPath, text := range texts {
		files[importPath] = []byte(text)
	}
	loader, err := periwinkle.NewMapLoader(files)
	if err != nil {
		return nil, fmt.Errorf("loading the embedded schema imports: %w", err)
	}
	return loader, nil
}

// sameLimits builds rootLimits that apply one reader's limits to every root.
//
// Takes limits (func() *wire.VerifyLimits) which returns the reader's limits.
//
// Returns rootLimits which holds the limits under anyRoot.
func sameLimits(limits func() *wire.VerifyLimits) rootLimits {
	return rootLimits{anyRoot: func(...wire.VerifyOption) *wire.VerifyLimits { return limits() }}
}

// forRoot returns the reader's limits for one root.
//
// Takes root (string) which is the root record name.
//
// Returns *wire.VerifyLimits which holds the root's limits, the anyRoot limits when the
// root has no entry, or nil when neither is registered.
func (r rootLimits) forRoot(root string) *wire.VerifyLimits {
	if limits, found := r[root]; found {
		return limits()
	}
	if limits, found := r[anyRoot]; found {
		return limits()
	}
	return nil
}

// maxBytes returns the largest frame any root accepts.
//
// Returns uint64 which is the largest MaxBytes of the registered limits.
func (r rootLimits) maxBytes() uint64 {
	var largest uint64
	for _, limits := range r {
		largest = max(largest, limits().MaxBytes)
	}
	return largest
}

// rootNameOf returns the name of the root record stored in a section.
//
// Takes parsed (*periwinkle.Schema) which is the schema that wrote the frame.
// Takes sectionID (uint16) which is the frame's root section.
//
// Returns string which is the root record name, or empty when no root uses the section.
func rootNameOf(parsed *periwinkle.Schema, sectionID uint16) string {
	for name, rootSection := range rootSectionsOf(parsed) {
		if rootSection == sectionID {
			return name
		}
	}
	return ""
}

// inspectionLimits relaxes a reader's limits for inspection.
//
// Compatible schemas may have different fingerprints. Checksums are optional but
// verified when present.
//
// Takes limits (*wire.VerifyLimits) which holds the reader's limits.
//
// Returns *wire.VerifyLimits which copies the size limits without sharing scratch space.
func inspectionLimits(limits *wire.VerifyLimits) *wire.VerifyLimits {
	relaxed := *limits
	relaxed.Mode = wire.VerifyCompatible
	relaxed.RequireChecksum = false
	relaxed.RequireFingerprint = false
	relaxed.Scratch = nil
	return &relaxed
}

// inspectFrameJSON renders a frame as JSON with Periwinkle's runtime inspection.
//
// Cancellation cannot interrupt Periwinkle once inspection starts. An inspection
// error or panic takes precedence over cancellation during that call.
//
// Takes parsed (*periwinkle.Schema) which is the schema selected to read the frame.
// Takes frame ([]byte) which is the frame.
// Takes limits (*wire.VerifyLimits) which bounds verification.
// Takes maxJSONBytes (int) which caps the output.
// Takes options (...periwinkle.InspectOption) which configure inspection, such as the
// salt.
//
// Returns []byte which is the JSON inspection envelope.
// Returns error which wraps errInspectPanicked for a panic or reports cancellation,
// failed verification or oversized JSON.
func inspectFrameJSON(
	ctx context.Context,
	parsed *periwinkle.Schema,
	frame []byte,
	limits *wire.VerifyLimits,
	maxJSONBytes int,
	options ...periwinkle.InspectOption,
) (output []byte, err error) {
	if ctx.Err() != nil {
		return nil, context.Cause(ctx)
	}
	defer func() {
		if recovered := recover(); recovered != nil {
			output, err = nil, fmt.Errorf("%w: %v", errInspectPanicked, recovered)
		}
	}()
	output, err = periwinkle.InspectJSON(parsed, frame, limits, maxJSONBytes, options...)
	if err != nil {
		return nil, fmt.Errorf("verifying the frame: %w", err)
	}
	if ctx.Err() != nil {
		return nil, context.Cause(ctx)
	}
	return output, nil
}
