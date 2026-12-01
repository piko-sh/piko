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

package coordinator_domain

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/coordinator/coordinator_dto"
	"piko.sh/piko/internal/resolver/resolver_domain"
	"piko.sh/safedisk"
)

func universeTestResolver(baseDir, moduleName string) *resolver_domain.MockResolver {
	return &resolver_domain.MockResolver{
		GetBaseDirFunc:    func() string { return baseDir },
		GetModuleNameFunc: func() string { return moduleName },
		ResolvePKPathFunc: func(_ context.Context, importPath string, _ string) (string, error) {
			if after, ok := strings.CutPrefix(importPath, moduleName+"/"); ok {
				return filepath.Join(baseDir, after), nil
			}
			return importPath, nil
		},
		ConvertEntryPointPathToManifestKeyFunc: func(path string) string { return path },
	}
}

func universeTestService(t *testing.T, universe *fakeTypeUniverse) *coordinatorService {
	t.Helper()
	files := map[string][]byte{"/project/pages/index.pk": []byte("<template><p>hi</p></template>")}
	sandbox := safedisk.NewMockSandbox("/project", safedisk.ModeReadOnly)
	sandbox.AddFile("pages/index.pk", files["/project/pages/index.pk"])
	return newCoordinatorService(&mockAnnotator{}, newMockCache(), newMockIntrospectionCache(),
		&mockFSReader{Files: files}, universeTestResolver("/project", "test-module"),
		applyCoordinatorOptions(WithBaseDirSandbox(sandbox), WithTypeUniverseFingerprint(universe)))
}

func universeTestRequest() *coordinator_dto.BuildRequest {
	entryPoints := []annotator_dto.EntryPoint{{Path: "test-module/pages/index.pk", IsPage: true}}
	return coordinator_dto.NewFullBuild(entryPoints, "").BuildRequest()
}

func TestTier2KeyIncludesTheUniverseKey(t *testing.T) {
	t.Parallel()

	first, err := universeTestService(t, &fakeTypeUniverse{fingerprint: "universe-1"}).prepareSources(t.Context(), universeTestRequest())
	require.NoError(t, err)
	same, err := universeTestService(t, &fakeTypeUniverse{fingerprint: "universe-1"}).prepareSources(t.Context(), universeTestRequest())
	require.NoError(t, err)
	changed, err := universeTestService(t, &fakeTypeUniverse{fingerprint: "universe-2"}).prepareSources(t.Context(), universeTestRequest())
	require.NoError(t, err)

	assert.Equal(t, first.inputHash, same.inputHash)
	assert.NotEqual(t, first.inputHash, changed.inputHash,
		"a go.mod, toolchain or replace-target change misses Tier-2 although no project file changed")
}

func TestUniverseKeyIsComputedOncePerRequest(t *testing.T) {
	t.Parallel()

	universe := &fakeTypeUniverse{fingerprint: "universe-1"}
	service := universeTestService(t, universe)
	prepared, err := service.prepareSources(t.Context(), universeTestRequest())
	require.NoError(t, err)

	_, err = service.snapshotIntrospectionHash(t.Context(), prepared.snapshot, service.resolver, prepared.inputPaths)
	require.NoError(t, err)

	assert.Len(t, universe.callsMade(), 1, "the Tier-1 key reuses the key carried on the snapshot")
}

func TestUniverseKeyUsesTheRequestModule(t *testing.T) {
	t.Parallel()

	universe := &fakeTypeUniverse{fingerprint: "universe-1"}
	service := universeTestService(t, universe)
	entryPoints := []annotator_dto.EntryPoint{{Path: "other-module/pages/index.pk", IsPage: true}}
	request := coordinator_dto.NewFullBuild(entryPoints, "").BuildRequest()
	request.Resolver = universeTestResolver("/project", "other-module")

	_, err := service.prepareSources(t.Context(), request)
	require.NoError(t, err)

	assert.Equal(t, []string{"/project|other-module"}, universe.callsMade(),
		"a per-module resolver fingerprints its own module, not the container default")
}

type walkCountingSandbox struct {
	safedisk.Sandbox
	walks atomic.Int64
}

func (s *walkCountingSandbox) WalkDir(root string, walkFunction fs.WalkDirFunc) error {
	s.walks.Add(1)
	return s.Sandbox.WalkDir(root, walkFunction)
}

func diskSourceService(t *testing.T) (*coordinatorService, *walkCountingSandbox, string) {
	t.Helper()
	root := t.TempDir()
	files := map[string][]byte{
		filepath.Join(root, "go.mod"):                    []byte("module test-module\n"),
		filepath.Join(root, "pages", "index.pk"):         []byte("<template><p>hi</p></template>"),
		filepath.Join(root, "build", "tools", "tool.go"): []byte("package tools\n"),
		filepath.Join(root, "dist", "pages", "home.go"):  []byte("package pages\n"),
	}
	for path, content := range files {
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
		require.NoError(t, os.WriteFile(path, content, 0o600))
	}
	sandbox, err := safedisk.NewSandbox(root, safedisk.ModeReadOnly)
	require.NoError(t, err)
	t.Cleanup(func() { _ = sandbox.Close() })
	counting := &walkCountingSandbox{Sandbox: sandbox}
	service := newCoordinatorService(&mockAnnotator{}, newMockCache(), newMockIntrospectionCache(),
		&mockFSReader{Files: files}, universeTestResolver(root, "test-module"),
		applyCoordinatorOptions(WithBaseDirSandbox(counting), WithTypeUniverseFingerprint(&fakeTypeUniverse{fingerprint: "universe-1"})))
	service.baseDirSandboxPath = root
	return service, counting, root
}

func TestOneSourceWalkServesBothKeys(t *testing.T) {
	t.Parallel()

	service, sandbox, _ := diskSourceService(t)
	prepared, err := service.prepareSources(t.Context(), universeTestRequest())
	require.NoError(t, err)
	walksAfterTier2 := sandbox.walks.Load()

	_, err = service.calculateIntrospectionHash(t.Context(), universeTestRequest(), prepared.snapshot)
	require.NoError(t, err)

	assert.Equal(t, int64(1), walksAfterTier2, "the Tier-2 key walks the project once")
	assert.Equal(t, walksAfterTier2, sandbox.walks.Load(), "the Tier-1 key reuses the walk carried on the snapshot")
}

func TestGoPackagesUnderBuildEnterTheKeys(t *testing.T) {
	t.Parallel()

	service, _, root := diskSourceService(t)
	prepared, err := service.prepareSources(t.Context(), universeTestRequest())
	require.NoError(t, err)

	assert.Contains(t, prepared.inputPaths, filepath.Join(root, "build", "tools", "tool.go"),
		"the Go source set follows go list ./..., which loads packages under build/")
	assert.NotContains(t, prepared.inputPaths, filepath.Join(root, "dist", "pages", "home.go"))
}
