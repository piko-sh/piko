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

package generation_budget_test

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"piko.sh/piko/internal/testutil/leakcheck"
)

func TestMain(m *testing.M) {
	absolute, err := filepath.Abs(baselineFile)
	if err != nil {
		_, _ = fmt.Fprintf(os.Stderr, "resolving %s: %v\n", baselineFile, err)
		os.Exit(2)
	}
	baselinePath = absolute
	code := m.Run()
	if err := removeTemporaryDirectories(); err != nil {
		_, _ = fmt.Fprintf(os.Stderr, "removing the fixture copies: %v\n", err)
		code = max(code, 1)
	}
	if err := leakcheck.FindLeaks(); err != nil {
		_, _ = fmt.Fprintf(os.Stderr, "goleak: %v\n", err)
		code = max(code, 1)
	}
	os.Exit(code)
}

func removeTemporaryDirectories() error {
	var removeErrs []error
	for _, directory := range temporaryDirectories {
		if err := os.RemoveAll(directory); err != nil {
			removeErrs = append(removeErrs, fmt.Errorf("removing %s: %w", directory, err))
		}
	}
	return errors.Join(removeErrs...)
}
