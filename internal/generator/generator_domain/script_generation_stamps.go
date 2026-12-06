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
	"errors"
	"fmt"
	"sync"

	"github.com/cespare/xxhash/v2"

	"piko.sh/piko/internal/logger/logger_domain"
)

// ScriptGenerationStamps records, per client script artefact ID, the generation that last
// stored it and the hash of the code it stored, so a PKScriptStorePort never lets an
// older generation overwrite a newer one and never stores the same code again.
//
// It holds one entry per artefact ID ever stored, which is bounded by the project's
// components.
type ScriptGenerationStamps struct {
	// stamps maps an artefact ID to its stamp, under mu.
	stamps map[string]scriptStamp

	// storing serialises stores, so the stamp check and the store of one script are one step
	// against every other store. It is held while the scripts are stored.
	storing sync.Mutex

	// mu guards stamps only and is never held while a script is stored.
	mu sync.Mutex
}

// scriptStamp is what the last store of one artefact ID stored.
type scriptStamp struct {
	// generation is the generation that last stored or confirmed the script.
	generation uint64

	// codeHash is the xxhash of the code that was stored.
	codeHash uint64
}

// NewScriptGenerationStamps creates an empty stamp record.
//
// Returns *ScriptGenerationStamps which has stored nothing.
func NewScriptGenerationStamps() *ScriptGenerationStamps {
	return &ScriptGenerationStamps{stamps: make(map[string]scriptStamp), storing: sync.Mutex{}, mu: sync.Mutex{}}
}

// Store publishes scripts whose artefact IDs have no newer generation.
//
// Scripts without IDs are skipped. Unchanged scripts receive the new stamp without
// another write. If the sink cannot report which scripts it holds, Store writes the
// remaining scripts. Store continues after individual failures and stamps only successful
// scripts.
//
// Takes generation (uint64) which numbers the generation. Zero is refused.
// Takes scripts ([]CompiledScript) which are the generation's scripts.
// Takes held (StoredScriptsPort) which reports the scripts the sink already holds.
// Takes store (func(ctx context.Context, script CompiledScript) error) which stores one
// script.
//
// Returns error which wraps errUnnumberedGeneration for generation zero, or joining every
// store failure and the cancellation cause, after which no further script is stored.
//
// Concurrency: Stores are serialised. Generation never waits for a store.
func (s *ScriptGenerationStamps) Store(
	ctx context.Context,
	generation uint64,
	scripts []CompiledScript,
	held StoredScriptsPort,
	store func(ctx context.Context, script CompiledScript) error,
) error {
	ctx, l := logger_domain.From(ctx, log)
	if generation == 0 {
		return fmt.Errorf("storing client scripts: %w", errUnnumberedGeneration)
	}
	s.storing.Lock()
	defer s.storing.Unlock()
	pending, stamps := s.scriptsToStore(generation, scripts)
	if len(pending) == 0 {
		return nil
	}
	unchanged, err := held.UnchangedScripts(ctx, pending)
	if err != nil {
		if ctx.Err() != nil {
			return fmt.Errorf("reading stored client scripts: %w", context.Cause(ctx))
		}
		l.Warn(ctx, "Reading the stored client scripts failed; storing every changed script", logger_domain.Error(err))
		unchanged = nil
	}
	var failures []error
	for index, script := range pending {
		if _, found := unchanged[script.ID]; found {
			s.stamp(script.ID, stamps[index])
			continue
		}
		if err := ctx.Err(); err != nil {
			failures = append(failures, fmt.Errorf("storing client script %s: %w", script.ID, context.Cause(ctx)))
			break
		}
		if err := store(ctx, script); err != nil {
			failures = append(failures, fmt.Errorf("storing client script %s: %w", script.ID, err))
			continue
		}
		s.stamp(script.ID, stamps[index])
	}
	return errors.Join(failures...)
}

// Generation returns the generation that last stored an artefact ID.
//
// Takes artefactID (string) which is the script's artefact ID.
//
// Returns uint64 which is the generation, or zero when the ID was never stored.
func (s *ScriptGenerationStamps) Generation(artefactID string) uint64 {
	return s.stampOf(artefactID).generation
}

// scriptsToStore selects changed scripts whose IDs have no newer generation. Matching
// code receives the current generation stamp without another write.
//
// Takes generation (uint64) which numbers the generation.
// Takes scripts ([]CompiledScript) which are the generation's scripts.
//
// Returns []CompiledScript which are the scripts to store.
// Returns []scriptStamp which holds, at the same index, the stamp each one gets once
// stored.
func (s *ScriptGenerationStamps) scriptsToStore(generation uint64, scripts []CompiledScript) ([]CompiledScript, []scriptStamp) {
	var pending []CompiledScript
	var stamps []scriptStamp
	for _, script := range scripts {
		if script.ID == "" {
			continue
		}
		previous := s.stampOf(script.ID)
		if previous.generation > generation {
			continue
		}
		current := scriptStamp{generation: generation, codeHash: xxhash.Sum64(script.Code)}
		if previous.generation != 0 && previous.codeHash == current.codeHash {
			s.stamp(script.ID, current)
			continue
		}
		pending = append(pending, script)
		stamps = append(stamps, current)
	}
	return pending, stamps
}

// stampOf returns the stamp of an artefact ID.
//
// Takes artefactID (string) which is the script's artefact ID.
//
// Returns scriptStamp which is zero when the ID was never stored.
//
// Concurrency: Callers can check for changes while a store is in progress without waiting
// for it.
func (s *ScriptGenerationStamps) stampOf(artefactID string) scriptStamp {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.stamps[artefactID]
}

// stamp records what the last store of an artefact ID stored.
//
// Takes artefactID (string) which is the script's artefact ID.
// Takes stamp (scriptStamp) which is the generation and code hash.
//
// Concurrency: Safe for concurrent use.
func (s *ScriptGenerationStamps) stamp(artefactID string, stamp scriptStamp) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.stamps[artefactID] = stamp
}
