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

package generator_adapters

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"strconv"
	"strings"

	"piko.sh/piko/internal/generator/generator_domain"
	"piko.sh/piko/internal/generator/generator_dto"
	"piko.sh/piko/internal/gsclient"
	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/safedisk"
)

const (
	// embedDirName is the directory under dist/ holding the copied runtime payload.
	embedDirName = "embed"

	// embedPikoDirName is the directory under embedDirName mirroring the .piko root.
	embedPikoDirName = "embed/piko"

	// embedMarkerName is a marker file written into the payload so the go:embed directive
	// always resolves, even for a project with no blobs, storage, or snapshot.
	embedMarkerName = "embed/piko/.pikoembed"

	// embedGenFileName is the generated Go file that embeds and registers the payload.
	embedGenFileName = "embed_gen.go"

	// embedRegistrySnapshotPath is the registry snapshot's path inside .piko, the single
	// file the embedded runtime loads its artefact metadata from.
	embedRegistrySnapshotPath = "wal/persistence/registry/snapshot.piko"

	// embedDirPermission is the mode for directories created inside the payload.
	embedDirPermission = 0o750

	// embedFilePermission is the mode for files created inside the payload.
	embedFilePermission = 0o640

	// copyBufferSize is the chunk size used by the cancellable payload copy loop.
	copyBufferSize = 32 * 1024

	// goSourceExtension is the one extension the Go toolchain parses when it walks a
	// directory, which is what makes a blobbed Go file poisonous inside dist/.
	goSourceExtension = ".go"

	// embedGoSourceListLimit bounds how many offending paths an error names, so a tree full
	// of Go files produces a message a person can read.
	embedGoSourceListLimit = 10
)

var (
	// embedPayloadTrees are the .piko subtrees the runtime reads from an embedded
	// filesystem.
	embedPayloadTrees = []string{"blobs", "storage", gsclient.StoreDirectory}

	// ErrEmbedGoSourceAsset reports that the embed payload holds a Go source file.
	ErrEmbedGoSourceAsset = errors.New("embed payload holds Go source")
)

// DrivenEmbedEmitter copies the runtime payload out of .piko into dist/embed/piko and
// emits the tag-gated dist/embed_gen.go that embeds and registers it, which is what makes
// a piko_embed-tagged build self-contained.
type DrivenEmbedEmitter struct {
	// source is a read-only sandbox rooted at the project's .piko directory.
	source safedisk.Sandbox

	// destination is a writable sandbox rooted at the project's dist directory.
	destination safedisk.Sandbox

	// snapshotSource, when set, supplies the registry snapshot in place of source.
	snapshotSource safedisk.Sandbox

	// moduleName is the project's Go module path, recorded in the generated file so the
	// embedded binary resolves "@/" aliases against it. Empty records nothing.
	moduleName string
}

// NewDrivenEmbedEmitter creates an embed emitter over the given sandboxes.
//
// Takes source (safedisk.Sandbox) which is rooted at the project's .piko directory.
// Takes destination (safedisk.Sandbox) which is rooted at the project's dist directory.
// Takes opts (...EmbedEmitterOption) which configures the emitter.
//
// Returns *DrivenEmbedEmitter ready to emit.
func NewDrivenEmbedEmitter(source, destination safedisk.Sandbox, opts ...EmbedEmitterOption) *DrivenEmbedEmitter {
	emitter := &DrivenEmbedEmitter{source: source, destination: destination, snapshotSource: nil, moduleName: ""}
	for _, opt := range opts {
		opt(emitter)
	}
	return emitter
}

// EmbedEmitterOption configures a DrivenEmbedEmitter.
type EmbedEmitterOption func(*DrivenEmbedEmitter)

// WithSnapshotSource selects the sandbox used to read registry snapshots.
//
// Takes source (safedisk.Sandbox) which holds wal/persistence/registry/snapshot.piko.
//
// Returns EmbedEmitterOption which applies the setting.
func WithSnapshotSource(source safedisk.Sandbox) EmbedEmitterOption {
	return func(e *DrivenEmbedEmitter) {
		e.snapshotSource = source
	}
}

// WithEmbedModuleName records the project's Go module path in the generated
// dist/embed_gen.go, so the embedded binary resolves "@/" aliases against the module it
// was built from rather than any go.mod found at runtime.
//
// Takes moduleName (string) which is the project's Go module path.
//
// Returns EmbedEmitterOption which applies the setting.
func WithEmbedModuleName(moduleName string) EmbedEmitterOption {
	return func(e *DrivenEmbedEmitter) {
		e.moduleName = moduleName
	}
}

// Emit rebuilds dist/embed/piko from the current .piko payload and writes
// dist/embed_gen.go.
//
// The previous payload directory is removed first, so a rerun never accumulates stale
// blobs. The copy takes only the allow-listed subtrees (blobs, storage) and the registry
// snapshot; a marker file guarantees the embed directive resolves even when all three are
// absent.
//
// Returns error when the payload cannot be copied or the generated file cannot be
// written.
func (e *DrivenEmbedEmitter) Emit(ctx context.Context) error {
	ctx, l := logger_domain.From(ctx, log)

	copied, err := e.writePayload(ctx)
	if err != nil {
		e.cleanupPartialPayload(ctx)
		return err
	}

	l.Internal(ctx, "Emitted embedded runtime payload",
		logger_domain.Int("files", copied))
	return nil
}

// writePayload clears any previous payload, copies the allow-listed subtrees and the
// registry snapshot into dist/embed/piko, writes the marker, and only then writes
// dist/embed_gen.go, so the generated file never references a half-copied tree. Returns
// the count copied.
//
// Returns int which is the number of payload files copied so far, even on failure.
// Returns error when any clear, copy, or write step fails.
func (e *DrivenEmbedEmitter) writePayload(ctx context.Context) (int, error) {
	if err := e.destination.RemoveAll(embedDirName); err != nil {
		return 0, fmt.Errorf("clearing previous embed payload: %w", err)
	}
	if err := e.destination.MkdirAll(embedPikoDirName, embedDirPermission); err != nil {
		return 0, fmt.Errorf("creating embed payload directory: %w", err)
	}

	copied := 0
	var goSources []string
	for _, tree := range embedPayloadTrees {
		treeCopied, treeGoSources, err := e.copyTree(ctx, tree)
		copied += treeCopied
		goSources = append(goSources, treeGoSources...)
		if err != nil {
			return copied, err
		}
	}

	if len(goSources) > 0 {
		return copied, newEmbedGoSourceError(goSources)
	}

	snapshotSource := e.source
	if e.snapshotSource != nil {
		snapshotSource = e.snapshotSource
	}
	snapshotCopied, err := e.copyFileIfPresent(ctx, snapshotSource, embedRegistrySnapshotPath)
	if err != nil {
		return copied, err
	}
	if snapshotCopied {
		copied++
	}

	marker := []byte("Embedded runtime payload. Generated by Piko; do not edit.\n")
	if err := e.destination.WriteFile(embedMarkerName, marker, embedFilePermission); err != nil {
		return copied, fmt.Errorf("writing embed marker: %w", err)
	}

	if err := generator_domain.AtomicWriteFile(ctx, e.destination, embedGenFileName, []byte(GenerateEmbedGenFile(e.moduleName)), generator_domain.FilePermission); err != nil {
		return copied, fmt.Errorf("writing %s: %w", embedGenFileName, err)
	}

	return copied, nil
}

// cleanupPartialPayload removes a half-written payload after a failed emit.
//
// It deletes the embed directory and any stale generated file. Without it a later
// piko_embed build could embed a truncated tree or a generated file that outlived its
// payload. Removal failures are logged and never returned, so they cannot mask the
// original emit error.
func (e *DrivenEmbedEmitter) cleanupPartialPayload(ctx context.Context) {
	_, l := logger_domain.From(ctx, log)
	if err := e.destination.RemoveAll(embedDirName); err != nil {
		l.Warn(ctx, "Failed to remove the partial embed payload after an emit error",
			logger_domain.Error(err))
	}
	if err := e.destination.RemoveAll(embedGenFileName); err != nil {
		l.Warn(ctx, "Failed to remove the stale generated embed file after an emit error",
			logger_domain.Error(err))
	}
}

// copyTree streams every regular file under the named .piko subtree into the payload.
//
// Takes tree (string) which is the subtree name relative to the .piko root.
//
// Returns int which is the number of files copied, even on failure.
// Returns []string which are the Go source files found, which cannot be copied.
// Returns error when the subtree cannot be inspected, read, or written.
func (e *DrivenEmbedEmitter) copyTree(ctx context.Context, tree string) (int, []string, error) {
	ctx, l := logger_domain.From(ctx, log)
	if _, err := e.source.Stat(tree); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			l.Internal(ctx, "Embed payload subtree absent, skipping", logger_domain.String("tree", tree))
			return 0, nil, nil
		}
		return 0, nil, fmt.Errorf("inspecting .piko/%s for the embed payload: %w", tree, err)
	}

	copied := 0
	var goSources []string
	walkErr := e.source.WalkDir(tree, func(entryPath string, entry fs.DirEntry, err error) error {
		switch {
		case err != nil:
			return err
		case ctx.Err() != nil:
			return ctx.Err()
		case entry.IsDir():
			return e.destination.MkdirAll(path.Join(embedPikoDirName, entryPath), embedDirPermission)
		case !entry.Type().IsRegular():
			return nil
		case isGoSourcePath(entryPath):
			goSources = append(goSources, path.Join(tree, entryPath))
			return nil
		}

		if tree == gsclient.StoreDirectory {
			private, err := gsclient.PrivateDebugFile(entryPath, e.source.Stat)
			if err != nil || private {
				return err
			}
		}
		if copyErr := e.copyFile(ctx, e.source, entryPath); copyErr != nil {
			return copyErr
		}
		copied++

		return nil
	})
	if walkErr != nil {
		return copied, goSources, fmt.Errorf("copying .piko/%s into the embed payload: %w", tree, walkErr)
	}

	return copied, goSources, nil
}

// copyFileIfPresent copies one file from the .piko root into the payload when it exists.
//
// Takes source (safedisk.Sandbox) which is the sandbox to read from.
// Takes relativePath (string) which is the file's path relative to the .piko root.
//
// Returns bool which is true when the file existed and was copied.
// Returns error when the copy fails for a reason other than absence.
func (e *DrivenEmbedEmitter) copyFileIfPresent(ctx context.Context, source safedisk.Sandbox, relativePath string) (bool, error) {
	if err := e.copyFile(ctx, source, relativePath); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return false, nil
		}
		return false, fmt.Errorf("copying .piko/%s into the embed payload: %w", relativePath, err)
	}
	return true, nil
}

// copyFile streams one file from the source sandbox into the payload at the same relative
// path.
//
// Takes source (safedisk.Sandbox) which is the sandbox to read from.
// Takes relativePath (string) which is the file's path relative to the .piko root.
//
// Returns error when the read, directory creation, write, or close fails.
func (e *DrivenEmbedEmitter) copyFile(ctx context.Context, source safedisk.Sandbox, relativePath string) (err error) {
	sourceFile, err := source.Open(relativePath)
	if err != nil {
		return err
	}
	defer func() { _ = sourceFile.Close() }()

	destinationPath := path.Join(embedPikoDirName, relativePath)
	if mkdirErr := e.destination.MkdirAll(path.Dir(destinationPath), embedDirPermission); mkdirErr != nil {
		return mkdirErr
	}

	destinationFile, err := e.destination.OpenFile(destinationPath, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, embedFilePermission)
	if err != nil {
		return err
	}
	defer func() {
		if closeErr := destinationFile.Close(); closeErr != nil && err == nil {
			err = closeErr
		}
	}()

	return copyStreamWithContext(ctx, destinationFile, sourceFile)
}

// newEmbedGoSourceError builds the error raised when the embed payload holds Go source.
//
// The file cannot be copied: the blob store is flat, so two Go files from two packages
// would land in one directory under dist/ with two package clauses, and "go build ./..."
// would then fail module-wide pointing at a hash-named file nobody wrote. Copying it
// would also serve the project's own server-side code over HTTP. Dropping it silently is
// worse than either, because the registry still lists the asset, so a request for it
// finds a manifest entry and no bytes.
//
// Takes goSources ([]string) which are the offending paths within .piko.
//
// Returns error which names the paths and how to resolve them.
func newEmbedGoSourceError(goSources []string) error {
	listed := goSources
	suffix := ""
	if len(listed) > embedGoSourceListLimit {
		listed = listed[:embedGoSourceListLimit]
		suffix = fmt.Sprintf(" and %d more", len(goSources)-embedGoSourceListLimit)
	}

	return fmt.Errorf(
		"%w: %s%s. A Go file cannot be embedded as an asset, because the copied payload sits "+
			"inside your module and the go tool would compile it. Move these files out of the "+
			"asset directory",
		ErrEmbedGoSourceAsset, strings.Join(listed, ", "), suffix,
	)
}

// isGoSourcePath reports whether a payload file would be compiled if it were copied into
// dist.
//
// The asset directory defaults to lib/, which legitimately holds mixed content, so a
// project's own Go packages get blobbed as assets alongside its CSS and JavaScript. The
// blob store is flat and keyed by content hash, so two Go files from two different
// packages land side by side in one directory of the copied payload with two different
// package clauses. That directory sits under dist/, inside the user's module, and the go
// tool walks it: "go build ./..." then fails module-wide with "found packages a and b",
// pointing at a hash-named file nobody wrote, while the generator reports success.
//
// Dropping these files costs an embedded build nothing it should have had. Serving a
// project's own Go source over HTTP discloses server-side code, so the asset is one no
// deployment wants; every other asset type is copied as before.
//
// The comparison is case-sensitive because the go tool's own is: a file named "X.GO" is
// never compiled, so dropping it would lose an asset for nothing.
//
// Takes relativePath (string) which is the file's path within the .piko subtree.
//
// Returns bool which is true when the file must stay out of the payload.
func isGoSourcePath(relativePath string) bool {
	return path.Ext(relativePath) == goSourceExtension
}

// GenerateEmbedGenFile generates dist/embed_gen.go for builds with the piko_embed tag.
//
// The generated file registers the embedded manifest and runtime payload during package
// initialisation.
//
// Takes moduleName (string) which is the project's Go module path, registered alongside
// the payload when non-empty.
//
// Returns string which is the complete Go source of the generated file.
func GenerateEmbedGenFile(moduleName string) string {
	var builder strings.Builder
	builder.WriteString(generator_dto.EmbedBuildConstraint)
	builder.WriteString(`// Code generated by Piko. DO NOT EDIT.
// This file embeds the runtime payload (registry snapshot, blobs, storage, and the compiled
// manifest) and registers it with the runtime, so a production build made with the
// piko_embed tag serves entirely from the binary.

package dist

import (
	"context"
	"embed"
	"io/fs"

	pikoruntime "piko.sh/piko/wdk/runtime"
)

//go:embed manifest.bin
var embeddedManifest []byte

//go:embed all:embed/piko
var embeddedPikoTree embed.FS

func init() {
	sub, err := fs.Sub(embeddedPikoTree, "embed/piko")
	if err != nil {
		panic("piko: embedded runtime payload is malformed: " + err.Error())
	}
	pikoruntime.RegisterEmbeddedRuntime(context.Background(), sub, embeddedManifest)
`)
	if moduleName != "" {
		builder.WriteString("\tpikoruntime.RegisterEmbeddedModuleName(")
		builder.WriteString(strconv.Quote(moduleName))
		builder.WriteString(")\n")
	}
	builder.WriteString("}\n")
	return builder.String()
}

// copyStreamWithContext copies source into destination in bounded chunks, checking ctx
// before each read so a large payload file copy is cancellable, returning any write or
// read error.
//
// Takes destination (io.Writer) which receives the copied bytes.
// Takes source (io.Reader) which supplies the bytes to copy.
//
// Returns error when ctx is cancelled, a read fails, or a write fails.
func copyStreamWithContext(ctx context.Context, destination io.Writer, source io.Reader) error {
	buffer := make([]byte, copyBufferSize)
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		readCount, readErr := source.Read(buffer)
		if readCount > 0 {
			if _, writeErr := destination.Write(buffer[:readCount]); writeErr != nil {
				return writeErr
			}
		}
		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				return nil
			}
			return readErr
		}
	}
}
