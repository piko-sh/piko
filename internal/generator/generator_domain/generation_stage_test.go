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
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGenerationStage_StagesArtefactsAndScriptsRelativeToTheProject(t *testing.T) {
	t.Parallel()

	stage := newGenerationStage(7, "/project")
	require.NoError(t, stage.putFile("dist/collections/blog/generated.go", []byte("wrapper")))
	require.NoError(t, stage.putFile("dist/collections/blog/generated.go", []byte("wrapper with search")))
	require.NoError(t, stage.putScript(CompiledScript{}))

	staged, err := stage.finish(t.Context(), nil, nil, nil, []string{"dist/pages/gone"})
	require.NoError(t, err)

	assert.Equal(t, uint64(7), staged.Generation)
	assert.Equal(t, []StagedFile{{Path: "dist/collections/blog/generated.go", Content: []byte("wrapper with search")}}, staged.Files)
	assert.Empty(t, staged.Scripts)
	assert.NotNil(t, staged.Artefacts)
	assert.Equal(t, []string{"dist/pages/gone"}, staged.OrphanDirs)
	assert.Equal(t, "dist/pages/x/generated.go", relativeStagedPath("/project", "/project/dist/pages/x/generated.go"))
	assert.Equal(t, "dist/pages/x/generated.go", relativeStagedPath("/project", "dist/pages/x/generated.go"))
}

func TestGenerationStage_ReplacingAFileCountsOnlyItsNewSize(t *testing.T) {
	t.Parallel()

	stage := newGenerationStage(1, "/project").withMaxStagedBytes(10)
	require.NoError(t, stage.putFile("dist/a.bin", []byte("12345678")))
	require.NoError(t, stage.putFile("dist/a.bin", []byte("1234567890")))

	assert.Equal(t, int64(10), stage.stagedBytes)
}

func TestGenerationStage_RefusesAFilePastTheStagedBytesBound(t *testing.T) {
	t.Parallel()

	stage := newGenerationStage(1, "/project").withMaxStagedBytes(10)
	require.NoError(t, stage.putFile("dist/a.bin", []byte("123456")))

	err := stage.putFiles([]StagedFile{{Path: "dist/b.bin", Content: []byte("12345")}})

	require.ErrorIs(t, err, errStagedBytesExceeded)
	assert.Len(t, stage.files, 1)
	assert.Equal(t, int64(6), stage.stagedBytes)
}

func TestGenerationStage_RefusesAScriptPastTheStagedBytesBound(t *testing.T) {
	t.Parallel()

	stage := newGenerationStage(1, "/project").withMaxStagedBytes(4)

	err := stage.putScript(CompiledScript{ID: "pk-js/pages/index.js", Code: []byte("12345")})

	require.ErrorIs(t, err, errStagedBytesExceeded)
	assert.Empty(t, stage.scripts)
}

func TestGenerationStage_FinishRefusesArtefactsPastTheStagedBytesBound(t *testing.T) {
	t.Parallel()

	stage := newGenerationStage(1, "/project").withMaxStagedBytes(8)
	artefacts := []*EmittedComponent{
		{SuggestedPath: "/project/dist/pages/a/generated.go", Content: []byte("12345")},
		{SuggestedPath: "/project/dist/pages/b/generated.go", Content: []byte("12345")},
	}

	_, err := stage.finish(t.Context(), nil, artefacts, nil, nil)

	require.ErrorIs(t, err, errStagedBytesExceeded)
}

func TestGenerationStage_FinishKeepsReusedArtefactsOutOfTheStagedBytes(t *testing.T) {
	t.Parallel()

	stage := newGenerationStage(1, "/project").withMaxStagedBytes(8)
	artefacts := []*EmittedComponent{
		{SuggestedPath: "/project/dist/pages/a/generated.go", Content: []byte("12345"), ReusedOutput: true},
		{SuggestedPath: "/project/dist/pages/b/generated.go", Content: []byte("12345")},
	}

	staged, err := stage.finish(t.Context(), nil, artefacts, nil, nil)

	require.NoError(t, err)
	assert.Len(t, staged.ArtefactFiles, 1)
	assert.Equal(t, 1, staged.ReusedOutputs)
}

func TestRelativeStagedPath_ResolvesARelativeProjectRoot(t *testing.T) {
	workingDirectory, err := os.Getwd()
	require.NoError(t, err)
	suggested := filepath.Join(workingDirectory, "dist", "pages", "pages_main_594861c5", "generated.go")

	assert.Equal(t, "dist/pages/pages_main_594861c5/generated.go", relativeStagedPath(".", suggested))
	assert.Equal(t, "dist/pages/pages_main_594861c5/generated.go", relativeStagedPath(workingDirectory, suggested))
	assert.Equal(t, "dist/register.go", relativeStagedPath(".", "dist/register.go"))
	require.NoError(t, validateStagedPath(relativeStagedPath(".", suggested)))
}

func TestRelativeStagedPath_StagesUnderDistForEveryProjectRoot(t *testing.T) {
	t.Parallel()

	workingDirectory, err := os.Getwd()
	require.NoError(t, err)
	absoluteRoot := filepath.Join(workingDirectory, "project")

	testCases := []struct {
		name          string
		baseDir       string
		suggestedPath string
	}{
		{name: "dot root, joined path", baseDir: ".", suggestedPath: filepath.Join(".", "dist", "piko_register.go")},
		{name: "dot root, absolute path", baseDir: ".", suggestedPath: filepath.Join(workingDirectory, "dist", "piko_register.go")},
		{name: "relative root, joined path", baseDir: "site", suggestedPath: filepath.Join("site", "dist", "piko_register.go")},
		{name: "relative root, absolute path", baseDir: "site", suggestedPath: filepath.Join(workingDirectory, "site", "dist", "piko_register.go")},
		{name: "dot-slash root, joined path", baseDir: "./site", suggestedPath: filepath.Join("./site", "dist", "piko_register.go")},
		{name: "dot-slash root, absolute path", baseDir: "./site", suggestedPath: filepath.Join(workingDirectory, "site", "dist", "piko_register.go")},
		{name: "parent root, joined path", baseDir: "../x/site", suggestedPath: filepath.Join("../x/site", "dist", "piko_register.go")},
		{name: "parent root, absolute path", baseDir: "../x/site", suggestedPath: filepath.Join(filepath.Dir(workingDirectory), "x", "site", "dist", "piko_register.go")},
		{name: "absolute root, absolute path", baseDir: absoluteRoot, suggestedPath: filepath.Join(absoluteRoot, "dist", "piko_register.go")},
		{name: "absolute root, project-relative path", baseDir: absoluteRoot, suggestedPath: filepath.Join("dist", "piko_register.go")},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			staged := relativeStagedPath(tc.baseDir, tc.suggestedPath)

			assert.Equal(t, "dist/piko_register.go", staged)
			require.NoError(t, validateStagedPath(staged))
		})
	}
}

func TestRelativeStagedPath_LeavesAPathOutsideTheRootForTheCommitToReject(t *testing.T) {
	t.Parallel()

	staged := relativeStagedPath("site", filepath.Join("other", "dist", "piko_register.go"))

	require.ErrorIs(t, validateStagedPath(staged), errInvalidStagedPath)
}
