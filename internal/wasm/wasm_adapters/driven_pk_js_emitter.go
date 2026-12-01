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
	"bytes"
	"context"
	"errors"
	"fmt"
	"maps"
	"path"
	"strings"
	"sync"

	"piko.sh/piko/internal/generator/generator_domain"
	"piko.sh/piko/internal/generator/generator_dto"
	"piko.sh/piko/wdk/goroutine"
)

const (
	// pkJSCompileMemoBytes limits the bytes of compiled client scripts retained across
	// Generate calls.
	pkJSCompileMemoBytes = 8 << 20

	// pkJSEmitterComponent identifies the emitter when logging recovered compiler panics.
	pkJSEmitterComponent = "wasm_adapters.InMemoryPKJSEmitter.Compile"
)

var (
	_ generator_domain.PKJSEmitterPort = (*InMemoryPKJSEmitter)(nil)

	_ generator_domain.PKScriptStorePort = (*InMemoryPKJSEmitter)(nil)

	_ generator_domain.StoredScriptsPort = (*InMemoryPKJSEmitter)(nil)

	// errPKJSPathInvalid reports a cleaned artefact ID that is empty, absolute or outside
	// the artefact namespace.
	errPKJSPathInvalid = errors.New("invalid PKJS artefact path")
)

// InMemoryPKJSEmitter compiles PK client scripts and stores the current generation's
// output in memory. Compiled scripts can be reused across generations.
type InMemoryPKJSEmitter struct {
	// compiler transforms, transpiles and names PK client scripts.
	compiler *generator_domain.PKScriptCompiler

	// scripts maps artefact IDs to the compiled scripts stored since the last Reset.
	scripts map[string]generator_domain.CompiledScript

	// stamps records the generation that stored each artefact ID this run.
	stamps *generator_domain.ScriptGenerationStamps

	// mu protects scripts and stamps during storage and lookup. Compilation runs outside the
	// lock.
	mu sync.Mutex
}

// NewInMemoryPKJSEmitter creates a new in-memory PKJS emitter.
//
// Returns *InMemoryPKJSEmitter which captures compiled JavaScript.
func NewInMemoryPKJSEmitter() *InMemoryPKJSEmitter {
	return &InMemoryPKJSEmitter{
		compiler: generator_domain.NewPKScriptCompiler(generator_domain.WithCompileMemoBytes(pkJSCompileMemoBytes)),
		scripts:  make(map[string]generator_domain.CompiledScript),
		stamps:   generator_domain.NewScriptGenerationStamps(),
		mu:       sync.Mutex{},
	}
}

// CompileJS compiles a PK client script without storing it.
//
// Callers that miss the cache at the same time may compile the same input independently.
// Blank source skips path and target validation. Treat the cached code as read-only.
//
// Takes source (string) which is the raw client-script TypeScript extracted by the
// annotator.
// Takes pagePath (string) which identifies the page or partial.
// Takes target (generator_dto.ClientScriptTarget) which says what the script belongs to.
// Takes moduleName (string) which supplies the module path for rewriting "@/" import
// aliases.
//
// Returns generator_domain.CompiledScript which contains the JavaScript under
// "pk-js/<page path without .pk>.js", or is empty for blank source.
// Returns error when the path or target is invalid, or compilation fails or panics.
func (e *InMemoryPKJSEmitter) CompileJS(
	ctx context.Context,
	source string,
	pagePath string,
	target generator_dto.ClientScriptTarget,
	moduleName string,
) (generator_domain.CompiledScript, error) {
	script := generator_domain.PKScriptSource{
		Target:     target,
		Source:     source,
		PagePath:   pagePath,
		ModuleName: moduleName,
	}
	return goroutine.SafeCall1(ctx, pkJSEmitterComponent, func() (generator_domain.CompiledScript, error) {
		return e.compiler.Compile(ctx, script)
	})
}

// StoreScripts stores the scripts of a successful generation for this run. A script whose
// artefact ID a newer generation stored this run is skipped.
//
// Takes generation (uint64) which numbers the generation.
// Takes scripts ([]generator_domain.CompiledScript) which are the scripts to store.
//
// Returns error when the generation is zero or ctx is cancelled.
//
// Concurrency: Concurrent stores are ordered by generation for each script ID.
func (e *InMemoryPKJSEmitter) StoreScripts(ctx context.Context, generation uint64, scripts []generator_domain.CompiledScript) error {
	e.mu.Lock()
	stamps := e.stamps
	e.mu.Unlock()
	return stamps.Store(ctx, generation, scripts, e, func(_ context.Context, script generator_domain.CompiledScript) error {
		e.mu.Lock()
		defer e.mu.Unlock()
		e.scripts[script.ID] = script
		return nil
	})
}

// UnchangedScripts reports the scripts stored this run with the same code.
//
// Takes scripts ([]generator_domain.CompiledScript) which are the scripts about to be
// stored.
//
// Returns map[string]struct{} which holds the artefact IDs of the unchanged scripts.
// Returns error which is always nil.
//
// Concurrency: The emitter compares scripts under its mutex.
func (e *InMemoryPKJSEmitter) UnchangedScripts(_ context.Context, scripts []generator_domain.CompiledScript) (map[string]struct{}, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	unchanged := make(map[string]struct{})
	for index := range scripts {
		if stored, found := e.scripts[scripts[index].ID]; found && bytes.Equal(stored.Code, scripts[index].Code) {
			unchanged[scripts[index].ID] = struct{}{}
		}
	}
	return unchanged, nil
}

// Scripts returns a copy of the current script map. Each script's code is shared and must
// remain read-only.
//
// Returns map[string]generator_domain.CompiledScript which maps artefact IDs to scripts.
//
// Concurrency: The emitter copies the map under its mutex.
func (e *InMemoryPKJSEmitter) Scripts() map[string]generator_domain.CompiledScript {
	e.mu.Lock()
	defer e.mu.Unlock()
	return maps.Clone(e.scripts)
}

// GetArtefacts returns a copy of all JavaScript stored this run.
//
// Returns map[string]string which maps artefact IDs to JavaScript content.
//
// Concurrency: The emitter copies the scripts under its mutex.
func (e *InMemoryPKJSEmitter) GetArtefacts() map[string]string {
	e.mu.Lock()
	defer e.mu.Unlock()

	result := make(map[string]string, len(e.scripts))
	for artefactID, script := range e.scripts {
		result[artefactID] = string(script.Code)
	}
	return result
}

// Reset clears stored scripts and generation stamps while retaining the compile cache.
//
// Concurrency: The emitter resets its state under its mutex.
func (e *InMemoryPKJSEmitter) Reset() {
	e.mu.Lock()
	defer e.mu.Unlock()
	clear(e.scripts)
	e.stamps = generator_domain.NewScriptGenerationStamps()
}

// Put stores precompiled JavaScript verbatim. Empty content leaves the store unchanged
// and skips ID validation.
//
// Takes artefactID (string) which names the relative path under which to store the
// script.
// Takes content (string) which is the pre-compiled JavaScript.
//
// Returns error which wraps errPKJSPathInvalid when artefactID is empty, absolute, or
// contains a parent-directory segment after cleaning.
//
// Concurrency: The emitter updates the script map under its mutex.
func (e *InMemoryPKJSEmitter) Put(artefactID, content string) error {
	if content == "" {
		return nil
	}
	cleaned, err := normalisePutArtefactID(artefactID)
	if err != nil {
		return err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.scripts[cleaned] = generator_domain.CompiledScript{ID: cleaned, Code: []byte(content)}
	return nil
}

// normalisePutArtefactID cleans and validates a slash-separated relative artefact path.
//
// Takes artefactID (string) which is the candidate artefact ID.
//
// Returns string which is the cleaned, validated artefact ID.
// Returns error which wraps errPKJSPathInvalid when the cleaned path is empty, names the
// root, is absolute or escapes the artefact namespace.
func normalisePutArtefactID(artefactID string) (string, error) {
	if artefactID == "" {
		return "", fmt.Errorf("%w: empty artefact id", errPKJSPathInvalid)
	}
	cleaned := path.Clean(artefactID)
	if cleaned == "." || cleaned == "/" {
		return "", fmt.Errorf("%w: %q", errPKJSPathInvalid, artefactID)
	}
	if strings.HasPrefix(cleaned, "/") {
		return "", fmt.Errorf("%w: absolute artefact id %q", errPKJSPathInvalid, artefactID)
	}
	if cleaned == ".." || strings.HasPrefix(cleaned, "../") {
		return "", fmt.Errorf("%w: parent traversal in %q", errPKJSPathInvalid, artefactID)
	}
	return cleaned, nil
}
