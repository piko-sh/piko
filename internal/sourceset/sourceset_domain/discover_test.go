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

package sourceset_domain_test

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"piko.sh/safedisk"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/sourceset/sourceset_adapters"
	"piko.sh/piko/internal/sourceset/sourceset_domain"
)

func TestMisnamedErrorPageFailsEveryOperation(t *testing.T) {
	t.Parallel()

	files := map[string]string{"pages/index.pk": "", "pages/!oops.pk": ""}
	classifier := sourceset_domain.NewClassifier(fixtureLayout(false))
	discoverer := sourceset_domain.NewDiscoverer(classifier, newMemoryTree(files))

	_, _, _, err := classifier.Classify("pages/!oops.pk")
	require.ErrorContains(t, err, "invalid error page filename")
	_, err = discoverer.DiscoverForBuild(t.Context())
	require.ErrorContains(t, err, "invalid error page filename")
	_, err = discoverer.DiscoverForDevServer(t.Context())
	require.ErrorContains(t, err, "invalid error page filename")

	editor, err := discoverer.DiscoverForEditor(t.Context())
	require.NoError(t, err, "the editor skips a misnamed file")
	assert.Equal(t, []annotator_dto.EntryPoint{ep("pages/index.pk", page)}, editor)
}

func TestMissingPagesDirectory(t *testing.T) {
	t.Parallel()

	discoverer := sourceset_domain.NewDiscoverer(sourceset_domain.NewClassifier(fixtureLayout(false)),
		newMemoryTree(map[string]string{"partials/card.pk": ""}))

	_, err := discoverer.DiscoverForBuild(t.Context())
	require.ErrorContains(t, err, "pages source directory")

	dev, err := discoverer.DiscoverForDevServer(t.Context())
	require.NoError(t, err)
	assert.Len(t, dev, 1, "the dev server starts without pages")
}

func TestDiscoverForBuild_DiskAndMemoryTreesAgree(t *testing.T) {
	t.Parallel()

	baseDir := t.TempDir()
	for relPath := range fixtureFiles() {
		absPath := filepath.Join(baseDir, filepath.FromSlash(relPath))
		require.NoError(t, os.MkdirAll(filepath.Dir(absPath), 0o755))
		require.NoError(t, os.WriteFile(absPath, nil, 0o600))
	}
	layout := fixtureLayout(true)
	layout.BaseDir = baseDir

	disk, err := sourceset_domain.NewDiscoverer(sourceset_domain.NewClassifier(layout),
		sourceset_adapters.NewDiskTree(baseDir, func() (safedisk.Sandbox, error) {
			return safedisk.NewSandbox(baseDir, safedisk.ModeReadOnly)
		})).DiscoverForBuild(t.Context())
	require.NoError(t, err)
	assert.Equal(t, expectedEntryPoints(true), disk)
}

type refusingTree struct {
	sourceset_domain.SourceTreePort
}

func (refusingTree) Stat(string) (os.FileInfo, error) { return nil, os.ErrPermission }

func (refusingTree) WalkDir(string, fs.WalkDirFunc) error {
	panic("a directory that cannot be checked must never be walked")
}

func TestUncheckableDirectoryIsNeverWalked(t *testing.T) {
	t.Parallel()

	discoverer := sourceset_domain.NewDiscoverer(sourceset_domain.NewClassifier(fixtureLayout(false)), refusingTree{})

	_, err := discoverer.DiscoverForBuild(t.Context())
	require.ErrorIs(t, err, os.ErrPermission)

	for _, discover := range []func(context.Context) ([]annotator_dto.EntryPoint, error){
		discoverer.DiscoverForDevServer, discoverer.DiscoverForEditor,
	} {
		found, err := discover(t.Context())
		require.NoError(t, err)
		assert.Empty(t, found)
	}
}

func TestDiscoverForBuild_StopsAtTheEntryLimit(t *testing.T) {
	t.Parallel()

	discoverer := sourceset_domain.NewDiscoverer(sourceset_domain.NewClassifier(fixtureLayout(true)),
		newMemoryTree(fixtureFiles()), sourceset_domain.WithMaxDiscoveryEntries(2))

	_, err := discoverer.DiscoverForBuild(t.Context())

	require.Error(t, err)
	assert.Contains(t, err.Error(), "more entries than the discovery limit")
}
