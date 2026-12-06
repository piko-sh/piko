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

package quickpackages

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/tools/go/packages"
)

func TestMinorVersionOf(t *testing.T) {
	t.Parallel()

	assert.Equal(t, 27, minorVersionOf("go1.27.1"))
	assert.Equal(t, 28, minorVersionOf("devel go1.28-146327d7b3 Wed Dec 3 2026"))
	assert.Equal(t, 0, minorVersionOf("devel +146327d7b3"))
}

func fakeGoRoot(t *testing.T, minor int) string {
	t.Helper()
	goRoot := t.TempDir()
	path := filepath.Join(goRoot, goVersionSourcePath)
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o750))
	require.NoError(t, os.WriteFile(path, fmt.Appendf(nil, "package goversion\n\nconst Version = %d\n", minor), 0o600))
	return goRoot
}

func TestExplainNewerToolchainMarksFailedStandardPackages(t *testing.T) {
	t.Parallel()

	newer := fakeGoRoot(t, checkerMinorVersion()+1)
	same := fakeGoRoot(t, checkerMinorVersion())
	typeError := packages.Error{Msg: "undefined: x", Kind: packages.TypeError}
	failedNewer := &loaderPkg{Package: &packages.Package{PkgPath: "fmt", Errors: []packages.Error{typeError}}, standard: true, directory: filepath.Join(newer, "src", "fmt")}
	failedSame := &loaderPkg{Package: &packages.Package{PkgPath: "fmt", Errors: []packages.Error{typeError}}, standard: true, directory: filepath.Join(same, "src", "fmt")}
	cleanNewer := &loaderPkg{Package: &packages.Package{PkgPath: "io"}, standard: true, directory: filepath.Join(newer, "src", "io")}

	explainNewerToolchain(t.Context(), map[string]*loaderPkg{"fmt": failedNewer, "io": cleanNewer})
	explainNewerToolchain(t.Context(), map[string]*loaderPkg{"fmt": failedSame})

	require.Len(t, failedNewer.Errors, 2)
	assert.Contains(t, failedNewer.Errors[1].Msg, "newer than the")
	assert.Len(t, failedSame.Errors, 1, "a toolchain no newer than the checker needs no explanation")
	assert.Empty(t, cleanNewer.Errors)
}
