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
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"testing"

	"github.com/cespare/xxhash/v2"
	"github.com/stretchr/testify/require"
)

const (
	encoderSourceDigestGolden  = "744942d859e2052a"
	encoderSourceDigestVersion = 5
)

func encoderSourceFiles(t *testing.T) []string {
	t.Helper()
	patterns := []string{"builder_serialiser*.go", "encoder_arena*.go", "../inspector_dto/types.go"}
	var files []string
	for _, pattern := range patterns {
		matches, err := filepath.Glob(pattern)
		require.NoError(t, err)
		for _, match := range matches {
			if filepath.Ext(match) == ".go" && !isTestFile(match) {
				files = append(files, match)
			}
		}
	}
	slices.Sort(files)
	require.NotEmpty(t, files)
	return files
}

func isTestFile(name string) bool {
	return len(name) > len("_test.go") && name[len(name)-len("_test.go"):] == "_test.go"
}

func TestEncoderVersionTracksEncoderSources(t *testing.T) {
	hasher := xxhash.New()
	for _, file := range encoderSourceFiles(t) {
		content, err := os.ReadFile(file)
		require.NoError(t, err)
		_, _ = hasher.WriteString(filepath.ToSlash(file) + "\x1f" + strconv.Itoa(len(content)) + "\x1f")
		_, _ = hasher.Write(content)
	}
	digest := strconv.FormatUint(hasher.Sum64(), 16)
	require.Equal(t, encoderSourceDigestVersion, encoderVersion,
		"encoderVersion changed: set encoderSourceDigestVersion to it and encoderSourceDigestGolden to %q", digest)
	require.Equal(t, encoderSourceDigestGolden, digest,
		"the encoder sources changed: bump encoderVersion if the encoding changed, then set encoderSourceDigestVersion and encoderSourceDigestGolden = %q", digest)
}
