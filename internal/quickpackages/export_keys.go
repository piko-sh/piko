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
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"hash"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"piko.sh/piko/wdk/clock"
)

const (
	// exportKeyVersion names the form of the export data the loader writes. Changing how the
	// data is written or keyed must change it.
	exportKeyVersion = "quickpackages export data 3"

	// maxFileDigests bounds the file digests the process remembers. The memo starts again
	// when it is full.
	maxFileDigests = 1 << 18

	// maxExportKeyDepth bounds the import depth keys are computed through. A deeper graph is
	// checked from source.
	maxExportKeyDepth = 4096

	// goRootVersionFile names the file in a released toolchain's GOROOT that holds its
	// version.
	goRootVersionFile = "VERSION"

	// goRootPlaceholder names the toolchain root in the file names of standard library
	// positions.
	goRootPlaceholder = "$GOROOT"

	// releaseVersionPrefix opens the version of a released toolchain, as opposed to a
	// development build whose sources can change in place.
	releaseVersionPrefix = "go1"
)

var (
	// processFileDigests remembers file digests across the process's loads.
	processFileDigests = newFileDigestMemo()

	// processGoRootReleases remembers the release of each GOROOT, or empty for a development
	// build.
	processGoRootReleases sync.Map
)

// fileDigest is the SHA-256 of a file's content with the stat that vouches for it.
type fileDigest struct {
	// modTime is the modification time the stat reported.
	modTime time.Time

	// size is the size the stat reported.
	size int64

	// sum is the SHA-256 of the content.
	sum [sha256.Size]byte

	// trustStat reports whether the stat preceded the read by the racy window, so an
	// unchanged stat proves unchanged content.
	trustStat bool
}

// fileDigestMemo remembers the digest of each file read for a key, so a later load
// re-reads only files whose stat changed.
//
// Safe for concurrent use.
type fileDigestMemo struct {
	// clock supplies the time a stat is taken at.
	clock clock.Clock

	// digests maps file paths to their digests, under mu.
	digests map[string]fileDigest

	// mu guards digests.
	mu sync.Mutex
}

// digest computes the SHA-256 of a file, reusing a cached hash when size and modification
// time match a trusted observation.
//
// Takes path (string) which is the file's path.
//
// Returns [sha256.Size]byte which is the digest.
// Returns error when the file cannot be read.
//
// Concurrency: Safe for concurrent use.
func (m *fileDigestMemo) digest(path string) ([sha256.Size]byte, error) {
	statTime := m.clock.Now()
	info, err := os.Stat(path)
	if err != nil {
		return [sha256.Size]byte{}, fmt.Errorf("stating %s: %w", path, err)
	}
	m.mu.Lock()
	remembered, found := m.digests[path]
	m.mu.Unlock()
	if found && remembered.trustStat && remembered.size == info.Size() && remembered.modTime.Equal(info.ModTime()) {
		return remembered.sum, nil
	}
	content, err := os.ReadFile(path) //nolint:gosec // a source file go list named
	if err != nil {
		return [sha256.Size]byte{}, fmt.Errorf("reading %s: %w", path, err)
	}
	digest := fileDigest{
		modTime:   info.ModTime(),
		size:      info.Size(),
		sum:       sha256.Sum256(content),
		trustStat: info.Size() == int64(len(content)) && info.ModTime().Before(statTime.Add(-racyModificationWindow)),
	}
	m.mu.Lock()
	if len(m.digests) >= maxFileDigests {
		clear(m.digests)
	}
	m.digests[path] = digest
	m.mu.Unlock()
	return digest.sum, nil
}

// exportKeyer derives cache keys from the type checker, target architecture, package
// sources and import keys.
type exportKeyer struct {
	// packagesByPath holds every listed package.
	packagesByPath map[string]*loaderPkg

	// overlay maps file paths to in-memory content, which replaces the file on disk.
	overlay map[string][]byte

	// files remembers file digests across loads.
	files *fileDigestMemo

	// digests holds the digest of every file a key names by content, filled before keys are
	// derived.
	digests map[string][sha256.Size]byte

	// keys stores the cache key of each package, or an empty string for an uncacheable
	// package.
	keys map[*loaderPkg]string

	// visiting marks packages whose key is being derived, so an import cycle is keyed as
	// unkeyable rather than recursing forever.
	visiting map[*loaderPkg]bool

	// target names the checker and architecture every key shares.
	target string
}

// assignExportKeys derives an export key for every dependency package and points those
// already in the cache at their entries.
//
// Takes packagesByPath (map[string]*loaderPkg) which holds every listed package.
// Takes overlay (map[string][]byte) which holds in-memory file content.
// Takes goarch (string) which is the target architecture.
// Takes cache (*exportCache) which holds the entries.
// Takes workers (int) which bounds the files read at once.
func assignExportKeys(ctx context.Context, packagesByPath map[string]*loaderPkg, overlay map[string][]byte, goarch string, cache *exportCache, workers int) {
	keyer := &exportKeyer{
		packagesByPath: packagesByPath,
		overlay:        overlay,
		files:          processFileDigests,
		digests:        nil,
		keys:           make(map[*loaderPkg]string, len(packagesByPath)),
		visiting:       make(map[*loaderPkg]bool),
		target:         runtime.Version() + " " + goarch,
	}
	keyer.digestFiles(ctx, workers)
	for _, loader := range packagesByPath {
		if loader.initial || ctx.Err() != nil {
			continue
		}
		loader.exportKey = keyer.key(loader, 0)
		if loader.exportKey == "" {
			continue
		}
		if entry, found := cache.lookup(loader.exportKey); found {
			loader.exportFile = entry
			loader.ExportFile = entry
		}
	}
}

// digestFiles hashes on-disk sources in parallel, skipping unreadable files.
//
// Takes workers (int) which limits concurrent reads. A non-positive value uses one
// worker.
//
// Concurrency: Concurrent calls on the same exportKeyer are unsafe.
func (k *exportKeyer) digestFiles(ctx context.Context, workers int) {
	paths := k.contentKeyedFiles()
	k.digests = make(map[string][sha256.Size]byte, len(paths))
	var mu sync.Mutex
	pending := make(chan string)
	var group sync.WaitGroup
	for range max(1, min(workers, len(paths))) {
		group.Go(func() {
			for path := range pending {
				if sum, err := k.files.digest(path); err == nil {
					mu.Lock()
					k.digests[path] = sum
					mu.Unlock()
				}
			}
		})
	}
	for _, path := range paths {
		if ctx.Err() != nil {
			break
		}
		pending <- path
	}
	close(pending)
	group.Wait()
}

// contentKeyedFiles lists on-disk sources for packages without an immutable identity.
// Files replaced by the overlay are excluded.
//
// Returns []string which holds the paths.
func (k *exportKeyer) contentKeyedFiles() []string {
	var paths []string
	for _, loader := range k.packagesByPath {
		if k.immutableIdentity(loader) != "" {
			continue
		}
		for _, path := range loader.goFiles {
			if _, inOverlay := k.overlay[path]; !inOverlay {
				paths = append(paths, path)
			}
		}
	}
	return paths
}

// key derives a package's export key from its sources and its imports' keys.
//
// Takes loader (*loaderPkg) which is the package.
// Takes depth (int) which is the import depth reached.
//
// Returns string which is the hex key, or empty when the package or an import cannot be
// keyed, for example because a file cannot be read.
func (k *exportKeyer) key(loader *loaderPkg, depth int) string {
	if key, done := k.keys[loader]; done {
		return key
	}
	if k.visiting[loader] || depth > maxExportKeyDepth {
		return ""
	}
	k.visiting[loader] = true
	key := k.derive(loader, depth)
	delete(k.visiting, loader)
	k.keys[loader] = key
	return key
}

// derive hashes the inputs of a package's export data.
//
// Takes loader (*loaderPkg) which is the package.
// Takes depth (int) which is the import depth reached.
//
// Returns string which is the hex key, or empty when an input cannot be keyed.
func (k *exportKeyer) derive(loader *loaderPkg, depth int) string {
	hasher := sha256.New()
	goVersion := ""
	if loader.Module != nil {
		goVersion = loader.Module.GoVersion
	}
	_, _ = fmt.Fprintf(hasher, "%s\n%s\n%s %s go%s\n", exportKeyVersion, k.target, loader.PkgPath, loader.Name, goVersion)
	identity := k.immutableIdentity(loader)
	_, _ = fmt.Fprintf(hasher, "identity %s\n", identity)
	if !k.hashFiles(hasher, loader, identity != "") {
		return ""
	}
	for _, importPath := range loader.importPaths {
		dependency, listed := k.packagesByPath[resolveImportPath(loader.importMap, importPath)]
		if !listed {
			_, _ = fmt.Fprintf(hasher, "import %s unlisted\n", importPath)
			continue
		}
		dependencyKey := k.key(dependency, depth+1)
		if dependencyKey == "" {
			return ""
		}
		_, _ = fmt.Fprintf(hasher, "import %s %s\n", importPath, dependencyKey)
	}
	return hex.EncodeToString(hasher.Sum(nil))
}

// hashFiles writes each source file's path and, unless the package's identity vouches for
// its content, the content's digest.
//
// Takes hasher (hash.Hash) which receives the files.
// Takes loader (*loaderPkg) which is the package.
// Takes immutable (bool) which is true when the package's identity fixes its content.
//
// Returns bool which is false when a file's content is unknown.
func (k *exportKeyer) hashFiles(hasher hash.Hash, loader *loaderPkg, immutable bool) bool {
	for _, path := range loader.goFiles {
		if content, inOverlay := k.overlay[path]; inOverlay {
			_, _ = fmt.Fprintf(hasher, "file %s overlay %x\n", path, sha256.Sum256(content))
			continue
		}
		if immutable {
			_, _ = fmt.Fprintf(hasher, "file %s\n", path)
			continue
		}
		sum, digested := k.digests[path]
		if !digested {
			return false
		}
		_, _ = fmt.Fprintf(hasher, "file %s %x\n", path, sum)
	}
	return true
}

// immutableIdentity identifies unchanged sources by module version for cached modules or
// by toolchain release for standard library packages.
//
// Takes loader (*loaderPkg) which is the package.
//
// Returns string which is the identity, or empty when the sources must be read. A cgo
// package is always read, as its generated files depend on the C toolchain.
func (*exportKeyer) immutableIdentity(loader *loaderPkg) string {
	if loader.cgo {
		return ""
	}
	if goRoot, isStandard := standardGoRoot(loader); isStandard {
		release := goRootRelease(filepath.FromSlash(goRoot))
		if release == "" {
			return ""
		}
		return "std " + release + " " + goRoot
	}
	module := loader.Module
	if module == nil || module.Replace != nil || module.Version == "" || module.Dir == "" {
		return ""
	}
	if !strings.HasSuffix(module.Dir, "@"+module.Version) || !strings.HasPrefix(loader.directory, module.Dir) {
		return ""
	}
	return "module " + module.Path + "@" + module.Version
}

// standardGoRoot finds the toolchain root of a standard library package from its
// directory.
//
// Takes loader (*loaderPkg) which is the package.
//
// Returns string which is the root, with forward slashes.
// Returns bool which is false for a package outside the standard library or one whose
// directory does not end in src and its import path.
func standardGoRoot(loader *loaderPkg) (string, bool) {
	if !loader.standard {
		return "", false
	}
	return strings.CutSuffix(filepath.ToSlash(loader.directory), "/src/"+loader.PkgPath)
}

// goRootRelease returns the version of a released toolchain from its VERSION file.
//
// Takes goRoot (string) which is the toolchain's root directory.
//
// Returns string which is the version line, or empty for a development build or an
// unreadable file.
func goRootRelease(goRoot string) string {
	if release, found := processGoRootReleases.Load(goRoot); found {
		if text, isString := release.(string); isString {
			return text
		}
	}
	release := readGoRootRelease(goRoot)
	processGoRootReleases.Store(goRoot, release)
	return release
}

// readGoRootRelease reads the first line of a toolchain's VERSION file.
//
// Takes goRoot (string) which is the toolchain's root directory.
//
// Returns string which is the version when it names a release, or empty.
func readGoRootRelease(goRoot string) string {
	file, err := os.Open(filepath.Join(goRoot, goRootVersionFile)) //nolint:gosec // the GOROOT go list reported
	if err != nil {
		return ""
	}
	defer func() { _ = file.Close() }()
	scanner := bufio.NewScanner(file)
	if !scanner.Scan() {
		return ""
	}
	line := strings.TrimSpace(scanner.Text())
	if !strings.HasPrefix(line, releaseVersionPrefix) {
		return ""
	}
	return line
}

// newFileDigestMemo creates an empty memo on the real clock.
//
// Returns *fileDigestMemo which remembers nothing yet.
func newFileDigestMemo() *fileDigestMemo {
	return &fileDigestMemo{clock: clock.RealClock(), digests: make(map[string]fileDigest), mu: sync.Mutex{}}
}
