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

package lifecycle_domain

import (
	"context"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/coordinator/coordinator_domain"
	"piko.sh/piko/internal/coordinator/coordinator_dto"
	"piko.sh/piko/internal/lifecycle/lifecycle_dto"
	"piko.sh/piko/internal/registry/registry_dto"
	"piko.sh/piko/internal/templater/templater_domain"
)

// LifecycleService is the primary driving port for the lifecycle hexagon. It handles the
// build-to-runtime bridge: file watching, build notifications, asset pipeline
// orchestration, and router hot-reload coordination.
type LifecycleService interface {
	// Start begins lifecycle management: file watching and build notification handling. It
	// runs in the background and returns straight away after starting goroutines.
	//
	// Returns error when the lifecycle manager cannot be started.
	Start(ctx context.Context) error

	// Stop shuts down file watchers and cleans up resources.
	//
	// Returns error when the shutdown fails or the context is cancelled.
	Stop(ctx context.Context) error

	// RunInitialTasks runs one-time startup tasks such as asset seeding and config loading.
	// Call this after Start to perform the first asset discovery.
	//
	// Returns error when a startup task fails.
	RunInitialTasks(ctx context.Context) error

	// GetEntryPoints returns the current set of discovered entry points. The coordinator
	// uses this to know what to build.
	//
	// Returns []annotator_dto.EntryPoint which contains the entry points found.
	GetEntryPoints() []annotator_dto.EntryPoint

	// RequestRebuild triggers a rebuild through the coordinator.
	//
	// Takes causationID (string) which identifies the request for tracing.
	RequestRebuild(ctx context.Context, causationID string)
}

// FileSystemWatcher provides file system event detection for source files and assets. It
// implements lifecycle_domain.FileSystemWatcher and io.Closer.
type FileSystemWatcher interface {
	// Watch begins watching the specified directories for file changes.
	//
	// Takes recursiveDirs ([]string) which lists directories to watch recursively, including
	// all subdirectories.
	// Takes nonRecursiveDirs ([]string) which lists directories to watch at the top level
	// only.
	//
	// Returns <-chan lifecycle_dto.FileEvent which yields file change events as they occur.
	// Returns error when the watcher cannot be started.
	Watch(ctx context.Context, recursiveDirs []string, nonRecursiveDirs []string) (<-chan lifecycle_dto.FileEvent, error)

	// UpdateWatchedFiles adds or removes files from the watch list. Used to track asset
	// files found during builds.
	//
	// Takes files ([]string) which lists the file paths to watch.
	//
	// Returns error when the watch list cannot be updated.
	UpdateWatchedFiles(ctx context.Context, files []string) error

	// Close stops all file watching and releases resources.
	//
	// Returns error when closing fails.
	Close() error
}

// InterpretedBuildOrchestrator handles JIT compilation for interpreted mode, converting
// build artefacts into a runnable InterpretedManifestRunner. This is only used in dev-i
// mode and should be nil in compiled or production modes.
type InterpretedBuildOrchestrator interface {
	// BuildRunner compiles a full project and creates its manifest runner.
	//
	// Takes result (*annotator_dto.ProjectAnnotationResult) which contains the parsed
	// project data.
	// Takes generation (coordinator_dto.BuildGeneration) which identifies the build for
	// emission reuse.
	//
	// Returns templater_domain.ManifestRunnerPort which is the new runner.
	// Returns error when the build fails.
	BuildRunner(ctx context.Context, result *annotator_dto.ProjectAnnotationResult, generation coordinator_dto.BuildGeneration) (templater_domain.ManifestRunnerPort, error)

	// MarkDirty schedules changed components for recompilation on access.
	//
	// A complete result replaces the manifest. A partial result updates only its entries.
	//
	// Takes result (*annotator_dto.ProjectAnnotationResult) which contains the changed
	// components to mark.
	// Takes generation (coordinator_dto.BuildGeneration) which identifies the build.
	//
	// Returns error when marking fails.
	MarkDirty(ctx context.Context, result *annotator_dto.ProjectAnnotationResult, generation coordinator_dto.BuildGeneration) error

	// MarkComponentsDirty merges a targeted build into the cached manifest and marks the
	// affected components for recompilation.
	//
	// Takes result (*annotator_dto.ProjectAnnotationResult) which contains the changed
	// components to mark.
	// Takes generation (coordinator_dto.BuildGeneration) which identifies the build.
	//
	// Returns error when marking fails.
	MarkComponentsDirty(ctx context.Context, result *annotator_dto.ProjectAnnotationResult, generation coordinator_dto.BuildGeneration) error

	// IsInitialised reports whether the initial runner has been created. Callers use the
	// result to tell the first build apart from later updates.
	//
	// Returns bool which is true if the runner has been created, false otherwise.
	IsInitialised() bool

	// GetAffectedComponents returns all component paths that transitively depend on the
	// given component, found by BFS through the reverse dependency map. Used to determine
	// which components need rebuilding when a partial changes.
	//
	// Takes relPath (string) which is the relative path of the changed component.
	//
	// Returns []string which contains the relative paths of all affected components.
	GetAffectedComponents(relPath string) []string

	// ProactiveRecompile JIT-compiles all components currently in the dirty code cache. This
	// runs compilation eagerly rather than waiting for an HTTP request to trigger it.
	//
	// Returns error when compilation fails for any component.
	ProactiveRecompile(ctx context.Context) error

	// RemoveComponent drops a component from the orchestrator's caches so its page key is no
	// longer reported by the runner. Used when a page is deleted or renamed away so the
	// stale route disappears on the next route reload.
	//
	// Takes relPath (string) which is the project-relative source path of the removed
	// component (e.g. "pages/old.pk").
	RemoveComponent(ctx context.Context, relPath string)

	// InvalidateUserPackages records that user-written Go packages changed on disk. The
	// interpreter cannot recompile a package it has already registered, so afterwards
	// IsInitialised reports false and the next build compiles the whole program, user
	// packages included, with a fresh interpreter pool.
	InvalidateUserPackages()
}

// AssetPipelinePort processes build results to create transformation profiles. It turns
// asset requirements from the build manifest into instructions for the registry.
type AssetPipelinePort interface {
	// ProcessBuildResult processes a project annotation result from the build.
	//
	// Takes result (*annotator_dto.ProjectAnnotationResult) which contains the build
	// annotations to process.
	//
	// Returns error when processing fails.
	ProcessBuildResult(ctx context.Context, result *annotator_dto.ProjectAnnotationResult) error
}

// RenderRegistryCachePort provides cache clearing for render registries. It is used by
// lifecycle to clear caches when assets such as SVG files change.
type RenderRegistryCachePort interface {
	// ClearSvgCache removes the cached SVG data for the given identifier.
	//
	// Takes svgID (string) which identifies the SVG to remove from the cache.
	ClearSvgCache(ctx context.Context, svgID string)
}

// BuilderAdapter defines an interface for running a full build process.
type BuilderAdapter interface {
	// RunBuild runs the build process.
	//
	// Returns *BuildResult which holds task counts and any failure details.
	// Returns error when an infrastructure failure prevents the build from completing
	// (context cancelled, flush timeout).
	RunBuild(ctx context.Context) (*BuildResult, error)
}

// BridgeWithCounter provides access to the count of processed artefact events. It is used
// to detect when a pipeline flush has finished.
type BridgeWithCounter interface {
	// ArtefactEventsProcessed returns the count of artefact events processed.
	//
	// Returns int64 which is the total number of artefact events handled.
	ArtefactEventsProcessed() int64
}

// ArtefactReconciler is implemented by bridges that can re-check artefacts after a build.
// A build uses it to rebuild profiles whose events or dispatches were lost, and to report
// profiles that were never built; a server uses it at startup to rebuild the profiles an
// earlier run left unbuilt.
type ArtefactReconciler interface {
	// ReconcileArtefacts dispatches the tasks the given artefacts still need.
	//
	// Takes artefactIDs ([]string) which identifies the artefacts to re-check.
	//
	// Returns int which is the number of tasks dispatched.
	// Returns error when an artefact could not be read or dispatched.
	ReconcileArtefacts(ctx context.Context, artefactIDs []string) (int, error)

	// UnbuiltProfiles reports desired profiles that are not built although every profile
	// they depend on is.
	//
	// Takes artefactIDs ([]string) which identifies the artefacts to inspect.
	//
	// Returns map[string][]string which maps artefact IDs to unbuilt profile names.
	// Returns error when an artefact could not be read.
	UnbuiltProfiles(ctx context.Context, artefactIDs []string) (map[string][]string, error)
}

// ArtefactLister lists the artefacts a registry holds.
type ArtefactLister interface {
	// ListAllArtefactIDs returns the ID of every artefact.
	//
	// Returns []string which holds the IDs.
	// Returns error when the registry cannot be read.
	ListAllArtefactIDs(ctx context.Context) ([]string, error)
}

// SeedSink stores seeded artefacts and handles file access and failures for its caller.
type SeedSink interface {
	// UpsertContent stores generated content, such as theme.css or a captcha init script, as
	// an artefact.
	//
	// Takes artefactID (string) which identifies the artefact.
	// Takes content ([]byte) which is the artefact content.
	// Takes profiles ([]registry_dto.NamedProfile) which are the processing profiles.
	//
	// Returns error when the artefact cannot be stored.
	UpsertContent(ctx context.Context, artefactID string, content []byte, profiles []registry_dto.NamedProfile) error

	// PrepareExternalRoots is called once with every external directory about to be walked,
	// before any of their files are seeded.
	//
	// Takes roots ([]string) which lists the absolute external directories.
	PrepareExternalRoots(ctx context.Context, roots []string)

	// SeedFile stores one file a seeding walk found, handling its own failure.
	//
	// Takes file (SeedFile) which describes the file.
	SeedFile(ctx context.Context, file SeedFile)

	// WalkFailed reports a path a seeding walk could not read.
	//
	// Takes path (string) which is the path that failed.
	// Takes err (error) which is the cause.
	WalkFailed(ctx context.Context, path string, err error)
}

// projectBuilder builds a project, or returns its cached result, and waits.
type projectBuilder interface {
	// GetOrBuildGeneration returns the result for the request's current sources and the
	// generation that produced it.
	//
	// Takes request (coordinator_dto.PreparedRequest) which describes the build.
	//
	// Returns coordinator_dto.BuildOutcome which is the result and its generation.
	// Returns error when the build fails or is cancelled.
	GetOrBuildGeneration(ctx context.Context, request coordinator_dto.PreparedRequest) (coordinator_dto.BuildOutcome, error)
}

// rebuildScheduler queues a debounced background rebuild.
type rebuildScheduler interface {
	// RequestRebuild queues the request and returns at once.
	//
	// Takes request (coordinator_dto.PreparedRequest) which describes the build.
	RequestRebuild(ctx context.Context, request coordinator_dto.PreparedRequest)
}

// buildEventSource delivers build notifications.
type buildEventSource interface {
	// Subscribe registers a listener for build notifications.
	//
	// Takes name (string) which identifies the subscriber.
	//
	// Returns <-chan coordinator_domain.BuildNotification which yields notifications.
	// Returns coordinator_domain.UnsubscribeFunc which must be called to stop them.
	Subscribe(name string) (<-chan coordinator_domain.BuildNotification, coordinator_domain.UnsubscribeFunc)
}

// lastResultProvider returns the last successful build, building on a cold start.
type lastResultProvider interface {
	// LastResultOrBuild returns the last successful result.
	//
	// Takes request (coordinator_dto.PreparedRequest) which specifies what to build on a
	// cold start.
	//
	// Returns *annotator_dto.ProjectAnnotationResult which holds the most recent successful
	// project annotation.
	// Returns error when the cold-start build fails.
	LastResultOrBuild(ctx context.Context, request coordinator_dto.PreparedRequest) (*annotator_dto.ProjectAnnotationResult, error)
}

// CoordinatorPort schedules rebuilds and exposes build results and notifications to the
// lifecycle service.
type CoordinatorPort interface {
	projectBuilder

	rebuildScheduler

	buildEventSource

	lastResultProvider
}

// StyleDependencyRecord tracks CSS imports by absolute path.
//
// Its methods never call back into the lifecycle service, so callers can hold lifecycle
// locks during access.
type StyleDependencyRecord interface {
	// StyleImporters returns the components that import a stylesheet.
	//
	// Takes stylesheet (string) which is the stylesheet's absolute path.
	//
	// Returns []string which holds the importers' absolute source paths.
	StyleImporters(stylesheet string) []string

	// ImportedStylesheets returns every stylesheet any component imports.
	//
	// Returns []string which holds absolute stylesheet paths.
	ImportedStylesheets() []string

	// ForgetComponentStyles drops a removed component's imports.
	//
	// Takes component (string) which is the component's absolute source path.
	ForgetComponentStyles(component string)
}

// SchemaRegenerator updates generated Go packages when schemas change in development.
type SchemaRegenerator interface {
	// RegenerateSchema updates the affected package and warns about breaking changes.
	//
	// Takes schemaPath (string) which is the path of the changed schema file, as the watcher
	// reported it.
	//
	// Returns SchemaRegeneration which holds the diagnostics and the changed packages.
	// Returns error when the schemas directory cannot be read or written, or the context is
	// cancelled.
	RegenerateSchema(ctx context.Context, schemaPath string) (SchemaRegeneration, error)
}

// SchemaDiagnosticNotifier shows schema diagnostics in connected browsers during
// development.
type SchemaDiagnosticNotifier interface {
	// NotifySchemaDiagnostics replaces a package's findings or clears them when the list is
	// empty.
	//
	// Takes scope (string) which names the package or schema file the diagnostics belong to.
	// Takes diagnostics ([]*ast_domain.Diagnostic) which lists the findings.
	NotifySchemaDiagnostics(ctx context.Context, scope string, diagnostics []*ast_domain.Diagnostic)
}
