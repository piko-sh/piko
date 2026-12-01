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
	"bytes"
	"context"
	"errors"
	"fmt"
	"path"

	"piko.sh/piko/internal/assetprofile/assetprofile_domain"
	"piko.sh/piko/internal/generator/generator_domain"
	"piko.sh/piko/internal/generator/generator_dto"
	"piko.sh/piko/internal/registry/registry_domain"
	"piko.sh/piko/internal/registry/registry_dto"
)

// PKJSEmitter compiles PK client scripts and stores them in the registry.
//
// A script from an older generation cannot overwrite a newer script with the same
// artefact ID.
type PKJSEmitter struct {
	// compiler transforms, transpiles and names PK client scripts.
	compiler *generator_domain.PKScriptCompiler

	// registryService stores and retrieves JS artefacts.
	registryService registry_domain.RegistryService

	// stamps records the generation that last stored each artefact ID.
	stamps *generator_domain.ScriptGenerationStamps

	// blobStoreID is the identifier for the blob store where compiled JS is stored.
	blobStoreID string
}

var (
	_ generator_domain.PKJSEmitterPort = (*PKJSEmitter)(nil)

	_ generator_domain.PKScriptStorePort = (*PKJSEmitter)(nil)

	_ generator_domain.StoredScriptsPort = (*PKJSEmitter)(nil)

	// errNoPKJSRegistry reports a PK JavaScript emitter constructed without a registry,
	// which would otherwise drop every client script silently.
	errNoPKJSRegistry = errors.New("PK JavaScript emitter needs a registry service")
)

// NewPKJSEmitter creates a new PK JavaScript emitter.
//
// Takes registryService (registry_domain.RegistryService) which provides access to the
// registry for artefact storage.
// Takes compilerOptions (...generator_domain.PKScriptCompilerOption) which bound the
// compiler's memo of compiled scripts.
//
// Returns *PKJSEmitter which is the configured emitter ready for use.
// Returns error which wraps errNoPKJSRegistry when registryService is nil.
func NewPKJSEmitter(registryService registry_domain.RegistryService, compilerOptions ...generator_domain.PKScriptCompilerOption) (*PKJSEmitter, error) {
	if registryService == nil {
		return nil, errNoPKJSRegistry
	}
	return &PKJSEmitter{
		compiler:        generator_domain.NewPKScriptCompiler(compilerOptions...),
		registryService: registryService,
		stamps:          generator_domain.NewScriptGenerationStamps(),
		blobStoreID:     "local_disk_cache",
	}, nil
}

// CompileJS compiles a PK client script without storing it.
//
// Takes source (string) which is the TypeScript/JavaScript source code to compile.
// Takes pagePath (string) which identifies the page this script belongs to.
// Takes target (generator_dto.ClientScriptTarget) which says what the script belongs to.
// Takes moduleName (string) which identifies the module used to resolve JavaScript
// imports.
//
// Returns generator_domain.CompiledScript which is the compiled script, with an empty ID
// when the source is blank.
// Returns error when compilation fails.
func (e *PKJSEmitter) CompileJS(
	ctx context.Context,
	source string,
	pagePath string,
	target generator_dto.ClientScriptTarget,
	moduleName string,
) (generator_domain.CompiledScript, error) {
	return e.compiler.Compile(ctx, generator_domain.PKScriptSource{
		Target:     target,
		Source:     source,
		PagePath:   pagePath,
		ModuleName: moduleName,
	})
}

// StoreScripts serialises publication of compiled scripts to the registry.
//
// Takes generation (uint64) which numbers the generation.
// Takes scripts ([]generator_domain.CompiledScript) which are the scripts to store.
//
// Returns error when the generation is zero or the registry refuses a script.
func (e *PKJSEmitter) StoreScripts(ctx context.Context, generation uint64, scripts []generator_domain.CompiledScript) error {
	return e.stamps.Store(ctx, generation, scripts, e, e.upsert)
}

// UnchangedScripts reads the registry's artefacts for every script in one batched call
// and reports the scripts whose stored source has the same content hash and whose
// artefact wants the same profiles, so storing them again would change nothing.
//
// Takes scripts ([]generator_domain.CompiledScript) which are the scripts about to be
// stored.
//
// Returns map[string]struct{} which holds the artefact IDs of the unchanged scripts.
// Returns error when the registry cannot be read.
func (e *PKJSEmitter) UnchangedScripts(ctx context.Context, scripts []generator_domain.CompiledScript) (map[string]struct{}, error) {
	artefactIDs := make([]string, len(scripts))
	for index := range scripts {
		artefactIDs[index] = scripts[index].ID
	}
	artefacts, err := e.registryService.GetMultipleArtefacts(ctx, artefactIDs)
	if err != nil {
		return nil, fmt.Errorf("reading stored PK JS artefacts: %w", err)
	}
	stored := make(map[string]*registry_dto.ArtefactMeta, len(artefacts))
	for _, artefact := range artefacts {
		if artefact != nil {
			stored[artefact.ID] = artefact
		}
	}
	unchanged := make(map[string]struct{}, len(stored))
	for index := range scripts {
		script := &scripts[index]
		if registry_domain.HoldsUnchangedSource(stored[script.ID], script.Code, assetprofile_domain.GetProfilesForFile(script.ID, "")) {
			unchanged[script.ID] = struct{}{}
		}
	}
	return unchanged, nil
}

// upsert stores one compiled script in the registry.
//
// Takes script (generator_domain.CompiledScript) which is the script to store.
//
// Returns error when the registry refuses the script.
func (e *PKJSEmitter) upsert(ctx context.Context, script generator_domain.CompiledScript) error {
	desiredProfiles := assetprofile_domain.GetProfilesForFile(script.ID, "")
	blobSourcePath := "pk/" + path.Base(script.ID)

	_, err := e.registryService.UpsertArtefact(
		ctx,
		script.ID,
		blobSourcePath,
		bytes.NewReader(script.Code),
		e.blobStoreID,
		desiredProfiles,
	)
	if err != nil {
		return fmt.Errorf("storing PK JS artefact %s in registry: %w", script.ID, err)
	}
	return nil
}
