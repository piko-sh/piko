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

package sourcedebug

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/safedisk"
)

const (
	// testCode is a generated script used across the store tests.
	testCode = "function x() {}"

	// testMap is a valid map of testCode from original.ts.
	testMap = `{"version":3,"sources":["original.ts"],"mappings":"AAAA"}`
)

// newTestStore returns a store in a new temporary directory and a context that
// captures into it.
//
// Returns context.Context which has capture on.
// Returns safedisk.Sandbox which is the store, opened read-write.
// Returns string which is the store directory.
func newTestStore(t *testing.T) (context.Context, safedisk.Sandbox, string) {
	t.Helper()
	directory := t.TempDir()
	store, err := safedisk.NewSandbox(directory, safedisk.ModeReadWrite)
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, store.Close()) })
	return WithDirectory(t.Context(), directory), store, directory
}

func TestWithDirectory_EmptyDirectoryLeavesCaptureOff(t *testing.T) {
	ctx := WithDirectory(t.Context(), "")

	assert.False(t, Enabled(ctx))
	assert.NoError(t, Write(ctx, testCode, testMap))
	assert.NoError(t, WriteUnavailable(ctx, testCode, "reason"))
}

func TestWrite_StoresAVerifiedPrivateMap(t *testing.T) {
	ctx, store, directory := newTestStore(t)

	require.NoError(t, Write(ctx, testCode, testMap))
	require.NoError(t, Write(ctx, testCode, testMap))

	data, reason, err := Read(store, digest([]byte(testCode)))
	require.NoError(t, err)
	assert.Empty(t, reason)
	assert.Equal(t, testMap, string(data))

	files, err := filepath.Glob(filepath.Join(directory, "*", "*"+mapSuffix))
	require.NoError(t, err)
	require.Len(t, files, 1)
	info, err := os.Stat(files[0])
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(storeFilePermission), info.Mode().Perm())
}

func TestReadWasmMap_RequiresSymbolIdentity(t *testing.T) {
	ctx, store, directory := newTestStore(t)
	moduleHash := digest([]byte(testCode))
	data, err := ReadWasmMap(store, moduleHash, []byte(`{"sourceMap":"module.wasm.map"}`))
	require.NoError(t, err)
	require.Nil(t, data)
	_, err = ReadWasmMap(store, moduleHash, []byte("{"))
	require.Error(t, err)
	_, err = ReadWasmMap(store, moduleHash, []byte(`{"sourceMapSHA256":"../other"}`))
	require.ErrorIs(t, err, ErrInvalidHash)
	symbols := []byte(fmt.Sprintf(`{"sourceMapSHA256":"%s"}`, digest([]byte(testMap))))
	_, err = ReadWasmMap(store, moduleHash, symbols)
	require.ErrorIs(t, err, ErrSourceMapInvalid)
	require.NoError(t, Write(ctx, testCode, testMap))
	_, err = ReadWasmMap(store, "invalid", symbols)
	require.ErrorIs(t, err, ErrInvalidHash)
	wrong := []byte(fmt.Sprintf(`{"sourceMapSHA256":"%s"}`, moduleHash))
	_, err = ReadWasmMap(store, moduleHash, wrong)
	require.ErrorIs(t, err, ErrSourceMapInvalid)
	data, err = ReadWasmMap(store, moduleHash, symbols)
	require.NoError(t, err)
	require.Equal(t, testMap, string(data))
	files, err := filepath.Glob(filepath.Join(directory, moduleHash, "*"+mapSuffix))
	require.NoError(t, err)
	require.Len(t, files, 1)
	require.NoError(t, os.WriteFile(files[0], []byte("{}"), 0o600))
	_, err = ReadWasmMap(store, moduleHash, symbols)
	require.ErrorIs(t, err, ErrSourceMapInvalid)
}

func TestWrite_ReplacesTheMapOfTheSameSource(t *testing.T) {
	ctx, store, _ := newTestStore(t)
	edited := `{"version":3,"sources":["original.ts"],"mappings":"AACA"}`

	require.NoError(t, Write(ctx, testCode, testMap))
	require.NoError(t, Write(ctx, testCode, edited))

	data, reason, err := Read(store, digest([]byte(testCode)))
	require.NoError(t, err)
	assert.Empty(t, reason)
	assert.Equal(t, edited, string(data))
}

func TestWrite_MapsFromTwoSourcesAreAmbiguous(t *testing.T) {
	ctx, store, _ := newTestStore(t)

	require.NoError(t, Write(ctx, testCode, testMap))
	require.NoError(t, Write(ctx, testCode, `{"version":3,"sources":["alias.ts"],"mappings":"AAAA"}`))

	data, reason, err := Read(store, digest([]byte(testCode)))
	require.NoError(t, err)
	assert.Empty(t, data)
	assert.Equal(t, ReasonAmbiguous, reason)

	collected, err := Collected(store, digest([]byte(testCode)), time.Now())
	require.NoError(t, err)
	assert.True(t, collected)
}

func TestWrite_RejectsBadMaps(t *testing.T) {
	ctx, _, _ := newTestStore(t)

	testCases := []struct {
		want      error
		name      string
		sourceMap string
	}{
		{name: "not JSON", sourceMap: "{", want: ErrSourceMapInvalid},
		{name: "too large", sourceMap: strings.Repeat(" ", maximumMapBytes+1), want: ErrSourceMapTooLarge},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			assert.ErrorIs(t, Write(ctx, testCode, testCase.sourceMap), testCase.want)
		})
	}
}

func TestWrite_ReportsAStoreThatCannotBeOpened(t *testing.T) {
	blocker := filepath.Join(t.TempDir(), "file")
	require.NoError(t, os.WriteFile(blocker, []byte("x"), 0o600))
	ctx := WithDirectory(t.Context(), filepath.Join(blocker, "store"))

	assert.Error(t, Write(ctx, testCode, testMap))
	assert.Error(t, WriteUnavailable(ctx, testCode, "reason"))
}

func TestWriteUnavailable_RejectsALongReason(t *testing.T) {
	ctx, _, _ := newTestStore(t)

	err := WriteUnavailable(ctx, testCode, strings.Repeat("x", maximumReasonBytes+1))

	assert.ErrorIs(t, err, ErrReasonTooLong)
}

func TestRead_ExplainsMissingMaps(t *testing.T) {
	ctx, store, directory := newTestStore(t)
	hash := digest([]byte(testCode))

	t.Run("capture off", func(t *testing.T) {
		_, reason, err := Read(nil, hash)
		require.NoError(t, err)
		assert.Equal(t, ReasonNotEnabled, reason)
	})
	t.Run("nothing recorded", func(t *testing.T) {
		_, reason, err := Read(store, hash)
		require.NoError(t, err)
		assert.Equal(t, ReasonNotGenerated, reason)
	})
	t.Run("invalid key", func(t *testing.T) {
		for _, key := range []string{"../escape", strings.Repeat("A", hashLength), strings.Repeat("g", hashLength)} {
			_, _, err := Read(store, key)
			assert.ErrorIs(t, err, ErrInvalidHash, key)
		}
	})
	t.Run("compiler produced none", func(t *testing.T) {
		require.NoError(t, Write(ctx, testCode, ""))
		_, reason, err := Read(store, hash)
		require.NoError(t, err)
		assert.Equal(t, ReasonCompilerProducedNone, reason)
	})
	t.Run("unknown marker text", func(t *testing.T) {
		require.NoError(t, os.WriteFile(filepath.Join(directory, hash, unavailableMarkerName), []byte("other"), 0o600))
		_, reason, err := Read(store, hash)
		require.NoError(t, err)
		assert.Equal(t, ReasonNotGenerated, reason)
	})
}

func TestRead_ReportsACorruptMapAsAReason(t *testing.T) {
	ctx, store, directory := newTestStore(t)
	hash := digest([]byte(testCode))
	require.NoError(t, Write(ctx, testCode, testMap))
	files, err := filepath.Glob(filepath.Join(directory, hash, "*"+mapSuffix))
	require.NoError(t, err)
	require.Len(t, files, 1)

	require.NoError(t, os.WriteFile(files[0], []byte(`{}`), 0o600))

	data, reason, err := Read(store, hash)
	require.NoError(t, err)
	assert.Empty(t, data)
	assert.Equal(t, ReasonCorrupt, reason)
	collected, err := Collected(store, hash, time.Now())
	require.NoError(t, err)
	assert.False(t, collected, "a corrupt map is compiled again")

	require.NoError(t, Write(ctx, testCode, testMap))
	data, _, err = Read(store, hash)
	require.NoError(t, err)
	assert.Equal(t, testMap, string(data), "writing again repairs the entry")
}

func TestRead_LimitsTheEntriesOfAKey(t *testing.T) {
	_, store, directory := newTestStore(t)
	hash := digest([]byte(testCode))
	bucket := filepath.Join(directory, hash)
	require.NoError(t, os.MkdirAll(bucket, 0o700))
	for index := range maximumBucketEntries + 1 {
		require.NoError(t, os.WriteFile(filepath.Join(bucket, fmt.Sprintf("entry-%d", index)), nil, 0o600))
	}

	_, reason, err := Read(store, hash)

	require.NoError(t, err)
	assert.Equal(t, ReasonTooManyEntries, reason)
}

func TestRead_ReportsATooLargeMap(t *testing.T) {
	_, store, directory := newTestStore(t)
	hash := digest([]byte(testCode))
	bucket := filepath.Join(directory, hash)
	require.NoError(t, os.MkdirAll(bucket, 0o700))
	large := make([]byte, maximumMapBytes+1)
	require.NoError(t, os.WriteFile(filepath.Join(bucket, "alias-"+digest(large)+mapSuffix), large, 0o600))

	_, reason, err := Read(store, hash)

	require.NoError(t, err)
	assert.Equal(t, ReasonTooLarge, reason)
}

func TestRead_ReportsStoreErrors(t *testing.T) {
	hash := digest([]byte(testCode))

	t.Run("listing fails", func(t *testing.T) {
		store := safedisk.NewMockSandbox("/store", safedisk.ModeReadOnly)
		store.ReadDirErr = errors.New("disk failure")
		_, _, err := Read(store, hash)
		assert.ErrorContains(t, err, "disk failure")
		collected, err := Collected(store, hash, time.Now())
		assert.Error(t, err)
		assert.False(t, collected)
	})
	t.Run("reading the marker fails", func(t *testing.T) {
		_, store, directory := newTestStore(t)
		require.NoError(t, os.MkdirAll(filepath.Join(directory, hash, unavailableMarkerName), 0o700))
		_, _, err := Read(store, hash)
		assert.Error(t, err)
	})
}

func TestCollected_DistinguishesMissingAndRecordedEntries(t *testing.T) {
	ctx, store, directory := newTestStore(t)
	hash := digest([]byte(testCode))

	collected, err := Collected(store, hash, time.Now())
	require.NoError(t, err)
	assert.False(t, collected)

	require.NoError(t, WriteUnavailable(ctx, testCode, minifierReasonPrefix+"no map"))
	usedAt := time.Now().Add(-time.Hour).Truncate(time.Second)
	collected, err = Collected(store, hash, usedAt)
	require.NoError(t, err)
	assert.True(t, collected)
	info, err := os.Stat(filepath.Join(directory, hash))
	require.NoError(t, err)
	assert.True(t, info.ModTime().Equal(usedAt), "a collected entry is marked as used")

	require.NoError(t, Write(ctx, testCode, testMap))
	assert.NoFileExists(t, filepath.Join(directory, hash, unavailableMarkerName), "a stored map removes the unavailable marker")
}

func TestCollected_DoesNotTouchAReadOnlyStore(t *testing.T) {
	ctx, _, directory := newTestStore(t)
	require.NoError(t, Write(ctx, testCode, testMap))
	readOnly, err := safedisk.NewSandbox(directory, safedisk.ModeReadOnly)
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, readOnly.Close()) })

	collected, err := Collected(readOnly, digest([]byte(testCode)), time.Now())

	require.NoError(t, err)
	assert.True(t, collected)
}

func TestCollected_ReportsAFailedTouch(t *testing.T) {
	store := safedisk.NewMockSandbox(t.TempDir(), safedisk.ModeReadWrite)
	hash := digest([]byte(testCode))
	store.AddFile(hash+"/unavailable-v1", []byte(ReasonCompilerProducedNone))
	store.ChtimesErr = errors.New("touch failure")

	collected, err := Collected(store, hash, time.Now())

	assert.True(t, collected)
	assert.ErrorContains(t, err, "touch failure")
}

func TestChooseMap_IgnoresTemporaryAndUnnamedFiles(t *testing.T) {
	directory := t.TempDir()
	for _, name := range []string{".alias-x.map.tmp.1", "nodash.map", "alias-abc.map", "notes.txt"} {
		require.NoError(t, os.WriteFile(filepath.Join(directory, name), nil, 0o600))
	}
	entries, err := os.ReadDir(directory)
	require.NoError(t, err)

	chosen, aliases := chooseMap(entries)

	assert.Equal(t, "alias-abc.map", chosen)
	assert.Equal(t, 1, aliases)
}

func TestBoundedReason_CutsOnACharacterBoundary(t *testing.T) {
	reason := strings.Repeat("é", maximumReasonBytes)

	bounded := boundedReason(reason)

	assert.LessOrEqual(t, len(bounded), maximumReasonBytes)
	assert.True(t, strings.HasSuffix(bounded, "é"))
	assert.Equal(t, "short", boundedReason("short"))
}

// writeAgedKey stores a map for code and sets the key's use time to usedAt.
//
// Takes code (string) which is the generated JavaScript.
// Takes usedAt (time.Time) which is the use time to set.
//
// Returns string which is the key.
func writeAgedKey(t *testing.T, ctx context.Context, directory, code string, usedAt time.Time) string {
	t.Helper()
	require.NoError(t, Write(ctx, code, testMap))
	hash := digest([]byte(code))
	files, err := filepath.Glob(filepath.Join(directory, hash, "*"))
	require.NoError(t, err)
	for _, path := range append(files, filepath.Join(directory, hash)) {
		require.NoError(t, os.Chtimes(path, usedAt, usedAt))
	}
	return hash
}

func TestPrune_RemovesExpiredKeys(t *testing.T) {
	ctx, store, directory := newTestStore(t)
	now := time.Now()
	old := writeAgedKey(t, ctx, directory, "old", now.Add(-48*time.Hour))
	fresh := writeAgedKey(t, ctx, directory, "fresh", now.Add(-time.Hour))

	removed, err := Prune(t.Context(), store, PrunePolicy{Now: now, MaximumAge: 24 * time.Hour})

	require.NoError(t, err)
	assert.Equal(t, 1, removed)
	assert.NoDirExists(t, filepath.Join(directory, old))
	assert.DirExists(t, filepath.Join(directory, fresh))
}

func TestPrune_RemovesTheLeastRecentlyUsedKeysOverTheSizeLimit(t *testing.T) {
	ctx, store, directory := newTestStore(t)
	now := time.Now()
	oldest := writeAgedKey(t, ctx, directory, "one", now.Add(-3*time.Hour))
	middle := writeAgedKey(t, ctx, directory, "two", now.Add(-2*time.Hour))
	newest := writeAgedKey(t, ctx, directory, "three", now.Add(-time.Hour))
	require.NoError(t, os.WriteFile(filepath.Join(directory, "not-a-key"), []byte("x"), 0o600))

	removed, err := Prune(t.Context(), store, PrunePolicy{Now: now, MaximumBytes: int64(2 * len(testMap))})

	require.NoError(t, err)
	assert.Equal(t, 1, removed)
	assert.NoDirExists(t, filepath.Join(directory, oldest))
	assert.DirExists(t, filepath.Join(directory, middle))
	assert.DirExists(t, filepath.Join(directory, newest))
	assert.FileExists(t, filepath.Join(directory, "not-a-key"))
}

func TestPrune_KeepsEverythingWithoutLimits(t *testing.T) {
	ctx, store, directory := newTestStore(t)
	writeAgedKey(t, ctx, directory, "one", time.Unix(0, 0))

	removed, err := Prune(t.Context(), store, PrunePolicy{Now: time.Now()})

	require.NoError(t, err)
	assert.Zero(t, removed)
}

func TestPrune_StopsWhenTheContextEnds(t *testing.T) {
	ctx, store, directory := newTestStore(t)
	writeAgedKey(t, ctx, directory, "one", time.Unix(0, 0))
	cancelled, cancel := context.WithCancelCause(t.Context())
	cancel(errors.New("stopped"))

	_, err := Prune(cancelled, store, PrunePolicy{Now: time.Now(), MaximumAge: time.Second})

	assert.ErrorContains(t, err, "stopped")
}

func TestPrune_ReportsStoreErrors(t *testing.T) {
	store := safedisk.NewMockSandbox("/store", safedisk.ModeReadWrite)
	store.ReadDirErr = errors.New("listing failure")

	_, err := Prune(t.Context(), store, PrunePolicy{Now: time.Now()})

	assert.ErrorContains(t, err, "listing failure")
}

func TestMeasureBucket_ReportsAMissingKey(t *testing.T) {
	_, store, _ := newTestStore(t)

	_, err := measureBucket(store, digest([]byte("missing")))

	assert.Error(t, err)
}

func TestWriteTypes_StoresTheSidecarByTheGeneratedBytes(t *testing.T) {
	ctx, store, _ := newTestStore(t)
	sidecar := "fn 1 1 1 10 nn\n"

	require.NoError(t, WriteTypes(ctx, testCode, sidecar))

	data, err := ReadTypes(store, digest([]byte(testCode)))
	require.NoError(t, err)
	assert.Equal(t, sidecar, string(data))
}

func TestWriteTypes_DoesNothingWithoutCaptureOrSidecar(t *testing.T) {
	ctx, store, directory := newTestStore(t)

	require.NoError(t, WriteTypes(t.Context(), testCode, "fn 1 1 1 1 n\n"))
	require.NoError(t, WriteTypes(ctx, testCode, ""))

	entries, err := os.ReadDir(directory)
	require.NoError(t, err)
	assert.Empty(t, entries)
	data, err := ReadTypes(store, digest([]byte(testCode)))
	require.NoError(t, err)
	assert.Nil(t, data)
}

func TestWriteTypes_RejectsAnOversizedSidecar(t *testing.T) {
	ctx, _, _ := newTestStore(t)

	err := WriteTypes(ctx, testCode, strings.Repeat("x", maximumTypesBytes+1))

	assert.ErrorIs(t, err, ErrTypesTooLarge)
}

func TestReadTypes_ChecksTheKeyAndTheSize(t *testing.T) {
	_, store, directory := newTestStore(t)
	hash := digest([]byte(testCode))

	data, err := ReadTypes(nil, hash)
	require.NoError(t, err)
	assert.Nil(t, data)

	_, err = ReadTypes(store, "not-a-hash")
	assert.ErrorIs(t, err, ErrInvalidHash)

	require.NoError(t, os.MkdirAll(filepath.Join(directory, hash), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(directory, hash, typesName), make([]byte, maximumTypesBytes+1), 0o600))
	_, err = ReadTypes(store, hash)
	assert.ErrorIs(t, err, ErrTypesTooLarge)

	require.NoError(t, os.Remove(filepath.Join(directory, hash, typesName)))
	require.NoError(t, os.Mkdir(filepath.Join(directory, hash, typesName), 0o700))
	_, err = ReadTypes(store, hash)
	assert.Error(t, err)
}
