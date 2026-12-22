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
	"runtime/debug"
	"time"

	"golang.org/x/sync/errgroup"
	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/generator/generator_domain"
	"piko.sh/piko/internal/lifecycle/lifecycle_adapters"
	"piko.sh/piko/internal/lifecycle/lifecycle_domain"
	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/piko/internal/pagecontract/pagecontract_adapters"
	"piko.sh/piko/internal/pagecontract/pagecontract_dto"
	"piko.sh/piko/internal/schemagen/schemagen_adapters"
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

	// GenerateModeSchemas limits generation to Go packages for Periwinkle schemas.
	GenerateModeSchemas = "schemas"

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

	// errSchemaGenerationFailed reports that a schema package could not be generated.
	errSchemaGenerationFailed = errors.New("schema generation failed")
)

// buildOperation holds the state and logic for a single build run.
type buildOperation struct {
	// container provides access to services through dependency injection.
	container *Container

	// manifest holds the generated build manifest, committed with the generation.
	manifest *pagecontract_dto.Manifest

	// runMode specifies which build mode to use, such as "all" for full builds.
	runMode string

	// entryPoints holds the pages and emails found during discovery.
	entryPoints []annotator_dto.EntryPoint

	// artefacts holds the generated Go source files.
	artefacts []*generator_domain.EmittedComponent

	// sqlQueryCount tracks how many SQL queries had Go code generated.
	sqlQueryCount int

	// schemaPackageCount tracks how many schema packages had Go code generated.
	schemaPackageCount int
}

// execute runs the build steps selected by the generation mode.
//
// A full build generates schema and SQL packages before discovering entry points. Code
// emission and asset building run in parallel after annotation.
//
// Returns error when any step fails.
func (op *buildOperation) execute(ctx context.Context) error {
	ctx, l := logger_domain.From(ctx, log)
	l.Notice(ctx, "Starting Piko project build...", logger_domain.String("mode", op.runMode))

	switch op.runMode {
	case GenerateModeSQL:
		return op.generateSQL(ctx)
	case GenerateModeSchemas:
		return op.generateSchemas(ctx)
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

// prepareForDiscovery generates dependencies and initialises the asset pipeline as
// required by the selected mode.
//
// Returns error when schema or SQL generation, or orchestrator initialisation, fails.
func (op *buildOperation) prepareForDiscovery(ctx context.Context) error {
	if op.runMode == GenerateModeAll {
		if err := op.generateSchemas(ctx); err != nil {
			return fmt.Errorf("generating schemas: %w", err)
		}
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
		l.Notice(ctx, "No pages found. Build is complete with nothing to do.")
		return false, nil
	}
	l.Internal(ctx, "Pages found for compilation", logger_domain.Int("page_count", len(op.entryPoints)))
	return true, nil
}

// generateAndWriteArtefacts runs code generation, commits the staged generation and
// prints the build summary.
//
// Returns error when generation or the commit fails.
func (op *buildOperation) generateAndWriteArtefacts(ctx context.Context) error {
	ctx, l := logger_domain.From(ctx, log)

	genStart := time.Now()
	staged, err := op.runGeneration(ctx)
	if err != nil {
		return fmt.Errorf("running generation: %w", err)
	}
	genDuration := time.Since(genStart)

	if err := op.commitGeneration(ctx, staged); err != nil {
		return fmt.Errorf("committing the generation: %w", err)
	}

	genSummary := lifecycle_adapters.FormatGeneratorSummary(&lifecycle_adapters.GeneratorResult{
		Pages:      len(op.manifest.Pages),
		Partials:   len(op.manifest.Partials),
		Emails:     len(op.manifest.Emails),
		PDFs:       len(op.manifest.Pdfs),
		SQLQueries: op.sqlQueryCount,
		Schemas:    op.schemaPackageCount,
		Artefacts:  len(op.artefacts),
		Duration:   genDuration,
	})
	_, _ = fmt.Fprint(os.Stderr, genSummary)

	l.Internal(ctx, "Build successful",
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
	l.Internal(ctx, "Initialising orchestrator early for static asset processing...")
	_, err := op.container.GetOrchestratorService()
	if err != nil {
		return fmt.Errorf("failed to initialise orchestrator service: %w", err)
	}
	l.Internal(ctx, "Orchestrator subscriptions established, ready for artefact events")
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

// runAnnotationEmitAndBuildAssets streams annotated components to code emission and
// starts building assets when annotation finishes.
//
// Returns error when annotation, emission, or asset building fails.
func (op *buildOperation) runAnnotationEmitAndBuildAssets(ctx context.Context) error {
	generatorService, err := op.container.GetGeneratorService()
	if err != nil {
		return fmt.Errorf("getting generator service: %w", err)
	}

	totalStart := time.Now()

	var annotationDuration time.Duration
	var genDuration time.Duration
	var buildResult *lifecycle_domain.BuildResult

	g, gctx := errgroup.WithContext(ctx)

	annotated := make(chan *annotator_dto.ProjectAnnotationResult, 1)
	emitted := make(chan struct{})

	g.Go(func() error {
		defer close(emitted)
		var legErr error
		genDuration, legErr = op.runEmissionLeg(gctx, generatorService, func(result *annotator_dto.ProjectAnnotationResult) {
			annotationDuration = time.Since(totalStart)
			annotated <- result
		})
		return legErr
	})

	g.Go(func() error {
		annotationResult, ok := awaitAnnotation(annotated, emitted)
		if !ok {
			return nil
		}
		var legErr error
		buildResult, legErr = op.runAssetLeg(gctx, annotationResult, emitted)
		return legErr
	})

	if waitErr := g.Wait(); waitErr != nil {
		return waitErr
	}
	totalDuration := time.Since(totalStart)

	op.printCombinedSummary(genDuration, buildResult, annotationDuration, totalDuration)

	if buildResult != nil && buildResult.HasFailures() {
		return fmt.Errorf("%w: %s", lifecycle_domain.ErrBuildHasFailures, buildResult.FailureSummary())
	}
	return nil
}

// printCombinedSummary prints the summary of a GenerateModeAll build.
//
// Takes genDuration (time.Duration) which is the emission time after annotation.
// Takes buildResult (*lifecycle_domain.BuildResult) which is the asset build result.
// Takes annotationDuration (time.Duration) which is the annotation time.
// Takes totalDuration (time.Duration) which is the whole build's time.
func (op *buildOperation) printCombinedSummary(
	genDuration time.Duration,
	buildResult *lifecycle_domain.BuildResult,
	annotationDuration, totalDuration time.Duration,
) {
	summary := lifecycle_adapters.FormatCombinedSummary(
		&lifecycle_adapters.GeneratorResult{
			Pages:      len(op.manifest.Pages),
			Partials:   len(op.manifest.Partials),
			Emails:     len(op.manifest.Emails),
			PDFs:       len(op.manifest.Pdfs),
			SQLQueries: op.sqlQueryCount,
			Schemas:    op.schemaPackageCount,
			Artefacts:  len(op.artefacts),
			Duration:   genDuration,
		},
		buildResult,
		annotationDuration,
		totalDuration,
	)
	_, _ = fmt.Fprint(os.Stderr, summary)
}

// awaitAnnotation waits for the emission leg to hand over the annotation result.
//
// Takes annotated (<-chan *annotator_dto.ProjectAnnotationResult) which receives the
// result once annotation finishes.
// Takes emitted (<-chan struct{}) which is closed when the emission leg ends.
//
// Returns *annotator_dto.ProjectAnnotationResult which is the annotation result.
// Returns bool which is false when the emission leg ended without one.
func awaitAnnotation(
	annotated <-chan *annotator_dto.ProjectAnnotationResult,
	emitted <-chan struct{},
) (*annotator_dto.ProjectAnnotationResult, bool) {
	select {
	case result := <-annotated:
		return result, true
	case <-emitted:
		select {
		case result := <-annotated:
			return result, true
		default:
			return nil, false
		}
	}
}

// runEmissionLeg emits annotated components and commits the staged generation.
//
// Takes generatorService (generator_domain.GeneratorService) which drives annotation and
// code emission.
// Takes annotationReady (func(result *annotator_dto.ProjectAnnotationResult)) which
// receives the annotation result as soon as annotation finishes.
//
// Returns time.Duration which measures emission after annotation and excludes commit
// time.
// Returns error when generation or commit fails.
func (op *buildOperation) runEmissionLeg(
	ctx context.Context,
	generatorService generator_domain.GeneratorService,
	annotationReady func(result *annotator_dto.ProjectAnnotationResult),
) (time.Duration, error) {
	ctx, l := logger_domain.From(ctx, log)

	var genStart time.Time
	staged, err := generatorService.GenerateProjectOnce(ctx, op.entryPoints,
		generator_domain.WithAnnotationReady(func(result *annotator_dto.ProjectAnnotationResult) {
			genStart = time.Now()
			annotationReady(result)
		}))
	if err != nil {
		return 0, fmt.Errorf("emitting project: %w", err)
	}
	genDuration := time.Since(genStart)

	op.artefacts = staged.Artefacts
	op.manifest = staged.Manifest

	if err := op.commitGeneration(ctx, staged); err != nil {
		return 0, fmt.Errorf("committing the generation: %w", err)
	}

	l.Internal(ctx, "Emission and write complete",
		logger_domain.Int("artefact_count", len(op.artefacts)),
		logger_domain.String("dist_dir", distDirName))
	return genDuration, nil
}

// runAssetLeg processes the assets referenced by templates and builds the static assets.
//
// Takes annotationResult (*annotator_dto.ProjectAnnotationResult) which contains the
// FinalAssetManifest.
// Takes emitted (<-chan struct{}) which closes when emission finishes and releases the
// asset seeding barrier.
//
// Returns *lifecycle_domain.BuildResult which includes individual asset failures.
// Returns error when processing asset profiles or running the build fails for another
// reason.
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
		l.Notice(ctx, "E2E mode enabled - including test pages and partials from e2e/ directory")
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
// Returns *generator_domain.StagedGeneration which is the staged output to commit.
// Returns error when the generator service cannot be obtained or generation fails.
func (op *buildOperation) runGeneration(ctx context.Context) (*generator_domain.StagedGeneration, error) {
	generatorService, err := op.container.GetGeneratorService()
	if err != nil {
		return nil, fmt.Errorf("failed to get generator service for build: %w", err)
	}

	staged, err := generatorService.GenerateProjectOnce(ctx, op.entryPoints)
	if err != nil {
		return nil, fmt.Errorf("generating project: %w", err)
	}

	op.artefacts = staged.Artefacts
	op.manifest = staged.Manifest
	return staged, nil
}

// commitGeneration writes generated files and commits the manifest before removing
// orphans and publishing scripts and SEO artefacts.
//
// Failure before the manifest commit preserves the previous generation.
//
// Takes staged (*generator_domain.StagedGeneration) which is the generation to commit.
//
// Returns error when the commit fails or a step after it could not be published.
func (op *buildOperation) commitGeneration(ctx context.Context, staged *generator_domain.StagedGeneration) error {
	committer, err := op.container.getGenerationCommitter()
	if err != nil {
		return err
	}
	encodedManifest, err := pagecontract_adapters.EncodeManifest(staged.Manifest)
	if err != nil {
		return fmt.Errorf("encoding %s: %w", manifestFilenameBinary, err)
	}
	manifest := generator_domain.StagedFile{
		Path:    distDirName + "/" + manifestFilenameBinary,
		Content: encodedManifest,
	}
	if err := committer.Commit(ctx, staged, manifest); err != nil {
		return err
	}

	_, l := logger_domain.From(ctx, log)
	l.Internal(ctx, "Committed generation",
		logger_domain.Int("file_count", len(staged.Files)),
		logger_domain.String("manifest", manifest.Path))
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
	l.Internal(ctx, "Building static assets...")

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
		append([]lifecycle_adapters.BuildServiceOption{lifecycle_adapters.WithLeftoverAdoption(), lifecycle_adapters.WithFrameworkAssets(op.container.FrameworkAssets())}, opts...)...,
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
		l.Internal(ctx, "No databases registered, skipping SQL generation")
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
		l.Notice(ctx, "SQL code generation complete",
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
	l.Internal(ctx, "Generating SQL code", logger_domain.String("database", name))

	result, genErr := reg.EngineConfig.Engine.Toolchain().Generate(ctx, sqldb_dto.GenerateRequest{
		Files:              reg.QueryFS,
		PackageName:        stringOrDefault(reg.GeneratedPackageName, "generated"),
		MigrationDirectory: stringOrDefault(reg.MigrationDirectory, defaultMigrationDirectory),
		QueryDirectory:     stringOrDefault(reg.QueryDirectory, defaultQueryDirectory),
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

	l.Internal(ctx, "SQL code generated",
		logger_domain.String("database", name),
		logger_domain.Int("queries", queryCount),
		logger_domain.String("output", outputDir))

	return queryCount, nil
}

// generateSchemas generates Go packages from the project's Periwinkle schema files.
//
// Diagnostics are sent to the container's diagnostic output in the same format as
// template diagnostics. A schema error, including a breaking change in enforce mode,
// fails the step after every package has been tried.
//
// Returns error when the schema service cannot be created, the schemas directory cannot
// be read or written, or a schema has errors.
func (op *buildOperation) generateSchemas(ctx context.Context) error {
	ctx, l := logger_domain.From(ctx, log)

	service, err := op.container.GetSchemaGenerationService()
	if err != nil {
		return err
	}
	mode := op.container.GetSchemaCompatibilityMode()
	report, err := service.GenerateAll(ctx, mode)
	if err != nil {
		return fmt.Errorf("generating schema packages: %w", err)
	}
	op.schemaPackageCount = report.GeneratedCount()

	if diagnostics := schemagen_adapters.ToASTDiagnostics(report.AllDiagnostics()); len(diagnostics) > 0 {
		op.container.diagnosticOutput().OutputDiagnostics(diagnostics, report.AllSources(), report.HasErrors())
	}
	if report.HasErrors() {
		return fmt.Errorf("%w: see the schema diagnostics above (compatibility mode %s)", errSchemaGenerationFailed, mode)
	}
	if op.schemaPackageCount > 0 {
		l.Notice(ctx, "Schema code generation complete",
			logger_domain.Int("packages", op.schemaPackageCount),
			logger_domain.Int("changed", len(report.ChangedPackages())))
	}
	return nil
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
		runMode:            runMode,
		container:          c,
		manifest:           nil,
		entryPoints:        nil,
		artefacts:          nil,
		sqlQueryCount:      0,
		schemaPackageCount: 0,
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
		l.Warn(ctx, "SQL generation warning",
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
