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

package lifecycle_adapters

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"sync/atomic"

	"go.opentelemetry.io/otel/trace"

	"piko.sh/piko/internal/daemon/daemon_frontend"
	"piko.sh/piko/internal/lifecycle/lifecycle_domain"
	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/piko/internal/registry/registry_dto"
	"piko.sh/safedisk"
)

// buildSeedSink stores seeded build artefacts and records successful upserts and failures
// for reconciliation.
type buildSeedSink struct {
	// bs is the build whose registry, sandboxes and logs are used.
	bs *buildService

	// external opens sandboxes for external files after their roots are prepared. A nil
	// factory disables external reads.
	external atomic.Pointer[externalSandboxes]

	// files counts the files handed to the sink.
	files atomic.Int64
}

// externalSandboxes holds the sandbox factory scoped to one build's external roots.
type externalSandboxes struct {
	// factory creates sandboxes inside the external roots only.
	factory safedisk.Factory
}

var (
	_ lifecycle_domain.SeedSink = (*buildSeedSink)(nil)

	// errNoExternalSandbox reports an attempt to read an external file without a sandbox.
	errNoExternalSandbox = errors.New("no sandbox covers the external module roots")
)

// UpsertContent stores generated content and records it as upserted.
//
// Takes artefactID (string) which identifies the artefact.
// Takes content ([]byte) which is the artefact content.
// Takes profiles ([]registry_dto.NamedProfile) which are the processing profiles.
//
// Returns error when the registry refuses the artefact.
func (s *buildSeedSink) UpsertContent(ctx context.Context, artefactID string, content []byte, profiles []registry_dto.NamedProfile) error {
	if _, err := s.bs.registryService.UpsertArtefact(ctx, artefactID, artefactID, bytes.NewReader(content), lifecycle_domain.SeedSourceLabel, profiles); err != nil {
		return err
	}
	s.bs.upserted.record(artefactID)
	return nil
}

// PrepareExternalRoots creates the sandbox factory used for external reads.
//
// If creation fails, each root records a seed failure and subsequent external reads fail.
//
// Takes roots ([]string) which lists the absolute external directories.
func (s *buildSeedSink) PrepareExternalRoots(ctx context.Context, roots []string) {
	if len(roots) == 0 {
		return
	}
	factory, err := safedisk.NewFactory(safedisk.FactoryConfig{
		Enabled:      true,
		AllowedPaths: roots,
		CWD:          "",
	})
	if err != nil {
		for _, root := range roots {
			s.bs.recordSeedFailure(ctx, seedStageWalk, root, fmt.Errorf("creating the external module sandbox: %w", err))
		}
		return
	}
	_, l := logger_domain.From(ctx, log)
	l.Internal(ctx, "Created sandbox factory for external modules", logger_domain.Int("allowed_paths", len(roots)))
	s.external.Store(&externalSandboxes{factory: factory})
}

// SeedFile reads one walked file through a sandbox and upserts it, recording a failure.
//
// Takes file (lifecycle_domain.SeedFile) which describes the file.
func (s *buildSeedSink) SeedFile(ctx context.Context, file lifecycle_domain.SeedFile) {
	s.files.Add(1)
	reader, err := s.open(ctx, file)
	if err != nil {
		s.bs.recordSeedFailure(ctx, seedStageRead, file.AbsPath, err)
		return
	}
	defer func() { _ = reader.Close() }()

	if err := s.upsert(ctx, file, reader); err != nil {
		s.bs.recordSeedFailure(ctx, seedStageUpsert, file.AbsPath, err)
	}
}

// WalkFailed records a walk error unless the path is missing.
//
// Takes path (string) which is the path that failed.
// Takes err (error) which is the cause.
func (s *buildSeedSink) WalkFailed(ctx context.Context, path string, err error) {
	s.bs.recordSeedFailure(ctx, seedStageWalk, path, err)
}

// open reads a project file through the project sandbox factory and an external file
// through the external one.
//
// Takes file (lifecycle_domain.SeedFile) which describes the file.
//
// Returns io.ReadCloser which reads the file and closes its sandbox.
// Returns error when the sandbox or the file cannot be opened.
func (s *buildSeedSink) open(ctx context.Context, file lifecycle_domain.SeedFile) (io.ReadCloser, error) {
	if file.Origin == lifecycle_domain.SeedOriginSource {
		return s.bs.openFileForProcessing(ctx, file.AbsPath, trace.SpanFromContext(ctx))
	}
	external := s.external.Load()
	if external == nil {
		return nil, errNoExternalSandbox
	}
	sandbox, err := external.factory.Create("build-external-file", filepath.Dir(file.AbsPath), safedisk.ModeReadOnly)
	if err != nil {
		return nil, fmt.Errorf("creating sandbox for external file: %w", err)
	}
	return openInSandbox(sandbox, filepath.Base(file.AbsPath))
}

// upsert stores a file with its origin's profile policy and publishes SRI for source
// files.
//
// Takes file (lifecycle_domain.SeedFile) which describes the file.
// Takes reader (io.ReadCloser) which provides its content.
//
// Returns error when the registry refuses the file.
func (s *buildSeedSink) upsert(ctx context.Context, file lifecycle_domain.SeedFile, reader io.ReadCloser) error {
	artefactID := file.RegistryID()
	profiles := file.Profiles(lifecycle_domain.ResolverModuleName(s.bs.resolver))
	meta, err := s.bs.registryService.UpsertArtefact(ctx, artefactID, file.SourcePath, reader, lifecycle_domain.SeedSourceLabel, profiles, file.UpsertOptions()...)
	if err != nil {
		return fmt.Errorf("upserting artefact %q: %w", artefactID, err)
	}
	s.bs.upserted.record(artefactID)
	if file.Origin == lifecycle_domain.SeedOriginSource {
		publishSRIHash(s.bs.frameworkAssets, artefactID, meta)
	}
	return nil
}

// publishSRIHash records the SRI hash of an upserted artefact's served source for the
// frontend.
//
// The source is the one the registry serves (registry_dto.ArtefactMeta
// .ServableVariantByID), so the published hash always matches the bytes a browser
// receives for the artefact.
//
// Takes assets (*daemon_frontend.FrameworkAssets) which receives the hash; nil uses the
// process-default store.
// Takes artefactID (string) which identifies the artefact.
// Takes meta (*registry_dto.ArtefactMeta) which holds the stored artefact metadata, or is
// nil to skip publication.
func publishSRIHash(assets *daemon_frontend.FrameworkAssets, artefactID string, meta *registry_dto.ArtefactMeta) {
	if meta == nil {
		return
	}
	assets = daemon_frontend.OrDefault(assets)
	if source := meta.ServableVariantByID("source", ""); source != nil && source.SRIHash != "" {
		assets.SetSRIHash(artefactID, source.SRIHash)
	}
}

// openInSandbox opens a file inside a sandbox, closing the sandbox if the open fails.
//
// Takes sandbox (safedisk.Sandbox) which scopes the read.
// Takes fileName (string) which is the file inside the sandbox.
//
// Returns io.ReadCloser which reads the file and closes the sandbox with it.
// Returns error when the file cannot be opened.
func openInSandbox(sandbox safedisk.Sandbox, fileName string) (io.ReadCloser, error) {
	file, err := sandbox.Open(fileName)
	if err != nil {
		_ = sandbox.Close()
		return nil, err
	}
	return &sandboxedFile{file: file, sandbox: sandbox}, nil
}
