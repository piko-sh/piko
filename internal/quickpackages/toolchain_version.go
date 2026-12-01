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
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"sync"

	"golang.org/x/tools/go/packages"

	"piko.sh/piko/internal/logger/logger_domain"
)

var (
	// goVersionSourcePath names the file in GOROOT declaring the toolchain's Go 1.x minor
	// version, present in released and development toolchains alike.
	goVersionSourcePath = filepath.Join("src", "internal", "goversion", "goversion.go")

	// goVersionDeclaration matches the declaration in that file.
	goVersionDeclaration = regexp.MustCompile(`(?m)^const Version = (\d+)$`)

	// goMinorVersionPattern matches the minor version in a version string such as "go1.27.1"
	// or "devel go1.28-abcdef".
	goMinorVersionPattern = regexp.MustCompile(`go1\.(\d+)`)

	// processGoRootMinors remembers the minor version of each GOROOT, or zero when unknown.
	processGoRootMinors sync.Map

	// newerToolchainWarned holds the GOROOTs already warned about.
	newerToolchainWarned sync.Map
)

// checkerMinorVersion returns the Go 1.x minor version of the type checker, which is the
// toolchain this binary was built with.
//
// Returns int which is the minor version, or zero when unknown.
func checkerMinorVersion() int {
	return minorVersionOf(runtime.Version())
}

// minorVersionOf extracts the Go 1.x minor version from a version string.
//
// Takes version (string) which is the version, such as "go1.27.1".
//
// Returns int which is the minor version, or zero when the string names none.
func minorVersionOf(version string) int {
	match := goMinorVersionPattern.FindStringSubmatch(version)
	if match == nil {
		return 0
	}
	minor, err := strconv.Atoi(match[1])
	if err != nil {
		return 0
	}
	return minor
}

// goRootMinorVersion returns the Go 1.x minor version of the toolchain at a GOROOT.
//
// Takes goRoot (string) which is the toolchain's root directory.
//
// Returns int which is the minor version, or zero when it cannot be read.
func goRootMinorVersion(goRoot string) int {
	if minor, found := processGoRootMinors.Load(goRoot); found {
		if value, isInt := minor.(int); isInt {
			return value
		}
	}
	minor := 0
	if content, err := os.ReadFile(filepath.Join(goRoot, goVersionSourcePath)); err == nil { //nolint:gosec // the GOROOT go list reported
		if match := goVersionDeclaration.FindSubmatch(content); match != nil {
			minor, _ = strconv.Atoi(string(match[1]))
		}
	}
	processGoRootMinors.Store(goRoot, minor)
	return minor
}

// explainNewerToolchain marks the standard library packages that failed to type-check
// because the toolchain is newer than the type checker, which cannot read the newer
// standard library, and warns once per toolchain.
//
// Takes packagesByPath (map[string]*loaderPkg) which holds the loaded packages.
func explainNewerToolchain(ctx context.Context, packagesByPath map[string]*loaderPkg) {
	checker := checkerMinorVersion()
	if checker == 0 {
		return
	}
	for _, loader := range packagesByPath {
		if !loader.standard || !hasTypeErrors(loader.Errors) {
			continue
		}
		goRoot, isStandard := standardGoRoot(loader)
		if !isStandard {
			continue
		}
		toolchain := goRootMinorVersion(filepath.FromSlash(goRoot))
		if toolchain <= checker {
			continue
		}
		message := fmt.Sprintf("the go toolchain at %s is go1.%d, newer than the go1.%d type checker piko was built with; "+
			"rebuild piko with go1.%d or later", goRoot, toolchain, checker, toolchain)
		loader.Errors = append(loader.Errors, packages.Error{Pos: "", Msg: message, Kind: packages.UnknownError})
		if _, warned := newerToolchainWarned.LoadOrStore(goRoot, struct{}{}); !warned {
			_, l := logger_domain.From(ctx, log)
			l.Warn(ctx, message)
		}
	}
}

// hasTypeErrors reports whether a package has a type error.
//
// Takes packageErrors ([]packages.Error) which are the package's errors.
//
// Returns bool which is true when one is a type error.
func hasTypeErrors(packageErrors []packages.Error) bool {
	for _, packageError := range packageErrors {
		if packageError.Kind == packages.TypeError {
			return true
		}
	}
	return false
}
