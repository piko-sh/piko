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

package generator_domain

import (
	"context"
	"io"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/collection/collection_dto"
	"piko.sh/piko/internal/coordinator/coordinator_dto"
	"piko.sh/piko/internal/generator/generator_dto"
	"piko.sh/piko/internal/midend/midend_dto"
	"piko.sh/piko/internal/resolver/resolver_domain"
	"piko.sh/piko/internal/seo/seo_dto"
)

// GeneratorService is the primary driving port for the entire compilation process. It
// orchestrates the annotation and code generation stages.
type GeneratorService interface {
	// GenerateProject stages a project build for its caller to commit.
	//
	// It discovers actions in the actions directory during annotation, emits components as
	// their annotations finish, and builds a manifest. The caller publishes the staged files
	// with a GenerationCommitter.
	//
	// Takes entryPoints ([]annotator_dto.EntryPoint) which contains the annotated source
	// files to compile.
	// Takes opts (...GenerateProjectOption) which configure the call, for example to hand
	// the annotation result to the caller before emission completes.
	//
	// Returns *StagedGeneration which holds the artefacts, the manifest, every file to
	// write, the client scripts and the orphaned directories.
	// Returns error when compilation or manifest generation fails.
	GenerateProject(
		ctx context.Context,
		entryPoints []annotator_dto.EntryPoint,
		opts ...GenerateProjectOption,
	) (*StagedGeneration, error)

	// GenerateProjectOnce stages a project for a caller that consumes each annotated tree
	// once.
	//
	// It releases fresh trees after emission and keeps component facts in the staged
	// results. It neither caches nor publishes the annotation.
	//
	// Takes entryPoints ([]annotator_dto.EntryPoint) which contains the annotated source
	// files to compile.
	// Takes opts (...GenerateProjectOption) which configure the call.
	//
	// Returns *StagedGeneration which holds the artefacts, the manifest, every file to
	// write, the client scripts and the orphaned directories.
	// Returns error when compilation or manifest generation fails.
	GenerateProjectOnce(
		ctx context.Context,
		entryPoints []annotator_dto.EntryPoint,
		opts ...GenerateProjectOption,
	) (*StagedGeneration, error)

	// AnnotateProject runs only the annotation phase of the compilation pipeline, returning
	// the project analysis result without generating any code. This is used by assets-only
	// builds where the FinalAssetManifest (containing template-derived image sizes,
	// densities, and formats) is needed, but Go code emission and formatting are not.
	//
	// Takes entryPoints ([]annotator_dto.EntryPoint) which contains the source files to
	// analyse.
	//
	// Returns *annotator_dto.ProjectAnnotationResult which contains the FinalAssetManifest
	// and all component metadata.
	// Returns error when annotation fails.
	AnnotateProject(
		ctx context.Context,
		entryPoints []annotator_dto.EntryPoint,
	) (*annotator_dto.ProjectAnnotationResult, error)

	// Resolver returns the resolver port for cross-reference resolution.
	//
	// Returns resolver_domain.ResolverPort which provides symbol lookup.
	Resolver() resolver_domain.ResolverPort

	// EnsureDistPackage creates the dist directory and its placeholder generated.go when
	// they are missing, so the project's dist package is a valid Go package before the first
	// build. It does nothing in in-memory mode.
	//
	// Returns error when the placeholder cannot be checked or written.
	EnsureDistPackage(ctx context.Context) error
}

// CodeEmitterFactoryPort defines a factory that creates CodeEmitterPort instances,
// letting the domain service create new emitters for each task without being tied to a
// specific implementation.
type CodeEmitterFactoryPort interface {
	// NewEmitter creates a new code emitter for output generation.
	//
	// Returns CodeEmitterPort which handles code output formatting.
	NewEmitter() CodeEmitterPort
}

// CodeEmitterPort defines the contract for turning a fully annotated AST into its final
// Go source code representation. It is a simple translator that relies on the metadata
// provided by the annotator's AnnotationResult.
type CodeEmitterPort interface {
	// EmitCode generates output code from the given annotation result, lowering the compiled
	// midend output rather than the raw annotated tree.
	//
	// Takes annotationResult (*annotator_dto.AnnotationResult) which contains the parsed
	// annotations to process.
	// Takes compiled (*midend_dto.CompileResult) which holds the compiled tree unit,
	// optional stream program and pass reports.
	// Takes request (generator_dto.GenerateRequest) which specifies generation options.
	//
	// Returns []byte which contains the generated code.
	// Returns []*ast_domain.Diagnostic which contains any warnings or issues found.
	// Returns error when code generation fails.
	EmitCode(
		ctx context.Context,
		annotationResult *annotator_dto.AnnotationResult,
		compiled *midend_dto.CompileResult,
		request generator_dto.GenerateRequest,
	) ([]byte, []*ast_domain.Diagnostic, error)

	// EmissionStats reports the work of the last EmitCode call.
	//
	// Returns generator_dto.EmissionStats which counts the emission's decisions.
	EmissionStats() generator_dto.EmissionStats
}

// FSReaderPort defines the contract for reading files from the filesystem. It provides an
// abstraction layer for file I/O operations during generation.
type FSReaderPort interface {
	// ReadFile reads the contents of a file at the given path.
	//
	// Takes filePath (string) which is the path to the file to read.
	//
	// Returns []byte which contains the file contents.
	// Returns error when the file cannot be read.
	ReadFile(ctx context.Context, filePath string) ([]byte, error)
}

// GeneratedFileListerPort lists generated files for orphan removal and commit recovery.
type GeneratedFileListerPort interface {
	// ListFiles lists the files under a directory without following symbolic links.
	//
	// Takes path (string) which is the directory to list, relative to the project root. A
	// missing directory lists nothing.
	//
	// Returns []string which holds the slash-separated file paths.
	// Returns error when the directory cannot be walked.
	ListFiles(path string) ([]string, error)
}

// RegisterEmitterPort defines the contract for generating the component registration
// file. This file aggregates all generated components for runtime discovery.
type RegisterEmitterPort interface {
	// Generates documentation output for the given package paths.
	//
	// Takes allPackagePaths ([]string) which lists the packages to document.
	//
	// Returns []byte which contains the generated documentation.
	// Returns error when generation fails.
	Generate(ctx context.Context, allPackagePaths []string) ([]byte, error)
}

// SEOServicePort generates SEO files, including sitemap.xml and robots.txt, from a
// project view. Builds without SEO output must supply DisabledSEOService.
type SEOServicePort interface {
	// GenerateArtefacts creates SEO artefacts for the given project view.
	//
	// Takes view (*seo_dto.ProjectView) which contains the project data to process.
	//
	// Returns error when artefact generation fails.
	GenerateArtefacts(ctx context.Context, view *seo_dto.ProjectView) error
}

// SEOViewTranslatorPort builds the project view used to generate SEO files. Builds
// without SEO output must pair DisabledSEOViewTranslator with DisabledSEOService.
type SEOViewTranslatorPort interface {
	// Translate extracts the SEO project view from an annotation result.
	//
	// Takes result (*annotator_dto.ProjectAnnotationResult) which holds the annotated
	// project.
	//
	// Returns *seo_dto.ProjectView which lists the project's components for SEO output.
	Translate(result *annotator_dto.ProjectAnnotationResult) *seo_dto.ProjectView
}

// CollectionEmitterPort encodes static collection items and generates their Go wrapper.
// The generation stages data.bin and generated.go under dist/collections/{package}/.
type CollectionEmitterPort interface {
	// EmitCollection produces the binary and Go wrapper files for a static collection.
	//
	// Takes collectionName (string) which is the name of the collection (for example "docs"
	// or "blog").
	// Takes items ([]collection_dto.ContentItem) which is the slice of items to encode.
	//
	// Returns EmittedCollection which holds the Go package path and the staged files. An
	// empty package path means no package was generated (DisabledCollectionEmitter).
	// Returns error when encoding fails.
	EmitCollection(
		ctx context.Context,
		collectionName string,
		items []collection_dto.ContentItem,
	) (EmittedCollection, error)
}

// EmittedCollection is the staged output of one static collection.
type EmittedCollection struct {
	// PackagePath is the Go package path of the generated collection package, or empty when
	// no package was generated.
	PackagePath string

	// Files holds the collection's data and wrapper files, relative to the project root.
	Files []StagedFile
}

// SearchIndexEmitterPort stages fast and smart search indexes with the collection package
// that embeds them.
type SearchIndexEmitterPort interface {
	// EmitSearchIndex produces the search index binaries of a collection and the collection
	// wrapper that embeds and registers them, which replaces the wrapper the collection
	// emitter staged.
	//
	// Takes collectionName (string) which identifies the collection to index.
	// Takes items ([]collection_dto.ContentItem) which contains the content to index.
	// Takes modes ([]string) which specifies search modes ("fast", "smart", or both).
	//
	// Returns []StagedFile which holds the index files and the wrapper, relative to the
	// project root.
	// Returns error when index building fails or a mode is unknown.
	EmitSearchIndex(
		ctx context.Context,
		collectionName string,
		items []collection_dto.ContentItem,
		modes []string,
	) ([]StagedFile, error)
}

// PKJSEmitterPort compiles PK client scripts without storing them. The generation stores
// compiled scripts only after it succeeds.
type PKJSEmitterPort interface {
	// CompileJS compiles the client script of a PK page.
	//
	// Takes source (string) which is the TypeScript/JavaScript source code from the PK
	// <script> block.
	// Takes pagePath (string) which is the relative path of the page (e.g.
	// "pages/checkout").
	// Takes target (generator_dto.ClientScriptTarget) which says whether the script belongs
	// to a page, a partial or a plain module, and names the partial.
	// Takes moduleName (string) which is the Go module name for @/ alias resolution in
	// imports.
	//
	// Returns CompiledScript which carries the artefact ID (e.g. "pk-js/pages/checkout.js")
	// for the manifest, or empty when the source is blank.
	// Returns error when the page path or target is not valid, or compilation fails.
	CompileJS(
		ctx context.Context,
		source string,
		pagePath string,
		target generator_dto.ClientScriptTarget,
		moduleName string,
	) (CompiledScript, error)
}

// PKScriptStorePort publishes a generation's compiled client scripts.
//
// A sink tracks the last stored generation per artefact ID so an older generation cannot
// replace a newer script.
type PKScriptStorePort interface {
	// StoreScripts stores the scripts of one generation.
	//
	// Takes generation (uint64) which numbers the generation. Zero is not a generation.
	// Takes scripts ([]CompiledScript) which are the scripts to store.
	//
	// Returns error when the generation is zero or a script cannot be stored.
	StoreScripts(ctx context.Context, generation uint64, scripts []CompiledScript) error
}

// StoredScriptsPort tells ScriptGenerationStamps which client scripts a sink already
// holds, so a process that never stored a script itself still skips storing code the sink
// has.
type StoredScriptsPort interface {
	// UnchangedScripts reads, in one batched lookup, which scripts the sink already holds
	// with the same code.
	//
	// Takes scripts ([]CompiledScript) which are the scripts about to be stored.
	//
	// Returns map[string]struct{} which holds the artefact IDs of the scripts held
	// unchanged.
	// Returns error when the lookup fails.
	UnchangedScripts(ctx context.Context, scripts []CompiledScript) (map[string]struct{}, error)
}

// I18nEmitterPort encodes global translations as the binary i18n manifest for the
// generation to stage at dist/i18n.bin.
type I18nEmitterPort interface {
	// EmitI18n encodes the project's translations to the binary i18n manifest.
	//
	// Returns []byte which is the encoded binary, or nil when there are no translations and
	// nothing is staged.
	// Returns error when the translations cannot be loaded or encoded.
	EmitI18n(ctx context.Context) ([]byte, error)
}

// ActionGeneratorPort generates Go action registries, wrappers and TypeScript client
// definitions for the staged generation.
type ActionGeneratorPort interface {
	// GenerateActions generates the action code from the manifest.
	//
	// Takes manifest (*annotator_dto.ActionManifest) which contains the discovered actions
	// from the actions/ directory.
	// Takes moduleName (string) which is the Go module name for imports.
	//
	// Returns GeneratedActions which holds the generated code. Every field is empty when the
	// manifest has no actions.
	// Returns error when code generation fails.
	GenerateActions(
		ctx context.Context,
		manifest *annotator_dto.ActionManifest,
		moduleName string,
	) (GeneratedActions, error)
}

// GeneratedActions holds the code generated for a project's actions.
type GeneratedActions struct {
	// RegistryCode is the Go source of dist/actions/registry.go, or nil.
	RegistryCode []byte

	// WrapperCode is the Go source of dist/actions/wrappers.go, or nil.
	WrapperCode []byte

	// TypeScriptCode is the TypeScript of dist/ts/actions.gen.ts, or nil.
	TypeScriptCode []byte
}

// GenerationFileStorePort is the file system a GenerationCommitter applies a generation
// to. Every path is slash-separated and relative to the project root.
type GenerationFileStorePort interface {
	GeneratedFileListerPort

	// LockCommits takes the exclusive lock that serialises generation commits to the
	// project, across processes, waiting until it is free.
	//
	// Returns io.Closer which releases the lock.
	// Returns error when ctx ends before the lock is free or the lock cannot be taken.
	LockCommits(ctx context.Context) (io.Closer, error)

	// WriteFile writes a new file with the generated file mode and syncs it, creating
	// missing parent directories. It never replaces an existing file.
	//
	// Takes path (string) which is the file to write.
	// Takes data ([]byte) which is its content.
	//
	// Returns error when the path already exists or the file cannot be written. A partly
	// written file is removed.
	WriteFile(ctx context.Context, path string, data []byte) error

	// KeepCopy preserves the source file at a second path using a hard link when available
	// or a synced copy otherwise.
	//
	// Takes from (string) which is the file to keep.
	// Takes to (string) which is the new path. It must not exist.
	//
	// Returns error when the copy cannot be made.
	KeepCopy(from, to string) error

	// Rename moves a file over another, replacing it atomically.
	//
	// Takes from (string) which is the file to move.
	// Takes to (string) which is its new path.
	//
	// Returns error when the rename fails.
	Rename(from, to string) error

	// SyncDirectory makes the entries of a directory durable after renames into it.
	//
	// Takes path (string) which is the directory to sync.
	//
	// Returns error when the directory cannot be synced.
	SyncDirectory(path string) error

	// Remove removes a file or an empty directory.
	//
	// Takes path (string) which is the entry to remove.
	//
	// Returns error when the entry cannot be removed.
	Remove(path string) error

	// RemoveAll removes a directory and everything in it without following symbolic links,
	// refusing a path reached through one.
	//
	// Takes path (string) which is the directory to remove.
	//
	// Returns error when the removal fails or the path passes through a symbolic link.
	RemoveAll(path string) error

	// Exists reports whether an entry exists.
	//
	// Takes path (string) which is the entry to check.
	//
	// Returns bool which is true when the entry exists.
	// Returns error when existence cannot be decided.
	Exists(path string) (bool, error)

	// ReadFile reads a small file the commit keeps beside the generation, such as its
	// journal or the committed generation number.
	//
	// Takes path (string) which is the file to read.
	// Takes limit (int64) which bounds the bytes read. A larger file is an error.
	//
	// Returns []byte which is the file's content.
	// Returns error when the file is missing (wrapping fs.ErrNotExist), is larger than limit
	// or cannot be read.
	ReadFile(path string, limit int64) ([]byte, error)

	// HoldsContent reports whether a committed file already holds exactly the given bytes
	// with the generated file mode, so the transaction neither rewrites nor syncs it and the
	// file keeps its modification time.
	//
	// Takes path (string) which is the file to compare.
	// Takes data ([]byte) which is the content it must hold.
	//
	// Returns bool which is true when the file exists as a regular file holding data.
	// Returns error when the file exists but cannot be read.
	HoldsContent(path string, data []byte) (bool, error)
}

// PageOutputStorePort persists the page output ledger and identifies generated files on
// disk.
type PageOutputStorePort interface {
	// ReadLedger returns the persisted ledger.
	//
	// Returns []byte which is the ledger.
	// Returns error which wraps fs.ErrNotExist when there is none.
	ReadLedger(ctx context.Context) ([]byte, error)

	// WriteLedger replaces the persisted ledger atomically.
	//
	// Takes data ([]byte) which is the new ledger.
	//
	// Returns error when the ledger cannot be written.
	WriteLedger(ctx context.Context, data []byte) error

	// DigestOutput reads a generated file and checks its size and modification time across
	// the read.
	//
	// Takes path (string) which is slash-separated and relative to the project root.
	//
	// Returns PageOutputFileStat which describes the file.
	// Returns uint64 which is the xxhash of its content.
	// Returns error when the read fails or its byte count, file size or modification time is
	// inconsistent.
	DigestOutput(path string) (PageOutputFileStat, uint64, error)
}

// AnnotationProvider retrieves project annotation, building on a cold start.
type AnnotationProvider interface {
	// LastResultOrBuild returns the last successful annotation result.
	//
	// Takes request (coordinator_dto.PreparedRequest) which specifies what to build on a
	// cold start.
	//
	// Returns *annotator_dto.ProjectAnnotationResult which holds the most recent successful
	// project annotation.
	// Returns error when the cold-start build fails.
	LastResultOrBuild(ctx context.Context, request coordinator_dto.PreparedRequest) (*annotator_dto.ProjectAnnotationResult, error)
}

// SVGCatalogueLoaderPort loads an immutable, bounded build-time SVG catalogue snapshot
// and deterministic source digests from the project source tree.
type SVGCatalogueLoaderPort interface {
	// LoadSnapshot loads the requested static files and dynamic directories.
	//
	// Takes staticPaths ([]string) which lists literal SVG sources.
	// Takes dynamicDirectories ([]string) which lists directory prefixes for dynamic
	// sources.
	//
	// Returns *midend_dto.SVGCatalogueSnapshot which contains the loaded SVG entries.
	// Returns map[string]string which maps lookup paths to digests or "missing".
	// Returns error when loading fails or a configured limit truncates the snapshot.
	LoadSnapshot(
		ctx context.Context,
		staticPaths []string,
		dynamicDirectories []string,
	) (*midend_dto.SVGCatalogueSnapshot, map[string]string, error)

	// LoadProjectSnapshot also scans project SVGs for sources without a directory prefix.
	//
	// Takes staticPaths ([]string) which lists literal SVG sources.
	// Takes dynamicDirectories ([]string) which lists directory prefixes for dynamic
	// sources.
	//
	// Returns *midend_dto.SVGCatalogueSnapshot which contains the loaded SVG entries.
	// Returns map[string]string which maps lookup paths to digests or "missing".
	// Returns error when loading fails or a configured limit truncates the snapshot.
	LoadProjectSnapshot(
		ctx context.Context,
		staticPaths []string,
		dynamicDirectories []string,
	) (*midend_dto.SVGCatalogueSnapshot, map[string]string, error)
}

// SVGCatalogueHelperEmitter generates Go lookup helpers for dynamic SVG directories.
//
// Takes packageName (string) which names the generated Go package.
// Takes catalogue (*midend_dto.SVGCatalogueSnapshot) which provides the SVG directories.
//
// Returns []byte which contains the generated Go source.
// Returns error when the lookup helpers cannot be generated.
type SVGCatalogueHelperEmitter func(
	packageName string,
	catalogue *midend_dto.SVGCatalogueSnapshot,
) ([]byte, error)
