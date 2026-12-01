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

package browser

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCompareGolden(t *testing.T) {
	t.Chdir(t.TempDir())

	err := compareGolden(t, "card", "<p>one</p>", false)
	require.ErrorContains(t, err, "PIKO_UPDATE_GOLDEN=1")

	t.Setenv("PIKO_UPDATE_GOLDEN", "1")
	require.NoError(t, compareGolden(t, "nested/card", "<p>one</p>", false))
	written, err := os.ReadFile(filepath.Join(goldenDir, "nested", "card.html"))
	require.NoError(t, err)
	assert.Equal(t, "<p>one</p>", string(written))

	t.Setenv("PIKO_UPDATE_GOLDEN", "")
	require.NoError(t, compareGolden(t, "nested/card", "<p>one</p>", false))
	require.ErrorContains(t, compareGolden(t, "nested/card", "<p>two</p>", false), "golden file mismatch")
}

func TestCompareGoldenUpdateArgumentRewritesFile(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("PIKO_UPDATE_GOLDEN", "")

	require.NoError(t, compareGolden(t, "card", "<p>one</p>", true))
	require.NoError(t, compareGolden(t, "card", "<p>two</p>", true))
	require.NoError(t, compareGolden(t, "card", "<p>two</p>", false))
	require.ErrorContains(t, compareGolden(t, "card", "<p>one</p>", false), "golden file mismatch")
}

func TestCompareGoldenHonoursUpdateFlag(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("PIKO_UPDATE_GOLDEN", "")

	previous := *flagUpdateGolden
	*flagUpdateGolden = true
	t.Cleanup(func() { *flagUpdateGolden = previous })

	require.NoError(t, compareGolden(t, "card", "<p>one</p>", false))
	written, err := os.ReadFile(filepath.Join(goldenDir, "card.html"))
	require.NoError(t, err)
	assert.Equal(t, "<p>one</p>", string(written))
}

func TestCompareGoldenReportsUnwritableDirectory(t *testing.T) {
	t.Chdir(t.TempDir())
	require.NoError(t, os.WriteFile("testdata", []byte("not a directory"), 0o600))
	t.Setenv("PIKO_UPDATE_GOLDEN", "1")
	require.ErrorContains(t, compareGolden(t, "card", "<p>one</p>", false), "creating golden directory")
}

func TestCompareGoldenReportsUnwritableFile(t *testing.T) {
	t.Chdir(t.TempDir())
	require.NoError(t, os.MkdirAll(filepath.Join(goldenDir, "card.html"), 0o750))
	t.Setenv("PIKO_UPDATE_GOLDEN", "1")
	require.ErrorContains(t, compareGolden(t, "card", "<p>one</p>", false), "writing golden file")
}

func TestCompareGoldenRejectsNamesOutsideTheGoldenDirectory(t *testing.T) {
	workingDirectory := t.TempDir()
	t.Chdir(workingDirectory)
	t.Setenv("PIKO_UPDATE_GOLDEN", "")

	for _, name := range []string{"../../escape", "../outside", "/tmp/absolute", "nested/../../../escape"} {
		t.Run(name, func(t *testing.T) {
			err := compareGolden(t, name, "<p>one</p>", true)
			require.ErrorIs(t, err, errGoldenNameNotLocal)
		})
	}

	_, err := os.Stat(filepath.Join(workingDirectory, "escape.html"))
	assert.ErrorIs(t, err, os.ErrNotExist)
	_, err = os.Stat(filepath.Join(workingDirectory, "testdata", "outside.html"))
	assert.ErrorIs(t, err, os.ErrNotExist)
}

func TestCompareGoldenReportsMissingGoldenDirectory(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("PIKO_UPDATE_GOLDEN", "")

	err := compareGolden(t, "card", "<p>one</p>", false)
	require.ErrorContains(t, err, "reading golden file")
	require.ErrorContains(t, err, "-update-goldens")
}
