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

package wasm_adapters

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"

	"piko.sh/piko/internal/annotator/annotator_domain"
	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/compiler/compiler_domain"
	"piko.sh/piko/internal/generator/generator_adapters"
	"piko.sh/piko/internal/generator/generator_adapters/driven_code_emitter_go_literal"
	"piko.sh/piko/internal/generator/generator_domain"
	"piko.sh/piko/internal/generator/generator_dto"
	"piko.sh/piko/internal/midend/midend_domain"
	"piko.sh/piko/internal/pagecontract/pagecontract_dto"
	"piko.sh/piko/internal/resolver/resolver_domain"
	"piko.sh/piko/internal/sourceset/sourceset_domain"
	"piko.sh/piko/internal/sourceset/sourceset_dto"
	"piko.sh/piko/internal/wasm/wasm_domain"
	"piko.sh/piko/internal/wasm/wasm_dto"
)

const (
	// modulePathComponents is the number of path parts in a standard Go module path
	// (domain/org/repo).
	modulePathComponents = 3

	// moduleSplitParts is the number of parts to split an import path into when extracting
	// the module path and subpath.
	moduleSplitParts = 4

	// defaultMaxGenerateSourceFiles caps how many source files Generate / DynamicRender will
	// accept in a single call, so the input is bounded before it is walked.
	defaultMaxGenerateSourceFiles = 4096

	// defaultMaxGenerateSourceBytes caps total source bytes per generation request.
	defaultMaxGenerateSourceBytes = 8 * 1024 * 1024

	// defaultMaxGenerateFileBytes caps an individual source file's size before it is fed to
	// the SFC compiler / annotator, so one oversized file is rejected even when the
	// aggregate stays under defaultMaxGenerateSourceBytes.
	defaultMaxGenerateFileBytes = 1 * 1024 * 1024
)

const (
	// errorPositionLineGroup is the submatch index for the line component of
	// errorPositionPattern.
	errorPositionLineGroup = 2

	// errorPositionColumnGroup is the submatch index for the column component of
	// errorPositionPattern.
	errorPositionColumnGroup = 3

	// errorPositionMinMatches is the minimum number of submatches for errorPositionPattern
	// to yield a usable line/column pair.
	errorPositionMinMatches = 4
)

var (
	// errGenerateLimitsExceeded is returned by validateGenerateRequest when caller-supplied
	// sources exceed the adapter's configured limits.
	errGenerateLimitsExceeded = errors.New("generate request exceeds configured limits")

	// errorPositionPattern matches scanner-style file, line and column prefixes.
	errorPositionPattern = regexp.MustCompile(`^([^:]+):(\d+):(\d+)?:?\s*(.*)$`)
)

var (
	_ resolver_domain.ResolverPort = (*inMemoryResolver)(nil)
)

// generatorLimits bounds memory use from caller-supplied source files.
//
// A zero field disables that limit.
type generatorLimits struct {
	// MaxFileCount is the maximum number of entries allowed in request.Sources.
	MaxFileCount int

	// MaxTotalBytes is the maximum aggregate length (in bytes) of all source files in
	// request.Sources combined.
	MaxTotalBytes int

	// MaxFileBytes is the maximum length (in bytes) of any single source file.
	MaxFileBytes int
}

// GeneratorAdapter generates Piko artefacts from in-memory source files.
type GeneratorAdapter struct {
	// stdlibDataGetter retrieves the pre-bundled standard library type information.
	//
	// Returns wasm_domain.StdlibTypes which provides the bundled types.
	// Returns error which reports a load failure.
	stdlibDataGetter func() (wasm_domain.StdlibTypes, error)

	// pkJSEmitter captures compiled client-side JavaScript across Generate calls.
	pkJSEmitter *InMemoryPKJSEmitter

	// pathsConfig holds the resolved path settings.
	pathsConfig generator_domain.GeneratorPathsConfig

	// i18nDefaultLocale is the default locale.
	i18nDefaultLocale string

	// moduleName is the Go module name used for generated code.
	moduleName string

	// limits caps the caller-supplied source map size.
	limits generatorLimits

	// generateMu serialises Generate calls that share an emitter's scripts and generation
	// stamps.
	generateMu sync.Mutex

	// hasConfig indicates whether explicit configuration was provided.
	hasConfig bool
}

// NewGeneratorAdapter creates a new generator adapter with the given options.
//
// Takes opts (...GeneratorAdapterOption) which configure the adapter.
//
// Returns *GeneratorAdapter which is ready to generate code.
func NewGeneratorAdapter(opts ...GeneratorAdapterOption) *GeneratorAdapter {
	a := &GeneratorAdapter{
		moduleName:  "playground",
		pkJSEmitter: NewInMemoryPKJSEmitter(),
		limits: generatorLimits{
			MaxFileCount:  defaultMaxGenerateSourceFiles,
			MaxTotalBytes: defaultMaxGenerateSourceBytes,
			MaxFileBytes:  defaultMaxGenerateFileBytes,
		},
		stdlibDataGetter:  nil,
		pathsConfig:       generator_domain.GeneratorPathsConfig{},
		i18nDefaultLocale: "",
		generateMu:        sync.Mutex{},
		hasConfig:         false,
	}
	for _, opt := range opts {
		opt(a)
	}
	return a
}

var (
	_ wasm_domain.GeneratorPort = (*GeneratorAdapter)(nil)
)

// GeneratorAdapterOption configures a GeneratorAdapter instance.
type GeneratorAdapterOption func(*GeneratorAdapter)

// Generate produces code artefacts from in-memory sources.
//
// Takes request (*wasm_dto.GenerateFromSourcesRequest) which supplies the sources and
// generation settings.
//
// Returns *wasm_dto.GenerateFromSourcesResponse which contains the artefacts and manifest
// or reports a failure.
// Returns error which is always nil.
//
// Concurrency: Calls on one adapter serialise generation to keep client assets separate.
func (a *GeneratorAdapter) Generate(
	ctx context.Context,
	request *wasm_dto.GenerateFromSourcesRequest,
) (*wasm_dto.GenerateFromSourcesResponse, error) {
	if request == nil {
		return a.errorResponse("nil generate request"), nil
	}
	if errResp := validateGenerateRequest(request, a.limits); errResp != nil {
		return errResp, nil
	}

	a.generateMu.Lock()
	defer a.generateMu.Unlock()

	stdlibData, errResp := a.validateAndGetStdlib()
	if errResp != nil {
		return errResp, nil
	}

	moduleName := request.ModuleName
	if moduleName == "" {
		moduleName = a.moduleName
	}

	annotator := NewInMemoryAnnotatorService(request.Sources, moduleName, stdlibData.Packages())

	entryPoints := a.discoverEntryPoints(request.Sources, moduleName)
	if len(entryPoints) == 0 {
		return a.errorResponse("no .pk files found in sources"), nil
	}

	a.pkJSEmitter.Reset()

	fsWriter, generatorService, errResp := a.createGeneratorService(ctx, request, moduleName, annotator)
	if errResp != nil {
		return errResp, nil
	}

	staged, err := generatorService.GenerateProject(ctx, entryPoints)
	if err != nil {
		return a.errorResponse(fmt.Sprintf("generation failed: %v", err)), nil
	}
	if err := applyStagedGeneration(ctx, staged, fsWriter, a.pkJSEmitter); err != nil {
		return a.errorResponse(fmt.Sprintf("applying generation failed: %v", err)), nil
	}
	artefacts, manifest := staged.Artefacts, staged.Manifest

	componentDiagnostics, err := a.compileClientComponents(ctx, request.Sources, moduleName)
	if err != nil {
		return a.errorResponse(fmt.Sprintf("compiling client components cancelled: %v", err)), nil
	}

	response := &wasm_dto.GenerateFromSourcesResponse{
		Success:     true,
		Artefacts:   a.convertArtefacts(artefacts, fsWriter, a.pkJSEmitter, manifest),
		Manifest:    a.convertManifest(manifest),
		Diagnostics: componentDiagnostics,
		Error:       "",
	}

	return response, nil
}

// validateAndGetStdlib loads the standard library types for generation.
//
// Returns wasm_domain.StdlibTypes which supplies the bundled types on success.
// Returns *wasm_dto.GenerateFromSourcesResponse which reports a missing getter, a load
// error or missing types and is nil on success.
func (a *GeneratorAdapter) validateAndGetStdlib() (wasm_domain.StdlibTypes, *wasm_dto.GenerateFromSourcesResponse) {
	if a.stdlibDataGetter == nil {
		return nil, a.errorResponse("generator adapter not configured: stdlib data getter is nil")
	}
	stdlibData, err := a.stdlibDataGetter()
	if err != nil {
		return nil, a.errorResponse(fmt.Sprintf("failed to get stdlib data: %v", err))
	}
	if stdlibData == nil {
		return nil, a.errorResponse("failed to get stdlib data: no standard library types loaded")
	}
	return stdlibData, nil
}

// createGeneratorService creates the generator service with in-memory ports.
//
// Takes request (*wasm_dto.GenerateFromSourcesRequest) which contains the source files
// and configuration for generation.
// Takes moduleName (string) which specifies the Go module name for resolution.
// Takes annotator (annotator_domain.AnnotatorPort) which provides annotation services for
// the coordinator.
//
// Returns *InMemoryFSWriter which captures generated file output.
// Returns generator_domain.GeneratorService which is the configured service.
// Returns *wasm_dto.GenerateFromSourcesResponse which contains any error response, or nil
// on success.
func (a *GeneratorAdapter) createGeneratorService(
	ctx context.Context,
	request *wasm_dto.GenerateFromSourcesRequest,
	moduleName string,
	annotator annotator_domain.AnnotatorPort,
) (*InMemoryFSWriter, generator_domain.GeneratorService, *wasm_dto.GenerateFromSourcesResponse) {
	fsWriter := NewInMemoryFSWriter()
	coordinator := NewInMemoryCoordinator(annotator)

	baseDir := baseDirFor(request, a)

	ports := generator_domain.GeneratorPorts{
		GeneratedFiles:     fsWriter,
		Coordinator:        coordinator,
		Resolver:           newInMemoryResolver(moduleName, baseDir),
		RegisterEmitter:    NewInMemoryRegisterEmitter(),
		CodeEmitterFactory: driven_code_emitter_go_literal.NewEmitterFactory(),
		StaticRenderer:     midend_domain.DisabledStaticRenderer(),
		SVGCatalogue:       midend_domain.DisabledSVGCatalogue(),
		CollectionEmitter:  generator_domain.DisabledCollectionEmitter(),
		SearchIndexEmitter: generator_domain.DisabledSearchIndexEmitter(),
		PKJSEmitter:        a.pkJSEmitter,
		I18nEmitter:        generator_domain.DisabledI18nEmitter(),
		ActionGenerator:    generator_adapters.NewActionGeneratorAdapter(),
		SEOViewTranslator:  generator_domain.DisabledSEOViewTranslator(),
		OutputReuse:        generator_domain.NewAlwaysRegenerate(),
		BaseSandbox:        nil,
		SandboxFactory:     nil,
	}

	pathsConfig := generator_domain.GeneratorPathsConfig{
		BaseDir:        ".",
		PagesSourceDir: "pages",
		E2ESourceDir:   "",
		BaseServePath:  "",
	}
	i18nLocale := ""
	if a.hasConfig {
		pathsConfig = a.pathsConfig
		i18nLocale = a.i18nDefaultLocale
	}

	generatorService, err := generator_domain.NewGeneratorService(pathsConfig, i18nLocale, ports,
		generator_dto.PlaygroundPolicy(),
		generator_domain.WithInMemoryMode(),
	)
	if err != nil {
		return nil, nil, a.errorResponse(fmt.Sprintf("failed to create generator service: %v", err))
	}
	if err := generatorService.EnsureDistPackage(ctx); err != nil {
		return nil, nil, a.errorResponse(fmt.Sprintf("failed to prepare generator output: %v", err))
	}

	return fsWriter, generatorService, nil
}

// errorResponse creates a failed response with the given error message.
//
// Takes message (string) which provides the error message to include.
//
// Returns *wasm_dto.GenerateFromSourcesResponse which contains the failure status and
// error message.
func (*GeneratorAdapter) errorResponse(message string) *wasm_dto.GenerateFromSourcesResponse {
	return &wasm_dto.GenerateFromSourcesResponse{
		Success:     false,
		Error:       message,
		Manifest:    nil,
		Artefacts:   nil,
		Diagnostics: nil,
	}
}

// discoverEntryPoints finds the .pk source files to generate.
//
// Takes sources (map[string]string) which contains the source files to scan.
// Takes moduleName (string) which is the prefix for fully-qualified paths.
//
// Returns []annotator_dto.EntryPoint which contains the discovered entry points with
// their paths and page status.
func (*GeneratorAdapter) discoverEntryPoints(sources map[string]string, moduleName string) []annotator_dto.EntryPoint {
	entryPoints := make([]annotator_dto.EntryPoint, 0, len(sources))

	for sourcePath := range sources {
		if !strings.HasSuffix(sourcePath, ".pk") {
			continue
		}

		entryPoints = append(entryPoints, newSourceEntryPoint(moduleName, sourcePath))
	}

	return entryPoints
}

// compileClientComponents compiles .pkc files into custom-element classes with the SFC
// compiler.
//
// Component failures and missing generated JavaScript are reported as diagnostics.
// Cancellation is checked between components.
//
// Takes sources (map[string]string) which contains every source file the playground sent.
// Takes moduleName (string) which the SFC compiler uses to resolve "@/" alias paths in
// component imports.
//
// Returns []wasm_dto.Diagnostic with one entry per failed or empty component compile.
// Returns error only when ctx is cancelled mid-run (the partial diagnostic list is still
// returned alongside).
func (a *GeneratorAdapter) compileClientComponents(
	ctx context.Context,
	sources map[string]string,
	moduleName string,
) ([]wasm_dto.Diagnostic, error) {
	var diagnostics []wasm_dto.Diagnostic
	sfcCompiler := compiler_domain.NewSFCCompiler(moduleName, nil)

	for sourcePath, content := range sources {
		if err := ctx.Err(); err != nil {
			return diagnostics, fmt.Errorf("compileClientComponents cancelled: %w", err)
		}
		if !strings.HasSuffix(sourcePath, ".pkc") {
			continue
		}
		diagnostics = append(diagnostics, a.compileSingleClientComponent(ctx, sfcCompiler, sourcePath, content)...)
	}
	return diagnostics, nil
}

// compileSingleClientComponent runs one .pkc through the SFC compiler and stores its
// output in the emitter.
//
// Takes sfcCompiler (compiler_domain.SFCCompiler) which compiles the SFC.
// Takes sourcePath (string) which is the user-supplied source key.
// Takes content (string) which is the user-supplied raw .pkc text.
//
// Returns []wasm_dto.Diagnostic which is the per-component diagnostic stream
// (compiler-internal warnings plus this layer's own findings).
func (a *GeneratorAdapter) compileSingleClientComponent(
	ctx context.Context,
	sfcCompiler compiler_domain.SFCCompiler,
	sourcePath, content string,
) []wasm_dto.Diagnostic {
	artefact, err := sfcCompiler.CompileSFC(ctx, sourcePath, []byte(content))
	if err != nil {
		return []wasm_dto.Diagnostic{{
			Severity: "error",
			Message:  fmt.Sprintf("compiling component %s: %v", sourcePath, err),
			Location: locationFromError(err, sourcePath),
			Code:     "",
		}}
	}
	if artefact == nil || artefact.BaseJSPath == "" {
		return []wasm_dto.Diagnostic{{
			Severity: "warning",
			Message:  fmt.Sprintf("component %s produced no JavaScript artefact", sourcePath),
			Location: wasm_dto.Location{FilePath: sourcePath, Line: 0, Column: 0},
			Code:     "",
		}}
	}
	outputJS, ok := artefact.Files[artefact.BaseJSPath]
	if !ok || outputJS == "" {
		return []wasm_dto.Diagnostic{{
			Severity: "warning",
			Message:  fmt.Sprintf("component %s compiled but emitted empty JS body", sourcePath),
			Location: wasm_dto.Location{FilePath: sourcePath, Line: 0, Column: 0},
			Code:     "",
		}}
	}

	emitterPath := strings.TrimSuffix(sourcePath, ".pkc")
	artefactID := path.Join("pk-js", emitterPath) + ".js"
	if err := a.pkJSEmitter.Put(artefactID, outputJS); err != nil {
		return []wasm_dto.Diagnostic{{
			Severity: "error",
			Message:  fmt.Sprintf("rejecting component artefact id for %s: %v", sourcePath, err),
			Location: wasm_dto.Location{FilePath: sourcePath, Line: 0, Column: 0},
			Code:     "",
		}}
	}

	diagnostics := make([]wasm_dto.Diagnostic, 0, len(artefact.Diagnostics))
	for _, compilerDiagnostic := range artefact.Diagnostics {
		diagnostics = append(diagnostics, wasm_dto.Diagnostic{
			Severity: compilerDiagnostic.Severity,
			Message:  compilerDiagnostic.Message,
			Location: wasm_dto.Location{FilePath: sourcePath, Line: compilerDiagnostic.Line, Column: compilerDiagnostic.Column},
			Code:     compilerDiagnostic.Code,
		})
	}
	return diagnostics
}

// convertArtefacts combines generated Go, in-memory files and client JavaScript as WASM
// DTOs.
//
// Takes artefacts ([]*generator_domain.EmittedComponent) which contains the generated Go
// output.
// Takes fsWriter (*InMemoryFSWriter) which holds files written by register and manifest
// emitters.
// Takes pkJSEmitter (*InMemoryPKJSEmitter) which holds client JavaScript, or nil when
// absent.
// Takes manifest (*pagecontract_dto.Manifest) which maps package identities to source
// paths.
//
// Returns []wasm_dto.GeneratedArtefact which combines outputs without duplicate paths.
func (*GeneratorAdapter) convertArtefacts(
	artefacts []*generator_domain.EmittedComponent,
	fsWriter *InMemoryFSWriter,
	pkJSEmitter *InMemoryPKJSEmitter,
	manifest *pagecontract_dto.Manifest,
) []wasm_dto.GeneratedArtefact {
	totalCapacity := len(artefacts) + len(fsWriter.GetWrittenFiles())
	if pkJSEmitter != nil {
		totalCapacity += len(pkJSEmitter.GetArtefacts())
	}
	result := make([]wasm_dto.GeneratedArtefact, 0, totalCapacity)
	seen := make(map[string]struct{}, totalCapacity)

	sources := manifestSourcePaths(manifest)

	for _, artefact := range artefacts {
		result = append(result, convertGeneratedArtefact(artefact, sources))
		seen[artefact.SuggestedPath] = struct{}{}
	}

	for filePath, content := range fsWriter.GetWrittenFiles() {
		if _, found := seen[filePath]; found {
			continue
		}

		artefactType := determineArtefactType(filePath)
		result = append(result, wasm_dto.GeneratedArtefact{
			Path:       filePath,
			Content:    string(content),
			Type:       artefactType,
			SourcePath: "",
		})
		seen[filePath] = struct{}{}
	}

	if pkJSEmitter != nil {
		for filePath, content := range pkJSEmitter.GetArtefacts() {
			if _, found := seen[filePath]; found {
				continue
			}
			result = append(result, wasm_dto.GeneratedArtefact{
				Path:       filePath,
				Content:    content,
				Type:       wasm_dto.ArtefactTypeJS,
				SourcePath: "",
			})
			seen[filePath] = struct{}{}
		}
	}

	return result
}

// convertManifest converts a generator manifest to the WASM DTO format.
//
// Takes manifest (*pagecontract_dto.Manifest) which is the source manifest to convert.
//
// Returns *wasm_dto.GeneratedManifest which contains the converted manifest data, or nil
// if the input is nil.
func (*GeneratorAdapter) convertManifest(manifest *pagecontract_dto.Manifest) *wasm_dto.GeneratedManifest {
	if manifest == nil {
		return nil
	}

	result := &wasm_dto.GeneratedManifest{
		Pages:    maps.Clone(manifest.Pages),
		Partials: make(map[string]wasm_dto.ManifestPartialEntry),
	}

	for id, partial := range manifest.Partials {
		result.Partials[id] = wasm_dto.ManifestPartialEntry{
			PackagePath:   partial.PackagePath,
			SourcePath:    partial.OriginalSourcePath,
			JSArtefactID:  partial.JSArtefactID,
			StyleBlock:    partial.StyleBlock,
			PropsTypeName: "",
			HasProps:      false,
		}
	}

	return result
}

// inMemoryResolver provides path resolution for in-memory file systems.
type inMemoryResolver struct {
	// moduleName is the Go module path used to resolve import paths.
	moduleName string

	// baseDir is the base directory path, empty for in-memory resolution.
	baseDir string
}

// DetectLocalModule is a no-op for in-memory resolver.
//
// Returns error which is nil.
func (*inMemoryResolver) DetectLocalModule(_ context.Context) error {
	return nil
}

// GetModuleName returns the module name.
//
// Returns string which is the module name for this resolver.
func (r *inMemoryResolver) GetModuleName() string {
	return r.moduleName
}

// GetBaseDir returns the base directory (empty for in-memory).
//
// Returns string which is the base directory path, or empty if in-memory.
func (r *inMemoryResolver) GetBaseDir() string {
	return r.baseDir
}

// ResolvePKPath resolves a Piko component import path to an absolute path.
//
// Takes importPath (string) which is the import path to resolve.
//
// Returns string which is the resolved path with module prefix removed.
// Returns error which is always nil for this resolver.
func (r *inMemoryResolver) ResolvePKPath(_ context.Context, importPath string, _ string) (string, error) {
	clean := filepath.ToSlash(filepath.Clean(importPath))

	if trimmed, ok := strings.CutPrefix(clean, "@/"); ok {
		clean = trimmed
	}

	if trimmed, ok := strings.CutPrefix(clean, r.moduleName+"/"); ok {
		clean = trimmed
	}

	return clean, nil
}

// ResolveCSSPath resolves a CSS import path.
//
// Takes importPath (string) which is the path to resolve.
// Takes containingDir (string) which is the directory containing the import.
//
// Returns string which is the resolved path.
// Returns error when resolution fails.
func (*inMemoryResolver) ResolveCSSPath(_ context.Context, importPath string, containingDir string) (string, error) {
	clean := filepath.ToSlash(filepath.Clean(importPath))

	if trimmed, ok := strings.CutPrefix(clean, "@/"); ok {
		return trimmed, nil
	}

	if strings.HasPrefix(clean, "./") || strings.HasPrefix(clean, "../") {
		return filepath.ToSlash(filepath.Join(containingDir, clean)), nil
	}

	return clean, nil
}

// ResolveAssetPath resolves an asset path.
//
// Takes importPath (string) which is the asset import path to resolve.
//
// Returns string which is the resolved asset path.
// Returns error which is always nil for this resolver.
func (r *inMemoryResolver) ResolveAssetPath(_ context.Context, importPath string, _ string) (string, error) {
	clean := filepath.ToSlash(filepath.Clean(importPath))

	if trimmed, ok := strings.CutPrefix(clean, "@/"); ok {
		return trimmed, nil
	}

	if trimmed, ok := strings.CutPrefix(clean, r.moduleName+"/"); ok {
		return trimmed, nil
	}

	return clean, nil
}

// ConvertEntryPointPathToManifestKey converts a module-absolute path to a
// project-relative key.
//
// Takes entryPointPath (string) which is the module-absolute path to convert.
//
// Returns string which is the project-relative key with the module name prefix removed,
// or the original path if no prefix was present.
func (r *inMemoryResolver) ConvertEntryPointPathToManifestKey(entryPointPath string) string {
	if trimmed, ok := strings.CutPrefix(entryPointPath, r.moduleName+"/"); ok {
		return trimmed
	}
	return entryPointPath
}

// GetModuleDir rejects module directory lookups on the in-memory resolver.
//
// Takes modulePath (string) which identifies the module in the error.
//
// Returns string which is always empty.
// Returns error which reports that module directories are unavailable.
func (*inMemoryResolver) GetModuleDir(_ context.Context, modulePath string) (string, error) {
	return "", fmt.Errorf("external module %q not available in in-memory resolver", modulePath)
}

// FindModuleBoundary splits an import path into module and subpath.
//
// Takes importPath (string) which is the import path to split.
//
// Returns modulePath (string) which is the module portion of the path.
// Returns subpath (string) which is the path within the module.
// Returns err (error) when given an absolute path, and nil otherwise for this resolver.
func (r *inMemoryResolver) FindModuleBoundary(_ context.Context, importPath string) (modulePath, subpath string, err error) {
	if filepath.IsAbs(importPath) {
		return "", "", fmt.Errorf("in-memory resolver does not support absolute path %q", importPath)
	}

	if sub, ok := strings.CutPrefix(importPath, r.moduleName+"/"); ok {
		return r.moduleName, sub, nil
	}

	parts := strings.SplitN(importPath, "/", moduleSplitParts)
	if len(parts) >= modulePathComponents {
		modPath := strings.Join(parts[:modulePathComponents], "/")
		sub := ""
		if len(parts) > modulePathComponents {
			sub = parts[modulePathComponents]
		}
		return modPath, sub, nil
	}

	return importPath, "", nil
}

// parsePositiveInt returns the integer value of s, or an error when s is non-positive or
// unparseable.
//
// Takes s (string) which is the captured digit run.
//
// Returns int which is the parsed positive integer.
// Returns error when s is not a positive base-10 integer.
func parsePositiveInt(s string) (int, error) {
	if s == "" {
		return 0, errors.New("empty integer")
	}
	value, err := strconv.Atoi(s)
	if err != nil {
		return 0, err
	}
	if value <= 0 {
		return 0, fmt.Errorf("non-positive integer %d", value)
	}
	return value, nil
}

// validateGenerateRequest enforces caller-supplied limits.
//
// Takes request (*wasm_dto.GenerateFromSourcesRequest) which is the request to validate.
// Takes limits (generatorLimits) which configures the caps.
//
// Returns *wasm_dto.GenerateFromSourcesResponse which is non-nil when a limit is
// exceeded.
func validateGenerateRequest(request *wasm_dto.GenerateFromSourcesRequest, limits generatorLimits) *wasm_dto.GenerateFromSourcesResponse {
	fileCount := len(request.Sources)
	if fileCount == 0 {
		return nil
	}
	if limits.MaxFileCount > 0 && fileCount > limits.MaxFileCount {
		return &wasm_dto.GenerateFromSourcesResponse{
			Success: false,
			Error: fmt.Sprintf("%v: %d source files exceeds limit %d",
				errGenerateLimitsExceeded, fileCount, limits.MaxFileCount),
			Manifest:    nil,
			Artefacts:   nil,
			Diagnostics: nil,
		}
	}
	totalBytes := 0
	for filePath, content := range request.Sources {
		size := len(content)
		if limits.MaxFileBytes > 0 && size > limits.MaxFileBytes {
			return &wasm_dto.GenerateFromSourcesResponse{
				Success: false,
				Error: fmt.Sprintf("%v: source %s size %d exceeds per-file limit %d",
					errGenerateLimitsExceeded, filePath, size, limits.MaxFileBytes),
				Manifest:    nil,
				Artefacts:   nil,
				Diagnostics: nil,
			}
		}
		totalBytes += size
		if limits.MaxTotalBytes > 0 && totalBytes > limits.MaxTotalBytes {
			return &wasm_dto.GenerateFromSourcesResponse{
				Success: false,
				Error: fmt.Sprintf("%v: aggregate source size exceeds limit %d",
					errGenerateLimitsExceeded, limits.MaxTotalBytes),
				Manifest:    nil,
				Artefacts:   nil,
				Diagnostics: nil,
			}
		}
	}
	return nil
}

// locationFromError finds a parser location or a "file:line:col" prefix in an error.
//
// Takes err (error) which is the error returned from CompileSFC.
// Takes sourcePath (string) which is used as the FilePath of the location.
//
// Returns wasm_dto.Location which contains the source path and any available position.
func locationFromError(err error, sourcePath string) wasm_dto.Location {
	location := wasm_dto.Location{FilePath: sourcePath, Line: 0, Column: 0}
	if err == nil {
		return location
	}

	message := err.Error()
	if matches := errorPositionPattern.FindStringSubmatch(message); len(matches) >= errorPositionMinMatches {
		if line, parseErr := parsePositiveInt(matches[errorPositionLineGroup]); parseErr == nil {
			location.Line = line
		}
		if column, parseErr := parsePositiveInt(matches[errorPositionColumnGroup]); parseErr == nil {
			location.Column = column
		}
	}
	return location
}

// convertGeneratedArtefact converts one generated Go artefact, typing it by its component
// and linking it to the component's source file.
//
// Takes artefact (*generator_domain.EmittedComponent) which is the generated file.
// Takes sources (map[string]string) which maps Go package paths to source paths.
//
// Returns wasm_dto.GeneratedArtefact which is the converted artefact.
func convertGeneratedArtefact(artefact *generator_domain.EmittedComponent, sources map[string]string) wasm_dto.GeneratedArtefact {
	artefactType := wasm_dto.ArtefactTypePartial
	sourcePath := ""
	if component := artefact.Component; component != nil {
		sourcePath = sources[component.CanonicalGoPackagePath]
		if component.IsPage {
			artefactType = wasm_dto.ArtefactTypePage
		}
	}
	return wasm_dto.GeneratedArtefact{
		Path:       artefact.SuggestedPath,
		Content:    string(artefact.Content),
		Type:       artefactType,
		SourcePath: sourcePath,
	}
}

// WithStdlibDataGetter selects the source of standard library types for generation.
//
// Takes getter (func() (wasm_domain.StdlibTypes, error)) which loads the types.
//
// Returns GeneratorAdapterOption which installs the getter.
func WithStdlibDataGetter(getter func() (wasm_domain.StdlibTypes, error)) GeneratorAdapterOption {
	return func(a *GeneratorAdapter) {
		a.stdlibDataGetter = getter
	}
}

// WithGeneratorConfig sets the generator configuration for the adapter.
//
// Takes pathsConfig (generator_domain.GeneratorPathsConfig) which provides path settings.
// Takes i18nDefaultLocale (string) which specifies the default locale.
//
// Returns GeneratorAdapterOption which configures the adapter with the given settings.
func WithGeneratorConfig(pathsConfig generator_domain.GeneratorPathsConfig, i18nDefaultLocale string) GeneratorAdapterOption {
	return func(a *GeneratorAdapter) {
		a.pathsConfig = pathsConfig
		a.i18nDefaultLocale = i18nDefaultLocale
		a.hasConfig = true
	}
}

// WithModuleName sets the Go module name for generated code.
//
// Takes moduleName (string) which is the module name to use.
//
// Returns GeneratorAdapterOption which configures the adapter.
func WithModuleName(moduleName string) GeneratorAdapterOption {
	return func(a *GeneratorAdapter) {
		a.moduleName = moduleName
	}
}

// WithGeneratorLimits overrides the default per-call caps.
//
// Pass zero for any limit to disable it.
//
// Takes maxFileCount (int) which caps len(request.Sources).
// Takes maxTotalBytes (int) which caps the aggregate byte size of every source file.
// Takes maxFileBytes (int) which caps any single source file's byte size.
//
// Returns GeneratorAdapterOption which configures the adapter.
func WithGeneratorLimits(maxFileCount, maxTotalBytes, maxFileBytes int) GeneratorAdapterOption {
	return func(a *GeneratorAdapter) {
		a.limits = generatorLimits{
			MaxFileCount:  maxFileCount,
			MaxTotalBytes: maxTotalBytes,
			MaxFileBytes:  maxFileBytes,
		}
	}
}

// determineArtefactType guesses the artefact type from the file path.
//
// Takes filePath (string) which is the file path to analyse.
//
// Returns wasm_dto.ArtefactType which is the guessed type based on path patterns,
// defaulting to ArtefactTypePage if no pattern matches.
func determineArtefactType(filePath string) wasm_dto.ArtefactType {
	switch {
	case strings.Contains(filePath, "/pages/"):
		return wasm_dto.ArtefactTypePage
	case strings.Contains(filePath, "/partials/"):
		return wasm_dto.ArtefactTypePartial
	case strings.Contains(filePath, "/actions/"):
		return wasm_dto.ArtefactTypeAction
	case strings.HasSuffix(filePath, ".js"):
		return wasm_dto.ArtefactTypeJS
	case strings.HasSuffix(filePath, ".ts"):
		return wasm_dto.ArtefactTypeTypeScript
	case strings.Contains(filePath, "register"):
		return wasm_dto.ArtefactTypeRegister
	case strings.Contains(filePath, "manifest"):
		return wasm_dto.ArtefactTypeManifest
	default:
		return wasm_dto.ArtefactTypePage
	}
}

// newInMemoryResolver creates a resolver for in-memory generation.
//
// Takes moduleName (string) which specifies the Go module name.
// Takes baseDir (string) which specifies the base directory for resolution.
//
// Returns *inMemoryResolver which is the configured resolver ready for use.
func newInMemoryResolver(moduleName string, baseDir string) *inMemoryResolver {
	return &inMemoryResolver{
		moduleName: moduleName,
		baseDir:    baseDir,
	}
}

// newSourceEntryPoint classifies a playground source using the project layout.
//
// An unrecognised .pk file or invalid error-page name falls back to a private, non-page
// entry point.
//
// Takes moduleName (string) which prefixes the entry point path.
// Takes sourcePath (string) which is the source file's path within the module.
//
// Returns annotator_dto.EntryPoint which describes the source file.
func newSourceEntryPoint(moduleName, sourcePath string) annotator_dto.EntryPoint {
	entryPoint, _, ok, err := playgroundClassifier(moduleName).Classify(sourcePath)
	if ok && err == nil {
		return entryPoint
	}
	unplaced := annotator_dto.EntryPoint{}
	unplaced.Path = moduleName + "/" + sourcePath
	return unplaced
}

// playgroundClassifier classifies playground sources under the default project layout.
//
// Takes moduleName (string) which prefixes entry point paths.
//
// Returns *sourceset_domain.Classifier which classifies playground files.
func playgroundClassifier(moduleName string) *sourceset_domain.Classifier {
	return sourceset_domain.NewClassifier(sourceset_dto.DefaultLayout("", moduleName))
}

// manifestSourcePaths maps component package paths to the manifest's source paths.
//
// Package paths identify artefacts even when the manifest and output lists differ in
// order.
//
// Takes manifest (*pagecontract_dto.Manifest) which lists the pages, partials, emails,
// PDFs and error pages, or nil.
//
// Returns map[string]string which maps package paths to source paths.
func manifestSourcePaths(manifest *pagecontract_dto.Manifest) map[string]string {
	sources := make(map[string]string)
	if manifest == nil {
		return sources
	}
	for key := range manifest.Pages {
		page := manifest.Pages[key]
		sources[page.PackagePath] = page.OriginalSourcePath
	}
	for key := range manifest.Partials {
		partial := manifest.Partials[key]
		sources[partial.PackagePath] = partial.OriginalSourcePath
	}
	for key := range manifest.Emails {
		email := manifest.Emails[key]
		sources[email.PackagePath] = email.OriginalSourcePath
	}
	for key := range manifest.Pdfs {
		pdf := manifest.Pdfs[key]
		sources[pdf.PackagePath] = pdf.OriginalSourcePath
	}
	for key := range manifest.ErrorPages {
		errorPage := manifest.ErrorPages[key]
		sources[errorPage.PackagePath] = errorPage.OriginalSourcePath
	}
	return sources
}

// baseDirFor selects the request's project root, falling back to the adapter's root.
//
// Takes request (*wasm_dto.GenerateFromSourcesRequest) which may name a base directory.
// Takes adapter (*GeneratorAdapter) which may carry a configured base directory.
//
// Returns string which is the base directory, or empty when neither names one.
func baseDirFor(request *wasm_dto.GenerateFromSourcesRequest, adapter *GeneratorAdapter) string {
	if request.BaseDir == "" && adapter.hasConfig {
		return adapter.pathsConfig.BaseDir
	}
	return request.BaseDir
}

// applyStagedGeneration stores support files and compiled client scripts in memory.
//
// Takes staged (*generator_domain.StagedGeneration) which is the generation to apply.
// Takes fsWriter (*InMemoryFSWriter) which receives the support files.
// Takes scripts (*InMemoryPKJSEmitter) which receives the client scripts.
//
// Returns error when a file cannot be kept or the scripts cannot be stored.
func applyStagedGeneration(
	ctx context.Context,
	staged *generator_domain.StagedGeneration,
	fsWriter *InMemoryFSWriter,
	scripts *InMemoryPKJSEmitter,
) error {
	for _, file := range staged.Files {
		if err := fsWriter.WriteFile(ctx, file.Path, file.Content); err != nil {
			return fmt.Errorf("keeping %s: %w", file.Path, err)
		}
	}
	return scripts.StoreScripts(ctx, staged.Generation, staged.Scripts)
}
