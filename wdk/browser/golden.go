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
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"piko.sh/safedisk"
)

const (
	// goldenDirMode is the file mode for golden test directories.
	goldenDirMode = 0755

	// goldenFileMode is the file permission mode for golden test files.
	goldenFileMode = 0644

	// goldenDir is the directory under the test working directory where golden files are
	// stored.
	goldenDir = "testdata/golden"

	// goldenExtension is the file extension added to every golden name.
	goldenExtension = ".html"
)

var (
	// errGoldenNameNotLocal reports a golden file path outside the golden directory.
	errGoldenNameNotLocal = errors.New("golden name must be a relative path inside " + goldenDir)
)

// goldenUpdateRequested checks whether the test run should update golden files.
//
// Returns bool which reports whether PIKO_UPDATE_GOLDEN=1 or -update-goldens is set.
func goldenUpdateRequested() bool {
	return os.Getenv("PIKO_UPDATE_GOLDEN") == "1" || *flagUpdateGolden
}

// compareGolden compares HTML with testdata/golden/<name>.html under the test working
// directory. It writes the file before comparing when update is true,
// PIKO_UPDATE_GOLDEN=1 or -update-goldens is set.
//
// Takes t (testing.TB) which logs updates and mismatches.
// Takes name (string) which names a file inside the golden directory without its
// extension.
// Takes actual (string) which holds the HTML to compare.
// Takes update (bool) which requests a golden file update.
//
// Returns error when the path escapes the golden directory, file access fails or the
// HTML differs.
func compareGolden(t testing.TB, name, actual string, update bool) error {
	t.Helper()

	fileName := name + goldenExtension
	if !filepath.IsLocal(fileName) {
		return fmt.Errorf("%w: %q", errGoldenNameNotLocal, name)
	}
	goldenPath := filepath.Join(goldenDir, fileName)

	if update || goldenUpdateRequested() {
		if err := writeGolden(fileName, actual); err != nil {
			return err
		}
		t.Logf("Updated golden file: %s", goldenPath)
	}

	expected, err := readGolden(fileName)
	if err != nil {
		return fmt.Errorf("reading golden file %s (run with PIKO_UPDATE_GOLDEN=1 or -update-goldens to create): %w", goldenPath, err)
	}

	if string(expected) != actual {
		t.Logf("--- EXPECTED (%s) ---\n%s", name, string(expected))
		t.Logf("--- ACTUAL ---\n%s", actual)
		return fmt.Errorf("golden file mismatch: %s (run with PIKO_UPDATE_GOLDEN=1 or -update-goldens to update)", goldenPath)
	}

	return nil
}

// writeGolden writes a golden file inside the golden directory, creating the directory
// and any parent folders of the file first.
//
// Takes fileName (string) which is the local path of the file inside the golden
// directory.
// Takes content (string) which is the HTML to store.
//
// Returns error when the directory cannot be created or the file cannot be written.
func writeGolden(fileName, content string) (err error) {
	sandbox, err := safedisk.NewSandbox(goldenDir, safedisk.ModeReadWrite)
	if err != nil {
		return fmt.Errorf("creating golden directory: %w", err)
	}
	defer func() {
		if closeErr := sandbox.Close(); closeErr != nil {
			err = errors.Join(err, fmt.Errorf("closing golden directory: %w", closeErr))
		}
	}()

	if err := sandbox.MkdirAll(filepath.Dir(fileName), goldenDirMode); err != nil {
		return fmt.Errorf("creating golden directory: %w", err)
	}
	if err := sandbox.WriteFile(fileName, []byte(content), goldenFileMode); err != nil {
		return fmt.Errorf("writing golden file: %w", err)
	}
	return nil
}

// readGolden reads a golden file from inside the golden directory.
//
// Takes fileName (string) which is the local path of the file inside the golden
// directory.
//
// Returns []byte which is the stored HTML.
// Returns error when the golden directory or file cannot be opened or read.
func readGolden(fileName string) (content []byte, err error) {
	sandbox, err := safedisk.NewSandbox(goldenDir, safedisk.ModeReadOnly)
	if err != nil {
		return nil, err
	}
	defer func() {
		if closeErr := sandbox.Close(); closeErr != nil {
			err = errors.Join(err, fmt.Errorf("closing golden directory: %w", closeErr))
		}
	}()

	return sandbox.ReadFile(fileName)
}
