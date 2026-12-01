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

package bootstrap

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"runtime/debug"
	"time"

	"golang.org/x/sync/errgroup"
	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/generator/generator_adapters"
	"piko.sh/piko/internal/generator/generator_domain"
	"piko.sh/piko/internal/generator/generator_dto"
	"piko.sh/piko/internal/lifecycle/lifecycle_adapters"
	"piko.sh/piko/internal/lifecycle/lifecycle_domain"
	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/piko/internal/sqldb/sqldb_adapters/generated_writer"
	"piko.sh/piko/internal/sqldb/sqldb_dto"
	"piko.sh/safedisk"
)

const (
	// GenerateModeManifest is the generate mode that creates a manifest file.
	GenerateModeManifest = "manifest"

	// GenerateModeAll is the run mode that creates all build outputs.
	GenerateModeAll = "all"

	// GenerateModeSQL is the generate mode that runs the querier code generator against all
	// registered databases, producing typed Go query methods from SQL files.
	GenerateModeSQL = "sql"

	// GenerateModeAssets is the generate mode that runs annotation to discover
	// template-derived asset requirements (image sizes, densities, formats), then builds
	// static assets. Code emission and formatting are skipped.
	GenerateModeAssets = "assets"

	// generatedFilePerms is the file permission for generated source files.
	generatedFilePerms = 0o600

	// buildGCPercent is the GOGC percentage used during builds to reduce GC pressure at the
	// cost of higher peak memory.
	buildGCPercent = 500

	// buildMemoryLimitBytes is the soft memory limit applied while a build runs, so the
	// raised GOGC does not let the heap grow without bound.
	buildMemoryLimitBytes = 512 << 20
)

var (
	// errNoPagesFound is a checkable error for when no entry points are found.
	errNoPagesFound = errors.New("no pages found in configured directory")
)

// buildOperation holds the state and logic for a single build run.
type buildOperation struct {
	// container provides access to services through dependency injection.
	container *Container

	// manifest holds the generated build manifest for writing to disk.
	manifest *generator_dto.Manifest

	// runMode specifies which build mode to use, such as "all" for full builds.
	runMode string

	// entryPoints holds the pages and emails found during discovery.
	entryPoints []annotator_dto.EntryPoint

	// artefacts holds the generated Go source files.
	artefacts []*generator_dto.GeneratedArtefact

	// sqlQueryCount tracks how many SQL queries had Go code generated.
	sqlQueryCount int
}

// execute runs the build steps in order.
//
// The exact steps depend on runMode:
//   - GenerateModeSQL: generates SQL only, then returns.
//   - GenerateModeAssets: initialises the orchestrator, discovers entry points, runs
//     annotation (no code emission), feeds asset requirements to the pipeline, then
//     builds static assets.
//   - GenerateModeAll: generates SQL, initialises the orchestrator, discovers entry
//     points, runs annotation, then runs code emission and asset building in parallel.
//   - GenerateModeManifest: discovers entry points, generates and writes artefacts (no
//     SQL, no assets).
//
// Returns error when any step fails.
func (op *buildOperation) execute(ctx context.Context) error {
	ctx, l := logger_domain.From(ctx, log)
	l.Notice("Starting Piko project build...", logger_domain.String("mode", op.runMode))

	if op.runMode == GenerateModeSQL {
		return op.generateSQL(ctx)
	}

	if err := op.prepareForDiscovery(ctx); err != nil {
		return err
	}

	found, err := op.discoverEntryPointsWithFallback(ctx)
	if err != nil {
		return err
	}
	if !found {
		return nil
	}

	switch op.runMode {
	case GenerateModeAssets:
		if err := op.runAnnotationAndBuildAssets(ctx); err != nil {
			return fmt.Errorf("annotation and asset build: %w", err)
		}
		return nil
	case GenerateModeAll:
		return op.runAnnotationEmitAndBuildAssets(ctx)
	case GenerateModeManifest:
		return op.generateAndWriteArtefacts(ctx)
	default:
		return fmt.Errorf("unsupported generate mode %q", op.runMode)
	}
}

// prepareForDiscovery runs any mode-specific setup that must happen before entry-point
// discovery. For GenerateModeAll it generates SQL first; for modes that need the asset
// pipeline it initialises the orchestrator.
//
// Returns error when SQL generation or orchestrator initialisation fails.
func (op *buildOperation) prepareForDiscovery(ctx context.Context) error {
	if op.runMode == GenerateModeAll {
		if err := op.generateSQL(ctx); err != nil {
			return fmt.Errorf("generating SQL: %w", err)
		}
	}

	if op.runMode == GenerateModeAll || op.runMode == GenerateModeAssets {
		if err := op.initialiseOrchestratorEarly(ctx); err != nil {
			return fmt.Errorf("initialising orchestrator early: %w", err)
		}
	}

	return nil
}

// discoverEntryPointsWithFallback discovers entry points and handles the "no pages found"
// case. It returns found=true when pages were discovered and the caller should continue;
// found=false means the build is complete.
//
// Returns found (bool) which is true when pages were discovered and the caller should
// continue.
// Returns err (error) when discovery fails for a reason other than no pages found.
func (op *buildOperation) discoverEntryPointsWithFallback(ctx context.Context) (found bool, err error) {
	ctx, l := logger_domain.From(ctx, log)

	if err := op.discoverEntryPoints(ctx); err != nil {
		if !errors.Is(err, errNoPagesFound) {
			return false, fmt.Errorf("failed during discovery phase: %w", err)
		}
		if op.runMode == GenerateModeAssets {
			return false, op.buildStaticAssets(ctx)
		}
		l.Notice("No pages found. Build is complete with nothing to do.")
		return false, nil
	}
	l.Internal("Pages found for compilation", logger_domain.Int("page_count", len(op.entryPoints)))
	return true, nil
}

// generateAndWriteArtefacts runs code generation, writes the output files and manifest,
// and prints the build summary.
//
// Returns error when any generation or write step fails.
func (op *buildOperation) generateAndWriteArtefacts(ctx context.Context) error {
	ctx, l := logger_domain.From(ctx, log)

	genStart := time.Now()
	if err := op.runGeneration(ctx); err != nil {
		return fmt.Errorf("running generation: %w", err)
	}
	genDuration := time.Since(genStart)

	if err := op.writeArtefacts(ctx); err != nil {
		return fmt.Errorf("writing artefacts: %w", err)
	}

	if err := op.writeManifest(ctx); err != nil {
		return fmt.Errorf("writing manifest: %w", err)
	}

	genSummary := lifecycle_adapters.FormatGeneratorSummary(&lifecycle_adapters.GeneratorResult{
		Pages:      len(op.manifest.Pages),
		Partials:   len(op.manifest.Partials),
		Emails:     len(op.manifest.Emails),
		PDFs:       len(op.manifest.Pdfs),
		SQLQueries: op.sqlQueryCount,
		Artefacts:  len(op.artefacts),
		Duration:   genDuration,
	})
	_, _ = fmt.Fprint(os.Stderr, genSummary)

	l.Internal("Build successful",
		logger_domain.Int("artefact_count", len(op.artefacts)),
		logger_domain.String("dist_dir", distDirName))

	return nil
}

// initialiseOrchestratorEarly initialises the orchestrator service early in the build
// process.
//
// This is critical for 'all' mode because the orchestrator's event bridge must be
// subscribed to artefact events before any artefacts are created during generation.
// Without this, events published during runGeneration would have no subscribers.
//
// Returns error when the orchestrator service fails to initialise.
func (op *buildOperation) initialiseOrchestratorEarly(ctx context.Context) error {
	_, l := logger_domain.From(ctx, log)
	l.Internal("Initialising orchestrator early for static asset processing...")
	_, err := op.container.GetOrchestratorService()
	if err != nil {
		return fmt.Errorf("failed to initialise orchestrator service: %w", err)
	}
	l.Internal("Orchestrator subscriptions established, ready for artefact events")
	return nil
}

// runAnnotationAndBuildAssets runs annotation to discover template-derived asset
// requirements, feeds them to the asset pipeline, then builds all static assets. This is
// the core of GenerateModeAssets: it gives the asset pipeline the FinalAssetManifest
// (image sizes, densities, formats extracted from templates) without running the
// expensive code emission and formatting steps.
//
// Returns error when annotation or asset building fails.
func (op *buildOperation) runAnnotationAndBuildAssets(ctx context.Context) error {
	generatorService, err := op.container.GetGeneratorService()
	if err != nil {
		return fmt.Errorf("getting generator service: %w", err)
	}

	annotationResult, err := generatorService.AnnotateProject(ctx, op.entryPoints)
	if err != nil {
		return fmt.Errorf("running annotation: %w", err)
	}

	if err := op.processAnnotationForAssets(ctx, annotationResult); err != nil {
		return fmt.Errorf("processing annotation for assets: %w", err)
	}

	return op.buildStaticAssets(ctx)
}

// processAnnotationForAssets feeds the annotation result's FinalAssetManifest to the
// asset pipeline so template-derived transformation profiles (image sizes, densities,
// formats) are registered before the filesystem walk.
//
// Takes annotationResult (*annotator_dto.ProjectAnnotationResult) which contains the
// FinalAssetManifest from template analysis.
//
// Returns error when the registry service cannot be obtained or processing fails.
func (op *buildOperation) processAnnotationForAssets(
	ctx context.Context,
	annotationResult *annotator_dto.ProjectAnnotationResult,
) error {
	pipeline, err := op.container.newAssetPipeline(ctx)
	if err != nil {
		return err
	}
	return pipeline.ProcessBuildResult(ctx, annotationResult)
}

// runAnnotationEmitAndBuildAssets runs annotation first, then fans out code emission
// (with artefact writing) and asset building in parallel. This is the GenerateModeAll
// fast path: the expensive code formatting in EmitProject runs concurrently with image
// processing and other asset tasks.
//
// Returns error when annotation, emission, or asset building fails.
func (op *buildOperation) runAnnotationEmitAndBuildAssets(ctx context.Context) error {
	generatorService, err := op.container.GetGeneratorService()
	if err != nil {
		return fmt.Errorf("getting generator service: %w", err)
	}

	totalStart := time.Now()

	annotationResult, err := generatorService.AnnotateProject(ctx, op.entryPoints)
	if err != nil {
		return fmt.Errorf("running annotation: %w", err)
	}
	annotationDuration := time.Since(totalStart)

	var genDuration time.Duration
	var buildResult *lifecycle_domain.BuildResult

	g, gctx := errgroup.WithContext(ctx)

	emitted := make(chan struct{})

	g.Go(func() error {
		defer close(emitted)
		var legErr error
		genDuration, legErr = op.runEmissionLeg(gctx, generatorService, annotationResult)
		return legErr
	})

	g.Go(func() error {
		var legErr error
		buildResult, legErr = op.runAssetLeg(gctx, annotationResult, emitted)
		return legErr
	})

	if waitErr := g.Wait(); waitErr != nil {
		return waitErr
	}
	totalDuration := time.Since(totalStart)

	summary := lifecycle_adapters.FormatCombinedSummary(
		&lifecycle_adapters.GeneratorResult{
			Pages:      len(op.manifest.Pages),
			Partials:   len(op.manifest.Partials),
			Emails:     len(op.manifest.Emails),
			PDFs:       len(op.manifest.Pdfs),
			SQLQueries: op.sqlQueryCount,
			Artefacts:  len(op.artefacts),
			Duration:   genDuration,
		},
		buildResult,
		annotationDuration,
		totalDuration,
	)
	_, _ = fmt.Fprint(os.Stderr, summary)

	if buildResult != nil && buildResult.HasFailures() {
		return fmt.Errorf("%w: %s", lifecycle_domain.ErrBuildHasFailures, buildResult.FailureSummary())
	}
	return nil
}

// runEmissionLeg runs code emission, artefact writes, and manifest writing. It is the
// first leg of the parallel GenerateModeAll build.
//
// Takes generatorService (generator_domain.GeneratorService) which drives code emission.
// Takes annotationResult (*annotator_dto.ProjectAnnotationResult) which contains the
// pre-computed annotation output.
//
// Returns the time taken for the emission phase and any error.
func (op *buildOperation) runEmissionLeg(
	ctx context.Context,
	generatorService generator_domain.GeneratorService,
	annotationResult *annotator_dto.ProjectAnnotationResult,
) (time.Duration, error) {
	ctx, l := logger_domain.From(ctx, log)

	genStart := time.Now()
	artefacts, manifest, err := generatorService.EmitProject(ctx, annotationResult)
	if err != nil {
		return 0, fmt.Errorf("emitting project: %w", err)
	}
	genDuration := time.Since(genStart)

	op.artefacts = artefacts
	op.manifest = manifest

	if err := op.writeArtefacts(ctx); err != nil {
		return 0, fmt.Errorf("writing artefacts: %w", err)
	}
	if err := op.writeManifest(ctx); err != nil {
		return 0, fmt.Errorf("writing manifest: %w", err)
	}

	l.Internal("Emission and write complete",
		logger_domain.Int("artefact_count", len(op.artefacts)),
		logger_domain.String("dist_dir", distDirName))
	return genDuration, nil
}

// runAssetLeg processes annotation-derived asset profiles and then runs the static asset
// build. It is the second leg of the parallel GenerateModeAll build.
//
// Takes annotationResult (*annotator_dto.ProjectAnnotationResult) which contains the
// FinalAssetManifest.
// Takes emitted (<-chan struct{}) which is closed once the emission leg has finished
// upserting artefacts.
//
// Returns the build result and any error.
func (op *buildOperation) runAssetLeg(
	ctx context.Context,
	annotationResult *annotator_dto.ProjectAnnotationResult,
	emitted <-chan struct{},
) (*lifecycle_domain.BuildResult, error) {
	if err := op.processAnnotationForAssets(ctx, annotationResult); err != nil {
		return nil, fmt.Errorf("processing annotation for assets: %w", err)
	}
	result, err := op.runStaticAssetBuild(ctx, lifecycle_adapters.WithSeedBarrier(emitted))
	if errors.Is(err, lifecycle_domain.ErrBuildHasFailures) {
		return result, nil
	}
	return result, err
}

// discoverEntryPoints finds the configured template entry points for a build.
//
// When end-to-end sources are enabled, discovery includes their pages and partials.
//
// Returns error when the resolver is unavailable, discovery fails or no public entry
// point is found.
func (op *buildOperation) discoverEntryPoints(ctx context.Context) error {
	ctx, l := logger_domain.From(ctx, log)

	resolver, err := op.container.GetResolver()
	if err != nil {
		return fmt.Errorf("getting resolver for directory discovery: %w", err)
	}
	if deref(op.container.serverConfig.Build.E2EMode, false) {
		l.Notice("E2E mode enabled - including test pages and partials from e2e/ directory")
	}

	entryPoints, err := op.container.newSourceDiscoverer(resolver.GetModuleName()).DiscoverForBuild(ctx)
	if err != nil {
		return err
	}
	op.entryPoints = append(op.entryPoints, entryPoints...)

	if !op.hasPublicEntryPoint() {
		return errNoPagesFound
	}
	return nil
}

// hasPublicEntryPoint checks if any discovered entry point is public.
//
// Returns bool which is true if at least one entry point is a page or public.
func (op *buildOperation) hasPublicEntryPoint() bool {
	for _, ep := range op.entryPoints {
		if ep.IsPage || ep.IsPublic {
			return true
		}
	}
	return false
}

// runGeneration gets the generator service and runs the main compilation pipeline.
//
// Returns error when the generator service cannot be obtained or generation fails.
func (op *buildOperation) runGeneration(ctx context.Context) error {
	generatorService, err := op.container.GetGeneratorService()
	if err != nil {
		return fmt.Errorf("failed to get generator service for build: %w", err)
	}

	artefacts, manifest, err := generatorService.GenerateProject(ctx, op.entryPoints)
	if err != nil {
		return fmt.Errorf("generating project: %w", err)
	}

	op.artefacts = artefacts
	op.manifest = manifest
	return nil
}

// writeArtefacts writes all generated Go files to disk.
//
// Returns error when sandbox creation fails or a file cannot be written.
func (op *buildOperation) writeArtefacts(ctx context.Context) error {
	serverConfig := op.container.serverConfig
	baseDir := deref(serverConfig.Paths.BaseDir, ".")

	factory, err := op.container.GetSandboxFactory()
	if err != nil {
		return fmt.Errorf("failed to get sandbox factory: %w", err)
	}
	outputDir := filepath.Join(baseDir, distDirName)
	outputSandbox, err := factory.Create("build-output", outputDir, safedisk.ModeReadWrite)
	if err != nil {
		return fmt.Errorf("failed to create output sandbox: %w", err)
	}

	fsWriter := generator_adapters.NewFSWriter(outputSandbox)
	for _, artefact := range op.artefacts {
		if err := fsWriter.WriteFile(ctx, artefact.SuggestedPath, artefact.Content); err != nil {
			return fmt.Errorf("failed to write artefact %s: %w", artefact.SuggestedPath, err)
		}
	}
	return nil
}

// writeManifest writes the final project manifest file to the dist folder.
//
// Returns error when sandbox creation fails or the manifest cannot be written.
func (op *buildOperation) writeManifest(ctx context.Context) error {
	serverConfig := op.container.serverConfig
	baseDir := deref(serverConfig.Paths.BaseDir, ".")

	factory, err := op.container.GetSandboxFactory()
	if err != nil {
		return fmt.Errorf("failed to get sandbox factory: %w", err)
	}
	distDir := filepath.Join(baseDir, distDirName)
	outputSandbox, err := factory.Create("manifest-output", distDir, safedisk.ModeReadWrite)
	if err != nil {
		return fmt.Errorf("failed to create output sandbox: %w", err)
	}

	manifestEmitter, err := createManifestEmitterFromConfig(outputSandbox)
	if err != nil {
		return fmt.Errorf("creating manifest emitter: %w", err)
	}

	manifestFilename := manifestFilenameBinary
	manifestPath := filepath.Join(distDir, manifestFilename)

	if err := manifestEmitter.EmitCode(ctx, op.manifest, manifestPath); err != nil {
		return fmt.Errorf("failed to write manifest: %w", err)
	}

	_, l := logger_domain.From(ctx, log)
	l.Internal("Wrote manifest", logger_domain.String("path", manifestPath))
	return nil
}

// buildStaticAssets runs the static asset build process and prints the summary to stderr.
//
// Returns error when a required service cannot be obtained or the build fails.
func (op *buildOperation) buildStaticAssets(ctx context.Context) error {
	result, err := op.runStaticAssetBuild(ctx)
	if result != nil {
		summary := lifecycle_adapters.FormatBuildSummary(result)
		_, _ = fmt.Fprint(os.Stderr, summary)
	}
	return err
}

// runStaticAssetBuild runs the static asset build process, returning the result without
// printing a summary. The caller is responsible for printing or combining the result with
// other summaries.
//
// Takes opts (...lifecycle_adapters.BuildServiceOption) which are added to the build
// service's options.
//
// Returns *lifecycle_domain.BuildResult which holds task counts and failure details.
// Returns error when a required service cannot be obtained or the build fails.
func (op *buildOperation) runStaticAssetBuild(
	ctx context.Context,
	opts ...lifecycle_adapters.BuildServiceOption,
) (*lifecycle_domain.BuildResult, error) {
	ctx, l := logger_domain.From(ctx, log)
	l.Internal("Building static assets...")

	registryService, err := op.container.GetRegistryService()
	if err != nil {
		return nil, fmt.Errorf("failed to get registry service for asset build: %w", err)
	}
	orchestratorService, err := op.container.GetOrchestratorService()
	if err != nil {
		return nil, fmt.Errorf("failed to get orchestrator service for asset build: %w", err)
	}
	renderer := op.container.GetRenderer()
	resolver, err := op.container.GetResolver()
	if err != nil {
		return nil, fmt.Errorf("failed to get resolver for asset build: %w", err)
	}

	bridge := op.container.GetArtefactBridge()
	eventBus, err := op.container.GetEventBus()
	if err != nil {
		return nil, fmt.Errorf("getting event bus for asset build: %w", err)
	}

	buildFactory, buildFactoryErr := op.container.GetSandboxFactory()
	if buildFactoryErr != nil {
		return nil, fmt.Errorf("getting sandbox factory for static build service: %w", buildFactoryErr)
	}

	buildPathsConfig := NewLifecyclePathsConfig(&op.container.serverConfig)
	buildService := lifecycle_adapters.NewBuildService(
		&op.container.websiteConfig, buildPathsConfig, registryService,
		orchestratorService, bridge, eventBus, renderer, resolver,
		op.container.externalComponents, buildFactory,
		append([]lifecycle_adapters.BuildServiceOption{lifecycle_adapters.WithLeftoverAdoption()}, opts...)...,
	)
	defer orchestratorService.Stop()
	result, err := buildService.RunBuild(ctx)
	if err != nil {
		return nil, fmt.Errorf("static asset build failed: %w", err)
	}

	if result.HasFailures() {
		return result, fmt.Errorf("%w: %s", lifecycle_domain.ErrBuildHasFailures, result.FailureSummary())
	}
	return result, nil
}

// generateSQL runs the querier code generator against all registered databases that have
// query files configured. For each database with QueryFS set, it builds a schema
// catalogue from the migration files, analyses the SQL queries, and writes typed Go code
// to the output directory.
//
// Returns error when any database's code generation fails.
func (op *buildOperation) generateSQL(ctx context.Context) error {
	ctx, l := logger_domain.From(ctx, log)

	if len(op.container.dbRegistrations) == 0 {
		l.Internal("No databases registered, skipping SQL generation")
		return nil
	}

	generatedCount := 0

	for name, reg := range op.container.dbRegistrations {
		if reg.QueryFS == nil || reg.EngineConfig.Engine == nil {
			continue
		}

		queryCount, err := op.generateSQLForDatabase(ctx, name, reg)
		if err != nil {
			return err
		}
		op.sqlQueryCount += queryCount
		generatedCount++
	}

	if generatedCount > 0 {
		l.Notice("SQL code generation complete",
			logger_domain.Int("databases", generatedCount))
	}

	return nil
}

// generateSQLForDatabase generates typed Go code for a single database registration.
//
// Takes name (string) which identifies the database registration.
// Takes reg (*DatabaseRegistration) which provides the database configuration.
//
// Returns int which is the number of query methods generated.
// Returns error when code generation or file writing fails.
func (op *buildOperation) generateSQLForDatabase(ctx context.Context, name string, reg *DatabaseRegistration) (int, error) {
	ctx, l := logger_domain.From(ctx, log)
	l.Internal("Generating SQL code", logger_domain.String("database", name))

	result, genErr := reg.EngineConfig.Engine.Toolchain().Generate(ctx, sqldb_dto.GenerateRequest{
		Files:              reg.QueryFS,
		PackageName:        stringOrDefault(reg.GeneratedPackageName, "generated"),
		MigrationDirectory: stringOrDefault(reg.MigrationDirectory, "migrations"),
		QueryDirectory:     stringOrDefault(reg.QueryDirectory, "queries"),
		TypeOverrides:      nil,
		CustomFunctions:    nil,
		Driver:             sqldb_dto.DriverDatabaseSQL,
	})
	if genErr != nil {
		return 0, fmt.Errorf("generating code for database %q: %w", name, genErr)
	}

	if err := checkSQLDiagnostics(ctx, name, result.Diagnostics); err != nil {
		return 0, err
	}

	outputDir := stringOrDefault(reg.GeneratedOutputDirectory, "db/generated")

	factory, factoryErr := op.container.GetSandboxFactory()
	if factoryErr != nil {
		return 0, fmt.Errorf("getting sandbox factory for database %q: %w", name, factoryErr)
	}

	if err := writeSQLGeneratedFiles(factory, outputDir, name, result.Files); err != nil {
		return 0, err
	}

	queryCount := result.QueryCount

	l.Internal("SQL code generated",
		logger_domain.String("database", name),
		logger_domain.Int("queries", queryCount),
		logger_domain.String("output", outputDir))

	return queryCount, nil
}

// BuildProject runs the build process for the piko generate command. It creates and runs
// a build operation with the given settings.
//
// Takes runMode (string) which sets how the build should run.
// Takes c (*Container) which holds the dependencies needed for the build.
//
// Returns error when the build fails to run.
func BuildProject(
	ctx context.Context,
	runMode string,
	c *Container,
) error {
	c.isBuildTime = true

	if cleanup := c.StartGeneratorProfiling(); cleanup != nil {
		defer cleanup()
	}

	previousGOGC := debug.SetGCPercent(buildGCPercent)
	debug.SetMemoryLimit(buildMemoryLimitBytes)
	defer func() {
		debug.SetGCPercent(previousGOGC)
		debug.SetMemoryLimit(math.MaxInt64)
	}()

	operation := &buildOperation{
		runMode:       runMode,
		container:     c,
		manifest:      nil,
		entryPoints:   nil,
		artefacts:     nil,
		sqlQueryCount: 0,
	}
	return operation.execute(ctx)
}

// checkSQLDiagnostics scans diagnostics for errors and logs warnings.
//
// Takes name (string) which identifies the database for error messages.
// Takes diagnostics ([]sqldb_dto.SourceError) which holds the diagnostics to check.
//
// Returns error when a diagnostic with error severity is found.
func checkSQLDiagnostics(ctx context.Context, name string, diagnostics []sqldb_dto.SourceError) error {
	_, l := logger_domain.From(ctx, log)

	for _, diagnostic := range diagnostics {
		if diagnostic.Severity == sqldb_dto.SeverityError {
			return fmt.Errorf("SQL generation error in %q: %s:%d: %s", name, diagnostic.Filename, diagnostic.Line, diagnostic.Message)
		}
		l.Warn("SQL generation warning",
			logger_domain.String("database", name),
			logger_domain.String("file", diagnostic.Filename),
			logger_domain.String("message", diagnostic.Message))
	}
	return nil
}

// writeSQLGeneratedFiles writes the generated Go files to the output directory using
// safedisk for safe file operations, pruning files an earlier run generated.
//
// Takes factory (safedisk.Factory) which creates the sandbox the files are written
// through.
// Takes outputDir (string) which is the directory to write files into.
// Takes name (string) which identifies the database for error messages.
// Takes files ([]sqldb_dto.GeneratedFile) which holds the files to write.
//
// Returns error when directory creation or file writing fails.
func writeSQLGeneratedFiles(factory safedisk.Factory, outputDir, name string, files []sqldb_dto.GeneratedFile) error {
	sandbox, sandboxErr := factory.Create("sql-output-"+name, outputDir, safedisk.ModeReadWrite)
	if sandboxErr != nil {
		return fmt.Errorf("creating output sandbox for database %q: %w", name, sandboxErr)
	}
	defer func() { _ = sandbox.Close() }()

	if err := generated_writer.WriteFiles(sandbox, files, generatedFilePerms); err != nil {
		return fmt.Errorf("writing generated files for database %q: %w", name, err)
	}
	return nil
}

// stringOrDefault returns value if non-empty, otherwise fallback.
//
// Takes value (string) which is the preferred value.
// Takes fallback (string) which is used when value is empty.
//
// Returns string which is value when non-empty, otherwise fallback.
func stringOrDefault(value, fallback string) string {
	if value == "" {
		return fallback
	}
	return value
}
