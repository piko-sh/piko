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

package inspector_domain

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/inspector/inspector_dto"
)

var (
	errFingerprintTestCancelled = errors.New("test: fingerprint cancelled")
)

func TestTypeUniverseFingerprint(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeTree(t, root, map[string]string{
		"site/go.mod": "module example.org/site\n\nreplace example.org/lib => ../lib\n",
		"site/go.sum": "example.org/x v1.0.0 h1:abc=\n",
		"lib/go.mod":  "module example.org/lib\n",
		"lib/lib.go":  "package lib\n",
	})
	config := inspector_dto.Config{}
	config.BaseDir = filepath.Join(root, "site")

	fingerprinter := NewUniverseFingerprinter(nil)
	first, err := fingerprinter.UniverseKey(t.Context(), config)
	require.NoError(t, err)
	second, err := fingerprinter.UniverseKey(t.Context(), config)
	require.NoError(t, err)
	assert.Equal(t, first, second, "the fingerprint is stable")

	future := time.Now().Add(time.Hour)
	require.NoError(t, os.Chtimes(filepath.Join(root, "lib", "lib.go"), future, future))
	edited, err := fingerprinter.UniverseKey(t.Context(), config)
	require.NoError(t, err)
	assert.NotEqual(t, first, edited, "editing a replace target changes the fingerprint")

	config.BuildFlags = []string{"-tags=extra"}
	flagged, err := fingerprinter.UniverseKey(t.Context(), config)
	require.NoError(t, err)
	assert.NotEqual(t, edited, flagged, "build flags change the fingerprint")
}

func TestTypeUniverseFingerprintHonoursTheEntryLimitOption(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeTree(t, root, map[string]string{
		"site/go.mod": "module example.org/site\n\nreplace example.org/lib => ../lib\n",
		"lib/go.mod":  "module example.org/lib\n",
		"lib/a.go":    "package lib\n",
		"lib/b.go":    "package lib\n",
	})
	config := inspector_dto.Config{}
	config.BaseDir = filepath.Join(root, "site")

	_, err := NewUniverseFingerprinter(nil, WithMaxReplaceTargetEntries(1)).UniverseKey(t.Context(), config)
	require.ErrorIs(t, err, ErrReplaceTargetTooLarge)

	_, err = NewUniverseFingerprinter(nil, WithMaxReplaceTargetEntries(0)).UniverseKey(t.Context(), config)
	require.NoError(t, err, "a non-positive limit keeps the default")
}

func TestTypeUniverseFingerprintWithoutGoMod(t *testing.T) {
	t.Parallel()

	config := inspector_dto.Config{}
	config.BaseDir = t.TempDir()

	key, err := NewUniverseFingerprinter(nil).UniverseKey(t.Context(), config)

	require.NoError(t, err)
	assert.NotEmpty(t, key.Fingerprint)
	assert.Equal(t, config.BaseDir, key.ModuleRoot)
}

func TestUniverseFingerprinterMemoisesUnchangedModules(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeTree(t, root, map[string]string{
		"site/go.mod": "module example.org/site\n\nreplace example.org/lib => ../lib\n",
		"lib/go.mod":  "module example.org/lib\n",
		"lib/lib.go":  "package lib\n",
	})
	config := inspector_dto.Config{}
	config.BaseDir = filepath.Join(root, "site")
	fingerprinter := NewUniverseFingerprinter(nil)

	first, err := fingerprinter.UniverseKey(t.Context(), config)
	require.NoError(t, err)
	second, err := fingerprinter.UniverseKey(t.Context(), config)
	require.NoError(t, err)
	assert.Equal(t, first, second)
	assert.Equal(t, UniverseFingerprinterStats{Computations: 1, MemoHits: 1, ReplaceWalks: 2}, fingerprinter.Stats())

	future := time.Now().Add(time.Hour)
	require.NoError(t, os.Chtimes(filepath.Join(root, "lib", "lib.go"), future, future))
	edited, err := fingerprinter.UniverseKey(t.Context(), config)
	require.NoError(t, err)
	assert.NotEqual(t, first, edited, "a replace-target edit invalidates the memo")

	require.NoError(t, os.WriteFile(filepath.Join(root, "site", "go.mod"), []byte("module example.org/site\n\nrequire example.org/x v1.0.0\n"), 0o600))
	rewritten, err := fingerprinter.UniverseKey(t.Context(), config)
	require.NoError(t, err)
	assert.NotEqual(t, edited, rewritten, "a go.mod edit invalidates the memo")
	assert.Equal(t, int64(3), fingerprinter.Stats().Computations)
}

func TestUniverseFingerprinterCoversTheLoaderKind(t *testing.T) {
	t.Parallel()

	config := inspector_dto.Config{}
	config.BaseDir = t.TempDir()
	fingerprinter := NewUniverseFingerprinter(nil)

	quick, err := fingerprinter.UniverseKey(t.Context(), config)
	require.NoError(t, err)
	config.UseStandardLoader = true
	standard, err := fingerprinter.UniverseKey(t.Context(), config)
	require.NoError(t, err)

	assert.NotEqual(t, quick.Fingerprint, standard.Fingerprint)
}

func TestUniverseFingerprinterCoversTheVendorManifest(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeTree(t, root, map[string]string{"go.mod": "module example.org/site\n"})
	config := inspector_dto.Config{}
	config.BaseDir = root
	fingerprinter := NewUniverseFingerprinter(nil)

	before, err := fingerprinter.UniverseKey(t.Context(), config)
	require.NoError(t, err)
	writeTree(t, root, map[string]string{"vendor/modules.txt": "# example.org/x v1.0.0\n"})
	after, err := fingerprinter.UniverseKey(t.Context(), config)
	require.NoError(t, err)

	assert.NotEqual(t, before.Fingerprint, after.Fingerprint)
}

func TestUniverseFingerprinterProbesTheLoaderToolchain(t *testing.T) {
	binDirectory := t.TempDir()
	fakeGo := filepath.Join(binDirectory, "go")
	writeFakeGo := func(goVersion string) {
		script := "#!/bin/sh\nv=" + goVersion + "\nwhile IFS= read -r line; do case \"$line\" in \"toolchain go1.99\") v=go1.99;; esac; done < go.mod\n" +
			"printf '{\"GOVERSION\":\"%s\",\"GOROOT\":\"/fake\",\"GOFLAGS\":\"\",\"GOEXPERIMENT\":\"\"}' \"$v\"\n"
		require.NoError(t, os.WriteFile(fakeGo, []byte(script), 0o700))
		future := time.Now().Add(time.Duration(len(goVersion)) * time.Hour)
		require.NoError(t, os.Chtimes(fakeGo, future, future))
	}
	writeFakeGo("go1.30")
	t.Setenv("PATH", binDirectory)

	root := t.TempDir()
	writeTree(t, root, map[string]string{
		"a/go.mod": "module example.org/a\n\ngo 1.25\n",
		"b/go.mod": "module example.org/b\n\ngo 1.25\n\ntoolchain go1.99\n",
	})
	fingerprinter := NewUniverseFingerprinter(nil)
	configA := inspector_dto.Config{}
	configA.BaseDir = filepath.Join(root, "a")

	first, err := fingerprinter.UniverseKey(t.Context(), configA)
	require.NoError(t, err)
	writeFakeGo("go1.31")
	upgraded, err := fingerprinter.UniverseKey(t.Context(), configA)
	require.NoError(t, err)
	assert.NotEqual(t, first.Fingerprint, upgraded.Fingerprint, "a different toolchain changes the key")

	identityA, err := fingerprinter.probe.identity(t.Context(), configA, []byte("module example.org/a\n\ngo 1.25\n"))
	require.NoError(t, err)
	configB := inspector_dto.Config{}
	configB.BaseDir = filepath.Join(root, "b")
	identityB, err := fingerprinter.probe.identity(t.Context(), configB, []byte("module example.org/b\n\ngo 1.25\n\ntoolchain go1.99\n"))
	require.NoError(t, err)
	assert.Contains(t, identityB, "GOVERSION=go1.99")
	assert.NotEqual(t, identityA, identityB, "one go binary resolves a toolchain per module")
}

func TestUniverseFingerprinterWithoutAGoCommand(t *testing.T) {
	t.Setenv("PATH", t.TempDir())

	config := inspector_dto.Config{}
	config.BaseDir = t.TempDir()
	identity, err := newToolchainProbe().identity(t.Context(), config, nil)

	require.NoError(t, err)
	assert.Contains(t, identity, toolchainUnavailablePrefix)
}

func TestUniverseFingerprinterSkipsNodeModulesInReplaceTargets(t *testing.T) {
	t.Parallel()

	tree := map[string]string{
		"site/go.mod": "module example.org/site\n\nreplace example.org/lib => ../lib\n",
		"lib/go.mod":  "module example.org/lib\n",
		"lib/lib.go":  "package lib\n",
	}
	for index := range 20 {
		tree[filepath.Join("lib", "node_modules", "pkg", "f"+strconv.Itoa(index)+".go")] = "package pkg\n"
	}
	root := t.TempDir()
	writeTree(t, root, tree)
	config := inspector_dto.Config{}
	config.BaseDir = filepath.Join(root, "site")

	_, err := NewUniverseFingerprinter(nil, WithMaxReplaceTargetEntries(4)).UniverseKey(t.Context(), config)

	require.NoError(t, err, "node_modules is pruned before its entries count against the limit")
}

type fakeReplaceTargetVersions struct {
	version atomic.Uint64
	covered atomic.Bool
}

func (f *fakeReplaceTargetVersions) RootsVersion([]string) (uint64, bool) {
	return f.version.Load(), f.covered.Load()
}

func TestUniverseFingerprinterTrustsReplaceTargetVersions(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeTree(t, root, map[string]string{
		"site/go.mod": "module example.org/site\n\nreplace example.org/lib => ../lib\n",
		"lib/go.mod":  "module example.org/lib\n",
		"lib/lib.go":  "package lib\n",
	})
	config := inspector_dto.Config{}
	config.BaseDir = filepath.Join(root, "site")
	versions := &fakeReplaceTargetVersions{}
	versions.covered.Store(true)
	fingerprinter := NewUniverseFingerprinter(nil, WithReplaceTargetVersions(versions))

	first, err := fingerprinter.UniverseKey(t.Context(), config)
	require.NoError(t, err)
	future := time.Now().Add(time.Hour)
	require.NoError(t, os.Chtimes(filepath.Join(root, "lib", "lib.go"), future, future))
	trusted, err := fingerprinter.UniverseKey(t.Context(), config)
	require.NoError(t, err)
	assert.Equal(t, first, trusted, "an unchanged version skips the replace-target walk")

	versions.version.Add(1)
	changed, err := fingerprinter.UniverseKey(t.Context(), config)
	require.NoError(t, err)
	assert.NotEqual(t, first, changed, "a reported change walks again")

	versions.covered.Store(false)
	require.NoError(t, os.Chtimes(filepath.Join(root, "lib", "lib.go"), future.Add(time.Hour), future.Add(time.Hour)))
	uncovered, err := fingerprinter.UniverseKey(t.Context(), config)
	require.NoError(t, err)
	assert.NotEqual(t, changed, uncovered, "without coverage the walk decides")
}
