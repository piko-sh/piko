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
	"context"
	"crypto/sha256"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/cespare/xxhash/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/testutil/allocbudget"
)

func writeTree(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for relativePath, content := range files {
		absolutePath := filepath.Join(root, filepath.FromSlash(relativePath))
		require.NoError(t, os.MkdirAll(filepath.Dir(absolutePath), 0o755))
		require.NoError(t, os.WriteFile(absolutePath, []byte(content), 0o600))
	}
}

func replaceTargetDigest(t *testing.T, projectDirectory string, maxEntries int) ([]byte, error) {
	t.Helper()
	goMod, err := readDependencyFile(projectDirectory, goModFileName, nil)
	require.NoError(t, err)
	hasher := sha256.New()
	if err := hashLocalReplaceTargets(t.Context(), hasher, projectDirectory, goMod, maxEntries); err != nil {
		return nil, err
	}
	return hasher.Sum(nil), nil
}

func TestLocalReplaceTargets(t *testing.T) {
	t.Parallel()

	goMod := []byte(`module example.org/site

require example.org/lib v1.0.0

replace example.org/lib => ../lib
replace example.org/abs => /opt/abs
replace example.org/remote => example.org/fork v1.2.0
replace example.org/dup => ../lib/
`)
	targets, err := localReplaceTargets("/work/site", goMod)

	require.NoError(t, err)
	assert.Equal(t, []string{"/opt/abs", "/work/lib"}, targets, "local targets only, absolute, cleaned and de-duplicated")

	none, err := localReplaceTargets("/work/site", nil)
	require.NoError(t, err)
	assert.Empty(t, none, "a project without go.mod has no targets")

	_, err = localReplaceTargets("/work/site", []byte("module ("))
	require.Error(t, err)
}

func TestReplaceTargetDigestIgnoresNestedModulesAndNonPackageDirectories(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeTree(t, root, map[string]string{
		"lib/go.mod":                       "module example.org/lib\n",
		"lib/lib.go":                       "package lib\n",
		"lib/lib_test.go":                  "package lib\n",
		"lib/vendor/x/x.go":                "package x\n",
		"lib/testdata/fixture.go":          "package fixture\n",
		"lib/.cache/c.go":                  "package c\n",
		"lib/_build/b.go":                  "package b\n",
		"lib/site/go.mod":                  "module example.org/site\n\nreplace example.org/lib => ../\n",
		"lib/site/dist/generated.go":       "package dist\n",
		"lib/site/pages/main/generated.go": "package main\n",
	})
	project := filepath.Join(root, "lib", "site")

	before, err := replaceTargetDigest(t, project, defaultMaxReplaceTargetEntries)
	require.NoError(t, err)

	for _, relativePath := range []string{"lib/site/dist/generated.go", "lib/vendor/x/x.go", "lib/testdata/fixture.go", "lib/.cache/c.go", "lib/_build/b.go", "lib/lib_test.go"} {
		future := time.Now().Add(time.Hour)
		require.NoError(t, os.Chtimes(filepath.Join(root, filepath.FromSlash(relativePath)), future, future))
	}
	after, err := replaceTargetDigest(t, project, defaultMaxReplaceTargetEntries)
	require.NoError(t, err)
	assert.Equal(t, before, after, "a project inside its replace target must not see its own output, vendored code, test data or hidden directories in the key")

	future := time.Now().Add(2 * time.Hour)
	require.NoError(t, os.Chtimes(filepath.Join(root, "lib", "lib.go"), future, future))
	changed, err := replaceTargetDigest(t, project, defaultMaxReplaceTargetEntries)
	require.NoError(t, err)
	assert.NotEqual(t, before, changed, "editing a package file of the target changes the key")
}

func TestReplaceTargetDigestEnforcesTheEntryLimit(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeTree(t, root, map[string]string{
		"site/go.mod": "module example.org/site\n\nreplace example.org/lib => ../lib\n",
		"lib/go.mod":  "module example.org/lib\n",
		"lib/a.go":    "package lib\n",
		"lib/b.go":    "package lib\n",
		"lib/c.go":    "package lib\n",
	})

	_, err := replaceTargetDigest(t, filepath.Join(root, "site"), 2)

	require.ErrorIs(t, err, ErrReplaceTargetTooLarge)
}

func TestReplaceTargetDigestToleratesAMissingTarget(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeTree(t, root, map[string]string{
		"site/go.mod": "module example.org/site\n\nreplace example.org/lib => ../missing\n",
	})

	_, err := replaceTargetDigest(t, filepath.Join(root, "site"), defaultMaxReplaceTargetEntries)

	require.NoError(t, err)
}

func TestReplaceTargetDigestSkipsAnUnreadableDirectory(t *testing.T) {
	t.Parallel()
	if os.Geteuid() == 0 {
		t.Skip("permission bits do not restrict root")
	}

	root := t.TempDir()
	writeTree(t, root, map[string]string{
		"site/go.mod":        "module example.org/site\n\nreplace example.org/lib => ../lib\n",
		"lib/go.mod":         "module example.org/lib\n",
		"lib/lib.go":         "package lib\n",
		"lib/locked/hide.go": "package locked\n",
	})
	locked := filepath.Join(root, "lib", "locked")
	require.NoError(t, os.Chmod(locked, 0o000))
	t.Cleanup(func() { _ = os.Chmod(locked, 0o755) })

	_, err := replaceTargetDigest(t, filepath.Join(root, "site"), defaultMaxReplaceTargetEntries)

	require.NoError(t, err, "an unreadable directory in a replace target is skipped, not fatal")
}

func TestReplaceTargetDigestStopsWhenTheContextEnds(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeTree(t, root, map[string]string{
		"site/go.mod": "module example.org/site\n\nreplace example.org/lib => ../lib\n",
		"lib/go.mod":  "module example.org/lib\n",
		"lib/lib.go":  "package lib\n",
	})
	goMod, err := readDependencyFile(filepath.Join(root, "site"), goModFileName, nil)
	require.NoError(t, err)
	ctx, cancel := context.WithCancelCause(t.Context())
	cancel(errFingerprintTestCancelled)

	err = hashLocalReplaceTargets(ctx, sha256.New(), filepath.Join(root, "site"), goMod, defaultMaxReplaceTargetEntries)

	require.ErrorIs(t, err, errFingerprintTestCancelled)
}

func TestReadDependencyFile(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeTree(t, root, map[string]string{"go.mod": "module example.org/site\n"})

	content, err := readDependencyFile(root, goModFileName, nil)
	require.NoError(t, err)
	assert.Equal(t, "module example.org/site\n", string(content))

	missing, err := readDependencyFile(root, goSumFileName, nil)
	require.NoError(t, err)
	assert.Nil(t, missing, "a missing file reads as nil")

	absent, err := readDependencyFile(filepath.Join(root, "nowhere"), goModFileName, nil)
	require.NoError(t, err)
	assert.Nil(t, absent, "a missing directory reads as nil")
}

func TestLocalReplaceTargetsToleratesUnknownDirectives(t *testing.T) {
	t.Parallel()

	goMod := []byte("module example.org/site\n\ngo 1.27.0\n\nfuturedirective foo\n\nreplace (\n\texample.org/lib => ../lib\n\texample.org/q v1.0.0 => \"../quoted dir\"\n\texample.org/mod => example.org/fork v1.0.0\n)\n")

	targets, err := localReplaceTargets("/work/site", goMod)

	require.NoError(t, err, "a directive this toolchain does not know must not fail the fingerprint")
	assert.Equal(t, []string{"/work/lib", "/work/quoted dir"}, targets, "block replacements, versions and quoted paths are read")
}

func TestReplaceTargetDigestHashesEachSourcesPathSizeAndModificationTime(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeTree(t, root, map[string]string{
		"lib/go.mod":         "module example.org/lib\n",
		"lib/lib.go":         "package lib\n",
		"lib/inner/inner.go": "package inner // inner\n",
		"site/go.mod":        "module example.org/site\n\nreplace example.org/lib => ../lib\n",
	})
	modified := time.Date(2026, time.March, 4, 5, 6, 7, 8, time.UTC)
	for _, relativePath := range []string{"lib/go.mod", "lib/lib.go", "lib/inner/inner.go"} {
		require.NoError(t, os.Chtimes(filepath.Join(root, filepath.FromSlash(relativePath)), modified, modified))
	}
	target := filepath.ToSlash(filepath.Join(root, "lib"))
	expected := sha256.New()
	for _, line := range []string{
		target + "/go.mod\x1f23\x1f" + strconv.FormatInt(modified.UnixNano(), 10) + "\n",
		target + "/inner/inner.go\x1f23\x1f" + strconv.FormatInt(modified.UnixNano(), 10) + "\n",
		target + "/lib.go\x1f12\x1f" + strconv.FormatInt(modified.UnixNano(), 10) + "\n",
	} {
		_, err := expected.Write([]byte(line))
		require.NoError(t, err)
	}

	digest, err := replaceTargetDigest(t, filepath.Join(root, "site"), defaultMaxReplaceTargetEntries)

	require.NoError(t, err)
	assert.Equal(t, expected.Sum(nil), digest)
	directoryDigest, err := replaceDirectoryDigest(filepath.Join(root, "lib"))
	require.NoError(t, err)
	assert.Equal(t, xxhash.Sum64String("go.mod\x1f23\x1f"+strconv.FormatInt(modified.UnixNano(), 10)+"\nlib.go\x1f12\x1f"+strconv.FormatInt(modified.UnixNano(), 10)+"\n"), directoryDigest)
}

func TestWriteDirectoryFileIdentityAllocatesNothing(t *testing.T) {
	filePath := filepath.Join(t.TempDir(), "lib.go")
	require.NoError(t, os.WriteFile(filePath, []byte("package lib\n"), 0o600))
	info, err := os.Stat(filePath)
	require.NoError(t, err)
	digest := xxhash.New()

	allocbudget.Assert(t, allocbudget.Budget{Allocs: 0, Bytes: 0}, func() {
		writeDirectoryFileIdentity(digest, info)
	})
}
