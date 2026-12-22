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

// Package aotmanifest lists the generated scripts, the generated WebAssembly modules
// and the framework's own scripts for a native ahead-of-time build. The manifest and copies of the framework scripts go
// under dist/aot, so every path in the manifest resolves under dist. Every listed
// script is vetted code, the project's or piko's own, never a script fetched from
// elsewhere at run time.
package aotmanifest

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"piko.sh/json"
	"piko.sh/piko/aot"

	"piko.sh/piko/aot/aotgen/internal/sourcedebug"
	"piko.sh/piko/internal/daemon/daemon_frontend"
	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/piko/internal/registry/registry_domain"
	"piko.sh/piko/internal/registry/registry_dto"
	"piko.sh/safedisk"
)

const (
	// Schema names the manifest's format.
	Schema = aot.Schema

	// Dir is the directory under dist that holds the manifest and the framework copies.
	Dir = aot.Dir

	// ManifestName is the manifest's file name inside Dir.
	ManifestName = aot.ManifestName

	// TypesDirectory is the directory inside Dir that holds sidecars keyed by script
	// hash.
	TypesDirectory = aot.TypesDirectory

	// OriginApp marks a script the project's generator wrote.
	OriginApp = aot.OriginApp

	// OriginFramework marks one of piko's own runtime scripts.
	OriginFramework = aot.OriginFramework

	// DefaultMaximumScriptBytes is the default size limit for one script or map.
	DefaultMaximumScriptBytes int64 = 64 << 20

	// frameworkDirectory is the directory inside Dir for the framework copies.
	frameworkDirectory = "framework"

	// mapsDirectory is the directory inside Dir for maps taken from the store.
	mapsDirectory = "maps"

	// wasmDirectory is the directory inside Dir for WebAssembly sidecars taken from the
	// store.
	wasmDirectory = "wasm"

	// frameworkRoot is the embedded directory that holds the framework scripts.
	frameworkRoot = "built"

	// aotTypesRoot is the embedded directory that holds the framework sidecars.
	aotTypesRoot = "aot-types"

	// mapExtension ends the name of a source map.
	mapExtension = ".map"

	// outputDirectoryPermission is the mode of directories written under dist/aot.
	outputDirectoryPermission = 0o755

	// outputFilePermission is the mode of files written under dist/aot. They are
	// build outputs that other build tools and container images read.
	outputFilePermission = 0o644
)

var (
	// ErrNoDist is returned when Write is given no dist directory.
	ErrNoDist = errors.New("writing the native AOT manifest: no dist directory")

	// log is the package logger.
	log = logger_domain.GetLogger("piko/internal/aotmanifest")
)

type Entry = aot.Entry
type Manifest = aot.Manifest

// AssetLookup resolves the storage key of an emitted blob to its logical asset.
type AssetLookup func(context.Context, string) (*registry_dto.ArtefactMeta, error)

// Options configures Write.
type Options struct {
	Build       aot.Build
	LookupAsset AssetLookup
	AssetPrefix string
	DistPrefix  string

	// Dist is the project's dist directory, opened read-write.
	Dist safedisk.Sandbox

	// SourceMaps is the source-map store, or nil when capture is off.
	SourceMaps safedisk.Sandbox

	// MaximumScriptBytes is the size limit for one script or map. Zero or less means
	// DefaultMaximumScriptBytes.
	MaximumScriptBytes int64
}

// writer holds the state of one manifest write.
type writer struct {
	build       aot.Build
	lookupAsset AssetLookup
	assetPrefix string
	distPrefix  string

	// dist is the project's dist directory.
	dist safedisk.Sandbox

	// sourceMaps is the source-map store, or nil.
	sourceMaps safedisk.Sandbox

	// firstReadError is the first error met while reading the source-map store.
	firstReadError error

	// entries holds the scripts found so far.
	entries []Entry

	// maximumBytes is the size limit for one script or map.
	maximumBytes int64

	// readErrors counts the source-map store errors met.
	readErrors int
}

// Write writes dist/aot/manifest.json: every JavaScript file the generator wrote under
// dist and piko's embedded framework scripts, which are copied to dist/aot/framework.
// The stored map and type sidecar of each generated script are copied to
// dist/aot/maps and dist/aot/types, named by the script's hash. Earlier framework
// copies, maps and sidecars are removed first, so nothing stale is left beside the
// manifest. Symbolic links under dist are skipped. A map or sidecar that cannot be
// read from the source-map store is recorded as a reason or left out, with one
// warning, and never fails the build.
//
// Takes options (Options) which says where to read and write.
//
// Returns error when a script cannot be read, an output cannot be written, a script
// exceeds the size limit, or ctx ends.
func Write(ctx context.Context, options Options) error {
	if options.Dist == nil {
		return ErrNoDist
	}
	if options.Build.Release == "" || options.Build.PikoVersion == "" {
		return fmt.Errorf("writing native AOT manifest: missing build identity")
	}
	if options.AssetPrefix == "" {
		options.AssetPrefix = "/_piko/assets"
	}
	ctx, l := logger_domain.From(ctx, log)
	state := &writer{
		build:          options.Build,
		lookupAsset:    options.LookupAsset,
		assetPrefix:    options.AssetPrefix,
		distPrefix:     options.DistPrefix,
		dist:           options.Dist,
		sourceMaps:     options.SourceMaps,
		firstReadError: nil,
		entries:        nil,
		maximumBytes:   options.MaximumScriptBytes,
		readErrors:     0,
	}
	if state.maximumBytes <= 0 {
		state.maximumBytes = DefaultMaximumScriptBytes
	}
	for _, directory := range []string{frameworkDirectory, mapsDirectory, TypesDirectory, wasmDirectory} {
		if err := state.dist.RemoveAll(path.Join(Dir, directory)); err != nil {
			return fmt.Errorf("clearing dist/%s/%s: %w", Dir, directory, err)
		}
	}
	if err := state.dist.WalkDir(".", func(name string, entry fs.DirEntry, err error) error {
		return state.visit(ctx, name, entry, err)
	}); err != nil {
		return fmt.Errorf("listing the generated scripts: %w", err)
	}
	if err := state.copyFramework(ctx); err != nil {
		return fmt.Errorf("copying the framework scripts: %w", err)
	}
	if state.readErrors > 0 {
		l.Warn(ctx, "Some source maps could not be read from the source-map store; their manifest entries record the reason",
			logger_domain.Int("count", state.readErrors),
			logger_domain.Error(state.firstReadError))
	}
	return state.writeManifest()
}

// visit handles one entry of the dist walk.
//
// Takes name (string) which is the entry's path relative to dist.
// Takes entry (fs.DirEntry) which describes it.
// Takes walkErr (error) which is the walk's error for the entry.
//
// Returns error when the walk should stop.
func (w *writer) visit(ctx context.Context, name string, entry fs.DirEntry, walkErr error) error {
	if walkErr != nil {
		return walkErr
	}
	if err := ctx.Err(); err != nil {
		return context.Cause(ctx)
	}
	if entry.IsDir() {
		if filepath.ToSlash(name) == Dir {
			return filepath.SkipDir
		}
		return nil
	}
	if !entry.Type().IsRegular() {
		return nil
	}
	switch productKind(name) {
	case aot.KindScript:
		return w.addApp(ctx, filepath.ToSlash(name))
	case aot.KindWasm:
		return w.addWasm(ctx, filepath.ToSlash(name))
	}
	return nil
}

// addWasm lists one generated WebAssembly module with its ABI header, imports list and
// symbol table. A sibling `<module>.h`, `<module>.imports.json` or
// `<module>.symbols.json` under dist wins; otherwise the
// sidecars recorded for the module's bytes are copied from the store into
// dist/aot/wasm, named by the module's hash. A module without sidecars is still listed:
// the native build then resolves its imports from the module itself.
//
// Takes name (string) which is the module's slash-separated path relative to dist.
//
// Returns error when the module or a sibling sidecar cannot be read, or a sidecar
// cannot be written.
func (w *writer) addWasm(ctx context.Context, name string) error {
	data, err := w.read(name)
	if err != nil {
		return err
	}
	item := newEntry(OriginApp, name, data)
	item.Kind, item.MediaType = aot.KindWasm, aot.MediaTypeWasm
	item.Integrity = daemon_frontend.ComputeSRIHash(data)
	if err := w.appURLs(ctx, &item); err != nil {
		return err
	}
	var storedABI, storedImports, storedSymbols []byte
	if w.sourceMaps != nil {
		storedABI, storedImports, err = sourcedebug.ReadWasmSidecars(w.sourceMaps, item.SHA256)
		if err != nil {
			w.noteReadError(err)
			storedABI, storedImports = nil, nil
		}
		storedSymbols, err = sourcedebug.ReadWasmSymbols(w.sourceMaps, item.SHA256)
		if err != nil {
			w.noteReadError(err)
			storedSymbols = nil
		}
	}
	item.ABI, item.ABISHA256, err = w.wasmSidecar(name, aot.WasmABISuffix, item.SHA256, storedABI)
	if err != nil {
		return err
	}
	item.Imports, item.ImportsSHA256, err = w.wasmSidecar(name, aot.WasmImportsSuffix, item.SHA256, storedImports)
	if err != nil {
		return err
	}
	item.Symbols, item.SymbolsSHA256, err = w.wasmSidecar(name, aot.WasmSymbolsSuffix, item.SHA256, storedSymbols)
	if err != nil {
		return err
	}
	// A wasm map belongs to the private symbol table. Its digest is in
	// that table, so the public manifest keeps its existing schema.
	if item.Symbols == path.Join(Dir, wasmDirectory, item.SHA256+aot.WasmSymbolsSuffix) {
		mapping, err := sourcedebug.ReadWasmMap(w.sourceMaps, item.SHA256, storedSymbols)
		if err != nil {
			return fmt.Errorf("reading the WebAssembly map for %s: %w", name, err)
		}
		if len(mapping) > 0 {
			if err := w.writeOutput(path.Join(Dir, wasmDirectory, item.SHA256+mapExtension), mapping); err != nil {
				return err
			}
		}
	}
	w.entries = append(w.entries, item)
	return nil
}

// wasmSidecar resolves one WebAssembly sidecar: the sibling file under dist when it
// exists, else the stored copy written to dist/aot/wasm.
//
// Takes module (string) which is the module's path relative to dist.
// Takes suffix (string) which ends the sidecar's name.
// Takes moduleHash (string) which names the stored copy.
// Takes stored ([]byte) which is the stored copy, or nil.
//
// Returns string which is the sidecar's path relative to dist, or "" for none.
// Returns string which is its SHA-256.
// Returns error when the sibling cannot be read or the copy cannot be written.
func (w *writer) wasmSidecar(module, suffix, moduleHash string, stored []byte) (string, string, error) {
	sibling := module + suffix
	data, err := w.read(sibling)
	if err == nil {
		return sibling, digest(data), nil
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return "", "", err
	}
	if len(stored) == 0 {
		return "", "", nil
	}
	target := path.Join(Dir, wasmDirectory, moduleHash+suffix)
	if err := w.writeOutput(target, stored); err != nil {
		return "", "", err
	}
	return target, digest(stored), nil
}

// addApp lists one generated script, with its map when one is found.
//
// Takes name (string) which is the script's slash-separated path relative to dist.
//
// Returns error when the script or its sibling map cannot be read, or a map cannot be
// written.
func (w *writer) addApp(ctx context.Context, name string) error {
	data, err := w.read(name)
	if err != nil {
		return err
	}
	item := newEntry(OriginApp, name, data)
	item.Kind, item.MediaType = aot.KindScript, aot.MediaTypeScript
	item.Integrity = daemon_frontend.ComputeSRIHash(data)
	if err := w.appURLs(ctx, &item); err != nil {
		return err
	}
	sibling, err := w.read(name + mapExtension)
	switch {
	case err == nil:
		item.SourceMap = name + mapExtension
		item.SourceMapSHA256 = digest(sibling)
	case !errors.Is(err, fs.ErrNotExist):
		return err
	default:
		if err := w.addStoredMap(&item); err != nil {
			return err
		}
	}
	if err := w.addStoredTypes(&item); err != nil {
		return err
	}
	w.entries = append(w.entries, item)
	return nil
}

// appURLs records the same logical and storage-key routes the HTTP handler serves.
// Files in dist without a corresponding registry entry have no public asset URL.
func (w *writer) appURLs(ctx context.Context, entry *Entry) error {
	key, blob := strings.CutPrefix(entry.Path, "embed/piko/blobs/")
	if !blob || w.lookupAsset == nil {
		return nil
	}
	asset, err := w.lookupAsset(ctx, key)
	if errors.Is(err, registry_domain.ErrArtefactNotFound) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("looking up generated script %s: %w", entry.Path, err)
	}
	if asset == nil {
		return nil
	}
	v := asset.SelectVariantByStorageKey(key)
	if v == nil || (v.ContentHash != "" && v.ContentHash != entry.SHA256) {
		return fmt.Errorf("generated script %s disagrees with its asset registry", entry.Path)
	}
	entry.ImmutableURL = (&url.URL{Path: path.Join(w.assetPrefix, key)}).String()
	entry.Variant = v.VariantID
	// A retained release still has an immutable URL. Only the variant selected
	// by the running release can also advertise a stable route.
	if selected := asset.SelectVariant(v.VariantID, w.build.Release); selected != nil && selected.StorageKey == key {
		logical := url.URL{Path: path.Join(w.assetPrefix, asset.ID)}
		// The default route may negotiate a compiled representation of its
		// source. Name the profile even for source so this URL is exact.
		logical.RawQuery = url.Values{"v": {v.VariantID}}.Encode()
		entry.ServedURL = logical.String()
	}
	return nil
}

// addStoredTypes copies the stored type sidecar of a script's exact bytes into
// dist/aot/types, named by the script's hash. A sidecar that cannot be read is
// counted as a store error and left out.
//
// Takes item (*Entry) which is the script's entry.
//
// Returns error when the sidecar cannot be written.
func (w *writer) addStoredTypes(item *Entry) error {
	sibling := item.Path + aot.TypesSuffix
	data, err := w.read(sibling)
	if err == nil {
		item.Types = sibling
		item.TypesSHA256 = digest(data)
		return nil
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if w.sourceMaps == nil {
		return nil
	}
	sidecar, err := sourcedebug.ReadTypes(w.sourceMaps, item.SHA256)
	if err != nil {
		w.noteReadError(err)
		return nil
	}
	if len(sidecar) == 0 {
		return nil
	}
	item.Types = path.Join(Dir, TypesDirectory, item.SHA256+aot.TypesSuffix)
	item.TypesSHA256 = digest(sidecar)
	return w.writeOutput(item.Types, sidecar)
}

// noteReadError counts one source-map store error and keeps the first.
//
// Takes err (error) which is the store error.
func (w *writer) noteReadError(err error) {
	w.readErrors++
	if w.firstReadError == nil {
		w.firstReadError = err
	}
}

// addStoredMap copies the stored map of a script's exact bytes into dist/aot/maps, or
// records why there is none.
//
// Takes item (*Entry) which is the script's entry.
//
// Returns error when the map cannot be written.
func (w *writer) addStoredMap(item *Entry) error {
	if w.sourceMaps == nil {
		return nil
	}
	mapping, reason, err := sourcedebug.Read(w.sourceMaps, item.SHA256)
	if err != nil {
		w.noteReadError(err)
		item.SourceMapReason = "source map could not be read: " + err.Error()
		return nil
	}
	item.SourceMapReason = reason
	if len(mapping) == 0 {
		return nil
	}
	item.SourceMap = path.Join(Dir, mapsDirectory, item.SHA256+mapExtension)
	if err := w.writeOutput(item.SourceMap, mapping); err != nil {
		return err
	}
	item.SourceMapSHA256 = digest(mapping)
	return nil
}

// copyFramework copies piko's embedded framework scripts, with their maps and type
// sidecars, under dist/aot/framework and lists them.
//
// Returns error when a framework file cannot be read or written, or ctx ends.
func (w *writer) copyFramework(ctx context.Context) error {
	for _, asset := range daemon_frontend.FrameworkVariantsAt(w.distPrefix) {
		if err := ctx.Err(); err != nil {
			return context.Cause(ctx)
		}
		if err := w.copyFrameworkScript(asset); err != nil {
			return err
		}
	}
	return nil
}

// copyFrameworkScript copies one framework script, its map and its type sidecar.
//
// Takes name (string) which is the script's path in the embedded filesystem.
//
// Returns error when a file cannot be read or written.
func (w *writer) copyFrameworkScript(asset daemon_frontend.FrameworkAsset) error {
	name := asset.Path
	data, err := daemon_frontend.EmbeddedFrontendTemplates.ReadFile(name)
	if err != nil {
		return fmt.Errorf("reading framework script %s: %w", name, err)
	}
	relative := strings.TrimPrefix(name, frameworkRoot+"/")
	target := path.Join(Dir, frameworkDirectory, relative)
	if err := w.writeOutput(target, data); err != nil {
		return err
	}
	item := newEntry(OriginFramework, target, data)
	item.Kind, item.MediaType = aot.KindScript, aot.MediaTypeScript
	item.ServedURL, item.ImmutableURL, item.Variant = asset.ServedURL, asset.ImmutableURL, asset.Variant
	item.Integrity = asset.Integrity
	sourceMap, err := daemon_frontend.ReadFrameworkFile(name + mapExtension)
	switch {
	case err == nil:
		if err := w.writeOutput(target+mapExtension, sourceMap); err != nil {
			return err
		}
		item.SourceMap = target + mapExtension
		item.SourceMapSHA256 = digest(sourceMap)
	case !errors.Is(err, fs.ErrNotExist):
		return fmt.Errorf("reading framework map %s: %w", name, err)
	}
	sidecar, err := embeddedAOTTypes.ReadFile(path.Join(aotTypesRoot, path.Base(name)+aot.TypesSuffix))
	switch {
	case err == nil:
		item.Types = target + aot.TypesSuffix
		item.TypesSHA256 = digest(sidecar)
		if err := w.writeOutput(item.Types, sidecar); err != nil {
			return err
		}
	case errors.Is(err, fs.ErrNotExist):
	default:
		return fmt.Errorf("reading framework type sidecar of %s: %w", name, err)
	}
	w.entries = append(w.entries, item)
	return nil
}

// writeManifest sorts the entries and writes the manifest.
//
// Returns error when the manifest cannot be encoded or written.
func (w *writer) writeManifest() error {
	slices.SortFunc(w.entries, func(first, second Entry) int {
		return strings.Compare(first.Path, second.Path)
	})
	encoded, err := json.MarshalIndent(Manifest{Schema: Schema, Build: w.build, Entries: w.entries}, "", "  ")
	if err != nil {
		return fmt.Errorf("encoding the native AOT manifest: %w", err)
	}
	return w.writeOutput(path.Join(Dir, ManifestName), append(encoded, '\n'))
}

// read reads one file under dist within the size limit.
//
// Takes name (string) which is the file's path relative to dist.
//
// Returns []byte which is the file's content.
// Returns error when the file cannot be read or exceeds the limit.
func (w *writer) read(name string) ([]byte, error) {
	data, _, err := w.dist.ReadFileLimit(name, w.maximumBytes)
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", name, err)
	}
	return data, nil
}

// writeOutput writes one file under dist atomically, creating its directory.
//
// Takes name (string) which is the file's slash-separated path relative to dist.
// Takes data ([]byte) which is the content.
//
// Returns error when the file cannot be written.
func (w *writer) writeOutput(name string, data []byte) error {
	if err := w.dist.MkdirAll(path.Dir(name), outputDirectoryPermission); err != nil {
		return fmt.Errorf("creating the directory of %s: %w", name, err)
	}
	if err := w.dist.WriteFileAtomic(name, data, outputFilePermission); err != nil {
		return fmt.Errorf("writing %s: %w", name, err)
	}
	return nil
}

// productKind reports which kind of manifest entry a generated file is.
//
// Takes name (string) which is the file name.
//
// Returns string which is aot.KindScript for .js and .mjs files, aot.KindWasm for .wasm
// modules, and "" for anything else (maps, ABI headers and imports lists are sidecars,
// not entries).
func productKind(name string) string {
	switch {
	case strings.HasSuffix(name, ".js"), strings.HasSuffix(name, ".mjs"):
		return aot.KindScript
	case strings.HasSuffix(name, ".wasm"):
		return aot.KindWasm
	}
	return ""
}

// newEntry describes one script.
//
// Takes origin (string) which is OriginFramework or OriginApp.
// Takes name (string) which is its path relative to dist.
// Takes data ([]byte) which is its content.
//
// Returns Entry which describes the script.
func newEntry(origin, name string, data []byte) Entry {
	return Entry{
		SHA256:          digest(data),
		Origin:          origin,
		Path:            name,
		SourceMap:       "",
		SourceMapSHA256: "",
		SourceMapReason: "",
		Size:            len(data),
	}
}

// digest returns the lower-case hex SHA-256 of data.
//
// Takes data ([]byte) which is the data to hash.
//
// Returns string which is the digest.
func digest(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}
