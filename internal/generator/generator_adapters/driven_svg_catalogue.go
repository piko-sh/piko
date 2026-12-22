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

package generator_adapters

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"io/fs"
	"math"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/tdewolff/minify/v2"
	"github.com/tdewolff/minify/v2/svg"
	"golang.org/x/sync/singleflight"

	"piko.sh/piko/internal/assetpath"
	"piko.sh/piko/internal/boundedmemo"
	"piko.sh/piko/internal/generator/generator_domain"
	"piko.sh/piko/internal/generator/generator_helpers"
	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/piko/internal/midend/midend_dto"
	"piko.sh/piko/internal/svgasset"
	"piko.sh/piko/wdk/contextaware"
	"piko.sh/piko/wdk/goroutine"
	"piko.sh/safeconv"
	"piko.sh/safedisk"
)

const (
	// defaultSVGMaxEntries caps the total number of SVG entries loaded into one snapshot.
	defaultSVGMaxEntries = 4096

	// defaultSVGMaxTotalBytes caps the total SVG source bytes read into one snapshot (16
	// MiB).
	defaultSVGMaxTotalBytes int64 = 16 << 20

	// defaultSVGMaxFileBytes caps the raw byte size of any single SVG file (1 MiB).
	defaultSVGMaxFileBytes int64 = svgasset.DefaultMaxInputBytes

	// defaultSVGMaxDynamicPerPrefix caps the number of SVG assets loaded under one dynamic
	// directory prefix.
	defaultSVGMaxDynamicPerPrefix = 256

	// defaultSVGMaxProjectSVGs caps the number of SVG assets scanned into the bounded
	// whole-project SVG lookup table (LookupSVG_project).
	defaultSVGMaxProjectSVGs = 512

	// defaultSVGEntryCacheMaxEntries caps the parsed and minified SVG entries the adapter
	// keeps across snapshot loads.
	defaultSVGEntryCacheMaxEntries = 4096

	// defaultSVGEntryCacheMaxBytes caps the estimated bytes of the parsed and minified SVG
	// entries the adapter keeps across snapshot loads.
	defaultSVGEntryCacheMaxBytes = 64 << 20

	// svgWarningRecordMaxEntries limits how many warnings are suppressed at once.
	svgWarningRecordMaxEntries = 4096

	// svgEntryCacheOverheadBytes approximates the fixed per-entry cost of a cached entry.
	svgEntryCacheOverheadBytes = 256

	// svgFileExtension is the required lowercase filename suffix for dynamic directory SVG
	// assets.
	svgFileExtension = ".svg"

	// svgDigestPrefix prefixes hex-encoded SHA-256 asset digests.
	svgDigestPrefix = "sha256:"

	// svgMissingDigest records a requested static SVG or dynamic directory that was absent.
	svgMissingDigest = "missing"

	// svgTruncatedDigestKey distinguishes incomplete catalogues from empty catalogues.
	svgTruncatedDigestKey = "__svg_catalogue_truncated__"

	// svgDirDigestDomain domain-separates dynamic directory digest hashes.
	svgDirDigestDomain = "piko-svg-dir-v1:"

	// svgProjectDigestKey is the digest map key recorded for the project-wide SVG catalogue.
	svgProjectDigestKey = "svg_project"

	// svgProjectDigestDomain domain-separates whole-project SVG catalogue digest hashes.
	svgProjectDigestDomain = "piko-svg-project-v1:"

	// svgParentSegment is the parent directory segment rejected during path resolution.
	svgParentSegment = ".."

	// svgMimeType is the MIME type passed to the SVG minifier so build-time catalogue
	// entries match the runtime asset pipeline byte-for-byte.
	svgMimeType = "image/svg+xml"

	// svgDriveColonIndex is the byte index of a drive-letter separator in Windows paths.
	svgDriveColonIndex = 1

	// svgLogKeyAssetID is the structured log attribute key for SVG asset identifiers.
	svgLogKeyAssetID = "assetID"

	// svgWarningMalformed is the warning logged once per content for an SVG that does not
	// parse.
	svgWarningMalformed = "Malformed SVG asset; falling back to runtime SVG hole"

	// svgWarningSymbolFellBack is the warning logged once per content for an SVG whose
	// symbol is copied verbatim because its identifiers could not be namespaced.
	svgWarningSymbolFellBack = "SVG symbol build fell back to verbatim copy"

	// svgWarningMinifiedSymbolFellBack is the warning logged for an SVG whose minified
	// form could not be symbolised while its unminified form could, so the unminified form
	// is used. It points at a minifier defect for that input.
	svgWarningMinifiedSymbolFellBack = "Minified SVG could not be symbolised; using unminified SVG"

	// svgForeignObjectMarker is the lower-cased element name whose content the SVG minifier
	// cannot rewrite safely.
	svgForeignObjectMarker = "foreignobject"
)

var (
	// svgCatalogueMinifier minifies raw SVG bytes with the same settings as the asset
	// pipeline.
	svgCatalogueMinifier = newSVGCatalogueMinifier()

	// ErrSVGCatalogueNilSandbox reports an SVGCatalogueAdapter constructed without a
	// sandbox.
	ErrSVGCatalogueNilSandbox = errors.New("svg catalogue requires a sandbox")

	// ErrSVGPathTraversal reports a requested SVG path or directory escaping the sandbox.
	ErrSVGPathTraversal = errors.New("svg path escapes project sandbox")

	// ErrSVGFileTooLarge reports a single SVG file exceeding the configured file byte cap.
	ErrSVGFileTooLarge = errors.New("svg file exceeds maximum byte limit")

	// ErrSVGNonRegularFile reports an SVG path that refers to a non-regular file such as a
	// FIFO or device node.
	ErrSVGNonRegularFile = errors.New("svg path is not a regular file")

	// errStopDynamicWalk is an internal sentinel that stops WalkDir once a dynamic directory
	// exceeds MaxDynamicPerPrefix.
	errStopDynamicWalk = errors.New("stop dynamic svg walk")

	_ generator_domain.SVGCatalogueLoaderPort = (*SVGCatalogueAdapter)(nil)
)

// SVGCatalogueAdapter reads project SVG assets through a confined safedisk.Sandbox and
// builds immutable, bounded midend_dto.SVGCatalogueSnapshot values with deterministic
// SHA-256 digests.
type SVGCatalogueAdapter struct {
	// sandbox confines all SVG file and directory reads to the project source root.
	sandbox safedisk.Sandbox

	// minifyFunc optionally overrides SVG minification for tests.
	minifyFunc func([]byte) ([]byte, error)

	// parseFunc optionally overrides SVG parsing for tests. Nil uses svgasset.Parse.
	parseFunc func(raw []byte, options ...svgasset.ParseOption) (*svgasset.ParsedSVG, error)

	// entryCache reuses parsed and minified entries across snapshot loads unless nil.
	entryCache *boundedmemo.Memo[svgEntryCacheKey, midend_dto.SVGAssetEntry]

	// entryLoads collapses concurrent builds of one entry cache key into a single parse and
	// minify, since the generator loads the snapshots of many components at once and they
	// would otherwise all miss entryCache together. Nil when entryCache is nil.
	entryLoads *singleflight.Group

	// contentWarnings records which fallback warnings were logged for which file content
	// digest, so each is logged once per content, even after entryCache evicts the entry.
	// Nil disables the record.
	contentWarnings *svgWarningRecord

	// outsideRootsWarnings records the SVG files already reported for lying outside the
	// project roots. Nil disables the record.
	outsideRootsWarnings *svgWarningRecord

	// missingRootWarnings records the configured project roots already reported as missing.
	// Nil disables the record.
	missingRootWarnings *svgWarningRecord

	// optionErr holds the errors the options found, which NewSVGCatalogueAdapter returns.
	optionErr error

	// moduleName is the optional Go module name stripped when resolving module-prefixed
	// paths and applied when deriving canonical artefact identifiers from "@/" aliases.
	moduleName string

	// outsideRootsScan runs the scan for SVGs outside projectRoots once per adapter. Nil
	// disables the scan.
	outsideRootsScan *sync.Once

	// sourceDirectories lists the sandbox-relative directories a src can resolve into, which
	// the scan for SVGs outside projectRoots looks at.
	sourceDirectories []string

	// projectRoots lists the sandbox-relative directories the whole-project SVG catalogue
	// scans. Empty scans the whole project root.
	projectRoots []string

	// maxTotalBytes caps total SVG source bytes read across one snapshot load.
	maxTotalBytes int64

	// maxFileBytes caps the raw byte size of any single SVG file read.
	maxFileBytes int64

	// maxEntries caps the total number of SVG entries populated in one snapshot.
	maxEntries int

	// maxDynamicPerPrefix caps the number of SVG assets included under one dynamic directory
	// prefix.
	maxDynamicPerPrefix int

	// maxProjectSVGs caps the number of SVG assets included in the whole-project SVG
	// catalogue.
	maxProjectSVGs int

	// entryCacheMaxBytes caps the estimated bytes held by entryCache.
	entryCacheMaxBytes int64

	// entryCacheMaxEntries caps the number of entries held by entryCache.
	entryCacheMaxEntries int

	// disabled reports that this adapter returns empty snapshots without touching disk.
	disabled bool
}

// svgEntryCacheKey identifies one parsed SVG entry by its asset identity and content.
type svgEntryCacheKey struct {
	// assetID is the canonical artefact identifier of the entry.
	assetID string

	// relativePath is the path of the file within its lookup directory.
	relativePath string

	// digest is the SHA-256 digest of the raw file contents.
	digest string
}

// SVGCatalogueOption configures limits and module path handling on an
// SVGCatalogueAdapter.
type SVGCatalogueOption func(*SVGCatalogueAdapter)

// resolvedSVGPath pairs a normalised lookup key with its sandbox-relative path and
// canonical asset identifier.
type resolvedSVGPath struct {
	// lookupKey is the normalised path used as the snapshot map key and digest key.
	lookupKey string

	// sandboxRelPath is the slash-normalised path relative to the project sandbox root.
	sandboxRelPath string

	// assetID is the canonical artefact identifier embedded in <symbol id> and <use href>.
	assetID string

	// hasAliasPrefix reports whether the original path used the "@/" module alias.
	hasAliasPrefix bool
}

// svgLoadState tracks mutable counters and results while building one
// SVGCatalogueSnapshot.
type svgLoadState struct {
	// snapshot is the snapshot being assembled.
	snapshot *midend_dto.SVGCatalogueSnapshot

	// digests maps each requested static path or dynamic directory prefix to its
	// deterministic digest or missing marker.
	digests map[string]string

	// loadedFiles prevents repeated reads and double-counting within a snapshot load.
	loadedFiles map[string]cachedSVGFile

	// entryCount counts total SVG entries loaded across static assets and dynamic
	// directories.
	entryCount int
}

// cachedSVGFile caches the raw bytes and SHA-256 digest of a file read during one
// snapshot load.
type cachedSVGFile struct {
	// digest is the hex SHA-256 digest prefixed with svgDigestPrefix.
	digest string

	// raw holds the raw file bytes already validated against maxFileBytes.
	raw []byte

	// missing reports that the file did not exist in the sandbox.
	missing bool
}

// NewSVGCatalogueAdapter creates an SVG catalogue adapter backed by a caller-owned
// sandbox.
//
// Takes sandbox (safedisk.Sandbox) which confines reads to the project source root.
// Takes options (...SVGCatalogueOption) which override default limits or module naming.
//
// Returns *SVGCatalogueAdapter which builds bounded SVG catalogue snapshots.
// Returns error which is ErrSVGCatalogueNilSandbox when sandbox is nil, or wraps
// errSVGProjectRootOutsideSandbox when a project root is absolute or climbs out of the
// project.
func NewSVGCatalogueAdapter(sandbox safedisk.Sandbox, options ...SVGCatalogueOption) (*SVGCatalogueAdapter, error) {
	if sandbox == nil {
		return nil, ErrSVGCatalogueNilSandbox
	}

	adapter := &SVGCatalogueAdapter{
		sandbox:              sandbox,
		minifyFunc:           nil,
		parseFunc:            nil,
		moduleName:           "",
		maxTotalBytes:        defaultSVGMaxTotalBytes,
		maxFileBytes:         defaultSVGMaxFileBytes,
		maxEntries:           defaultSVGMaxEntries,
		maxDynamicPerPrefix:  defaultSVGMaxDynamicPerPrefix,
		maxProjectSVGs:       defaultSVGMaxProjectSVGs,
		entryCacheMaxEntries: defaultSVGEntryCacheMaxEntries,
		entryCacheMaxBytes:   defaultSVGEntryCacheMaxBytes,
		entryCache:           nil,
		entryLoads:           new(singleflight.Group),
		contentWarnings:      newSVGWarningRecord(),
		outsideRootsWarnings: newSVGWarningRecord(),
		missingRootWarnings:  newSVGWarningRecord(),
		optionErr:            nil,
		outsideRootsScan:     new(sync.Once),
		projectRoots:         nil,
		sourceDirectories:    nil,
		disabled:             false,
	}
	for _, option := range options {
		if option != nil {
			option(adapter)
		}
	}
	if adapter.optionErr != nil {
		return nil, adapter.optionErr
	}
	adapter.entryCache = newSVGEntryCache(adapter.entryCacheMaxEntries, adapter.entryCacheMaxBytes)
	return adapter, nil
}

// LoadSnapshot loads static SVGs and dynamic directories from the project sandbox.
//
// Missing paths have the digest "missing" and no snapshot entry. Malformed SVGs retain
// their content digest and have Valid set to false for runtime fallback.
//
// Exceeding a size or entry limit returns the partial snapshot marked Truncated, the
// digests collected so far and the matching limit error.
//
// Takes staticPaths ([]string) which lists static SVG source paths to load.
// Takes dynamicDirectories ([]string) which lists dynamic SVG directory prefixes to scan.
//
// Returns *midend_dto.SVGCatalogueSnapshot which holds parsed SVG entries and dynamic
// tables.
// Returns map[string]string which maps each normalised static path or dynamic directory
// prefix to its deterministic SHA-256 digest or "missing".
// Returns error when loading is cancelled, a path escapes, a limit is exceeded or I/O
// fails.
func (a *SVGCatalogueAdapter) LoadSnapshot(
	ctx context.Context,
	staticPaths []string,
	dynamicDirectories []string,
) (*midend_dto.SVGCatalogueSnapshot, map[string]string, error) {
	return a.loadSnapshot(ctx, staticPaths, dynamicDirectories, false)
}

// LoadProjectSnapshot reads staticPaths, scans dynamicDirectories, and scans the project
// source tree (skipping .git, dist, node_modules and .piko) to build the bounded
// LookupSVG_project dynamic catalogue entry alongside deterministic SHA-256 digests.
//
// Takes staticPaths ([]string) which lists static SVG source paths to load.
// Takes dynamicDirectories ([]string) which lists dynamic SVG directory prefixes to scan.
//
// Returns *midend_dto.SVGCatalogueSnapshot which holds parsed SVG entries and
// LookupSVG_project.
// Returns map[string]string which maps lookup paths and "svg_project" to digests.
// Returns error when loading is cancelled, a path escapes, a limit is exceeded or I/O
// fails.
func (a *SVGCatalogueAdapter) LoadProjectSnapshot(
	ctx context.Context,
	staticPaths []string,
	dynamicDirectories []string,
) (*midend_dto.SVGCatalogueSnapshot, map[string]string, error) {
	return a.loadSnapshot(ctx, staticPaths, dynamicDirectories, true)
}

// loadSnapshot loads a bounded SVG catalogue for a build.
//
// Takes staticPaths ([]string) which identifies static SVG files.
// Takes dynamicDirectories ([]string) which identifies dynamic SVG directory prefixes.
// Takes includeProjectSVGs (bool) which enables the project-wide catalogue scan.
//
// Returns *midend_dto.SVGCatalogueSnapshot which may be partial if a limit was reached.
// Returns map[string]string which maps SVG lookup paths to digests.
// Returns error when loading fails or a catalogue limit is reached.
func (a *SVGCatalogueAdapter) loadSnapshot(
	ctx context.Context,
	staticPaths []string,
	dynamicDirectories []string,
	includeProjectSVGs bool,
) (*midend_dto.SVGCatalogueSnapshot, map[string]string, error) {
	if err := ctx.Err(); err != nil {
		return nil, nil, fmt.Errorf("loading svg catalogue: %w", context.Cause(ctx))
	}
	if a == nil {
		return nil, nil, ErrSVGCatalogueNilSandbox
	}
	if a.disabled {
		return nil, nil, nil
	}
	if a.sandbox == nil {
		return nil, nil, ErrSVGCatalogueNilSandbox
	}

	resolvedStatic, err := resolveUniqueSVGPaths(staticPaths, a.moduleName, resolveStaticSVGPath)
	if err != nil {
		return nil, nil, err
	}
	resolvedDirs, err := resolveUniqueSVGPaths(dynamicDirectories, a.moduleName, resolveDynamicSVGDir)
	if err != nil {
		return nil, nil, err
	}

	dynamicCap := len(resolvedDirs)
	if includeProjectSVGs {
		dynamicCap++
	}
	state := &svgLoadState{
		snapshot: &midend_dto.SVGCatalogueSnapshot{
			Assets:              make(map[string]midend_dto.SVGAssetEntry, len(resolvedStatic)),
			DynamicDirectories:  make(map[string]midend_dto.SVGDynamicDirectoryEntry, dynamicCap),
			TotalBytes:          0,
			MaxEntries:          a.maxEntries,
			MaxDynamicPerPrefix: a.maxDynamicPerPrefix,
			Truncated:           false,
		},
		digests:     make(map[string]string, len(resolvedStatic)+dynamicCap),
		loadedFiles: make(map[string]cachedSVGFile, len(resolvedStatic)),
		entryCount:  0,
	}

	if err := a.loadStaticAssets(ctx, state, resolvedStatic); err != nil {
		return resultForError(state, err)
	}
	if err := a.loadDynamicDirectories(ctx, state, resolvedDirs); err != nil {
		return resultForError(state, err)
	}
	if includeProjectSVGs {
		if err := a.loadProjectSVGCatalogue(ctx, state); err != nil {
			return resultForError(state, err)
		}
	}

	return state.snapshot, state.digests, nil
}

// loadStaticAssets reads and parses each resolved static SVG path into state.
//
// Takes state (*svgLoadState) which collects assets, digests and limit usage for this
// load.
// Takes resolvedPaths ([]resolvedSVGPath) which lists validated SVG file paths.
//
// Returns error when an asset cannot be loaded within the catalogue limits.
func (a *SVGCatalogueAdapter) loadStaticAssets(
	ctx context.Context,
	state *svgLoadState,
	resolvedPaths []resolvedSVGPath,
) error {
	for _, resolved := range resolvedPaths {
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("loading static svg %q: %w", resolved.lookupKey, context.Cause(ctx))
		}

		cached, err := a.loadFileBytes(ctx, state, resolved.sandboxRelPath)
		if err != nil {
			return err
		}
		if cached.missing {
			state.digests[resolved.lookupKey] = svgMissingDigest
			continue
		}

		if state.entryCount >= a.maxEntries {
			state.snapshot.Truncated = true
			return fmt.Errorf("svg catalogue reached limit of %d entries at %q: %w",
				a.maxEntries, resolved.lookupKey, generator_domain.ErrSVGCatalogueEntriesExceeded)
		}

		entry := a.parseSVGEntry(ctx, resolved.assetID, resolved.sandboxRelPath, cached.raw, cached.digest)
		state.snapshot.Assets[resolved.lookupKey] = entry
		state.digests[resolved.lookupKey] = cached.digest
		state.entryCount++
	}
	return nil
}

// loadDynamicDirectories walks each resolved dynamic directory prefix and builds its
// bounded entry.
//
// Takes state (*svgLoadState) which collects assets, digests and limit usage for this
// load.
// Takes resolvedDirs ([]resolvedSVGPath) which lists validated directory prefixes.
//
// Returns error when a directory cannot be loaded within the catalogue limits.
func (a *SVGCatalogueAdapter) loadDynamicDirectories(
	ctx context.Context,
	state *svgLoadState,
	resolvedDirs []resolvedSVGPath,
) error {
	for _, resolved := range resolvedDirs {
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("scanning dynamic svg directory %q: %w", resolved.lookupKey, context.Cause(ctx))
		}
		if err := a.loadOneDynamicDir(ctx, state, resolved); err != nil {
			return err
		}
	}
	return nil
}

// loadOneDynamicDir scans, hashes, and parses SVG files under one dynamic directory
// prefix.
//
// Takes state (*svgLoadState) which collects assets, digests and limit usage for this
// load.
// Takes resolved (resolvedSVGPath) which identifies the directory within the sandbox.
//
// Returns error when scanning or loading the directory fails.
func (a *SVGCatalogueAdapter) loadOneDynamicDir(
	ctx context.Context,
	state *svgLoadState,
	resolved resolvedSVGPath,
) error {
	svgFiles, missing, dirTruncated, err := a.collectDynamicSVGFiles(ctx, resolved)
	if err != nil {
		return err
	}
	if missing {
		state.digests[resolved.lookupKey] = svgMissingDigest
		return nil
	}

	entries, dirDigest, err := a.populateDynamicDirEntries(ctx, state, resolved, svgFiles, dirTruncated)
	if err != nil {
		return err
	}

	state.snapshot.DynamicDirectories[resolved.lookupKey] = midend_dto.SVGDynamicDirectoryEntry{
		DirectoryPrefix: resolved.lookupKey,
		HelperName:      generator_helpers.SVGCatalogueHelperName(resolved.lookupKey),
		DirectoryDigest: dirDigest,
		Entries:         entries,
		Truncated:       dirTruncated,
	}
	state.digests[resolved.lookupKey] = dirDigest

	if dirTruncated {
		state.snapshot.Truncated = true
		return fmt.Errorf("dynamic svg directory %q exceeded %d entries: %w",
			resolved.lookupKey, a.maxDynamicPerPrefix, generator_domain.ErrSVGDynamicDirectoryLimitExceeded)
	}
	return nil
}

// collectDynamicSVGFiles walks resolved.sandboxRelPath to list up to maxDynamicPerPrefix
// SVG files in deterministic sorted order.
//
// Takes resolved (resolvedSVGPath) which identifies the directory within the sandbox.
//
// Returns files ([]string) which lists matching files in order.
// Returns missing (bool) which reports whether the directory is missing.
// Returns truncated (bool) which reports whether the directory contains more files than
// the limit.
// Returns err (error) which reports a scan failure.
func (a *SVGCatalogueAdapter) collectDynamicSVGFiles(
	ctx context.Context,
	resolved resolvedSVGPath,
) (files []string, missing bool, truncated bool, err error) {
	exists, checkErr := a.isDynamicSVGDirPresent(resolved)
	if checkErr != nil {
		return nil, false, false, checkErr
	}
	if !exists {
		return nil, true, false, nil
	}

	var collected []string
	walkErr := a.sandbox.WalkDir(filepath.FromSlash(resolved.sandboxRelPath), func(entryPath string, entry fs.DirEntry, inErr error) error {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return context.Cause(ctx)
		}
		if inErr != nil {
			return classifyWalkError(inErr, resolved.lookupKey)
		}
		if entry.IsDir() || !isSVGFilename(entry.Name()) {
			return nil
		}
		if len(collected) >= a.maxDynamicPerPrefix {
			truncated = true
			return errStopDynamicWalk
		}
		collected = append(collected, filepath.ToSlash(entryPath))
		return nil
	})
	if walkErr != nil && !errors.Is(walkErr, errStopDynamicWalk) {
		return nil, false, false, fmt.Errorf("walking dynamic svg directory %q: %w",
			resolved.lookupKey, walkErr)
	}

	slices.Sort(collected)
	return collected, false, truncated, nil
}

// isDynamicSVGDirPresent checks whether resolved points to an existing directory inside
// the sandbox.
//
// Takes resolved (resolvedSVGPath) which identifies the directory within the sandbox.
//
// Returns bool which reports whether the directory exists.
// Returns error when the directory cannot be checked.
func (a *SVGCatalogueAdapter) isDynamicSVGDirPresent(resolved resolvedSVGPath) (bool, error) {
	info, statErr := a.sandbox.Stat(filepath.FromSlash(resolved.sandboxRelPath))
	if statErr == nil {
		return info.IsDir(), nil
	}
	if safedisk.IsEscape(statErr) {
		return false, fmt.Errorf("statting dynamic svg directory %q: %w",
			resolved.lookupKey, ErrSVGPathTraversal)
	}
	if safedisk.IsNotExist(statErr) || errors.Is(statErr, fs.ErrNotExist) {
		return false, nil
	}
	return false, fmt.Errorf("statting dynamic svg directory %q: %w",
		resolved.lookupKey, statErr)
}

// populateDynamicDirEntries reads, hashes, and parses the collected SVG files under
// resolved.
//
// Takes state (*svgLoadState) which collects assets, digests and limit usage for this
// load.
// Takes resolved (resolvedSVGPath) which identifies the directory within the sandbox.
// Takes svgFiles ([]string) which lists the SVG files to load.
// Takes dirTruncated (bool) which reports whether the directory scan reached its limit.
//
// Returns []midend_dto.SVGAssetEntry which lists the loaded directory assets.
// Returns string which contains the directory digest.
// Returns error when an asset cannot be loaded.
func (a *SVGCatalogueAdapter) populateDynamicDirEntries(
	ctx context.Context,
	state *svgLoadState,
	resolved resolvedSVGPath,
	svgFiles []string,
	dirTruncated bool,
) ([]midend_dto.SVGAssetEntry, string, error) {
	entries := make([]midend_dto.SVGAssetEntry, 0, len(svgFiles))
	hasher := sha256.New()
	writeHashedFields(hasher,
		svgDirDigestDomain,
		resolved.lookupKey,
		"truncated="+strconv.FormatBool(dirTruncated),
	)

	for _, fileRelPath := range svgFiles {
		if err := ctx.Err(); err != nil {
			return nil, "", fmt.Errorf("loading dynamic svg %q: %w", fileRelPath, context.Cause(ctx))
		}

		cached, err := a.loadFileBytes(ctx, state, fileRelPath)
		if err != nil {
			return nil, "", err
		}
		if cached.missing {
			continue
		}

		subRel := trimDirectoryPrefix(fileRelPath, resolved.sandboxRelPath)
		assetID := resolved.assetID + subRel
		entry := a.parseSVGEntry(ctx, assetID, fileRelPath, cached.raw, cached.digest)
		writeHashedFields(hasher, subRel, cached.digest, "valid="+strconv.FormatBool(entry.Valid))

		if !entry.Valid {
			continue
		}
		if state.entryCount >= a.maxEntries {
			state.snapshot.Truncated = true
			return nil, "", fmt.Errorf("svg catalogue reached limit of %d entries in %q: %w",
				a.maxEntries, resolved.lookupKey, generator_domain.ErrSVGCatalogueEntriesExceeded)
		}
		entries = append(entries, entry)
		state.entryCount++
	}

	slices.SortFunc(entries, compareSVGAssetEntries)
	return entries, svgDigestPrefix + hex.EncodeToString(hasher.Sum(nil)), nil
}

// loadProjectSVGCatalogue walks the project sandbox (skipping build and VCS directories)
// to populate DynamicDirectories[""] with LookupSVG_project and record
// digests["svg_project"]. The first load also warns about SVGs outside the scanned roots.
//
// Takes state (*svgLoadState) which collects assets, digests and limit usage for this
// load.
//
// Returns error when the project catalogue cannot be loaded within its limits.
func (a *SVGCatalogueAdapter) loadProjectSVGCatalogue(
	ctx context.Context,
	state *svgLoadState,
) error {
	a.warnAboutSVGsOutsideRootsOnce(ctx)
	svgFiles, projectTruncated, err := a.collectProjectSVGFiles(ctx)
	if err != nil {
		return err
	}

	entries, projectDigest, err := a.populateProjectSVGEntries(ctx, state, svgFiles, projectTruncated)
	if err != nil {
		return err
	}

	state.snapshot.DynamicDirectories[midend_dto.SVGProjectDirectoryPrefix] = midend_dto.SVGDynamicDirectoryEntry{
		DirectoryPrefix: midend_dto.SVGProjectDirectoryPrefix,
		HelperName:      midend_dto.SVGProjectHelperName,
		DirectoryDigest: projectDigest,
		Entries:         entries,
		Truncated:       projectTruncated,
	}
	state.digests[svgProjectDigestKey] = projectDigest

	if projectTruncated {
		state.snapshot.Truncated = true
		return fmt.Errorf("project svg catalogue exceeded %d entries: %w",
			a.maxProjectSVGs, generator_domain.ErrSVGProjectCatalogueLimitExceeded)
	}
	return nil
}

// collectProjectSVGFiles walks the configured project roots, or the whole sandbox root
// when none are configured, to collect up to maxProjectSVGs SVG files in deterministic
// sorted order, skipping .git, dist, node_modules and .piko. A root that does not exist
// is skipped with a warning.
//
// Returns files ([]string) which lists matching files in order.
// Returns truncated (bool) which reports whether the project contains more files than the
// limit.
// Returns err (error) which reports a scan failure.
func (a *SVGCatalogueAdapter) collectProjectSVGFiles(ctx context.Context) (files []string, truncated bool, err error) {
	maxSVGs := a.maxProjectSVGs
	if maxSVGs <= 0 {
		maxSVGs = defaultSVGMaxProjectSVGs
	}

	roots := a.projectRoots
	if len(roots) == 0 {
		roots = []string{"."}
	}
	var collected []string
	for _, root := range roots {
		if truncated {
			break
		}
		walkErr := a.sandbox.WalkDir(root, func(entryPath string, entry fs.DirEntry, inErr error) error {
			return collectProjectSVGWalkEntry(ctx, entryPath, entry, inErr, maxSVGs, &collected, &truncated)
		})
		if errors.Is(walkErr, fs.ErrNotExist) {
			a.warnAboutMissingProjectRoot(ctx, root)
			continue
		}
		if walkErr != nil && !errors.Is(walkErr, errStopDynamicWalk) {
			return nil, false, fmt.Errorf("walking project svg catalogue root %q: %w", root, walkErr)
		}
	}

	slices.Sort(collected)
	return slices.Compact(collected), truncated, nil
}

// populateProjectSVGEntries reads, hashes and parses the project SVG files into sorted
// SVGAssetEntry values and a deterministic project digest.
//
// Takes state (*svgLoadState) which collects assets, digests and limit usage for this
// load.
// Takes svgFiles ([]string) which lists the SVG files to load.
// Takes projectTruncated (bool) which reports whether the project contains more files
// than the limit.
//
// Returns []midend_dto.SVGAssetEntry which lists the loaded project assets.
// Returns string which contains the project digest.
// Returns error when an asset cannot be loaded.
func (a *SVGCatalogueAdapter) populateProjectSVGEntries(
	ctx context.Context,
	state *svgLoadState,
	svgFiles []string,
	projectTruncated bool,
) ([]midend_dto.SVGAssetEntry, string, error) {
	entries := make([]midend_dto.SVGAssetEntry, 0, len(svgFiles))
	hasher := sha256.New()
	writeHashedFields(hasher,
		svgProjectDigestDomain,
		"truncated="+strconv.FormatBool(projectTruncated),
	)

	for _, fileRelPath := range svgFiles {
		if err := ctx.Err(); err != nil {
			return nil, "", fmt.Errorf("loading project svg %q: %w", fileRelPath, context.Cause(ctx))
		}

		cached, err := a.loadFileBytes(ctx, state, fileRelPath)
		if err != nil {
			return nil, "", err
		}
		if cached.missing {
			continue
		}

		assetID := assetpath.ResolveModuleAlias(assetpath.ModuleAliasPrefix+fileRelPath, a.moduleName)
		entry := a.parseSVGEntry(ctx, assetID, fileRelPath, cached.raw, cached.digest)
		writeHashedFields(hasher, fileRelPath, cached.digest, "valid="+strconv.FormatBool(entry.Valid))

		if !entry.Valid {
			continue
		}
		if state.entryCount >= a.maxEntries {
			state.snapshot.Truncated = true
			return nil, "", fmt.Errorf("svg catalogue reached limit of %d entries in project catalogue at %q: %w",
				a.maxEntries, fileRelPath, generator_domain.ErrSVGCatalogueEntriesExceeded)
		}
		entries = append(entries, entry)
		state.entryCount++
	}

	slices.SortFunc(entries, compareSVGAssetEntries)
	return entries, svgDigestPrefix + hex.EncodeToString(hasher.Sum(nil)), nil
}

// loadFileBytes returns cached or freshly read bytes for sandboxRelPath while enforcing
// maxFileBytes and maxTotalBytes.
//
// Takes state (*svgLoadState) which collects assets, digests and limit usage for this
// load.
// Takes sandboxRelPath (string) which identifies the file relative to the sandbox.
//
// Returns cachedSVGFile which holds the bytes and digest or marks a missing file.
// Returns error when reading fails or a size limit is exceeded.
func (a *SVGCatalogueAdapter) loadFileBytes(
	ctx context.Context,
	state *svgLoadState,
	sandboxRelPath string,
) (cachedSVGFile, error) {
	if cached, exists := state.loadedFiles[sandboxRelPath]; exists {
		return cached, nil
	}

	loaded, err := a.readBoundedSVGFile(ctx, sandboxRelPath)
	if err != nil {
		if errors.Is(err, ErrSVGFileTooLarge) {
			state.snapshot.Truncated = true
		}
		return cachedSVGFile{}, err
	}

	if !loaded.missing {
		nextTotal := state.snapshot.TotalBytes + int64(len(loaded.raw))
		if nextTotal > a.maxTotalBytes {
			state.snapshot.Truncated = true
			return cachedSVGFile{}, fmt.Errorf("reading %q would reach %d bytes, exceeding limit of %d: %w",
				sandboxRelPath, nextTotal, a.maxTotalBytes, generator_domain.ErrSVGCatalogueTotalBytesExceeded)
		}
		state.snapshot.TotalBytes = nextTotal
	}

	state.loadedFiles[sandboxRelPath] = loaded
	return loaded, nil
}

// readBoundedSVGFile opens sandboxRelPath through the sandbox and reads up to
// maxFileBytes+1 bytes via io.LimitReader to detect oversized files without silent
// truncation.
//
// Takes sandboxRelPath (string) which identifies the file relative to the sandbox.
//
// Returns cachedSVGFile which holds the bytes and digest or marks a missing file.
// Returns error when reading fails or the file is too large.
func (a *SVGCatalogueAdapter) readBoundedSVGFile(ctx context.Context, sandboxRelPath string) (cachedSVGFile, error) {
	relOSPath := filepath.FromSlash(sandboxRelPath)
	if missing, err := a.precheckSVGFileStat(relOSPath, sandboxRelPath); err != nil || missing {
		return cachedSVGFile{raw: nil, digest: "", missing: missing}, err
	}

	handle, err := a.sandbox.Open(relOSPath)
	if err != nil {
		return classifySVGOpenError(sandboxRelPath, err)
	}
	defer func() { _ = handle.Close() }()

	if info, statErr := handle.Stat(); statErr == nil {
		if missing, checkErr := a.validateSVGFileInfo(info, sandboxRelPath); checkErr != nil || missing {
			return cachedSVGFile{raw: nil, digest: "", missing: missing}, checkErr
		}
	}

	limited := io.LimitReader(contextaware.NewReader(ctx, handle), boundedReadLimit(a.maxFileBytes))
	raw, readErr := io.ReadAll(limited)
	if readErr != nil {
		if ctx.Err() != nil {
			return cachedSVGFile{}, fmt.Errorf("reading svg %q: %w", sandboxRelPath, context.Cause(ctx))
		}
		return cachedSVGFile{}, fmt.Errorf("reading svg %q: %w", sandboxRelPath, readErr)
	}
	if int64(len(raw)) > a.maxFileBytes {
		return cachedSVGFile{}, fmt.Errorf("svg file %q exceeds limit of %d bytes: %w",
			sandboxRelPath, a.maxFileBytes, ErrSVGFileTooLarge)
	}

	return cachedSVGFile{raw: raw, digest: hashSVGBytes(raw), missing: false}, nil
}

// precheckSVGFileStat checks stat metadata before opening so missing files, directories,
// oversized files and non-regular files (such as FIFOs) are rejected without blocking.
//
// Takes relOSPath (string) which gives the native path used for the stat call.
// Takes sandboxRelPath (string) which identifies the file relative to the sandbox.
//
// Returns bool which reports whether the path is missing or a directory.
// Returns error when the path escapes the sandbox or the file violates a limit or mode
// check.
func (a *SVGCatalogueAdapter) precheckSVGFileStat(relOSPath, sandboxRelPath string) (bool, error) {
	info, statErr := a.sandbox.Stat(relOSPath)
	if statErr != nil {
		if safedisk.IsEscape(statErr) {
			return false, fmt.Errorf("statting svg %q: %w", sandboxRelPath, ErrSVGPathTraversal)
		}
		if safedisk.IsNotExist(statErr) || errors.Is(statErr, fs.ErrNotExist) {
			return true, nil
		}
		return false, nil
	}
	return a.validateSVGFileInfo(info, sandboxRelPath)
}

// validateSVGFileInfo validates that an SVG file stat describes a bounded regular file.
//
// Takes info (fs.FileInfo) which describes the filesystem entry.
// Takes sandboxRelPath (string) which identifies the file relative to the sandbox.
//
// Returns bool which reports whether the entry is a directory.
// Returns error when the file is nonregular or too large.
func (a *SVGCatalogueAdapter) validateSVGFileInfo(info fs.FileInfo, sandboxRelPath string) (bool, error) {
	if info.IsDir() {
		return true, nil
	}
	if !info.Mode().IsRegular() {
		return false, fmt.Errorf("svg file %q has mode %s: %w",
			sandboxRelPath, info.Mode().Type(), ErrSVGNonRegularFile)
	}
	if info.Size() > a.maxFileBytes {
		return false, fmt.Errorf("svg file %q is %d bytes, exceeding limit of %d: %w",
			sandboxRelPath, info.Size(), a.maxFileBytes, ErrSVGFileTooLarge)
	}
	return false, nil
}

// minifyAndReparseSVG minifies raw SVG bytes inside SafeCall1 and re-parses them, falling
// back to parsed with a warning when minification or re-parsing fails.
//
// An SVG containing a foreignObject is not minified. The minifier treats the embedded
// XHTML as SVG, which unescapes entities inside quoted attributes and garbles inline CSS,
// so the result can be malformed or silently wrong.
//
// The minifier writes into the spare capacity of its input, and raw is the cached slice
// that loadFileBytes hands to every lookup of the same file, so the minifier works on a
// private copy with no spare capacity and the cached bytes are never changed.
//
// Takes assetID (string) which identifies the asset in the catalogue.
// Takes raw ([]byte) which contains the SVG source bytes.
// Takes maxInputBytes (int) which bounds the SVG parser input.
// Takes parsed (*svgasset.ParsedSVG) which holds the original parse result used on
// failure.
//
// Returns *svgasset.ParsedSVG which holds the minified parse result or the original on
// failure.
func (a *SVGCatalogueAdapter) minifyAndReparseSVG(
	ctx context.Context,
	assetID string,
	raw []byte,
	maxInputBytes int,
	parsed *svgasset.ParsedSVG,
) *svgasset.ParsedSVG {
	ctx, l := logger_domain.From(ctx, log)
	if svgHasForeignObject(raw) {
		l.Trace(ctx, "SVG contains a foreignObject; using unminified SVG",
			logger_domain.String(svgLogKeyAssetID, assetID))
		return parsed
	}
	input := slices.Clip(bytes.Clone(raw))
	minified, minifyErr := goroutine.SafeCall1(ctx, "generator_adapters.svgCatalogueMinifier", func() ([]byte, error) {
		if a.minifyFunc != nil {
			return a.minifyFunc(input)
		}
		return svgCatalogueMinifier.Bytes(svgMimeType, input)
	})
	if minifyErr != nil {
		l.Warn(ctx, "SVG minification failed; using unminified SVG",
			logger_domain.String(svgLogKeyAssetID, assetID),
			logger_domain.Error(minifyErr))
		return parsed
	}
	minParsed, minErr := svgasset.Parse(minified, svgasset.WithMaxInputBytes(maxInputBytes))
	if minErr != nil {
		l.Warn(ctx, "Failed to re-parse minified SVG; using unminified SVG",
			logger_domain.String(svgLogKeyAssetID, assetID),
			logger_domain.Error(minErr))
		return parsed
	}
	return minParsed
}

// svgHasForeignObject reports whether raw mentions a foreignObject element in any case.
//
// A false positive, such as the name inside a comment or text, only skips minification.
//
// Takes raw ([]byte) which contains the SVG source bytes.
//
// Returns bool which is true when the source may contain a foreignObject.
func svgHasForeignObject(raw []byte) bool {
	marker := []byte(svgForeignObjectMarker)
	for offset := 0; len(raw)-offset >= len(marker); offset++ {
		next := bytes.IndexAny(raw[offset:], "fF")
		if next < 0 {
			return false
		}
		offset += next
		if len(raw)-offset < len(marker) {
			return false
		}
		if bytes.EqualFold(raw[offset:offset+len(marker)], marker) {
			return true
		}
	}
	return false
}

// DisabledSVGCatalogue creates a disabled SVG catalogue adapter for environments without
// disk access, such as the WASM playground and unit tests.
//
// Returns *SVGCatalogueAdapter which returns empty snapshots without touching disk.
func DisabledSVGCatalogue() *SVGCatalogueAdapter {
	return &SVGCatalogueAdapter{
		sandbox:              nil,
		minifyFunc:           nil,
		parseFunc:            nil,
		moduleName:           "",
		maxTotalBytes:        0,
		maxFileBytes:         0,
		maxEntries:           0,
		maxDynamicPerPrefix:  0,
		maxProjectSVGs:       0,
		entryCacheMaxEntries: 0,
		entryCacheMaxBytes:   0,
		entryCache:           nil,
		entryLoads:           nil,
		contentWarnings:      nil,
		outsideRootsWarnings: nil,
		missingRootWarnings:  nil,
		optionErr:            nil,
		outsideRootsScan:     nil,
		projectRoots:         nil,
		sourceDirectories:    nil,
		disabled:             true,
	}
}

// WithSVGSourceDirectories sets the directories scanned for SVGs outside project roots.
//
// Only sandbox-relative source directories can produce outside-root warnings. Blank paths
// and duplicates are skipped.
//
// Takes directories (...string) which lists the directories relative to the sandbox.
//
// Returns SVGCatalogueOption which sets the warning scan directories.
func WithSVGSourceDirectories(directories ...string) SVGCatalogueOption {
	return func(adapter *SVGCatalogueAdapter) {
		adapter.sourceDirectories = adapter.sourceDirectories[:0]
		for _, directory := range directories {
			cleaned := strings.Trim(filepath.ToSlash(filepath.Clean(strings.TrimSpace(directory))), "/")
			if cleaned == "" || cleaned == "." || slices.Contains(adapter.sourceDirectories, cleaned) {
				continue
			}
			adapter.sourceDirectories = append(adapter.sourceDirectories, cleaned)
		}
	}
}

// WithSVGModuleName configures the Go module name used to strip module prefixes when
// opening sandbox files and to expand "@/" aliases into canonical artefact identifiers.
//
// Takes moduleName (string) which is the project Go module name.
//
// Returns SVGCatalogueOption which applies the setting.
func WithSVGModuleName(moduleName string) SVGCatalogueOption {
	return func(adapter *SVGCatalogueAdapter) {
		adapter.moduleName = strings.Trim(strings.TrimSpace(moduleName), "/")
	}
}

// resultForError returns the partial snapshot and digests for limit errors, or nil values
// for non-limit failures such as cancellation or path traversal.
//
// Takes state (*svgLoadState) which collects assets, digests and limit usage for this
// load.
// Takes err (error) which supplies the failure to classify.
//
// Returns *midend_dto.SVGCatalogueSnapshot which holds the partial catalogue for limit
// errors.
// Returns map[string]string which holds partial digests for limit errors.
// Returns error which reports the load failure.
func resultForError(state *svgLoadState, err error) (*midend_dto.SVGCatalogueSnapshot, map[string]string, error) {
	if isSVGLimitError(err) {
		state.snapshot.Truncated = true
		state.digests[svgTruncatedDigestKey] = "true"
		return state.snapshot, state.digests, err
	}
	return nil, nil, err
}

// isSVGLimitError reports whether err wraps one of the catalogue's configured cap errors.
//
// Takes err (error) which supplies the failure to classify.
//
// Returns bool which is true when a cap stopped the load.
func isSVGLimitError(err error) bool {
	return errors.Is(err, ErrSVGFileTooLarge) ||
		errors.Is(err, generator_domain.ErrSVGCatalogueTotalBytesExceeded) ||
		errors.Is(err, generator_domain.ErrSVGCatalogueEntriesExceeded) ||
		errors.Is(err, generator_domain.ErrSVGDynamicDirectoryLimitExceeded) ||
		errors.Is(err, generator_domain.ErrSVGProjectCatalogueLimitExceeded)
}

// shouldSkipProjectSVGDir reports whether a directory name is excluded from whole-project
// SVG catalogue scanning.
//
// Takes name (string) which supplies the filename to inspect.
//
// Returns bool which is true when the scan must not enter the directory.
func shouldSkipProjectSVGDir(name string) bool {
	switch name {
	case ".git", "dist", "node_modules", ".piko":
		return true
	default:
		return false
	}
}

// collectProjectSVGWalkEntry handles one WalkDir callback while scanning project SVGs.
//
// Takes entryPath (string) which names the current filesystem entry.
// Takes entry (fs.DirEntry) which describes the current entry.
// Takes inErr (error) which reports any failure visiting the entry.
// Takes maxSVGs (int) which limits the number of collected files.
// Takes collected (*[]string) which receives discovered SVG paths.
// Takes truncated (*bool) which records whether the scan exceeded its limit.
//
// Returns error which controls traversal or reports a scan failure.
func collectProjectSVGWalkEntry(
	ctx context.Context,
	entryPath string,
	entry fs.DirEntry,
	inErr error,
	maxSVGs int,
	collected *[]string,
	truncated *bool,
) error {
	if ctxErr := ctx.Err(); ctxErr != nil {
		return context.Cause(ctx)
	}
	if inErr != nil {
		return classifyWalkError(inErr, svgProjectDigestKey)
	}
	if entry.IsDir() {
		if shouldSkipProjectSVGDir(entry.Name()) {
			return fs.SkipDir
		}
		return nil
	}
	if !isSVGFilename(entry.Name()) {
		return nil
	}
	if len(*collected) >= maxSVGs {
		*truncated = true
		return errStopDynamicWalk
	}
	*collected = append(*collected, strings.TrimPrefix(filepath.ToSlash(entryPath), "./"))
	return nil
}

// classifyWalkError converts sandbox escape errors during WalkDir into
// ErrSVGPathTraversal.
//
// Takes err (error) which supplies the failure to classify.
// Takes directoryPrefix (string) which identifies the directory being scanned.
//
// Returns error which reports the walk failure with sandbox escapes classified as
// traversal.
func classifyWalkError(err error, directoryPrefix string) error {
	if safedisk.IsEscape(err) {
		return fmt.Errorf("walking %q: %w", directoryPrefix, ErrSVGPathTraversal)
	}
	return err
}

// resolveUniqueSVGPaths validates, normalises, deduplicates, and sorts raw SVG paths or
// directory prefixes using resolver.
//
// Takes rawPaths ([]string) which lists paths before normalisation.
// Takes moduleName (string) which identifies the project Go module.
// Takes resolver (func(string, string) (resolvedSVGPath, error)) which validates and
// normalises each path.
//
// Returns []resolvedSVGPath which lists unique paths in lookup order.
// Returns error when a path cannot be resolved.
func resolveUniqueSVGPaths(
	rawPaths []string,
	moduleName string,
	resolver func(string, string) (resolvedSVGPath, error),
) ([]resolvedSVGPath, error) {
	if len(rawPaths) == 0 {
		return nil, nil
	}

	seen := make(map[string]struct{}, len(rawPaths))
	resolved := make([]resolvedSVGPath, 0, len(rawPaths))
	for _, rawPath := range rawPaths {
		entry, err := resolver(rawPath, moduleName)
		if err != nil {
			return nil, err
		}
		if _, duplicate := seen[entry.lookupKey]; duplicate {
			continue
		}
		seen[entry.lookupKey] = struct{}{}
		resolved = append(resolved, entry)
	}
	slices.SortFunc(resolved, compareResolvedSVGPaths)
	return resolved, nil
}

// resolveStaticSVGPath validates and normalises one static SVG file path relative to the
// project sandbox, rejecting traversal and absolute paths.
//
// Takes rawPath (string) which supplies the original path.
// Takes moduleName (string) which identifies the project Go module.
//
// Returns resolvedSVGPath which identifies the sandbox path and canonical asset.
// Returns error when the path is invalid.
func resolveStaticSVGPath(rawPath string, moduleName string) (resolvedSVGPath, error) {
	if err := validateRawSVGPath(rawPath); err != nil {
		return resolvedSVGPath{}, err
	}

	remainder, hasAlias := strings.CutPrefix(rawPath, assetpath.ModuleAliasPrefix)
	if hasAlias {
		cleaned, err := cleanSafeRelativePath(remainder, rawPath, false)
		if err != nil {
			return resolvedSVGPath{}, err
		}
		lookupKey := assetpath.ModuleAliasPrefix + cleaned
		return resolvedSVGPath{
			lookupKey:      lookupKey,
			sandboxRelPath: cleaned,
			assetID:        assetpath.ResolveModuleAlias(lookupKey, moduleName),
			hasAliasPrefix: true,
		}, nil
	}

	cleaned, err := cleanSafeRelativePath(rawPath, rawPath, false)
	if err != nil {
		return resolvedSVGPath{}, err
	}

	sandboxRel := stripModulePrefix(cleaned, moduleName)
	return resolvedSVGPath{
		lookupKey:      cleaned,
		sandboxRelPath: sandboxRel,
		assetID:        cleaned,
		hasAliasPrefix: false,
	}, nil
}

// resolveDynamicSVGDir validates and normalises one dynamic SVG directory prefix relative
// to the project sandbox, rejecting traversal and absolute paths.
//
// Takes rawDir (string) which supplies the original directory prefix.
// Takes moduleName (string) which identifies the project Go module.
//
// Returns resolvedSVGPath which identifies the sandbox directory and lookup prefix.
// Returns error when the prefix is invalid.
func resolveDynamicSVGDir(rawDir string, moduleName string) (resolvedSVGPath, error) {
	if err := validateRawSVGPath(rawDir); err != nil {
		return resolvedSVGPath{}, err
	}

	remainder, hasAlias := strings.CutPrefix(rawDir, assetpath.ModuleAliasPrefix)
	if hasAlias {
		cleaned, err := cleanSafeRelativePath(strings.TrimSuffix(remainder, "/"), rawDir, true)
		if err != nil {
			return resolvedSVGPath{}, err
		}
		lookupKey := assetpath.ModuleAliasPrefix
		if cleaned != "." {
			lookupKey += cleaned + "/"
		}
		return resolvedSVGPath{
			lookupKey:      lookupKey,
			sandboxRelPath: cleaned,
			assetID:        assetpath.ResolveModuleAlias(lookupKey, moduleName),
			hasAliasPrefix: true,
		}, nil
	}

	cleaned, err := cleanSafeRelativePath(strings.TrimSuffix(rawDir, "/"), rawDir, false)
	if err != nil {
		return resolvedSVGPath{}, err
	}

	sandboxRel := stripModulePrefix(cleaned, moduleName)
	lookupKey := cleaned + "/"
	return resolvedSVGPath{
		lookupKey:      lookupKey,
		sandboxRelPath: sandboxRel,
		assetID:        lookupKey,
		hasAliasPrefix: false,
	}, nil
}

// validateRawSVGPath rejects empty strings, NUL bytes, backslashes, absolute paths, and
// Windows drive prefixes.
//
// Takes rawPath (string) which supplies the original path.
//
// Returns error when the path is empty, absolute or contains prohibited characters.
func validateRawSVGPath(rawPath string) error {
	if strings.TrimSpace(rawPath) == "" {
		return fmt.Errorf("empty svg path: %w", ErrSVGPathTraversal)
	}
	if strings.ContainsRune(rawPath, '\x00') || strings.ContainsRune(rawPath, '\\') {
		return fmt.Errorf("invalid characters in svg path %q: %w", rawPath, ErrSVGPathTraversal)
	}
	if strings.HasPrefix(rawPath, "/") {
		return fmt.Errorf("absolute svg path %q: %w", rawPath, ErrSVGPathTraversal)
	}
	if len(rawPath) > svgDriveColonIndex && rawPath[svgDriveColonIndex] == ':' {
		return fmt.Errorf("volume-prefixed svg path %q: %w", rawPath, ErrSVGPathTraversal)
	}
	return nil
}

// cleanSafeRelativePath rejects any ".." segment or root-escaping path before cleaning.
//
// Takes candidate (string) which supplies the path to clean.
// Takes original (string) which supplies the spelling used in diagnostics.
// Takes allowEmptyRoot (bool) which permits the project root.
//
// Returns string which contains the cleaned relative path.
// Returns error when the path violates the root or traversal constraints.
func cleanSafeRelativePath(candidate string, original string, allowEmptyRoot bool) (string, error) {
	if candidate == "" {
		if allowEmptyRoot {
			return ".", nil
		}
		return "", fmt.Errorf("empty svg path %q: %w", original, ErrSVGPathTraversal)
	}
	if strings.HasPrefix(candidate, "/") {
		return "", fmt.Errorf("absolute svg path %q: %w", original, ErrSVGPathTraversal)
	}
	if hasParentTraversalSegment(candidate) {
		return "", fmt.Errorf("parent traversal in svg path %q: %w", original, ErrSVGPathTraversal)
	}

	cleaned := path.Clean(candidate)
	if cleaned == svgParentSegment || strings.HasPrefix(cleaned, svgParentSegment+"/") || strings.HasPrefix(cleaned, "/") {
		return "", fmt.Errorf("path escapes sandbox %q: %w", original, ErrSVGPathTraversal)
	}
	if cleaned == "." && !allowEmptyRoot {
		return "", fmt.Errorf("root directory is not a valid svg path %q: %w", original, ErrSVGPathTraversal)
	}
	return cleaned, nil
}

// hasParentTraversalSegment reports whether slashPath contains any ".." path segment.
//
// Takes slashPath (string) which supplies a slash-separated path.
//
// Returns bool which is true when the path could leave its root.
func hasParentTraversalSegment(slashPath string) bool {
	for segment := range strings.SplitSeq(slashPath, "/") {
		if segment == svgParentSegment {
			return true
		}
	}
	return false
}

// stripModulePrefix removes a leading "<moduleName>/" prefix when moduleName is
// configured.
//
// Takes cleanedPath (string) which supplies the normalised path.
// Takes moduleName (string) which identifies the project Go module.
//
// Returns string which contains the path without a matching module prefix.
func stripModulePrefix(cleanedPath string, moduleName string) string {
	if moduleName == "" {
		return cleanedPath
	}
	if suffix, ok := strings.CutPrefix(cleanedPath, moduleName+"/"); ok && suffix != "" {
		return suffix
	}
	return cleanedPath
}

// trimDirectoryPrefix returns fileRelPath relative to dirRelPath using slash separators.
//
// Takes fileRelPath (string) which identifies the file relative to the project.
// Takes dirRelPath (string) which identifies the containing directory.
//
// Returns string which contains the path relative to the directory.
func trimDirectoryPrefix(fileRelPath string, dirRelPath string) string {
	if dirRelPath == "." || dirRelPath == "" {
		return strings.TrimPrefix(fileRelPath, "./")
	}
	return strings.TrimPrefix(fileRelPath, dirRelPath+"/")
}

// isSVGFilename reports whether name ends with the .svg extension (case-insensitive).
//
// Takes name (string) which supplies the filename to inspect.
//
// Returns bool which is true for any letter case of the extension.
func isSVGFilename(name string) bool {
	return len(name) > len(svgFileExtension) &&
		strings.EqualFold(name[len(name)-len(svgFileExtension):], svgFileExtension)
}

// boundedReadLimit returns maxFileBytes+1 without overflowing int64.
//
// Takes maxFileBytes (int64) which limits the bytes accepted per file.
//
// Returns int64 which allows one extra byte when representable.
func boundedReadLimit(maxFileBytes int64) int64 {
	if maxFileBytes == math.MaxInt64 {
		return math.MaxInt64
	}
	return maxFileBytes + 1
}

// hashSVGBytes computes the prefixed hex SHA-256 digest of raw SVG bytes.
//
// Takes raw ([]byte) which contains the SVG source bytes.
//
// Returns string which contains the prefixed hexadecimal SHA-256 digest.
func hashSVGBytes(raw []byte) string {
	sum := sha256.Sum256(raw)
	return svgDigestPrefix + hex.EncodeToString(sum[:])
}

// writeHashedFields writes each field with a uvarint length prefix to avoid framing
// ambiguity.
//
// Takes hasher (hash.Hash) which receives length-prefixed cache key fields.
// Takes fields (...string) which lists the fields in hash order.
func writeHashedFields(hasher hash.Hash, fields ...string) {
	var lengthBuf [binary.MaxVarintLen64]byte
	for _, field := range fields {
		_, _ = hasher.Write(binary.AppendUvarint(lengthBuf[:0], safeconv.IntToUint64(len(field))))
		_, _ = hasher.Write([]byte(field))
	}
}

// compareResolvedSVGPaths orders resolved SVG paths by their normalised lookup key.
//
// Takes left (resolvedSVGPath) which supplies the first operand.
// Takes right (resolvedSVGPath) which supplies the second operand.
//
// Returns int which is negative, zero or positive in lookup-key order.
func compareResolvedSVGPaths(left resolvedSVGPath, right resolvedSVGPath) int {
	return cmp.Compare(left.lookupKey, right.lookupKey)
}

// compareSVGAssetEntries orders SVG asset entries by their canonical AssetID.
//
// Takes left (midend_dto.SVGAssetEntry) which supplies the first operand.
// Takes right (midend_dto.SVGAssetEntry) which supplies the second operand.
//
// Returns int which is negative, zero or positive in asset-ID order.
func compareSVGAssetEntries(left midend_dto.SVGAssetEntry, right midend_dto.SVGAssetEntry) int {
	return cmp.Compare(left.AssetID, right.AssetID)
}

// classifySVGOpenError maps sandbox open errors into missing markers or sentinel errors.
//
// Takes sandboxRelPath (string) which identifies the file relative to the sandbox.
// Takes err (error) which supplies the failure to classify.
//
// Returns cachedSVGFile which marks a missing asset when appropriate.
// Returns error which reports other open failures.
func classifySVGOpenError(sandboxRelPath string, err error) (cachedSVGFile, error) {
	if safedisk.IsEscape(err) {
		return cachedSVGFile{}, fmt.Errorf("opening svg %q: %w", sandboxRelPath, ErrSVGPathTraversal)
	}
	if safedisk.IsNotExist(err) || errors.Is(err, fs.ErrNotExist) {
		return cachedSVGFile{raw: nil, digest: "", missing: true}, nil
	}
	return cachedSVGFile{}, fmt.Errorf("opening svg %q: %w", sandboxRelPath, err)
}

// invalidSVGAssetEntry builds a Valid=false entry for a malformed SVG source file.
//
// Takes assetID (string) which identifies the asset in the catalogue.
// Takes relativePath (string) which identifies the file within the lookup directory.
// Takes digest (string) which identifies the original file contents.
//
// Returns midend_dto.SVGAssetEntry which marks the asset as invalid while retaining its
// identity and digest.
func invalidSVGAssetEntry(assetID, relativePath, digest string) midend_dto.SVGAssetEntry {
	return midend_dto.SVGAssetEntry{
		AssetID:      assetID,
		RelativePath: relativePath,
		EscapedID:    svgasset.FormatEscapedArtefactID(assetID),
		Digest:       digest,
		OpenTagAttrs: "",
		SymbolMarkup: "",
		DefsMarkup:   "",
		ViewBox:      "",
		Width:        "",
		Height:       "",
		Valid:        false,
	}
}

// newSVGCatalogueMinifier configures an SVG minifier matching the asset pipeline's
// MinifySVG capability so build-time catalogue entries match runtime-served minified SVGs
// byte-for-byte.
//
// Returns *minify.M which applies the catalogue's SVG minification settings.
func newSVGCatalogueMinifier() *minify.M {
	minifier := minify.New()
	minifier.AddFunc(svgMimeType, svg.Minify)
	return minifier
}

// newSVGEntryCache builds the bounded cache of parsed SVG entries.
//
// Takes maxEntries (int) which caps the cached entries.
// Takes maxBytes (int64) which caps the estimated cached bytes.
//
// Returns *boundedmemo.Memo[svgEntryCacheKey, midend_dto.SVGAssetEntry] which is empty.
func newSVGEntryCache(maxEntries int, maxBytes int64) *boundedmemo.Memo[svgEntryCacheKey, midend_dto.SVGAssetEntry] {
	return boundedmemo.New(
		boundedmemo.WithMaxEntries[svgEntryCacheKey, midend_dto.SVGAssetEntry](maxEntries),
		boundedmemo.WithMaxBytes(maxBytes, svgEntryCacheWeight),
	)
}

// svgEntryCacheWeight estimates the resident bytes of one cached SVG entry.
//
// Takes key (svgEntryCacheKey) which identifies the entry.
// Takes entry (midend_dto.SVGAssetEntry) which is the cached entry.
//
// Returns int64 which is the estimated size in bytes.
func svgEntryCacheWeight(key svgEntryCacheKey, entry midend_dto.SVGAssetEntry) int64 {
	return int64(svgEntryCacheOverheadBytes +
		len(key.assetID) + len(key.relativePath) + len(key.digest) +
		len(entry.AssetID) + len(entry.RelativePath) + len(entry.EscapedID) + len(entry.Digest) +
		len(entry.OpenTagAttrs) + len(entry.SymbolMarkup) + len(entry.DefsMarkup) +
		len(entry.ViewBox) + len(entry.Width) + len(entry.Height))
}
