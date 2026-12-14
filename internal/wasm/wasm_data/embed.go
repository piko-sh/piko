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

package wasm_data

import (
	_ "embed"
	"errors"
	"fmt"
	"sync"

	"piko.sh/piko/internal/inspector/inspector_adapters"
	"piko.sh/piko/internal/inspector/inspector_domain"
)

var (
	// errStdlibBundleEmpty reports a missing or empty embedded stdlib bundle.
	errStdlibBundleEmpty = errors.New("stdlib data is empty (not generated?)")

	// StdlibBundle holds the immutable type data borrowed by decoded standard library
	// packages.
	//go:embed stdlib.bin
	StdlibBundle []byte

	// DefaultStdlibPackages is the list of stdlib packages included in the bundle.
	DefaultStdlibPackages = []string{
		"time",
		"context",
		"errors",
		"fmt",
		"strings",
		"strconv",
		"bytes",
		"bufio",
		"net/http",
		"net/url",
		"io",
		"io/fs",
		"mime",
		"mime/multipart",
		"encoding/json",
		"encoding/xml",
		"encoding/base64",
		"encoding/hex",
		"sort",
		"slices",
		"maps",
		"container/list",
		"container/heap",
		"text/template",
		"html",
		"html/template",
		"regexp",
		"unicode",
		"unicode/utf8",
		"os",
		"path",
		"path/filepath",
		"math",
		"math/rand",
		"math/rand/v2",
		"crypto/rand",
		"uuid",
	}

	// GetStdlibPackages opens the embedded bundle once using trusted frame checks.
	//
	// Returns inspector_domain.PackageSet which decodes packages on first lookup.
	// Returns error when the bundle is empty or fails the checks.
	//
	// Concurrency: All callers share the first result, including any error.
	GetStdlibPackages = sync.OnceValues(func() (inspector_domain.PackageSet, error) {
		return openStdlib(StdlibBundle)
	})
)

// GetStdlibPackageList returns the list of stdlib packages in the bundle.
//
// Returns []string which contains the default standard library package names.
func GetStdlibPackageList() []string {
	return DefaultStdlibPackages
}

// OpenStdlibPackages opens a compressed or plain standard library bundle.
//
// Only pass bundles fully verified by inspector_adapters.VerifyEmbeddedTypeData. The
// loader uses trusted frame checks and caches only the embedded bundle itself.
//
// Takes data ([]byte) which must remain unchanged while the package set or decoded
// strings borrow its bytes.
//
// Returns inspector_domain.PackageSet which decodes packages on first lookup.
// Returns error when data is empty or fails the trusted frame checks.
func OpenStdlibPackages(data []byte) (inspector_domain.PackageSet, error) {
	if isEmbeddedBundle(data) {
		return GetStdlibPackages()
	}
	return openStdlib(data)
}

// isEmbeddedBundle checks whether data refers to the embedded bundle itself.
//
// Takes data ([]byte) which is the bundle to check.
//
// Returns bool which is true for a nonempty slice with the same start and length.
func isEmbeddedBundle(data []byte) bool {
	return len(data) > 0 && len(data) == len(StdlibBundle) && &data[0] == &StdlibBundle[0]
}

// openStdlib opens a verified bundle for on-demand package decoding.
//
// Takes data ([]byte) which holds the immutable bundle.
//
// Returns inspector_domain.PackageSet which borrows the bundle.
// Returns error when data is empty or fails the trusted frame checks.
func openStdlib(data []byte) (inspector_domain.PackageSet, error) {
	if len(data) == 0 {
		return nil, errStdlibBundleEmpty
	}

	packages, err := inspector_adapters.OpenEmbeddedTypeData(data)
	if err != nil {
		return nil, fmt.Errorf("failed to open stdlib bundle: %w", err)
	}

	return packages, nil
}
