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

package goscriptc

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	gs "github.com/piko-sh/goscript"
	"github.com/piko-sh/goscript/generation"

	"piko.sh/piko/internal/buildcapture"
	"piko.sh/piko/internal/clientscript"
	"piko.sh/piko/internal/gsclient"
	"piko.sh/safedisk"
)

const (
	// packagePrefix roots the goscript import path of every piko script.
	packagePrefix = "piko.sh/app/"

	// clientBlockKey is the block key of the script in its host unit.
	clientBlockKey = "client"

	// hostBlockKey is the block key of the piko.sh/pkc module.
	hostBlockKey = "pkc"

	// targetAttribute selects a component's production target.
	targetAttribute = "target"

	// memoLimit bounds the remembered compile results.
	memoLimit = 512

	// nativeDirectory is the directory under dist that holds wasm-native products for
	// the AOT manifest.
	nativeDirectory = "gs"

	// nativeDirectoryMode permits the build group to traverse the generation.
	nativeDirectoryMode = 0o750

	// nativeFileMode confines build inputs to the owner.
	nativeFileMode = 0o600

	// maximumExplainRemarks bounds the explain remarks kept per script.
	maximumExplainRemarks = 64

	// pruneInterval is the least time between two prunes of the product store.
	pruneInterval = 10 * time.Minute
)

// Options configures the backend.
type Options struct {
	// Store receives published generations and the catalogue.
	Store *gsclient.Store

	// Development reports whether the server is in development, where every script
	// builds to JavaScript for a fast rebuild. Nil means production.
	Development func() bool

	// DistDirectory is where a native AOT build writes wasm-native products for the AOT
	// manifest; empty disables them.
	DistDirectory string

	// CacheDirectory is goscript's persistent product cache; empty disables it.
	CacheDirectory string

	// BaseDirectory is the project directory; a source path under it is named relative
	// to it in package paths and positions. Empty keeps source paths as given.
	BaseDirectory string

	// Explain keeps goscript's explain remarks in the catalogue.
	Explain bool
}

// Backend compiles lang="gs" scripts with goscript.
type Backend struct {
	compiler *gs.Compiler
	memo     map[string]*clientscript.Result
	options  Options
	pruned   time.Time
	mu       sync.Mutex
	build    chan struct{}
}

var (
	_                clientscript.Compiler = (*Backend)(nil)
	errNativeProduct                       = errors.New("invalid native GoScript product")
)

// New creates a backend.
func New(options Options) (*Backend, error) {
	if options.Store == nil {
		return nil, errors.New("goscript backend needs a product store")
	}
	if options.CacheDirectory != "" {
		if err := os.MkdirAll(options.CacheDirectory, 0o755); err != nil {
			return nil, fmt.Errorf("creating the goscript cache: %w", err)
		}
	}
	compiler, err := gs.NewCompiler(&gs.Options{CacheDir: options.CacheDirectory})
	if err != nil {
		return nil, fmt.Errorf("starting the goscript compiler: %w", err)
	}
	return &Backend{
		compiler: compiler, options: options, memo: map[string]*clientscript.Result{},
		pruned: time.Time{}, mu: sync.Mutex{}, build: make(chan struct{}, 1),
	}, nil
}

// Close releases the compiler.
func (b *Backend) Close() error {
	return b.compiler.Close()
}

// Store returns the product store.
func (b *Backend) Store() *gsclient.Store {
	return b.options.Store
}

// Compile compiles one lang="gs" script. Results are remembered by their inputs, so the
// annotator, the component compiler and the language server share one build.
func (b *Backend) Compile(ctx context.Context, request *clientscript.Request) (*clientscript.Result, error) {
	if err := context.Cause(ctx); err != nil {
		return nil, err
	}
	native := buildcapture.Enabled(ctx) && b.options.DistDirectory != "" && request.Kind == clientscript.KindComponent
	target := b.target(request, native)
	key := memoKey(request, target, native)
	if result := b.cached(key); result != nil {
		return result, nil
	}
	select {
	case b.build <- struct{}{}:
		defer func() { <-b.build }()
	case <-ctx.Done():
		return nil, context.Cause(ctx)
	}
	if err := context.Cause(ctx); err != nil {
		return nil, err
	}
	// A queued request may now have the same product as the previous build.
	if result := b.cached(key); result != nil {
		return result, nil
	}
	result, err := b.compile(ctx, request, target, native)
	if err != nil {
		return nil, err
	}
	b.mu.Lock()
	if len(b.memo) >= memoLimit {
		clear(b.memo)
	}
	b.memo[key] = result
	b.mu.Unlock()
	return result, nil
}

func (b *Backend) cached(key string) *clientscript.Result {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.memo[key]
}

// target keeps JavaScript in development. The portable Wasm selector follows
// the host, while an explicit browser target always uses the browser profile.
func (b *Backend) target(request *clientscript.Request, native bool) clientscript.Target {
	if b.options.Development != nil && b.options.Development() {
		return clientscript.TargetJS
	}
	switch strings.ToLower(strings.TrimSpace(request.Attributes[targetAttribute])) {
	case "wasm", "webassembly":
		if native {
			return clientscript.TargetWasmNative
		}
		return clientscript.TargetWasmBrowser
	case "wasm-browser":
		return clientscript.TargetWasmBrowser
	}
	return clientscript.TargetJS
}

// unitNames returns the host file name, package path and product name of a request.
func (b *Backend) unitNames(request *clientscript.Request) (hostFile, packagePath, product string) {
	hostFile = hostFileName(b.relative(request.SourcePath))
	base := strings.TrimSuffix(hostFile, path.Ext(hostFile))
	packagePath = packagePrefix + sanitise(base, true)
	if request.TagName != "" {
		product = sanitise(request.TagName, false)
	} else {
		product = sanitise(path.Base(base), false)
	}
	if product == "" {
		product = "script"
	}
	return hostFile, packagePath, product
}

// compile runs goscript once.
func (b *Backend) compile(ctx context.Context, request *clientscript.Request, target clientscript.Target, native bool) (*clientscript.Result, error) {
	hostFile, packagePath, product := b.unitNames(request)

	workspace, snapshot, err := b.apply(ctx, request, hostFile, packagePath)
	if err != nil {
		return nil, err
	}
	defer func() { _ = workspace.Close() }()
	defer snapshot.Release()

	sealed := target == clientscript.TargetWasmNative
	group := gs.LinkGroup{Name: product, Packages: []string{packagePath}, Request: gs.MixedRequest{
		Target: gs.Target(target), SourceMap: true, SourcesContent: true, Names: sealed, Sealed: sealed,
	}}
	built, err := snapshot.BuildGeneration(ctx, []gs.LinkGroup{group})
	if err != nil {
		return nil, fmt.Errorf("building %s with goscript: %w", request.SourcePath, err)
	}
	result := &clientscript.Result{}
	result.Diagnostics = append(result.Diagnostics, convert(request, hostFile, built.Diagnostics, clientscript.SeverityError)...)
	result.Diagnostics = append(result.Diagnostics, convert(request, hostFile, built.Warnings, clientscript.SeverityWarning)...)
	entry := gsclient.Entry{
		Updated: time.Now().UTC(), SourcePath: request.SourcePath, Tag: request.TagName,
		Kind: request.Kind.String(), Package: packagePath, Target: string(target),
	}
	if built.Product == nil || result.HasErrors() {
		entry.Diagnostics = diagnosticStrings(result.Diagnostics)
		_ = b.options.Store.Record(entry)
		return result, nil
	}

	descriptor, err := gsclient.Describe(request.Content, request.Kind == clientscript.KindComponent)
	if err != nil {
		result.Diagnostics = append(result.Diagnostics, clientscript.Diagnostic{
			Severity: clientscript.SeverityError, Code: "gs.component", Message: err.Error(),
			Line: request.ContentLocation.Line, Column: request.ContentLocation.Column,
		})
		entry.Diagnostics = diagnosticStrings(result.Diagnostics)
		_ = b.options.Store.Record(entry)
		return result, nil
	}

	manifest, err := built.Product.Manifest(ctx)
	if err != nil {
		return nil, fmt.Errorf("reading the goscript manifest of %s: %w", request.SourcePath, err)
	}
	productFiles := built.Product.Files()
	entryModule := ""
	for _, item := range manifest.Entries {
		if item.Name == packagePath {
			entryModule = item.Module
		}
	}
	if entryModule == "" {
		return nil, fmt.Errorf("goscript product of %s has no entry for %s", request.SourcePath, packagePath)
	}
	var nativeModule string
	if sealed {
		nativeModule, err = recordSealedComponent(ctx, &manifest, productFiles)
	} else if native {
		nativeModule, err = b.buildNative(ctx, snapshot, request, hostFile)
	}
	if err != nil {
		return nil, err
	}
	if err := b.options.Store.Publish(manifest.Generation, productFiles); err != nil {
		return nil, err
	}
	info := gsclient.ShimInfo{
		SourcePath: request.SourcePath, Tag: request.TagName, Generation: manifest.Generation,
		Target: string(target), Package: packagePath, EntryURL: gsclient.EntryURL(manifest.Generation, entryModule),
	}
	if request.Kind == clientscript.KindComponent {
		result.Script = gsclient.ComponentShim(descriptor, info)
	} else {
		result.Script = gsclient.PageShim(descriptor, info)
	}
	result.Product = &clientscript.Product{
		Lang: "gs", Generation: manifest.Generation, Target: target, Package: packagePath,
		EntryURL: info.EntryURL, Integrity: gsclient.Integrity(productFiles[entryModule]),
		UsesWasm: sealed || target == clientscript.TargetWasmBrowser, NativeModule: nativeModule,
	}
	entry.Generation, entry.EntryURL, entry.Integrity = manifest.Generation, info.EntryURL, result.Product.Integrity
	entry.NativeModule, entry.UsesWasm = result.Product.NativeModule, result.Product.UsesWasm
	entry.Diagnostics = diagnosticStrings(result.Diagnostics)
	if b.options.Explain {
		entry.Explain = remarks(built.Explanation)
	}
	if err := b.options.Store.Record(entry); err != nil {
		return nil, err
	}
	b.prune()
	return result, nil
}

// prune removes generations no script uses any more, at most once per pruneInterval.
// The store keeps every generation the catalogue references and every generation
// younger than its retention, so a page loaded before a rebuild still finds its modules.
func (b *Backend) prune() {
	now := time.Now()
	if now.Sub(b.pruned) < pruneInterval {
		return
	}
	b.pruned = now
	_, _ = b.options.Store.Prune(now, gsclient.DefaultRetention)
}

// apply opens a memory workspace holding the request's script as a host unit beside
// the piko.sh/pkc module. The caller closes the workspace and releases the snapshot.
func (b *Backend) apply(ctx context.Context, request *clientscript.Request, hostFile, packagePath string) (*gs.Workspace, *gs.Snapshot, error) {
	workspace, err := b.compiler.OpenMemory(ctx, nil)
	if err != nil {
		return nil, nil, fmt.Errorf("opening a goscript workspace: %w", err)
	}
	base, err := workspace.Snapshot()
	if err != nil {
		_ = workspace.Close()
		return nil, nil, fmt.Errorf("reading the goscript workspace: %w", err)
	}
	defer base.Release()

	block := gs.Block{Key: clientBlockKey, Language: gs.LangGoScript, Text: request.Content}
	if offset := clientscript.ContentOffset(request.HostText, request.Content, request.ContentLocation); offset >= 0 {
		block.Origin = gs.Origin{File: hostFile, Start: offset, End: offset + len(request.Content), Kind: "script"}
	}
	files := []gs.HostFile{
		{Name: hostFile, Text: request.HostText},
		{Name: gsclient.HostFileName, Text: gsclient.HostModule},
	}
	units := []gs.Unit{
		{File: hostFile, Package: packagePath, Blocks: []gs.Block{block}},
		{File: gsclient.HostFileName, Blocks: []gs.Block{{
			Key: hostBlockKey, Language: gs.LangTypeScript, Text: gsclient.HostModule, Specifier: gsclient.HostSpecifier,
			Origin: gs.Origin{File: gsclient.HostFileName, End: len(gsclient.HostModule), Kind: "host"},
		}}},
	}
	snapshot, err := workspace.ApplyUnits(ctx, base.Revision(), files, units)
	if err != nil {
		_ = workspace.Close()
		return nil, nil, fmt.Errorf("registering %s with goscript: %w", request.SourcePath, err)
	}
	return workspace, snapshot, nil
}

// buildNative links the wasm-native product of a native AOT build, writes it beside the
// generated code under dist/gs/<generation>/ for the AOT manifest, and records its ABI
// header, imports list and symbol table through the build-capture recorder.
//
// Returns string which is the module's path relative to dist.
func (b *Backend) buildNative(ctx context.Context, snapshot *gs.Snapshot, request *clientscript.Request, hostFile string) (string, error) {
	built, err := snapshot.BuildLibrary(ctx, gs.LibraryRequest{Products: gs.Products{Targets: []gs.Target{gs.NativeWebAssembly}, SourceMap: true}})
	if err != nil {
		return "", fmt.Errorf("building the native product of %s: %w", request.SourcePath, err)
	}
	if built.Product == nil {
		var messages []string
		for _, d := range convert(request, hostFile, built.Diagnostics, clientscript.SeverityError) {
			messages = append(messages, d.String())
		}
		return "", fmt.Errorf("native product of %s: %s", request.SourcePath, strings.Join(messages, "; "))
	}
	manifest, err := built.Product.Manifest(ctx)
	if err != nil {
		return "", fmt.Errorf("reading the native manifest of %s: %w", request.SourcePath, err)
	}
	files := built.Product.Files()
	if err := recordWasm(ctx, "module.wasm", files); err != nil {
		return "", fmt.Errorf("recording the native product of %s: %w", request.SourcePath, err)
	}
	return writeNativeModule(ctx, b.options.DistDirectory, manifest.Generation, files)
}

// writeNativeModule publishes the kernel last. All writes are confined to dist.
func writeNativeModule(ctx context.Context, dist, generationName string, files map[string][]byte) (_ string, err error) {
	if err := gsclient.ValidFileName(generationName); err != nil {
		return "", err
	}
	store, err := safedisk.NewSandboxWithOptions(dist, safedisk.ModeReadWrite,
		safedisk.WithNoSymlinks(), safedisk.WithRequireSingleLink())
	if err != nil {
		return "", fmt.Errorf("opening the native product directory: %w", err)
	}
	defer func() { err = errors.Join(err, store.Close()) }()
	directory := path.Join(nativeDirectory, generationName)
	if err := store.MkdirAll(directory, nativeDirectoryMode); err != nil {
		return "", fmt.Errorf("creating the native product directory: %w", err)
	}
	for _, name := range []string{"module.wasm.h", "module.wasm.imports.json", "module.wasm"} {
		if err := context.Cause(ctx); err != nil {
			return "", err
		}
		if err := store.WriteFileAtomic(path.Join(directory, name), files[name], nativeFileMode); err != nil {
			return "", fmt.Errorf("writing the native product %s: %w", name, err)
		}
	}
	return path.Join(directory, "module.wasm"), nil
}

// recordSealedComponent binds the loader's exact kernel to its ABI. Generation
// already copies the product store into dist before the AOT manifest walk.
func recordSealedComponent(ctx context.Context, manifest *generation.Manifest, files map[string][]byte) (string, error) {
	if len(manifest.Products) != 1 {
		return "", fmt.Errorf("%w: expected one sealed component, got %d", errNativeProduct, len(manifest.Products))
	}
	var module string
	for _, name := range manifest.Products[0].Modules {
		if err := context.Cause(ctx); err != nil {
			return "", err
		}
		if !strings.HasSuffix(name, ".wasm") {
			continue
		}
		if module != "" {
			return "", fmt.Errorf("%w: sealed component has several WebAssembly modules", errNativeProduct)
		}
		module = name
	}
	if module == "" {
		return "", fmt.Errorf("%w: sealed component has no WebAssembly module", errNativeProduct)
	}
	if err := recordWasm(ctx, module, files); err != nil {
		return "", fmt.Errorf("recording sealed GoScript component: %w", err)
	}
	// Product.Files returns a private copy. Exclude the debug files before
	// the serving store publishes or compresses any member of this generation.
	delete(files, module+".symbols.json")
	delete(files, module+".map")
	return path.Join(gsclient.StoreDirectory, manifest.Generation, module), nil
}

func recordWasm(ctx context.Context, module string, files map[string][]byte) error {
	if err := context.Cause(ctx); err != nil {
		return err
	}
	for _, suffix := range []string{"", ".h", ".imports.json", ".symbols.json"} {
		if len(files[module+suffix]) == 0 {
			return fmt.Errorf("%w: missing %s", errNativeProduct, module+suffix)
		}
	}
	if err := buildcapture.RecordWasmProduct(ctx, buildcapture.WasmProduct{
		Module: files[module], ABIHeader: string(files[module+".h"]), Imports: string(files[module+".imports.json"]),
		Symbols: string(files[module+".symbols.json"]), SourceMap: string(files[module+".map"]),
	}); err != nil {
		return err
	}
	return context.Cause(ctx)
}

// convert maps goscript diagnostics to host-file positions. A diagnostic in another
// file (the synthetic pkc module) is reported at the start of the script.
func convert(request *clientscript.Request, hostFile string, diagnostics []gs.Diagnostic, severity string) []clientscript.Diagnostic {
	converted := make([]clientscript.Diagnostic, 0, len(diagnostics))
	for _, d := range diagnostics {
		item := clientscript.Diagnostic{Severity: severity, Code: d.Code, Message: d.Message, Phase: d.Phase}
		if d.Span.File == hostFile {
			item.Line, item.Column = clientscript.Position(request.HostText, d.Span.Start)
			item.EndLine, item.EndColumn = clientscript.Position(request.HostText, d.Span.End)
		} else {
			item.Line, item.Column = request.ContentLocation.Line, request.ContentLocation.Column
			if d.Span.File != "" {
				item.Message += " (in " + d.Span.File + ")"
			}
		}
		converted = append(converted, item)
	}
	return converted
}

// diagnosticStrings formats diagnostics for the catalogue.
func diagnosticStrings(diagnostics []clientscript.Diagnostic) []string {
	if len(diagnostics) == 0 {
		return nil
	}
	out := make([]string, 0, len(diagnostics))
	for _, d := range diagnostics {
		out = append(out, d.String())
	}
	return out
}

// remarks formats goscript's optimisation remarks for the catalogue.
func remarks(explanation gs.Explanation) []string {
	out := make([]string, 0, min(len(explanation.Remarks), maximumExplainRemarks))
	for _, remark := range explanation.Remarks {
		if len(out) == maximumExplainRemarks {
			break
		}
		state := "skipped"
		if remark.Applied {
			state = "applied"
		}
		out = append(out, fmt.Sprintf("%s %s: %s", remark.Pass, state, remark.Reason))
	}
	sort.Strings(out)
	return out
}

// relative names sourcePath relative to the base directory when it lies under it.
func (b *Backend) relative(sourcePath string) string {
	if b.options.BaseDirectory == "" || !filepath.IsAbs(sourcePath) {
		return sourcePath
	}
	base, err := filepath.Abs(b.options.BaseDirectory)
	if err != nil {
		return sourcePath
	}
	relative, err := filepath.Rel(base, sourcePath)
	if err != nil || strings.HasPrefix(relative, "..") {
		return sourcePath
	}
	return relative
}

// hostFileName turns a source path into a goscript logical file name: relative, with
// forward slashes and no characters goscript rejects.
func hostFileName(sourcePath string) string {
	name := filepath.ToSlash(sourcePath)
	name = strings.TrimLeft(name, "/")
	name = strings.NewReplacer(":", "_", "\\", "/").Replace(name)
	parts := strings.Split(name, "/")
	kept := parts[:0]
	for _, part := range parts {
		if part == "" || part == "." || part == ".." {
			continue
		}
		kept = append(kept, part)
	}
	if len(kept) == 0 {
		return "script.pkc"
	}
	return strings.Join(kept, "/")
}

// sanitise keeps lower-case letters, digits, '-' and '_' (and '/' when slashes is true).
func sanitise(value string, slashes bool) string {
	var b strings.Builder
	for _, r := range strings.ToLower(value) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '-', r == '_':
			b.WriteRune(r)
		case r == '/' && slashes:
			b.WriteRune(r)
		default:
			b.WriteRune('_')
		}
	}
	return strings.Trim(b.String(), "/")
}

// memoKey identifies a compile by its inputs.
func memoKey(request *clientscript.Request, target clientscript.Target, native bool) string {
	hash := sha256.New()
	for _, part := range []string{request.SourcePath, request.HostText, request.Content, request.TagName, request.Kind.String(), string(target), fmt.Sprint(native, request.ContentLocation)} {
		_, _ = hash.Write([]byte(part))
		_, _ = hash.Write([]byte{0})
	}
	return hex.EncodeToString(hash.Sum(nil))
}
