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
	"maps"
	"path/filepath"
	"slices"
	"strings"

	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/piko/internal/pagecontract/pagecontract_dto"
	"piko.sh/piko/internal/seo/seo_dto"
)

const (
	// DefaultMaxStagedBytes limits the total file and script content staged by one
	// generation by default.
	DefaultMaxStagedBytes int64 = 4 << 30

	// stagedBytesWarningHeadroom sets the warning threshold one fifth below the staged byte
	// limit.
	stagedBytesWarningHeadroom = 5
)

var (
	// errStagedBytesExceeded reports a generation whose staged files and client scripts
	// exceed the configured bound.
	errStagedBytesExceeded = errors.New("the generation's staged output exceeds its size bound")

	// errInvalidStagedBytesLimit reports a non-positive staged bytes bound.
	errInvalidStagedBytesLimit = errors.New("staged bytes limit must be positive")
)

// generationStage collects the outputs of one GenerateProject call in memory. It is used
// by one goroutine, the one running the post-annotation pipeline.
type generationStage struct {
	// fileIndex maps a staged path to its position in files.
	fileIndex map[string]int

	// scripts maps an artefact ID to its compiled client script.
	scripts map[string]CompiledScript

	// baseDir is the project root that artefact paths are made relative to.
	baseDir string

	// outputs is the generation's page output session, or nil when it always regenerates.
	outputs *pageOutputSession

	// files holds the staged files in the order they were first staged.
	files []StagedFile

	// stagedBytes is the total size of the staged files and client scripts.
	stagedBytes int64

	// maxStagedBytes bounds stagedBytes.
	maxStagedBytes int64

	// generation numbers the generation.
	generation uint64
}

// newGenerationStage creates an empty stage.
//
// Takes generation (uint64) which numbers the generation.
// Takes baseDir (string) which is the project root, absolute or relative.
//
// Returns *generationStage which has staged nothing.
func newGenerationStage(generation uint64, baseDir string) *generationStage {
	return &generationStage{
		fileIndex:      make(map[string]int),
		scripts:        make(map[string]CompiledScript),
		baseDir:        baseDir,
		outputs:        nil,
		files:          nil,
		stagedBytes:    0,
		maxStagedBytes: DefaultMaxStagedBytes,
		generation:     generation,
	}
}

// putFile stages a file at its original position when replacing an earlier entry.
//
// Takes stagedPath (string) which is the path relative to the project root.
// Takes content ([]byte) which the stage retains without copying.
//
// Returns error which wraps errStagedBytesExceeded if the file would exceed the limit.
// The stage keeps its previous contents on failure.
func (g *generationStage) putFile(stagedPath string, content []byte) error {
	position, replacing := g.fileIndex[stagedPath]
	var replaced int
	if replacing {
		replaced = len(g.files[position].Content)
	}
	if err := g.account(stagedPath, replaced, len(content)); err != nil {
		return err
	}
	if replacing {
		g.files[position].Content = content
		return nil
	}
	g.fileIndex[stagedPath] = len(g.files)
	g.files = append(g.files, StagedFile{Path: stagedPath, Content: content})
	return nil
}

// putFiles stages files in order and keeps earlier files if a later file exceeds the
// limit.
//
// Takes files ([]StagedFile) which are the files to stage.
//
// Returns error which wraps errStagedBytesExceeded for the first file that exceeds the
// limit.
func (g *generationStage) putFiles(files []StagedFile) error {
	for _, file := range files {
		if err := g.putFile(file.Path, file.Content); err != nil {
			return err
		}
	}
	return nil
}

// putScript stages a script by ID and ignores scripts with an empty ID.
//
// Takes script (CompiledScript) which contains the code the stage retains without
// copying.
//
// Returns error which wraps errStagedBytesExceeded if the script would exceed the limit.
// The stage keeps its previous contents on failure.
func (g *generationStage) putScript(script CompiledScript) error {
	if script.ID == "" {
		return nil
	}
	if err := g.account(script.ID, len(g.scripts[script.ID].Code), len(script.Code)); err != nil {
		return err
	}
	g.scripts[script.ID] = script
	return nil
}

// account replaces the size of one staged output in the generation's total.
//
// Takes name (string) which names the output in the error.
// Takes replaced (int) which is the size of the output it replaces, zero for a new one.
// Takes added (int) which is the size of the new output.
//
// Returns error which wraps errStagedBytesExceeded if the new total would exceed the
// limit. The previous total is preserved on failure.
func (g *generationStage) account(name string, replaced, added int) error {
	total := g.stagedBytes - int64(replaced) + int64(added)
	if total > g.maxStagedBytes {
		return fmt.Errorf("staging %s: %d bytes, limit %d: %w", name, total, g.maxStagedBytes, errStagedBytesExceeded)
	}
	g.stagedBytes = total
	return nil
}

// withMaxStagedBytes bounds the bytes of files and client scripts the stage holds.
//
// Takes limit (int64) which is the bound.
//
// Returns *generationStage which is the stage itself.
func (g *generationStage) withMaxStagedBytes(limit int64) *generationStage {
	g.maxStagedBytes = limit
	return g
}

// withPageOutputs attaches the generation's page output session.
//
// Takes session (*pageOutputSession) which decided reuse for the generation's pages.
//
// Returns *generationStage which is the stage itself.
func (g *generationStage) withPageOutputs(session *pageOutputSession) *generationStage {
	g.outputs = session
	return g
}

// relativeStagedPath turns an artefact's suggested path into a slash-separated path
// relative to the project root.
//
// Under an absolute project root a relative suggested path is already relative to the
// root. Under a relative project root, such as ".", "site" or "../x/site", a relative
// suggested path was joined with the root, so the root and the path are both resolved
// against the working directory before one is made relative to the other. A path that
// cannot be made relative is returned cleaned, and the commit rejects it.
//
// Takes baseDir (string) which is the project root, absolute or relative to the working
// directory.
// Takes suggestedPath (string) which is the artefact's path.
//
// Returns string which is the staged path.
func relativeStagedPath(baseDir, suggestedPath string) string {
	cleaned := filepath.ToSlash(filepath.Clean(suggestedPath))
	if filepath.IsAbs(baseDir) && !filepath.IsAbs(suggestedPath) {
		return cleaned
	}
	absoluteBaseDir, baseErr := filepath.Abs(baseDir)
	absoluteSuggestedPath, suggestedErr := filepath.Abs(suggestedPath)
	if baseErr != nil || suggestedErr != nil {
		return cleaned
	}
	relative, err := filepath.Rel(absoluteBaseDir, absoluteSuggestedPath)
	if err != nil {
		return cleaned
	}
	return filepath.ToSlash(relative)
}

// finish stages emitted files and scripts for commit.
//
// Reused page outputs keep their existing files. The stage warns when its content reaches
// four fifths of the byte limit.
//
// Takes manifest (*pagecontract_dto.Manifest) which is the generation's manifest.
// Takes artefacts ([]*EmittedComponent) which are the component and register files.
// Takes view (*seo_dto.ProjectView) which is the SEO view.
// Takes orphans ([]string) which are the orphaned directories.
//
// Returns *StagedGeneration which holds every staged output.
// Returns error which wraps errStagedBytesExceeded when staged content exceeds the limit.
func (g *generationStage) finish(
	ctx context.Context,
	manifest *pagecontract_dto.Manifest,
	artefacts []*EmittedComponent,
	view *seo_dto.ProjectView,
	orphans []string,
) (*StagedGeneration, error) {
	if artefacts == nil {
		artefacts = []*EmittedComponent{}
	}
	ordered := slices.Clone(artefacts)
	slices.SortStableFunc(ordered, func(a, b *EmittedComponent) int {
		return strings.Compare(a.SuggestedPath, b.SuggestedPath)
	})
	artefactFiles := make([]StagedFile, 0, len(ordered))
	reusedOutputs := 0
	for _, artefact := range ordered {
		if err := g.putScript(CompiledScript{ID: artefact.JSArtefactID, Code: artefact.JSCode}); err != nil {
			return nil, err
		}
		if artefact.ReusedOutput {
			reusedOutputs++
			continue
		}
		artefactPath := relativeStagedPath(g.baseDir, artefact.SuggestedPath)
		if err := g.account(artefactPath, 0, len(artefact.Content)); err != nil {
			return nil, err
		}
		artefactFiles = append(artefactFiles, StagedFile{Path: artefactPath, Content: artefact.Content})
	}
	if g.stagedBytes >= g.maxStagedBytes-g.maxStagedBytes/stagedBytesWarningHeadroom {
		_, l := logger_domain.From(ctx, log)
		l.Warn(ctx, "The generation's staged output is approaching its size bound",
			logger_domain.Int64("staged_bytes", g.stagedBytes),
			logger_domain.Int64("limit", g.maxStagedBytes))
	}
	scripts := make([]CompiledScript, 0, len(g.scripts))
	for _, artefactID := range slices.Sorted(maps.Keys(g.scripts)) {
		scripts = append(scripts, g.scripts[artefactID])
	}
	return &StagedGeneration{
		Manifest:                manifest,
		SEOView:                 view,
		Artefacts:               artefacts,
		Files:                   g.files,
		ArtefactFiles:           artefactFiles,
		Scripts:                 scripts,
		OrphanDirs:              orphans,
		ReusedOutputs:           reusedOutputs,
		StreamedComponents:      0,
		ComponentsEmittedAtJoin: 0,
		DroppedEmissions:        0,
		Generation:              g.generation,
		pageOutputs:             stagePageOutputs(g.outputs, g.baseDir, ordered),
	}, nil
}
