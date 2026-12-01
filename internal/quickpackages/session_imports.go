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
	"go/token"
	"maps"
	"slices"
	"strings"
	"sync/atomic"

	"golang.org/x/tools/go/packages"
)

const (
	// cgoImportPath is the pseudo-package a cgo file imports.
	cgoImportPath = "C"

	// vendorPathPrefix opens an import path resolved into a vendor directory.
	vendorPathPrefix = "vendor/"

	// internalPathElement names the path element that restricts which packages may import a
	// package.
	internalPathElement = "internal"

	// unsafePath is the import path of package unsafe, which the checker provides itself.
	unsafePath = "unsafe"
)

// sessionListing is what a session keeps to rebuild its graph without running go list for
// the whole pattern again.
type sessionListing struct {
	// packages holds the seed's listing, patched with every import change absorbed since.
	packages []goListPkg

	// index maps import paths to their position in packages.
	index map[string]int

	// errorImporters holds the roots go list blamed for a package it could not load. The
	// error's position is in the root's source, so an edit to the root can move it.
	errorImporters map[string]struct{}

	// directory is the directory go list runs in.
	directory string

	// environment is the environment go list runs with.
	environment []string

	// buildFlags are the build flags go list runs with.
	buildFlags []string

	// options carries the seed's load settings.
	options LoadOptions

	// sharedFileSet is true when the caller supplied the file set, so a rebuild must parse
	// into it and cannot reset its growth.
	sharedFileSet bool

	// hasErrors is true when go list reported an error for any package. Such an error may
	// depend on the roots' imports and sources, so a patched listing could carry a stale
	// one.
	hasErrors bool
}

// newSessionListing keeps a load's listing for later rebuilds.
//
// Takes listed ([]goListPkg) which is the seed's listing.
// Takes config (*packages.Config) which ran the listing.
// Takes options (LoadOptions) which carries the seed's load settings.
//
// Returns *sessionListing which indexes the listing by import path.
func newSessionListing(listed []goListPkg, config *packages.Config, options LoadOptions) *sessionListing {
	options.AcquireTypeCheckSlot = nil
	listing := &sessionListing{
		packages:       listed,
		index:          make(map[string]int, len(listed)),
		errorImporters: make(map[string]struct{}),
		directory:      config.Dir,
		environment:    slices.Clone(config.Env),
		buildFlags:     slices.Clone(config.BuildFlags),
		options:        options,
		sharedFileSet:  config.Fset != nil,
		hasErrors:      false,
	}
	for position := range listed {
		listing.index[listed[position].ImportPath] = position
		listError := listed[position].Error
		if listError == nil {
			continue
		}
		listing.hasErrors = true
		if stack := listError.ImportStack; len(stack) > 0 {
			listing.errorImporters[stack[len(stack)-1]] = struct{}{}
		}
	}
	return listing
}

// config returns the configuration a rebuild loads with.
//
// Takes overlay (map[string][]byte) which holds the request's in-memory files.
// Takes parseFile (parseFileFunc) which parses root package files.
// Takes fileSet (*token.FileSet) which is the session's file set, reused only when the
// caller supplied it.
//
// Returns *packages.Config which lists and loads like the seed.
func (l *sessionListing) config(overlay map[string][]byte, parseFile parseFileFunc, fileSet *token.FileSet) *packages.Config {
	config := &packages.Config{
		Dir:        l.directory,
		Env:        l.environment,
		BuildFlags: l.buildFlags,
		Overlay:    overlay,
		ParseFile:  parseFile,
	}
	if l.sharedFileSet {
		config.Fset = fileSet
	}
	return config
}

// patched returns a copy of the listing in which the given roots import the given paths
// and hold the given files.
//
// Takes imports (map[string][]string) which maps root import paths to their resolved
// imports, sorted.
// Takes reselected (map[string]*derivedRoot) which holds the roots whose files were
// selected again.
//
// Returns []goListPkg which shares everything but the patched roots' lists.
func (l *sessionListing) patched(imports map[string][]string, reselected map[string]*derivedRoot) []goListPkg {
	listed := slices.Clone(l.packages)
	for path, resolved := range imports {
		if position, found := l.index[path]; found {
			listed[position].Imports = resolved
		}
	}
	for path, root := range reselected {
		if position, found := l.index[path]; found {
			listed[position].GoFiles = root.goFiles
			listed[position].CompiledGoFiles = root.goFiles
			listed[position].IgnoredGoFiles = root.ignoredGoFiles
		}
	}
	return listed
}

// importChanges collects the resolved imports of re-parsed roots whose imports differ
// from those they were listed or last absorbed with.
//
// Takes parsed (map[string]*loaderPkg) which holds the re-parsed roots.
//
// Returns map[string][]string which maps each changed root to its new imports, sorted.
func (s *Session) importChanges(parsed map[string]*loaderPkg) map[string][]string {
	changes := make(map[string][]string)
	for path, reparsed := range parsed {
		imports := syntaxImports(reparsed.Syntax, reparsed.importMap)
		if !slices.Equal(imports, resolvedImports(s.roots[path].meta)) {
			changes[path] = imports
		}
	}
	return changes
}

// checkImportRules applies the rules go list enforces on an import that the session can
// check itself, so a change it absorbs is one go list would have accepted.
//
// Takes importer (string) which is the importing root's path.
// Takes imported (string) which is the resolved import path.
//
// Returns string which is the reason the session cannot absorb the import, or empty.
func (s *Session) checkImportRules(importer, imported string) string {
	if imported == cgoImportPath || strings.HasPrefix(imported, vendorPathPrefix) || !internalImportAllowed(importer, imported) {
		return reasonImportsChanged
	}
	if root, isRoot := s.roots[imported]; isRoot && root.meta.Name == "main" {
		return reasonImportsChanged
	}
	if listed, isListed := s.external[imported]; isListed && listed.Name == "main" {
		return reasonImportsChanged
	}
	return ""
}

// absorbImports re-wires roots whose imports changed to packages the session already
// holds complete, without decoding or listing anything.
//
// Takes changes (map[string][]string) which maps each changed root to its new imports.
//
// Returns map[string]*loaderPkg which holds each changed root's new metadata, or nil when
// the change cannot be absorbed.
// Returns string which is the stale reason when go list must report the change, or empty.
// Returns bool which is true when an import is not held complete, so the graph must be
// rebuilt from the listing.
func (s *Session) absorbImports(changes map[string][]string) (map[string]*loaderPkg, string, bool) {
	metas := make(map[string]*loaderPkg, len(changes))
	needsListing := false
	for importer, imports := range changes {
		if reason := s.checkImports(importer, imports); reason != "" {
			return nil, reason, false
		}
		for _, imported := range imports {
			if _, isRoot := s.roots[imported]; isRoot || imported == unsafePath {
				continue
			}
			if pkg := s.importees.lookup(imported); pkg == nil || !pkg.Complete() {
				needsListing = true
			}
		}
		metas[importer] = s.rootMetaWithImports(s.roots[importer].meta, imports)
	}
	if needsListing {
		return nil, "", true
	}
	return metas, "", false
}

// checkImports applies checkImportRules to every import of a changed root.
//
// Takes importer (string) which is the root's path.
// Takes imports ([]string) which are its new resolved imports.
//
// Returns string which is the stale reason, or empty when every import passes.
func (s *Session) checkImports(importer string, imports []string) string {
	if len(s.roots[importer].meta.importMap) > 0 {
		return reasonImportsChanged
	}
	for _, imported := range imports {
		if reason := s.checkImportRules(importer, imported); reason != "" {
			return reason
		}
	}
	return ""
}

// rootMetaWithImports copies a root's metadata with a new import list.
//
// Takes meta (*loaderPkg) which is the root's current metadata.
// Takes imports ([]string) which are the resolved imports, sorted.
//
// Returns *loaderPkg which imports the session's packages for those paths.
func (s *Session) rootMetaWithImports(meta *loaderPkg, imports []string) *loaderPkg {
	next := newRootCheck(meta)
	next.Errors = meta.Errors
	next.importPaths = imports
	for _, imported := range imports {
		if root, isRoot := s.roots[imported]; isRoot {
			next.Imports[imported] = root.meta.Package
		} else if listed, isListed := s.external[imported]; isListed {
			next.Imports[imported] = listed.Package
		}
	}
	return next
}

// pendingMetas holds root metadata applied for a reload's checks, so a failed reload can
// put the previous metadata back.
type pendingMetas struct {
	// previous maps each changed root to the metadata it had before the reload.
	previous map[string]*loaderPkg

	// levels holds the root levels before the reload.
	levels [][]string
}

// newPendingMetas starts recording the metadata a reload replaces.
//
// Must be called with mu held.
//
// Takes session (*Session) which the metadata will be applied to.
//
// Returns pendingMetas which restores the session's current metadata.
func newPendingMetas(session *Session) pendingMetas {
	return pendingMetas{previous: make(map[string]*loaderPkg), levels: session.levels}
}

// applyMetas installs new root metadata and recomputes the root levels, recording the
// metadata each root had before the reload.
//
// Must be called with mu held.
//
// Takes pending (*pendingMetas) which records the replaced metadata.
// Takes metas (map[string]*loaderPkg) which holds the new metadata.
//
// Returns string which is the stale reason when the new imports form a cycle among roots.
func (s *Session) applyMetas(pending *pendingMetas, metas map[string]*loaderPkg) string {
	for path, meta := range metas {
		if _, recorded := pending.previous[path]; !recorded {
			pending.previous[path] = s.roots[path].meta
		}
		s.roots[path].meta = meta
	}
	s.levels = rootLevels(s.roots)
	if rootImportCycle(s.roots, s.levels) {
		return reasonImportsChanged
	}
	return ""
}

// restore puts back the metadata a failed reload applied.
//
// Must be called with mu held.
//
// Takes session (*Session) which the metadata was applied to.
func (p pendingMetas) restore(session *Session) {
	for path, meta := range p.previous {
		session.roots[path].meta = meta
	}
	session.levels = p.levels
}

// rootImportCycle reports whether roots import each other in a cycle, which go list must
// report.
//
// Takes roots (map[string]*sessionRoot) which holds the roots.
// Takes levels ([][]string) which groups them by dependency depth.
//
// Returns bool which is true when a root imports one at its own level or deeper.
func rootImportCycle(roots map[string]*sessionRoot, levels [][]string) bool {
	level := make(map[string]int, len(roots))
	for depth, paths := range levels {
		for _, path := range paths {
			level[path] = depth
		}
	}
	for path, root := range roots {
		for _, imported := range resolvedImports(root.meta) {
			if _, isRoot := roots[imported]; isRoot && level[imported] >= level[path] {
				return true
			}
		}
	}
	return false
}

// rebuildOrRestore rebuilds the session's graph and, when the rebuild fails, puts back
// the root metadata the reload applied.
//
// Must be called with mu held.
//
// Takes request (ReloadRequest) which carries the overlay and settings.
// Takes changes (map[string][]string) which maps changed roots to their new imports.
// Takes prepared (preparedReload) which holds the reselected roots and the replaced
// metadata.
// Takes excluded (map[string]fileIdentity) which holds the identities of the excluded
// files the patched listing describes.
//
// Returns []*packages.Package which holds the root packages in listing order.
// Returns ReloadResult which reports every root as re-checked.
// Returns error which wraps ErrSessionStale when go list must load in full, or the
// context's cause when cancelled.
func (s *Session) rebuildOrRestore(
	ctx context.Context,
	request ReloadRequest,
	changes map[string][]string,
	prepared preparedReload,
	excluded map[string]fileIdentity,
) ([]*packages.Package, ReloadResult, error) {
	roots, result, err := s.rebuild(ctx, request, changes, prepared, excluded)
	if err != nil {
		prepared.pending.restore(s)
	}
	return roots, result, err
}

// rebuild loads the session's graph again from its listing, patched with the roots' new
// imports and files, listing only import paths it has never seen, and replaces the
// session's state with the new graph.
//
// Must be called with mu held.
//
// Takes request (ReloadRequest) which carries the overlay and settings.
// Takes changes (map[string][]string) which maps changed roots to their new imports.
// Takes prepared (preparedReload) which holds the reselected roots.
// Takes excluded (map[string]fileIdentity) which holds the identities of the excluded
// files the patched listing describes.
//
// Returns []*packages.Package which holds the root packages in listing order.
// Returns ReloadResult which reports every root as re-checked.
// Returns error which wraps ErrSessionStale when go list must load in full, or the
// context's cause when cancelled.
func (s *Session) rebuild(
	ctx context.Context,
	request ReloadRequest,
	changes map[string][]string,
	prepared preparedReload,
	excluded map[string]fileIdentity,
) ([]*packages.Package, ReloadResult, error) {
	if s.listing == nil || s.listing.hasErrors {
		return nil, ReloadResult{}, s.staleError(reasonImportsChanged)
	}
	for importer, imports := range changes {
		if reason := s.checkImports(importer, imports); reason != "" {
			return nil, ReloadResult{}, s.staleError(reason)
		}
	}
	listed := s.listing.patched(changes, prepared.reselected)
	config := s.listing.config(request.Overlay, s.parseFile, s.fileSet)
	options := s.listing.options
	options.AcquireTypeCheckSlot = request.Load.AcquireTypeCheckSlot
	options.RecordDefinitionsOnly = request.Load.RecordDefinitionsOnly

	listed, listings, err := s.listMissing(ctx, listed, changes, config, options)
	if err != nil {
		return nil, ReloadResult{}, err
	}
	var slotDenied atomic.Bool
	options.AcquireTypeCheckSlot = recordDenials(options.typeCheckSlots(), &slotDenied)
	cache := openLoadExportCache(ctx, options)
	if cache != nil {
		defer cache.close()
	}
	graph, err := graphFromListing(ctx, listed, config, options, true, cache)
	if err != nil {
		return nil, ReloadResult{}, err
	}
	if slotDenied.Load() {
		return nil, ReloadResult{}, errSlotDenied
	}
	graph.listed = listed
	graph.stats.GoListInvocations = listings + prepared.goListRuns
	next := newSessionFromGraph(graph, config, SessionOptions{Universe: s.universe, Load: s.listing.options, MaxFileSetGrowth: 0, MaxSupersededBytes: 0, FullScanInterval: 0}, excluded)
	if next.staleReason != "" {
		return nil, ReloadResult{}, s.staleError(next.staleReason)
	}
	next.limits = s.limits
	s.adopt(next)
	if !prepared.fullScanAt.IsZero() {
		s.lastFullScan = prepared.fullScanAt
	}
	stats := graph.stats
	stats.SourceHashes = s.sourceHashes()
	rechecked := slices.Concat(s.levels...)
	return s.currentRoots(), ReloadResult{
		Rechecked:  rechecked,
		APIChanged: rechecked,
		Reselected: slices.Sorted(maps.Keys(prepared.reselected)),
		Stats:      stats,
		Rebuilt:    true,
	}, nil
}

// listMissing lists, in one go list run, the new import paths the listing does not hold,
// and adds them and their dependencies to it.
//
// Takes listed ([]goListPkg) which is the patched listing.
// Takes changes (map[string][]string) which maps changed roots to their new imports.
// Takes config (*packages.Config) which lists like the seed.
// Takes options (LoadOptions) which bounds the run.
//
// Returns []goListPkg which holds the listing with the new packages.
// Returns int which counts the go list runs.
// Returns error which wraps ErrSessionStale when a path cannot be listed or the run
// fails, so the full listing reports it with the importing position.
func (s *Session) listMissing(ctx context.Context, listed []goListPkg, changes map[string][]string, config *packages.Config, options LoadOptions) ([]goListPkg, int, error) {
	missing := s.unlistedImports(changes)
	if len(missing) == 0 {
		return listed, 0, nil
	}
	overlayFile, cleanup, err := writeOverlayJSON(config.Overlay)
	if err != nil {
		return nil, 0, fmt.Errorf("quickpackages: writing overlay: %w", err)
	}
	defer cleanup()
	added, err := runGoList(ctx, config, overlayFile, missing, options.resolvedLimits())
	if err != nil {
		if ctx.Err() != nil {
			return nil, 1, fmt.Errorf("quickpackages: session reload: %w", context.Cause(ctx))
		}
		return nil, 1, s.staleError(reasonImportsChanged)
	}
	merged, reason := s.mergeListed(listed, added)
	if reason != "" {
		return nil, 1, s.staleError(reason)
	}
	return merged, 1, nil
}

// unlistedImports returns the new import paths the listing does not hold.
//
// Takes changes (map[string][]string) which maps changed roots to their new imports.
//
// Returns []string which holds the paths, sorted and without duplicates.
func (s *Session) unlistedImports(changes map[string][]string) []string {
	var missing []string
	for _, imports := range changes {
		for _, imported := range imports {
			if _, isListed := s.listing.index[imported]; !isListed && imported != unsafePath {
				missing = append(missing, imported)
			}
		}
	}
	slices.Sort(missing)
	return slices.Compact(missing)
}

// mergeListed adds a targeted listing's packages to the session's listing as
// dependencies.
//
// Takes listed ([]goListPkg) which is the patched listing.
// Takes added ([]goListPkg) which is the targeted listing.
//
// Returns []goListPkg which holds the merged listing.
// Returns string which is the stale reason when a listed package has an error, whose
// position only the full listing gives, or is a root.
func (s *Session) mergeListed(listed, added []goListPkg) ([]goListPkg, string) {
	known := make(map[string]bool, len(listed))
	for position := range listed {
		known[listed[position].ImportPath] = true
	}
	for position := range added {
		listing := added[position]
		if listing.Error != nil {
			return nil, reasonImportsChanged
		}
		if _, isRoot := s.roots[listing.ImportPath]; isRoot {
			return nil, reasonUnsupportedGraph
		}
		if known[listing.ImportPath] {
			continue
		}
		listing.DepOnly = true
		listed = append(listed, listing)
		known[listing.ImportPath] = true
	}
	return listed, ""
}

// recordListingChanges patches the kept listing with the imports and files a reload
// absorbed, so a later rebuild lists the roots as they now are.
//
// Must be called with mu held.
//
// Takes changes (map[string][]string) which maps changed roots to their new imports.
// Takes reselected (map[string]*derivedRoot) which holds the roots whose files were
// selected again.
func (s *Session) recordListingChanges(changes map[string][]string, reselected map[string]*derivedRoot) {
	if s.listing == nil || len(changes)+len(reselected) == 0 {
		return
	}
	s.listing.packages = s.listing.patched(changes, reselected)
}

// adopt replaces the session's state with that of a session rebuilt from its listing.
//
// Must be called with mu held. The mutex, the build context and the time of the last full
// comparison are kept, as the universe is the same.
//
// Takes next (*Session) which is the rebuilt session.
func (s *Session) adopt(next *Session) {
	s.fileSet = next.fileSet
	s.sizes = next.sizes
	s.externalSources = next.externalSources
	s.external = next.external
	s.roots = next.roots
	s.importees = next.importees
	s.staleReason = next.staleReason
	s.files = next.files
	s.rootOrder = next.rootOrder
	s.rootDirectories = next.rootDirectories
	s.exportFiles = next.exportFiles
	s.levels = next.levels
	s.seedFileSetBase = next.seedFileSetBase
	s.supersededBytes = next.supersededBytes
	s.exportCursor = 0
	s.listing = next.listing
}

// internalImportAllowed applies the rule that a package under an internal directory may
// be imported only from within the tree rooted at that directory's parent.
//
// Takes importer (string) which is the importing package's path.
// Takes imported (string) which is the imported package's path.
//
// Returns bool which is true when the import is allowed. A root never imports the
// standard library's own internal packages.
func internalImportAllowed(importer, imported string) bool {
	elements := strings.Split(imported, "/")
	parent := -1
	for index, element := range elements {
		if element == internalPathElement {
			parent = index
		}
	}
	if parent < 0 {
		return true
	}
	if parent == 0 {
		return false
	}
	prefix := strings.Join(elements[:parent], "/")
	return importer == prefix || strings.HasPrefix(importer, prefix+"/")
}
