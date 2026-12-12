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

package daemon_frontend

import (
	"crypto/sha256"
	"crypto/sha512"
	"encoding/base64"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestFrameworkRuntimeSources_VerifyEmbeddedIntegrity(t *testing.T) {
	t.Parallel()

	core, err := FrameworkCore()
	require.NoError(t, err)
	assert.NotEmpty(t, core.Source)
	assert.NotEmpty(t, core.SRI)

	components, err := FrameworkComponents()
	require.NoError(t, err)
	assert.NotEmpty(t, components.Source)
	assert.NotEmpty(t, components.SRI)
}

func TestVerifyFrameworkSource_AlgorithmsAndErrors(t *testing.T) {
	t.Parallel()

	source := "console.log('piko');"
	sum256 := sha256.Sum256([]byte(source))
	sum384 := sha512.Sum384([]byte(source))
	sum512 := sha512.Sum512([]byte(source))

	t.Run("accepts valid sha256, sha384, and sha512", func(t *testing.T) {
		t.Parallel()

		for _, sri := range []string{
			"sha256-" + base64.StdEncoding.EncodeToString(sum256[:]),
			"sha384-" + base64.StdEncoding.EncodeToString(sum384[:]),
			"sha512-" + base64.StdEncoding.EncodeToString(sum512[:]),
		} {
			got, err := verifyFrameworkSource("test.js", source, sri)
			require.NoError(t, err)
			assert.Equal(t, source, got.Source)
			assert.Equal(t, sri, got.SRI)
		}
	})

	t.Run("rejects empty, mismatched, or unsupported SRI", func(t *testing.T) {
		t.Parallel()

		testCases := []struct {
			source string
			sri    string
		}{
			{source: source, sri: ""},
			{source: "", sri: "sha256-abc"},
			{source: source, sri: "sha256-invalid"},
			{source: source, sri: "sha384-invalid"},
			{source: source, sri: "sha512-invalid"},
			{source: source, sri: "md5-unsupported"},
		}
		for _, testCase := range testCases {
			_, err := verifyFrameworkSource("test.js", testCase.source, testCase.sri)
			require.ErrorIs(t, err, errFrameworkRuntimeIntegrity)
		}
	})
}
