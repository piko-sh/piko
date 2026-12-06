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
	"cmp"
	"encoding/hex"
	"errors"
	"fmt"
	"path/filepath"
	"slices"

	"github.com/cespare/xxhash/v2"
	"golang.org/x/tools/go/packages"

	"piko.sh/piko/internal/pathutil"
	"piko.sh/safedisk"
)

// moduleEncodeKeyBuilder hashes each module package's source identity and module
// dependency keys with the store key and module name. Changes to a module dependency
// invalidate its dependents' keys.
type moduleEncodeKeyBuilder struct {
	// factory opens source files that are not in the overlay, or nil to open them directly.
	factory safedisk.Factory

	// overlay holds in-memory file contents that replace the files on disk.
	overlay map[string][]byte

	// sourceHashes maps every file the load parsed to the hash of the bytes it parsed.
	sourceHashes map[string]uint64

	// digests caches each visited package's closure digest by import path.
	digests map[string]string

	// storeKey identifies the build's external type store.
	storeKey string

	// moduleName is the user module path.
	moduleName string

	// replaceTargets lists the module's local replace target directories, the only places
	// outside the project a source file is read from.
	replaceTargets []string
}

// key returns a module-layer package's memo key.
//
// Takes pkg (*packages.Package) which is the package.
//
// Returns string which is the memo key.
// Returns error when a source file cannot be read.
func (b *moduleEncodeKeyBuilder) key(pkg *packages.Package) (string, error) {
	digest, err := b.closureDigest(pkg)
	if err != nil {
		return "", err
	}
	hasher := xxhash.New()
	_, _ = hasher.WriteString("module-encode\x1f" + b.storeKey + "\x1f" + b.moduleName + "\x1f" + digest)
	return hex.EncodeToString(hasher.Sum(nil)), nil
}

// closureDigest returns the Merkle digest of a module-layer package and the module-layer
// packages it imports, transitively.
//
// Takes pkg (*packages.Package) which is the package.
//
// Returns string which is the digest.
// Returns error when a source file cannot be read.
func (b *moduleEncodeKeyBuilder) closureDigest(pkg *packages.Package) (string, error) {
	if digest, ok := b.digests[pkg.PkgPath]; ok {
		return digest, nil
	}
	contentID, err := packageContentID(pkg, contentSources{
		overlay:        b.overlay,
		sourceHashes:   b.sourceHashes,
		factory:        b.factory,
		replaceTargets: b.replaceTargets,
	})
	if err != nil {
		return "", err
	}
	dependencies := make([]*packages.Package, 0, len(pkg.Imports))
	for _, imported := range pkg.Imports {
		if imported != nil && !isExternalPackage(imported, b.moduleName) {
			dependencies = append(dependencies, imported)
		}
	}
	slices.SortFunc(dependencies, func(a, c *packages.Package) int {
		return cmp.Compare(a.PkgPath, c.PkgPath)
	})

	hasher := xxhash.New()
	_, _ = fmt.Fprintf(hasher, "%s\x1f%t\x1f%s\x1e", pkg.PkgPath, len(pkg.Syntax) > 0, contentID)
	for _, dependency := range dependencies {
		dependencyDigest, err := b.closureDigest(dependency)
		if err != nil {
			return "", err
		}
		_, _ = hasher.WriteString(dependency.PkgPath + "\x1f" + dependencyDigest + "\x1e")
	}
	digest := hex.EncodeToString(hasher.Sum(nil))
	b.digests[pkg.PkgPath] = digest
	return digest, nil
}

// contentSources supplies the content identities of a build's source files.
type contentSources struct {
	// factory opens source files that are neither recorded nor in the overlay, or nil to
	// open them directly.
	factory safedisk.Factory

	// overlay holds in-memory file contents that replace the files on disk.
	overlay map[string][]byte

	// sourceHashes maps every file the load parsed to the hash of the bytes it parsed, or
	// nil when the loader records none.
	sourceHashes map[string]uint64

	// replaceTargets lists the module's local replace target directories, the only places
	// outside the project a source file is read from.
	replaceTargets []string
}

// fileHash returns the hash of the bytes parsed by the loader when recorded. Otherwise it
// hashes the overlay entry or file on disk.
//
// Takes file (string) which is the absolute file path.
//
// Returns uint64 which is the content hash.
// Returns error when the file must be read and cannot be.
func (s contentSources) fileHash(file string) (uint64, error) {
	if hash, ok := s.sourceHashes[file]; ok {
		return hash, nil
	}
	if content, ok := s.overlay[file]; ok {
		return xxhash.Sum64(content), nil
	}
	content, err := readContentIdentityFile(file, s.factory, s.replaceTargets)
	if err != nil {
		return 0, fmt.Errorf("reading %s for its content identity: %w", file, err)
	}
	return xxhash.Sum64(content), nil
}

// packageContentID identifies a package by its source files or cached export file.
//
// Source identities hash paths and contents, using the parsed bytes when available, then
// the overlay or disk. A package loaded without syntax uses its export path when
// available and its Go sources otherwise.
//
// Takes pkg (*packages.Package) which is the package.
// Takes sources (contentSources) which supplies the file content hashes.
//
// Returns string which is the content identity.
// Returns error when a source file cannot be read.
func packageContentID(pkg *packages.Package, sources contentSources) (string, error) {
	if len(pkg.Syntax) == 0 && pkg.ExportFile != "" {
		return "export\x1f" + pkg.ExportFile, nil
	}
	files := syntaxFileNames(pkg)
	if len(pkg.Syntax) == 0 {
		files = slices.Sorted(slices.Values(pkg.GoFiles))
	}
	hasher := xxhash.New()
	for _, file := range files {
		hash, err := sources.fileHash(file)
		if err != nil {
			return "", err
		}
		_, _ = fmt.Fprintf(hasher, "%s\x1f%016x\x1e", file, hash)
	}
	return "source\x1f" + hex.EncodeToString(hasher.Sum(nil)), nil
}

// readContentIdentityFile reads a package source file for hashing.
//
// A local replacement outside the project uses a read-only sandbox rooted at that
// replacement. Other paths refused by the project sandbox remain inaccessible.
//
// Takes file (string) which is the absolute file path.
// Takes factory (safedisk.Factory) which opens project files, or nil to open them
// directly.
// Takes replaceTargets ([]string) which lists the local replace target directories.
//
// Returns []byte which is the content, or nil when the file does not exist.
// Returns error when the factory refuses a file that lies under no replace target, which
// wraps safedisk.ErrPathNotAllowed, or when the file cannot be read.
func readContentIdentityFile(file string, factory safedisk.Factory, replaceTargets []string) ([]byte, error) {
	content, err := readDependencyFile(filepath.Dir(file), filepath.Base(file), factory)
	if !errors.Is(err, safedisk.ErrPathNotAllowed) {
		return content, err
	}
	for _, target := range replaceTargets {
		if relative, within := pathutil.RelWithin(target, file); within {
			return readDependencyFile(target, relative, nil)
		}
	}
	return nil, fmt.Errorf("%s lies outside the project and every local replace target: %w", file, err)
}

// syntaxFileNames lists the sorted file names of a package's parsed files.
//
// Takes pkg (*packages.Package) which is the package.
//
// Returns []string which holds the file names.
func syntaxFileNames(pkg *packages.Package) []string {
	names := make([]string, 0, len(pkg.Syntax))
	for _, file := range pkg.Syntax {
		if pkg.Fset == nil {
			break
		}
		if tokenFile := pkg.Fset.File(file.Pos()); tokenFile != nil {
			names = append(names, tokenFile.Name())
		}
	}
	slices.Sort(names)
	return names
}
