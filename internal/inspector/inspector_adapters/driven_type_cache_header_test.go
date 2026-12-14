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
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/periwinkle/wire"
	"piko.sh/safedisk"
)

func testHeader() typeCacheHeader {
	return typeCacheHeader{
		moduleRoot:                 "/project",
		storeKey:                   storeTestKey,
		externalPackages:           []string{"fmt", "net/http"},
		modulePackageKeys:          map[string]string{"example.com/app": "abc"},
		replaceDirectories:         []string{"/lib", "/lib/inner"},
		encoderVersion:             2,
		savedAtUnixNano:            42,
		replaceDirectoriesRecorded: true,
	}
}

func encodeTestHeader(t *testing.T, header typeCacheHeader) []byte {
	t.Helper()
	frame, err := appendTypeCacheHeader(nil, header, cacheHeaderEncodeOptions)
	require.NoError(t, err)
	return frame
}

func writeTestFile(t *testing.T, data []byte) safedisk.Sandbox {
	t.Helper()
	directory := t.TempDir()
	sandbox, err := safedisk.NewNoOpSandbox(directory, safedisk.ModeReadWrite)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(directory, "segment.bin"), data, 0o644))
	return sandbox
}

func TestTypeCacheHeaderRoundTripsEveryField(t *testing.T) {
	t.Parallel()
	frame := encodeTestHeader(t, testHeader())
	file := append(slices.Clone(frame), "payload"...)

	header, rest, err := splitTypeCacheHeader(file)
	require.NoError(t, err)
	assert.Equal(t, testHeader(), header)
	assert.Equal(t, "payload", string(rest))
}

func TestTypeCacheHeaderChecksumCoversEveryHeaderByte(t *testing.T) {
	t.Parallel()
	frame := encodeTestHeader(t, testHeader())
	for offset := range frame {
		flipped := slices.Clone(frame)
		flipped[offset] ^= 0x01
		header, _, err := splitTypeCacheHeader(flipped)
		if err == nil {
			assert.Equal(t, testHeader(), header, "a flip at offset %d that verifies must not change the header", offset)
		}
	}
	flipped := slices.Clone(frame)
	flipped[len(flipped)-1] ^= 0x01
	_, _, err := splitTypeCacheHeader(flipped)
	require.Error(t, err)
}

func TestTypeCacheHeaderRejectsTruncatedFrames(t *testing.T) {
	t.Parallel()
	frame := encodeTestHeader(t, testHeader())
	for cut := range len(frame) {
		_, _, err := splitTypeCacheHeader(frame[:cut])
		require.Error(t, err, cut)
	}
}

func TestTypeCacheHeaderRejectsAFileWithoutAHeader(t *testing.T) {
	t.Parallel()
	_, _, err := splitTypeCacheHeader([]byte(strings.Repeat("PKTYPES6", 8)))
	require.ErrorIs(t, err, errTypeCacheHeaderMissing)
	_, _, err = splitTypeCacheHeader([]byte("short"))
	require.ErrorIs(t, err, errTypeCacheHeaderMissing)
}

func TestTypeCacheHeaderRefusesFieldsBeyondTheirBounds(t *testing.T) {
	t.Parallel()
	options := cacheHeaderEncodeOptions
	cases := map[string]func(*typeCacheHeader){
		"module root": func(header *typeCacheHeader) { header.moduleRoot = strings.Repeat("r", maxTypeCacheModuleRootLength+1) },
		"store key":   func(header *typeCacheHeader) { header.storeKey = strings.Repeat("a", maxTypeCacheStoreKeyLength+1) },
		"package path": func(header *typeCacheHeader) {
			header.externalPackages = []string{strings.Repeat("p", maxTypeCachePackagePathLength+1)}
		},
		"memo key": func(header *typeCacheHeader) {
			header.modulePackageKeys = map[string]string{"p": strings.Repeat("k", maxTypeCacheStoreKeyLength+1)}
		},
		"directory": func(header *typeCacheHeader) {
			header.replaceDirectories = []string{strings.Repeat("d", maxTypeCacheDirectoryLength+1)}
		},
		"directory count": func(header *typeCacheHeader) {
			header.replaceDirectories = make([]string, maxTypeCacheReplaceDirectories+1)
		},
		"encoder version": func(header *typeCacheHeader) { header.encoderVersion = -1 },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			header := testHeader()
			mutate(&header)
			_, err := appendTypeCacheHeader(nil, header, options)
			require.ErrorIs(t, err, errTypeCacheHeaderOutOfRange)
		})
	}
}

func TestReadTypeCacheHeaderReadsALongHeader(t *testing.T) {
	t.Parallel()
	header := testHeader()
	header.externalPackages = make([]string, 0, 200)
	for index := range 200 {
		header.externalPackages = append(header.externalPackages, fmt.Sprintf("example.com/%04d/%s", index, strings.Repeat("p", 1000)))
	}
	frame := encodeTestHeader(t, header)
	sandbox := writeTestFile(t, append(slices.Clone(frame), "payload"...))

	read, err := readTypeCacheHeader(sandbox, "segment.bin", defaultTypeCacheMaxFileBytes)
	require.NoError(t, err)
	assert.Equal(t, header.externalPackages, read.externalPackages)
	assert.Equal(t, int64(42), read.savedAtUnixNano)

	_, err = readTypeCacheHeader(sandbox, "segment.bin", int64(len(frame)/2))
	require.ErrorIs(t, err, errTypeDataLimitExceeded, "a header beyond the read bound is refused")
}

func TestReadTypeCacheHeaderRejectsATruncatedHeader(t *testing.T) {
	t.Parallel()
	frame := encodeTestHeader(t, testHeader())
	sandbox := writeTestFile(t, frame[:len(frame)-4])

	_, err := readTypeCacheHeader(sandbox, "segment.bin", defaultTypeCacheMaxFileBytes)

	require.ErrorIs(t, err, errTypeCacheHeaderBeyondFile)
}

func TestReadTypeCacheHeaderRejectsAChecksumMismatch(t *testing.T) {
	t.Parallel()
	frame := encodeTestHeader(t, testHeader())
	frame[len(frame)-1] ^= 0xff
	sandbox := writeTestFile(t, append(frame, "payload"...))

	_, err := readTypeCacheHeader(sandbox, "segment.bin", defaultTypeCacheMaxFileBytes)

	require.ErrorIs(t, err, errCorruptTypeData)
	assert.ErrorIs(t, err, wire.ErrChecksumMismatch)
}

func TestReadTypeCacheHeaderRejectsAFileWithoutAHeader(t *testing.T) {
	t.Parallel()
	sandbox := writeTestFile(t, []byte("tiny"))

	_, err := readTypeCacheHeader(sandbox, "segment.bin", defaultTypeCacheMaxFileBytes)

	require.ErrorIs(t, err, errTypeCacheHeaderMissing)
}
