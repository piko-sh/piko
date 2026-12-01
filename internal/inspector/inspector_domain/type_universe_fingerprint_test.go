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

	first, err := TypeUniverseFingerprint(t.Context(), config, nil)
	require.NoError(t, err)
	second, err := TypeUniverseFingerprint(t.Context(), config, nil)
	require.NoError(t, err)
	assert.Equal(t, first, second, "the fingerprint is stable")

	future := time.Now().Add(time.Hour)
	require.NoError(t, os.Chtimes(filepath.Join(root, "lib", "lib.go"), future, future))
	edited, err := TypeUniverseFingerprint(t.Context(), config, nil)
	require.NoError(t, err)
	assert.NotEqual(t, first, edited, "editing a replace target changes the fingerprint")

	config.BuildFlags = []string{"-tags=extra"}
	flagged, err := TypeUniverseFingerprint(t.Context(), config, nil)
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

	_, err := TypeUniverseFingerprint(t.Context(), config, nil, WithMaxReplaceTargetEntries(1))
	require.ErrorIs(t, err, ErrReplaceTargetTooLarge)

	_, err = TypeUniverseFingerprint(t.Context(), config, nil, WithMaxReplaceTargetEntries(0))
	require.NoError(t, err, "a non-positive limit keeps the default")
}

func TestTypeUniverseFingerprintWithoutGoMod(t *testing.T) {
	t.Parallel()

	config := inspector_dto.Config{}
	config.BaseDir = t.TempDir()

	fingerprint, err := TypeUniverseFingerprint(t.Context(), config, nil)

	require.NoError(t, err)
	assert.NotEmpty(t, fingerprint)
}
