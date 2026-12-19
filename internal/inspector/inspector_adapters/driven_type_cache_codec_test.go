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
package inspector_adapters

import (
	"bytes"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/periwinkle/wire"
	"piko.sh/piko/internal/inspector/inspector_domain"
	"piko.sh/piko/internal/inspector/inspector_dto"
)

const (
	typeCacheFixturesEnvironment = "PIKO_TYPE_CACHE_FIXTURES"
	embeddedStdlibBundlePath     = "../../wasm/wasm_data/stdlib.bin"
)

func testFileCodec(t testing.TB, compress bool) *typeCacheFileCodec {
	t.Helper()
	codec := newTypeCacheFileCodec(defaultTypeCacheMaxFileBytes, compress)
	t.Cleanup(func() { assert.NoError(t, codec.close()) })
	return codec
}

func readStdlibBundle(t testing.TB) []byte {
	t.Helper()
	data, err := os.ReadFile(embeddedStdlibBundlePath)
	require.NoError(t, err)
	return data
}

func stdlibSegmentFile(t testing.TB) []byte {
	t.Helper()
	typeData, err := DecodeTypeData(readStdlibBundle(t))
	require.NoError(t, err)
	file, err := testFileCodec(t, false).encode(inspector_dto.TypeCacheEntry{TypeData: typeData, StoreKey: "abcdef", ModuleRoot: "/stdlib", EncoderVersion: 1}, 1)
	require.NoError(t, err)
	return file
}

func segmentCorpus(t *testing.T) map[string][]byte {
	t.Helper()
	corpus := map[string][]byte{"stdlib": stdlibSegmentFile(t)}
	directory := os.Getenv(typeCacheFixturesEnvironment)
	if directory == "" {
		return corpus
	}
	names, err := filepath.Glob(filepath.Join(directory, "*typestore-*.bin"))
	require.NoError(t, err)
	for _, name := range names {
		data, err := os.ReadFile(name)
		require.NoError(t, err)
		corpus[filepath.Base(name)] = data
	}
	return corpus
}

func eagerAdmittedSegment(t *testing.T, file []byte) *inspector_dto.TypeData {
	t.Helper()
	entry, _, err := testFileCodec(t, true).decode(file)
	require.NoError(t, err)
	for _, pkg := range entry.TypeData.Packages {
		restoreEmptyPackageMaps(pkg)
	}
	require.NoError(t, inspector_domain.ValidateTypeData(entry.TypeData))
	return entry.TypeData
}

func TestLazySegmentPackagesMatchTheEagerDecode(t *testing.T) {
	ctx := t.Context()
	t.Parallel()
	for name, file := range segmentCorpus(t) {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			eager := eagerAdmittedSegment(t, file)
			entry, packages, _, err := testFileCodec(t, true).openSegment(file, nil)
			require.NoError(t, err)
			require.Nil(t, entry.TypeData)
			require.Len(t, packages, len(eager.Packages))

			lazy := inspector_domain.NewEncodedPackageSet(packages, nil)
			for packagePath, want := range eager.Packages {
				got, found := lazy.Lookup(ctx, packagePath)
				require.True(t, found, packagePath)
				require.Equal(t, want, got, packagePath)
				handle, found := lazy.Handle(packagePath)
				require.True(t, found, packagePath)
				assert.Equal(t, want.Name, handle.Name(), packagePath)
				assert.ElementsMatch(t, slices.Collect(maps.Keys(want.FileImports)), slices.Collect(handle.FilePaths()), packagePath)
			}
			t.Logf("%s: %d packages equal", name, len(eager.Packages))
		})
	}
}

func TestViewValidationRejectsBrokenSegments(t *testing.T) {
	t.Parallel()
	typeData := validationBaseTypeData()
	typeData.Packages["example.com/a"].NamedTypes["T"].Fields[0].DeclaringTypeName = "Other"
	codec := testFileCodec(t, true)
	file, err := codec.encode(inspector_dto.TypeCacheEntry{TypeData: typeData, StoreKey: "abcdef", EncoderVersion: 1}, 1)
	require.NoError(t, err)

	_, _, _, err = codec.openSegment(file, nil)
	require.ErrorIs(t, err, errInvalidTypeDataView)
}

func TestLazySegmentSurvivesEveryByteFlip(t *testing.T) {
	t.Parallel()
	file, err := testFileCodec(t, false).encode(inspector_dto.TypeCacheEntry{TypeData: validationBaseTypeData(), StoreKey: "abcdef", EncoderVersion: 1}, 1)
	require.NoError(t, err)
	for offset := range file {
		corrupt := slices.Clone(file)
		corrupt[offset] ^= 0x5a
		openAndMaterialiseSegment(t, corrupt)
	}
}

func FuzzOpenTypeCacheSegment(f *testing.F) {
	file, err := testFileCodec(f, false).encode(inspector_dto.TypeCacheEntry{TypeData: validationBaseTypeData(), StoreKey: "abcdef", EncoderVersion: 1}, 1)
	require.NoError(f, err)
	f.Add(file)
	f.Add(file[:len(file)/2])
	f.Fuzz(func(t *testing.T, data []byte) {
		openAndMaterialiseSegment(t, data)
		if packages, err := OpenEmbeddedTypeData(data); err == nil {
			for range packages.All(t.Context()) {
			}
		}
	})
}

func openAndMaterialiseSegment(t *testing.T, data []byte) {
	t.Helper()
	_, packages, _, err := testFileCodec(t, true).openSegment(data, nil)
	if err != nil {
		return
	}
	for _, encoded := range packages {
		_ = encoded.Name()
		_ = encoded.HasNamedType("T")
		for range encoded.FilePaths() {
		}
		require.NotNil(t, encoded.Materialise())
	}
}

func TestTypeCacheFileCodecRoundTripsCompressedAndPlainFiles(t *testing.T) {
	t.Parallel()
	for _, compress := range []bool{true, false} {
		codec := testFileCodec(t, compress)
		entry := inspector_dto.TypeCacheEntry{
			TypeData:                   validationBaseTypeData(),
			StoreKey:                   "abcdef",
			ExternalPackages:           []string{"fmt", "net/http"},
			ModulePackageKeys:          map[string]string{"example.com/a": "memo"},
			ModuleRoot:                 "/project",
			ReplaceDirectories:         []string{"/replaced"},
			EncoderVersion:             3,
			ReplaceDirectoriesRecorded: true,
		}
		file, err := codec.encode(entry, 42)
		require.NoError(t, err)
		_, stored, err := splitTypeCacheHeader(file)
		require.NoError(t, err)
		assert.Equal(t, !compress, bytes.HasPrefix(stored, []byte("PWK1")), "compress=%v", compress)

		decoded, savedAt, err := codec.decode(file)
		require.NoError(t, err)
		assert.Equal(t, int64(42), savedAt)
		assert.Equal(t, entry.ModuleRoot, decoded.ModuleRoot)
		assert.Equal(t, entry.ExternalPackages, decoded.ExternalPackages)
		assert.Equal(t, entry.ModulePackageKeys, decoded.ModulePackageKeys)
		assert.Equal(t, entry.ReplaceDirectories, decoded.ReplaceDirectories)
		assert.Equal(t, entry.EncoderVersion, decoded.EncoderVersion)
		assert.True(t, decoded.ReplaceDirectoriesRecorded)
		assert.Equal(t, entry.TypeData.FileToPackage, decoded.TypeData.FileToPackage)
		assert.Equal(t, entry.TypeData.Packages["example.com/a"].Name, decoded.TypeData.Packages["example.com/a"].Name)
	}
}

func TestTypeCacheFileCodecReadsFilesWrittenEitherWay(t *testing.T) {
	t.Parallel()
	entry := inspector_dto.TypeCacheEntry{TypeData: validationBaseTypeData(), StoreKey: "abcdef", EncoderVersion: 1}
	plainFile, err := testFileCodec(t, false).encode(entry, 1)
	require.NoError(t, err)
	compressedFile, err := testFileCodec(t, true).encode(entry, 1)
	require.NoError(t, err)
	assert.Less(t, len(compressedFile), len(plainFile))

	for _, reader := range []*typeCacheFileCodec{testFileCodec(t, true), testFileCodec(t, false)} {
		for _, file := range [][]byte{plainFile, compressedFile} {
			_, packages, _, err := reader.openSegment(file, nil)
			require.NoError(t, err)
			require.Len(t, packages, 1)
			require.NotNil(t, packages[0].Materialise())
		}
	}
}

func TestTypeCacheFileCodecTreatsAnUnknownFrameFormatAsAMiss(t *testing.T) {
	t.Parallel()
	codec := testFileCodec(t, true)
	file, err := codec.encode(inspector_dto.TypeCacheEntry{TypeData: validationBaseTypeData(), StoreKey: "abcdef", EncoderVersion: 1}, 1)
	require.NoError(t, err)
	_, stored, err := splitTypeCacheHeader(file)
	require.NoError(t, err)
	unknown := append(slices.Clone(file[:len(file)-len(stored)]), "not a frame"...)

	_, _, err = codec.decode(unknown)
	require.ErrorIs(t, err, errUnknownTypeDataFormat)
	assert.False(t, discardable(err))
}

func TestTypeCacheFileCodecRejectsHeadersBeyondTheirBounds(t *testing.T) {
	t.Parallel()
	codec := testFileCodec(t, true)
	tooLong := inspector_dto.TypeCacheEntry{TypeData: validationBaseTypeData(), ModuleRoot: string(make([]byte, maxTypeCacheModuleRootLength+1))}
	_, err := codec.encode(tooLong, 1)
	require.ErrorIs(t, err, errTypeCacheHeaderOutOfRange)
}

func TestTypeCacheFileCodecRefusesFramesBeyondTheReadLimit(t *testing.T) {
	t.Parallel()
	codec := newTypeCacheFileCodec(1024, false)
	t.Cleanup(func() { assert.NoError(t, codec.close()) })
	typeData := validationBaseTypeData()
	typeData.Packages["example.com/a"].Version = string(make([]byte, 4096))
	_, err := codec.encode(inspector_dto.TypeCacheEntry{TypeData: typeData}, 1)
	require.ErrorIs(t, err, wire.ErrLimitExceeded)
}
