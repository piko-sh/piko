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
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/generator/generator_domain"
	"piko.sh/piko/internal/midend/midend_dto"
	"piko.sh/safedisk"
)

const (
	testStarSVG      = `<svg viewBox="0 0 24 24" width="24" height="24" class="icon icon"><path d="M12 2l3 7h7l-5.5 4 2 7L12 16l-6.5 4 2-7L2 9h7z"/></svg>`
	testArrowSVG     = `<svg viewBox="0 0 16 16" fill="none"><path d="M2 8h12"/></svg>`
	testGradientSVG  = `<svg viewBox="0 0 24 24"><defs><linearGradient id="g"><stop offset="0%"/></linearGradient></defs><rect fill="url(#g)" width="24" height="24"/></svg>`
	testMalformedSVG = `<svg viewBox="0 0 24 24"><path d="M0 0"></g></svg>`
)

func TestSVGCatalogueAdapter_NewAndNilSandbox(t *testing.T) {
	t.Parallel()

	adapter, err := NewSVGCatalogueAdapter(nil)
	require.ErrorIs(t, err, ErrSVGCatalogueNilSandbox)
	assert.Nil(t, adapter)

	var nilAdapter *SVGCatalogueAdapter
	_, _, err = nilAdapter.LoadSnapshot(t.Context(), []string{"@/icons/star.svg"}, nil)
	require.ErrorIs(t, err, ErrSVGCatalogueNilSandbox)

	zeroAdapter := &SVGCatalogueAdapter{}
	_, _, err = zeroAdapter.LoadSnapshot(t.Context(), []string{"@/icons/star.svg"}, nil)
	require.ErrorIs(t, err, ErrSVGCatalogueNilSandbox)

	sandbox := safedisk.NewMockSandbox("/project", safedisk.ModeReadOnly)
	t.Cleanup(func() { _ = sandbox.Close() })

	configured, err := NewSVGCatalogueAdapter(
		sandbox,
		nil,
		WithSVGMaxEntries(0),
		WithSVGMaxTotalBytes(-1),
		WithSVGMaxFileBytes(0),
		WithSVGMaxDynamicPerPrefix(-5),
	)
	require.NoError(t, err)
	assert.Equal(t, defaultSVGMaxEntries, configured.maxEntries)
	assert.Equal(t, defaultSVGMaxTotalBytes, configured.maxTotalBytes)
	assert.Equal(t, defaultSVGMaxFileBytes, configured.maxFileBytes)
	assert.Equal(t, defaultSVGMaxDynamicPerPrefix, configured.maxDynamicPerPrefix)
}

func TestWithSVGEntryCacheLimits_ConfigureTheEntryCache(t *testing.T) {
	t.Parallel()

	adapter, err := NewSVGCatalogueAdapter(openTestReadOnlySandbox(t, t.TempDir()),
		WithSVGEntryCacheMaxEntries(1),
		WithSVGEntryCacheMaxBytes(1<<20))
	require.NoError(t, err)
	assert.Equal(t, 1, adapter.entryCacheMaxEntries)
	assert.Equal(t, int64(1<<20), adapter.entryCacheMaxBytes)

	first := svgEntryCacheKey{assetID: "a", relativePath: "a.svg", digest: "1"}
	second := svgEntryCacheKey{assetID: "b", relativePath: "b.svg", digest: "2"}
	require.NoError(t, adapter.entryCache.Put(first, midend_dto.SVGAssetEntry{AssetID: "a"}))
	require.NoError(t, adapter.entryCache.Put(second, midend_dto.SVGAssetEntry{AssetID: "b"}))
	_, firstFound := adapter.entryCache.Get(first)
	assert.False(t, firstFound, "a cache of one entry evicts the older entry")

	defaults, err := NewSVGCatalogueAdapter(openTestReadOnlySandbox(t, t.TempDir()),
		WithSVGEntryCacheMaxEntries(0),
		WithSVGEntryCacheMaxBytes(-1))
	require.NoError(t, err)
	assert.Equal(t, defaultSVGEntryCacheMaxEntries, defaults.entryCacheMaxEntries)
	assert.Equal(t, int64(defaultSVGEntryCacheMaxBytes), defaults.entryCacheMaxBytes)
}

func TestDisabledSVGCatalogue(t *testing.T) {
	t.Parallel()

	disabled := DisabledSVGCatalogue()
	require.NotNil(t, disabled)

	snapshot, digests, err := disabled.LoadSnapshot(
		t.Context(),
		[]string{"@/icons/star.svg", "../would-fail-if-enabled.svg"},
		[]string{"@/icons/"},
	)
	require.NoError(t, err)
	assert.Nil(t, snapshot)
	assert.Nil(t, digests)

	cancelledCtx, cancel := context.WithCancelCause(t.Context())
	cause := errors.New("stop disabled load")
	cancel(cause)

	_, _, err = disabled.LoadSnapshot(cancelledCtx, []string{"@/icons/star.svg"}, nil)
	require.ErrorIs(t, err, cause)
}

func TestSVGCatalogueAdapter_StaticHitsMissesAndAlias(t *testing.T) {
	t.Parallel()

	projectDir := t.TempDir()
	writeTestSVGFile(t, projectDir, "lib/icons/star.svg", testStarSVG)
	writeTestSVGFile(t, projectDir, "lib/icons/arrow.svg", testArrowSVG)
	writeTestSVGFile(t, projectDir, "lib/icons/grad.svg", testGradientSVG)

	sandbox := openTestReadOnlySandbox(t, projectDir)
	adapter, err := NewSVGCatalogueAdapter(sandbox, WithSVGModuleName("example.com/app"))
	require.NoError(t, err)

	snapshot, digests, err := adapter.LoadSnapshot(
		t.Context(),
		[]string{
			"@/lib/icons/star.svg",
			"@/lib/icons/star.svg",
			"example.com/app/lib/icons/arrow.svg",
			"./lib/icons/grad.svg",
			"@/lib/icons/missing.svg",
			"@/lib/icons",
		},
		nil,
	)
	require.NoError(t, err)
	require.NotNil(t, snapshot)
	assert.False(t, snapshot.Truncated)
	assert.Equal(t, int64(len(testStarSVG)+len(testArrowSVG)+len(testGradientSVG)), snapshot.TotalBytes)

	starHit := snapshot.Lookup("@/lib/icons/star.svg")
	require.True(t, starHit.Found)
	assert.True(t, starHit.Entry.Valid)
	assert.Equal(t, "example.com/app/lib/icons/star.svg", starHit.Entry.AssetID)
	assert.Equal(t, "example.com/app/lib/icons/star.svg", starHit.Entry.EscapedID)
	assert.Equal(t, "0 0 24 24", starHit.Entry.ViewBox)
	assert.Equal(t, "24", starHit.Entry.Width)
	assert.Equal(t, "24", starHit.Entry.Height)
	assert.Equal(t, `class="icon" viewBox="0 0 24 24" width="24" height="24"`, starHit.Entry.OpenTagAttrs)
	assert.Contains(t, starHit.Entry.SymbolMarkup, `<symbol id="example.com/app/lib/icons/star.svg" viewBox="0 0 24 24">`)
	assert.Equal(t, expectedSVGDigest(testStarSVG), starHit.Entry.Digest)
	assert.Equal(t, starHit.Entry.Digest, digests["@/lib/icons/star.svg"])

	arrowHit := snapshot.Lookup("example.com/app/lib/icons/arrow.svg")
	require.True(t, arrowHit.Found)
	assert.True(t, arrowHit.Entry.Valid)
	assert.Equal(t, "example.com/app/lib/icons/arrow.svg", arrowHit.Entry.AssetID)
	assert.Equal(t, expectedSVGDigest(testArrowSVG), digests["example.com/app/lib/icons/arrow.svg"])

	gradHit := snapshot.Lookup("lib/icons/grad.svg")
	require.True(t, gradHit.Found)
	assert.True(t, gradHit.Entry.Valid)
	assert.Contains(t, gradHit.Entry.SymbolMarkup, `<symbol id="lib/icons/grad.svg"`)

	assert.False(t, snapshot.Lookup("@/lib/icons/missing.svg").Found)
	assert.Equal(t, svgMissingDigest, digests["@/lib/icons/missing.svg"])

	assert.False(t, snapshot.Lookup("@/lib/icons").Found)
	assert.Equal(t, svgMissingDigest, digests["@/lib/icons"])
}

func TestSVGCatalogueAdapter_MalformedSVGGracefulFallback(t *testing.T) {
	t.Parallel()

	projectDir := t.TempDir()
	writeTestSVGFile(t, projectDir, "icons/broken.svg", testMalformedSVG)
	writeTestSVGFile(t, projectDir, "icons/valid.svg", testArrowSVG)

	sandbox := openTestReadOnlySandbox(t, projectDir)
	adapter, err := NewSVGCatalogueAdapter(sandbox)
	require.NoError(t, err)

	snapshot, digests, err := adapter.LoadSnapshot(
		t.Context(),
		[]string{"@/icons/broken.svg"},
		[]string{"@/icons/"},
	)
	require.NoError(t, err)
	require.NotNil(t, snapshot)

	broken := snapshot.Lookup("@/icons/broken.svg")
	require.True(t, broken.Found)
	assert.False(t, broken.Entry.Valid)
	assert.Empty(t, broken.Entry.SymbolMarkup)
	assert.Empty(t, broken.Entry.OpenTagAttrs)
	assert.Equal(t, expectedSVGDigest(testMalformedSVG), broken.Entry.Digest)
	assert.Equal(t, broken.Entry.Digest, digests["@/icons/broken.svg"])

	dirEntry, ok := snapshot.LookupDynamicDirectory("@/icons/")
	require.True(t, ok)
	require.Len(t, dirEntry.Entries, 1)
	assert.Equal(t, "@/icons/valid.svg", dirEntry.Entries[0].AssetID)
	assert.True(t, dirEntry.Entries[0].Valid)
	initialDirDigest := dirEntry.DirectoryDigest

	writeTestSVGFile(t, projectDir, "icons/broken.svg", testStarSVG)
	reloaded, reloadedDigests, err := adapter.LoadSnapshot(
		t.Context(),
		[]string{"@/icons/broken.svg"},
		[]string{"@/icons/"},
	)
	require.NoError(t, err)
	assert.True(t, reloaded.Lookup("@/icons/broken.svg").Entry.Valid)
	assert.NotEqual(t, initialDirDigest, reloadedDigests["@/icons/"])
	fixedDir, ok := reloaded.LookupDynamicDirectory("@/icons/")
	require.True(t, ok)
	assert.Len(t, fixedDir.Entries, 2)
}

func TestSVGCatalogueAdapter_DynamicDirectoryAndHelperNames(t *testing.T) {
	t.Parallel()

	projectDir := t.TempDir()
	writeTestSVGFile(t, projectDir, "lib/icons/zeta.svg", testArrowSVG)
	writeTestSVGFile(t, projectDir, "lib/icons/alpha.svg", testStarSVG)
	writeTestSVGFile(t, projectDir, "lib/icons/nested/beta.svg", testArrowSVG)
	writeTestSVGFile(t, projectDir, "lib/icons/README.md", "ignored")
	writeTestSVGFile(t, projectDir, "a-b/one.svg", testArrowSVG)
	writeTestSVGFile(t, projectDir, "a_b/one.svg", testArrowSVG)

	sandbox := openTestReadOnlySandbox(t, projectDir)
	adapter, err := NewSVGCatalogueAdapter(sandbox)
	require.NoError(t, err)

	snapshot, digests, err := adapter.LoadSnapshot(
		t.Context(),
		[]string{"@/lib/icons/alpha.svg"},
		[]string{"@/lib/icons", "@/a-b/", "@/a_b/", "@/missing-dir/", "@/lib/icons/README.md"},
	)
	require.NoError(t, err)

	iconsDir, ok := snapshot.LookupDynamicDirectory("@/lib/icons/")
	require.True(t, ok)
	assert.False(t, iconsDir.Truncated)
	assert.True(t, token.IsExported(iconsDir.HelperName), "helper %q must be an exported Go identifier", iconsDir.HelperName)
	assert.True(t, strings.HasPrefix(iconsDir.HelperName, "LookupSVG_"))
	assert.Equal(t, iconsDir.DirectoryDigest, digests["@/lib/icons/"])
	require.Len(t, iconsDir.Entries, 3)
	assert.Equal(t, "@/lib/icons/alpha.svg", iconsDir.Entries[0].AssetID)
	assert.Equal(t, "@/lib/icons/nested/beta.svg", iconsDir.Entries[1].AssetID)
	assert.Equal(t, "@/lib/icons/zeta.svg", iconsDir.Entries[2].AssetID)

	expectedBytes := int64(len(testStarSVG) + 4*len(testArrowSVG))
	assert.Equal(t, expectedBytes, snapshot.TotalBytes)

	dashDir, ok := snapshot.LookupDynamicDirectory("@/a-b/")
	require.True(t, ok)
	underDir, ok := snapshot.LookupDynamicDirectory("@/a_b/")
	require.True(t, ok)
	assert.NotEqual(t, dashDir.HelperName, underDir.HelperName)

	_, hasMissing := snapshot.LookupDynamicDirectory("@/missing-dir/")
	assert.False(t, hasMissing)
	assert.Equal(t, svgMissingDigest, digests["@/missing-dir/"])

	_, hasFileAsDir := snapshot.LookupDynamicDirectory("@/lib/icons/README.md/")
	assert.False(t, hasFileAsDir)
	assert.Equal(t, svgMissingDigest, digests["@/lib/icons/README.md/"])
}

func TestSVGCatalogueAdapter_LimitsAndTruncation(t *testing.T) {
	t.Parallel()

	t.Run("maxFileBytes rejects oversized file without silent truncation", func(t *testing.T) {
		t.Parallel()

		projectDir := t.TempDir()
		exactSVG := `<svg><path d="M0 0"/></svg>`
		oversizedSVG := exactSVG + " "
		writeTestSVGFile(t, projectDir, "icons/exact.svg", exactSVG)
		writeTestSVGFile(t, projectDir, "icons/oversized.svg", oversizedSVG)

		sandbox := openTestReadOnlySandbox(t, projectDir)
		adapter, err := NewSVGCatalogueAdapter(sandbox, WithSVGMaxFileBytes(int64(len(exactSVG))))
		require.NoError(t, err)

		snapshot, _, err := adapter.LoadSnapshot(t.Context(), []string{"@/icons/exact.svg"}, nil)
		require.NoError(t, err)
		assert.True(t, snapshot.Lookup("@/icons/exact.svg").Found)

		snapshot, digests, err := adapter.LoadSnapshot(t.Context(), []string{"@/icons/oversized.svg"}, nil)
		require.ErrorIs(t, err, ErrSVGFileTooLarge)
		require.NotNil(t, snapshot)
		assert.True(t, snapshot.Truncated)
		assert.Equal(t, "true", digests[svgTruncatedDigestKey])
		assert.False(t, snapshot.Lookup("@/icons/oversized.svg").Found)
	})

	t.Run("maxFileBytes detects truncation via LimitReader when mock sandbox reads", func(t *testing.T) {
		t.Parallel()

		sandbox := safedisk.NewMockSandbox("/project", safedisk.ModeReadOnly)
		t.Cleanup(func() { _ = sandbox.Close() })
		sandbox.AddFile("icons/big.svg", []byte(testStarSVG))

		adapter, err := NewSVGCatalogueAdapter(sandbox, WithSVGMaxFileBytes(16))
		require.NoError(t, err)

		snapshot, _, err := adapter.LoadSnapshot(t.Context(), []string{"@/icons/big.svg"}, nil)
		require.ErrorIs(t, err, ErrSVGFileTooLarge)
		require.NotNil(t, snapshot)
		assert.True(t, snapshot.Truncated)
		assert.False(t, snapshot.Lookup("@/icons/big.svg").Found)
	})

	t.Run("maxTotalBytes caps cumulative reads", func(t *testing.T) {
		t.Parallel()

		projectDir := t.TempDir()
		writeTestSVGFile(t, projectDir, "icons/a.svg", testArrowSVG)
		writeTestSVGFile(t, projectDir, "icons/b.svg", testArrowSVG)

		sandbox := openTestReadOnlySandbox(t, projectDir)
		limit := int64(len(testArrowSVG) + 5)
		adapter, err := NewSVGCatalogueAdapter(sandbox, WithSVGMaxTotalBytes(limit))
		require.NoError(t, err)

		snapshot, _, err := adapter.LoadSnapshot(t.Context(), []string{"@/icons/a.svg", "@/icons/b.svg"}, nil)
		require.ErrorIs(t, err, generator_domain.ErrSVGCatalogueTotalBytesExceeded)
		require.NotNil(t, snapshot)
		assert.True(t, snapshot.Truncated)
		assert.LessOrEqual(t, snapshot.TotalBytes, limit)
		assert.True(t, snapshot.Lookup("@/icons/a.svg").Found)
		assert.False(t, snapshot.Lookup("@/icons/b.svg").Found)
	})

	t.Run("maxEntries caps total entries across static assets", func(t *testing.T) {
		t.Parallel()

		projectDir := t.TempDir()
		writeTestSVGFile(t, projectDir, "icons/a.svg", testArrowSVG)
		writeTestSVGFile(t, projectDir, "icons/b.svg", testArrowSVG)
		writeTestSVGFile(t, projectDir, "icons/c.svg", testArrowSVG)

		sandbox := openTestReadOnlySandbox(t, projectDir)
		adapter, err := NewSVGCatalogueAdapter(sandbox, WithSVGMaxEntries(2))
		require.NoError(t, err)

		snapshot, _, err := adapter.LoadSnapshot(
			t.Context(),
			[]string{"@/icons/a.svg", "@/icons/b.svg", "@/icons/c.svg"},
			nil,
		)
		require.ErrorIs(t, err, generator_domain.ErrSVGCatalogueEntriesExceeded)
		require.NotNil(t, snapshot)
		assert.True(t, snapshot.Truncated)
		assert.Len(t, snapshot.Assets, 2)
		assert.False(t, snapshot.Lookup("@/icons/c.svg").Found)
	})

	t.Run("maxEntries caps entries loaded inside dynamic directory", func(t *testing.T) {
		t.Parallel()

		projectDir := t.TempDir()
		writeTestSVGFile(t, projectDir, "icons/a.svg", testArrowSVG)
		writeTestSVGFile(t, projectDir, "icons/b.svg", testArrowSVG)

		sandbox := openTestReadOnlySandbox(t, projectDir)
		adapter, err := NewSVGCatalogueAdapter(sandbox, WithSVGMaxEntries(1))
		require.NoError(t, err)

		snapshot, _, err := adapter.LoadSnapshot(t.Context(), nil, []string{"@/icons/"})
		require.ErrorIs(t, err, generator_domain.ErrSVGCatalogueEntriesExceeded)
		require.NotNil(t, snapshot)
		assert.True(t, snapshot.Truncated)
	})

	t.Run("maxDynamicPerPrefix caps entries per dynamic directory", func(t *testing.T) {
		t.Parallel()

		projectDir := t.TempDir()
		writeTestSVGFile(t, projectDir, "icons/a.svg", testArrowSVG)
		writeTestSVGFile(t, projectDir, "icons/b.svg", testArrowSVG)
		writeTestSVGFile(t, projectDir, "icons/c.svg", testArrowSVG)

		sandbox := openTestReadOnlySandbox(t, projectDir)
		adapter, err := NewSVGCatalogueAdapter(sandbox, WithSVGMaxDynamicPerPrefix(2))
		require.NoError(t, err)

		snapshot, digests, err := adapter.LoadSnapshot(t.Context(), nil, []string{"@/icons/"})
		require.ErrorIs(t, err, generator_domain.ErrSVGDynamicDirectoryLimitExceeded)
		require.NotNil(t, snapshot)
		assert.True(t, snapshot.Truncated)

		dirEntry, ok := snapshot.LookupDynamicDirectory("@/icons/")
		require.True(t, ok)
		assert.True(t, dirEntry.Truncated)
		assert.Len(t, dirEntry.Entries, 2)
		assert.Equal(t, dirEntry.DirectoryDigest, digests["@/icons/"])
	})
}

func TestSVGCatalogueAdapter_PathTraversalRejection(t *testing.T) {
	t.Parallel()

	projectDir := t.TempDir()
	outsideDir := t.TempDir()
	outsideSVG := filepath.Join(outsideDir, "secret.svg")
	require.NoError(t, os.WriteFile(outsideSVG, []byte(testArrowSVG), 0o600))
	require.NoError(t, os.MkdirAll(filepath.Join(projectDir, "icons"), 0o750))
	require.NoError(t, os.Symlink(outsideSVG, filepath.Join(projectDir, "icons", "escape.svg")))

	sandbox := openTestReadOnlySandbox(t, projectDir)
	adapter, err := NewSVGCatalogueAdapter(sandbox)
	require.NoError(t, err)

	badStaticPaths := []string{
		"",
		"   ",
		".",
		"..",
		"@/",
		"../secret.svg",
		"icons/../../secret.svg",
		"@/../secret.svg",
		"@/icons/../other.svg",
		"/etc/passwd",
		"@//etc/passwd",
		`icons\..\secret.svg`,
		"C:icons/star.svg",
		"icons/star\x00.svg",
		"@/icons/escape.svg",
	}

	for _, badPath := range badStaticPaths {
		t.Run("static_"+badPath, func(t *testing.T) {
			t.Parallel()
			snapshot, digests, loadErr := adapter.LoadSnapshot(t.Context(), []string{badPath}, nil)
			require.ErrorIs(t, loadErr, ErrSVGPathTraversal)
			assert.Nil(t, snapshot)
			assert.Nil(t, digests)
		})
	}

	badDynamicDirectories := []string{
		"",
		"   ",
		".",
		"..",
		"../outside/",
		"icons/../../outside/",
		"@/../outside/",
		"@/icons/../other/",
		"/etc/",
		"@//etc/",
		`icons\..\outside`,
		"C:icons/",
		"icons/\x00bad/",
	}

	for _, badDir := range badDynamicDirectories {
		t.Run("dynamic_"+badDir, func(t *testing.T) {
			t.Parallel()
			snapshot, digests, loadErr := adapter.LoadSnapshot(t.Context(), nil, []string{badDir})
			require.ErrorIs(t, loadErr, ErrSVGPathTraversal)
			assert.Nil(t, snapshot)
			assert.Nil(t, digests)
		})
	}
}

func TestSVGCatalogueAdapter_DeterministicDigestStability(t *testing.T) {
	t.Parallel()

	projectDir := t.TempDir()
	writeTestSVGFile(t, projectDir, "icons/a.svg", testArrowSVG)
	writeTestSVGFile(t, projectDir, "icons/b.svg", testStarSVG)

	sandbox := openTestReadOnlySandbox(t, projectDir)
	adapter, err := NewSVGCatalogueAdapter(sandbox)
	require.NoError(t, err)

	_, digestsOne, err := adapter.LoadSnapshot(
		t.Context(),
		[]string{"@/icons/b.svg", "@/icons/a.svg", "@/icons/future.svg"},
		[]string{"@/icons/"},
	)
	require.NoError(t, err)

	_, digestsTwo, err := adapter.LoadSnapshot(
		t.Context(),
		[]string{"@/icons/a.svg", "@/icons/future.svg", "@/icons/b.svg"},
		[]string{"@/icons"},
	)
	require.NoError(t, err)
	assert.Equal(t, digestsOne, digestsTwo)

	writeTestSVGFile(t, projectDir, "icons/notes.txt", "hello")
	_, digestsWithNote, err := adapter.LoadSnapshot(
		t.Context(),
		[]string{"@/icons/a.svg", "@/icons/b.svg", "@/icons/future.svg"},
		[]string{"@/icons/"},
	)
	require.NoError(t, err)
	assert.Equal(t, digestsOne, digestsWithNote)

	editedArrow := `<svg viewBox="0 0 16 16" fill="none"><path d="M1 8h14"/></svg>`
	writeTestSVGFile(t, projectDir, "icons/a.svg", editedArrow)
	_, digestsAfterEdit, err := adapter.LoadSnapshot(
		t.Context(),
		[]string{"@/icons/a.svg", "@/icons/b.svg", "@/icons/future.svg"},
		[]string{"@/icons/"},
	)
	require.NoError(t, err)
	assert.NotEqual(t, digestsOne["@/icons/a.svg"], digestsAfterEdit["@/icons/a.svg"])
	assert.Equal(t, digestsOne["@/icons/b.svg"], digestsAfterEdit["@/icons/b.svg"])
	assert.NotEqual(t, digestsOne["@/icons/"], digestsAfterEdit["@/icons/"])

	writeTestSVGFile(t, projectDir, "icons/future.svg", testStarSVG)
	_, digestsAfterCreate, err := adapter.LoadSnapshot(
		t.Context(),
		[]string{"@/icons/a.svg", "@/icons/b.svg", "@/icons/future.svg"},
		[]string{"@/icons/"},
	)
	require.NoError(t, err)
	assert.Equal(t, svgMissingDigest, digestsAfterEdit["@/icons/future.svg"])
	assert.Equal(t, expectedSVGDigest(testStarSVG), digestsAfterCreate["@/icons/future.svg"])
	assert.NotEqual(t, digestsAfterEdit["@/icons/"], digestsAfterCreate["@/icons/"])
}

func TestSVGCatalogueAdapter_ContextCancellation(t *testing.T) {
	t.Parallel()

	projectDir := t.TempDir()
	writeTestSVGFile(t, projectDir, "icons/star.svg", testStarSVG)
	sandbox := openTestReadOnlySandbox(t, projectDir)
	adapter, err := NewSVGCatalogueAdapter(sandbox)
	require.NoError(t, err)

	ctx, cancel := context.WithCancelCause(t.Context())
	cause := errors.New("build cancelled")
	cancel(cause)

	snapshot, digests, err := adapter.LoadSnapshot(ctx, []string{"@/icons/star.svg"}, []string{"@/icons/"})
	require.ErrorIs(t, err, cause)
	assert.Nil(t, snapshot)
	assert.Nil(t, digests)
}

func TestSVGCatalogueAdapter_RootAliasDynamicDir(t *testing.T) {
	t.Parallel()

	projectDir := t.TempDir()
	writeTestSVGFile(t, projectDir, "logo.svg", testStarSVG)
	sandbox := openTestReadOnlySandbox(t, projectDir)
	adapter, err := NewSVGCatalogueAdapter(sandbox)
	require.NoError(t, err)

	snapshot, digests, err := adapter.LoadSnapshot(t.Context(), nil, []string{"@/"})
	require.NoError(t, err)

	rootDir, ok := snapshot.LookupDynamicDirectory("@/")
	require.True(t, ok)
	require.Len(t, rootDir.Entries, 1)
	assert.Equal(t, "@/logo.svg", rootDir.Entries[0].AssetID)
	assert.True(t, strings.HasPrefix(rootDir.HelperName, "LookupSVG_root_"))
	assert.Equal(t, rootDir.DirectoryDigest, digests["@/"])
}

func TestSVGCatalogueAdapter_LoadProjectSnapshot(t *testing.T) {
	t.Parallel()

	projectDir := t.TempDir()
	writeTestSVGFile(t, projectDir, "lib/icons/star-fill.svg", testStarSVG)
	writeTestSVGFile(t, projectDir, "assets/arrow.svg", testArrowSVG)
	writeTestSVGFile(t, projectDir, "lib/icons/broken.svg", "not valid svg")
	writeTestSVGFile(t, projectDir, ".git/ignored.svg", testStarSVG)
	writeTestSVGFile(t, projectDir, "dist/ignored.svg", testStarSVG)
	writeTestSVGFile(t, projectDir, "node_modules/pkg/ignored.svg", testStarSVG)
	writeTestSVGFile(t, projectDir, ".piko/ignored.svg", testStarSVG)

	sandbox := openTestReadOnlySandbox(t, projectDir)
	adapter, err := NewSVGCatalogueAdapter(sandbox, WithSVGModuleName("my-piko-app"))
	require.NoError(t, err)

	snapshot, digests, err := adapter.LoadProjectSnapshot(t.Context(), nil, nil)
	require.NoError(t, err)
	require.NotNil(t, snapshot)

	projectEntry, ok := snapshot.LookupDynamicDirectory(midend_dto.SVGProjectDirectoryPrefix)
	require.True(t, ok)
	assert.Equal(t, midend_dto.SVGProjectHelperName, projectEntry.HelperName)
	assert.False(t, projectEntry.Truncated)
	assert.Equal(t, projectEntry.DirectoryDigest, digests[svgProjectDigestKey])
	require.Len(t, projectEntry.Entries, 2, "must include only valid SVGs outside excluded dirs")
	assert.Equal(t, "my-piko-app/assets/arrow.svg", projectEntry.Entries[0].AssetID)
	assert.Equal(t, "assets/arrow.svg", projectEntry.Entries[0].RelativePath)
	assert.Equal(t, "my-piko-app/lib/icons/star-fill.svg", projectEntry.Entries[1].AssetID)
	assert.Equal(t, "lib/icons/star-fill.svg", projectEntry.Entries[1].RelativePath)

	writeTestSVGFile(t, projectDir, "assets/arrow.svg", testStarSVG)
	_, updatedDigests, err := adapter.LoadProjectSnapshot(t.Context(), nil, nil)
	require.NoError(t, err)
	assert.NotEqual(t, digests[svgProjectDigestKey], updatedDigests[svgProjectDigestKey])
}

func TestSVGCatalogueAdapter_LoadProjectSnapshotCapTruncation(t *testing.T) {
	t.Parallel()

	projectDir := t.TempDir()
	writeTestSVGFile(t, projectDir, "icons/a.svg", testStarSVG)
	writeTestSVGFile(t, projectDir, "icons/b.svg", testArrowSVG)
	writeTestSVGFile(t, projectDir, "icons/c.svg", testStarSVG)

	sandbox := openTestReadOnlySandbox(t, projectDir)
	adapter, err := NewSVGCatalogueAdapter(sandbox, WithSVGMaxProjectSVGs(2))
	require.NoError(t, err)

	snapshot, digests, err := adapter.LoadProjectSnapshot(t.Context(), nil, nil)
	require.ErrorIs(t, err, generator_domain.ErrSVGProjectCatalogueLimitExceeded)
	require.NotNil(t, snapshot)
	assert.True(t, snapshot.Truncated)
	assert.NotEmpty(t, digests[svgProjectDigestKey])

	projectEntry, ok := snapshot.LookupDynamicDirectory(midend_dto.SVGProjectDirectoryPrefix)
	require.True(t, ok)
	assert.True(t, projectEntry.Truncated)
	assert.Len(t, projectEntry.Entries, 2)
	assert.Equal(t, "true", digests[svgTruncatedDigestKey])
}

func TestSVGCatalogueAdapter_MinifierPanicAndErrorFallBackCleanly(t *testing.T) {
	t.Parallel()

	t.Run("recovers minifier panic and uses unminified SVG", func(t *testing.T) {
		t.Parallel()

		projectDir := t.TempDir()
		writeTestSVGFile(t, projectDir, "icons/star.svg", testStarSVG)
		sandbox := openTestReadOnlySandbox(t, projectDir)
		adapter, err := NewSVGCatalogueAdapter(sandbox)
		require.NoError(t, err)
		adapter.minifyFunc = func([]byte) ([]byte, error) {
			panic("minifier exploded")
		}

		snapshot, _, err := adapter.LoadSnapshot(t.Context(), []string{"@/icons/star.svg"}, nil)
		require.NoError(t, err)
		result := snapshot.Lookup("@/icons/star.svg")
		require.True(t, result.Found)
		assert.True(t, result.Entry.Valid)
		assert.Contains(t, result.Entry.SymbolMarkup, "<symbol")
	})

	t.Run("handles minifier error and unparseable minified output", func(t *testing.T) {
		t.Parallel()

		projectDir := t.TempDir()
		writeTestSVGFile(t, projectDir, "icons/arrow.svg", testArrowSVG)
		sandbox := openTestReadOnlySandbox(t, projectDir)
		adapter, err := NewSVGCatalogueAdapter(sandbox)
		require.NoError(t, err)

		adapter.minifyFunc = func([]byte) ([]byte, error) {
			return nil, errors.New("minify boom")
		}
		snapshot, _, err := adapter.LoadSnapshot(t.Context(), []string{"@/icons/arrow.svg"}, nil)
		require.NoError(t, err)
		assert.True(t, snapshot.Lookup("@/icons/arrow.svg").Entry.Valid)

		adapter.minifyFunc = func([]byte) ([]byte, error) {
			return []byte(testMalformedSVG), nil
		}
		snapshot, _, err = adapter.LoadSnapshot(t.Context(), []string{"@/icons/arrow.svg"}, nil)
		require.NoError(t, err)
		assert.True(t, snapshot.Lookup("@/icons/arrow.svg").Entry.Valid)
	})
}

func TestSVGCatalogueAdapter_RejectsNonRegularFile(t *testing.T) {
	t.Parallel()

	projectDir := t.TempDir()
	fifoDir := filepath.Join(projectDir, "icons")
	require.NoError(t, os.MkdirAll(fifoDir, 0o750))
	fifoPath := filepath.Join(fifoDir, "pipe.svg")
	require.NoError(t, syscall.Mkfifo(fifoPath, 0o600))

	sandbox := openTestReadOnlySandbox(t, projectDir)
	adapter, err := NewSVGCatalogueAdapter(sandbox)
	require.NoError(t, err)

	snapshot, digests, err := adapter.LoadSnapshot(t.Context(), []string{"@/icons/pipe.svg"}, nil)
	require.ErrorIs(t, err, ErrSVGNonRegularFile)
	assert.Nil(t, snapshot)
	assert.Nil(t, digests)
}

func openTestReadOnlySandbox(t *testing.T, directory string) safedisk.Sandbox {
	t.Helper()
	sandbox, err := safedisk.NewSandbox(directory, safedisk.ModeReadOnly)
	require.NoError(t, err)
	t.Cleanup(func() { _ = sandbox.Close() })
	return sandbox
}

func writeTestSVGFile(t *testing.T, root string, relPath string, content string) {
	t.Helper()
	fullPath := filepath.Join(root, filepath.FromSlash(relPath))
	require.NoError(t, os.MkdirAll(filepath.Dir(fullPath), 0o750))
	require.NoError(t, os.WriteFile(fullPath, []byte(content), 0o600))
}

func expectedSVGDigest(content string) string {
	sum := sha256.Sum256([]byte(content))
	return svgDigestPrefix + hex.EncodeToString(sum[:])
}

func TestSVGCatalogueAdapter_SameIconThroughTwoPathsMinifiesIdentically(t *testing.T) {
	t.Parallel()

	const closingPathIcon = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M12 17.75l-6.172 3.245l1.179 -6.873l-5 -4.867l6.9 -1l3.086 -6.253l3.086 6.253l6.9 1l-5 4.867l1.179 6.873z"/></svg>`

	projectDir := t.TempDir()
	writeTestSVGFile(t, projectDir, "icons/star.svg", closingPathIcon)
	adapter, err := NewSVGCatalogueAdapter(openTestReadOnlySandbox(t, projectDir))
	require.NoError(t, err)

	snapshot, _, err := adapter.LoadSnapshot(t.Context(), []string{"@/icons/star.svg"}, []string{"@/icons/"})
	require.NoError(t, err)
	static := snapshot.Lookup("@/icons/star.svg")
	require.True(t, static.Found)
	require.True(t, static.Entry.Valid)

	directory, found := snapshot.DynamicDirectories["@/icons/"]
	require.True(t, found)
	require.Len(t, directory.Entries, 1)

	assert.Equal(t, static.Entry.SymbolMarkup, directory.Entries[0].SymbolMarkup)
	assert.Contains(t, static.Entry.SymbolMarkup, "6.873z")
	assert.NotContains(t, static.Entry.SymbolMarkup, "6.873z6.873z")

	secondSnapshot, _, err := adapter.LoadSnapshot(t.Context(), []string{"@/icons/star.svg"}, nil)
	require.NoError(t, err)
	assert.Equal(t, static.Entry.SymbolMarkup, secondSnapshot.Lookup("@/icons/star.svg").Entry.SymbolMarkup)
}

func TestSVGCatalogueAdapter_ReusesParsedEntriesAcrossLoads(t *testing.T) {
	t.Parallel()

	projectDir := t.TempDir()
	writeTestSVGFile(t, projectDir, "lib/icons/star.svg", testStarSVG)
	adapter, err := NewSVGCatalogueAdapter(openTestReadOnlySandbox(t, projectDir))
	require.NoError(t, err)
	var minifyCalls atomic.Int64
	adapter.minifyFunc = func(raw []byte) ([]byte, error) {
		minifyCalls.Add(1)
		return raw, nil
	}

	for range 3 {
		_, _, err := adapter.LoadProjectSnapshot(t.Context(), []string{"@/lib/icons/star.svg"}, nil)
		require.NoError(t, err)
	}
	assert.Equal(t, int64(1), minifyCalls.Load(), "the static and project entries share one parse, reused by later loads")

	writeTestSVGFile(t, projectDir, "lib/icons/star.svg", testArrowSVG)
	_, _, err = adapter.LoadSnapshot(t.Context(), []string{"@/lib/icons/star.svg"}, nil)
	require.NoError(t, err)
	assert.Equal(t, int64(2), minifyCalls.Load(), "changed content has a new digest and is parsed again")
}

func TestSVGCatalogueAdapter_ProjectRootsScopeTheProjectScan(t *testing.T) {
	t.Parallel()

	projectDir := t.TempDir()
	writeTestSVGFile(t, projectDir, "lib/icons/star.svg", testStarSVG)
	writeTestSVGFile(t, projectDir, "docs/diagram.svg", testArrowSVG)
	writeTestSVGFile(t, projectDir, "testdata/fixture.svg", testArrowSVG)

	adapter, err := NewSVGCatalogueAdapter(openTestReadOnlySandbox(t, projectDir), WithSVGProjectRoots("lib", "missing", " "))
	require.NoError(t, err)

	snapshot, _, err := adapter.LoadProjectSnapshot(t.Context(), nil, nil)
	require.NoError(t, err)
	projectEntry, ok := snapshot.LookupDynamicDirectory(midend_dto.SVGProjectDirectoryPrefix)
	require.True(t, ok)
	require.Len(t, projectEntry.Entries, 1)
	assert.Equal(t, "lib/icons/star.svg", projectEntry.Entries[0].RelativePath)
}
