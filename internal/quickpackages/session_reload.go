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
	"errors"
	"fmt"
	"go/ast"
	"maps"
	"path/filepath"
	"slices"
	"strconv"
	"sync/atomic"
	"time"

	"golang.org/x/tools/go/packages"
)

var (
	// errSlotDenied reports a reload in which a type-check slot could not be taken, so a
	// package was left unchecked. The session is unchanged.
	errSlotDenied = errors.New("quickpackages: session reload could not take a type-check slot")
)

// ReloadRequest carries one reload's inputs.
type ReloadRequest struct {
	// Overlay holds the request's in-memory files, compared with the previous request's to
	// find the changed root packages.
	Overlay map[string][]byte

	// DiskChanges names the files on disk that may have changed since the session's previous
	// reload, or is nil to compare every root file and directory.
	DiskChanges *DiskChanges

	// Universe is the request's type universe key. A different key makes the session stale.
	Universe string

	// Load carries the request's type-check settings. Its slot acquirer is the request's
	// own.
	Load LoadOptions
}

// DiskChanges names the files whose content may have changed on disk since the session's
// previous successful reload began, or since its seed began listing.
//
// A caller passes one only when its file watcher reports every change in the session's
// root directories (see Session.RootDirectories) and no file was added to, removed from
// or renamed within them in that time. A reload then reads only the named files, while
// the overlay is still compared in full. A change the caller failed to name is seen by
// the next full comparison, which runs at least once per full scan interval.
type DiskChanges struct {
	// Paths lists the absolute paths of the files that may have changed.
	Paths []string
}

// ReloadResult reports what one reload did.
type ReloadResult struct {
	// Rechecked lists the re-checked root packages in dependency order.
	Rechecked []string

	// APIChanged lists the re-checked roots whose importee was replaced, either because
	// their API digest changed or because one of their imports was replaced.
	APIChanged []string

	// Reselected lists, sorted, the roots whose files were selected again without go list,
	// because a Go file in their directory was added, removed or had its build constraints
	// or package clause edited.
	Reselected []string

	// Stats counts the reload's work. Only a rebuild, or the first reselection of a session,
	// runs go list, and only a rebuild decodes export data.
	Stats LoadStats

	// Rebuilt is true when the reload loaded the graph again from the session's listing,
	// because a root imports a package the session did not hold complete or a budget was
	// exceeded. Every root is then re-checked and replaced.
	Rebuilt bool
}

// Reload updates the session's root packages, normally without running go list or
// decoding export data.
//
// The session rechecks edited roots and, when their APIs change, their transitive
// importers. Changes to files or build constraints can trigger Go file selection. An
// incomplete dependency or an exceeded rebuild budget triggers a rebuild from the saved
// listing. Only unseen import paths require a new listing.
//
// Previously returned packages stay unchanged. The session never retains the request
// overlay and keeps its state on failure.
//
// Takes request (ReloadRequest) which supplies the overlay, changed files, universe key
// and settings.
//
// Returns []*packages.Package which lists the root packages in listing order.
// Returns ReloadResult which reports the packages rechecked.
// Returns error which wraps ErrSessionStale when a full load and new session are needed,
// or the cancellation cause when interrupted.
//
// Concurrency: The session serialises updates.
func (s *Session) Reload(ctx context.Context, request ReloadRequest) ([]*packages.Package, ReloadResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	reason := s.checkUsable(request.Universe)
	overBudget := s.rebuildsOverBudget(reason)
	if reason != "" && !overBudget {
		return nil, ReloadResult{}, s.staleError(reason)
	}
	scanStart := s.clock.Now()
	scope := s.diskScope(request.DiskChanges, scanStart)
	disk := diskAccess{readFile: s.readFile, statFile: s.statFile, clock: s.clock}
	found, nextFiles, reason := s.files.diff(request.Overlay, disk, scope)
	if reason == "" {
		reason = s.listingErrorMoved(found.changed)
	}
	if reason != "" {
		return nil, ReloadResult{}, s.staleError(reason)
	}

	var slotDenied atomic.Bool
	st := newTypeCheckState(s.fileSet, s.sizes, request.Overlay, recordDenials(request.Load.typeCheckSlots(), &slotDenied), request.Load.RecordDefinitionsOnly)
	st.readFile = s.readFile
	st.statFile = s.statFile
	st.clock = s.clock
	st.exports = newExportEntryCodec(request.Load)
	defer func() { _ = st.exports.close() }()
	prepared, err := s.prepareRoots(ctx, st, request.Overlay, found)
	if err != nil {
		return nil, ReloadResult{}, err
	}
	if scope == nil {
		prepared.fullScanAt = scanStart
	}
	nextFiles = nextFiles.withReselected(prepared.reselected)
	changes := s.importChanges(prepared.parsed)
	if overBudget {
		return s.rebuildOrRestore(ctx, request, changes, prepared, nextFiles.excluded)
	}
	if len(changes) > 0 {
		metas, reason, needsListing := s.absorbImports(changes)
		if needsListing {
			return s.rebuildOrRestore(ctx, request, changes, prepared, nextFiles.excluded)
		}
		if reason == "" {
			reason = s.applyMetas(&prepared.pending, metas)
		}
		if reason != "" {
			prepared.pending.restore(s)
			return nil, ReloadResult{}, s.staleError(reason)
		}
	}
	return s.recheckAndCommit(ctx, st, request, recheckInput{prepared: prepared, nextFiles: nextFiles, changes: changes, slotDenied: &slotDenied})
}

// preparedReload holds a reload's re-parsed roots and the metadata applied for them.
type preparedReload struct {
	// fullScanAt is when the reload's comparison of every root file began, or zero when it
	// compared only the files a caller named.
	fullScanAt time.Time

	// parsed holds the re-parsed roots.
	parsed map[string]*loaderPkg

	// reselected holds the roots whose files were selected again.
	reselected map[string]*derivedRoot

	// pending restores the roots' previous metadata when the reload fails.
	pending pendingMetas

	// goListRuns counts the go list runs the reselection needed.
	goListRuns int
}

// recheckInput carries what a reload's recheck and commit need.
type recheckInput struct {
	// changes maps the roots whose imports were absorbed to their new imports.
	changes map[string][]string

	// slotDenied is set when a check could not take its slot.
	slotDenied *atomic.Bool

	// nextFiles holds the request's file identities.
	nextFiles sessionFiles

	// prepared holds the re-parsed roots and the metadata applied for them.
	prepared preparedReload
}

// prepareRoots selects again the files of the roots that need it and re-parses every
// changed root, reselecting too any root whose re-parsed headers no longer match.
//
// Must be called with mu held. On error the roots' metadata is as it was.
//
// Takes st (*typeCheckState) which reads the request's overlay.
// Takes overlay (map[string][]byte) which holds the request's in-memory files.
// Takes found (fileChanges) which holds the changed and reselected roots.
//
// Returns preparedReload which holds the re-parsed roots.
// Returns error which wraps ErrSessionStale, or the context's cause when cancelled.
func (s *Session) prepareRoots(ctx context.Context, st *typeCheckState, overlay map[string][]byte, found fileChanges) (preparedReload, error) {
	prepared := preparedReload{
		fullScanAt: time.Time{},
		parsed:     nil,
		reselected: make(map[string]*derivedRoot, len(found.reselect)),
		pending:    newPendingMetas(s),
		goListRuns: 0,
	}
	changed := maps.Clone(found.changed)
	for path := range found.reselect {
		changed[path] = true
	}
	reason := s.reselect(ctx, overlay, slices.Collect(maps.Keys(found.reselect)), &prepared)
	if reason == "" {
		prepared.parsed, reason = s.parseWithReselection(ctx, st, overlay, changed, &prepared)
	}
	if ctx.Err() != nil {
		prepared.pending.restore(s)
		return prepared, fmt.Errorf("quickpackages: session reload: %w", context.Cause(ctx))
	}
	switch {
	case st.panicked.Load():
		reason = reasonCheckPanicked
	case reason == "" && !derivedReadsMatch(prepared.reselected, overlay, st.sources.snapshot()):
		reason = reasonHeaderChanged
	}
	if reason != "" {
		prepared.pending.restore(s)
		return prepared, s.staleError(reason)
	}
	return prepared, nil
}

// parseWithReselection re-parses the changed roots, then selects again the files of any
// whose headers changed and re-parses those.
//
// Must be called with mu held.
//
// Takes st (*typeCheckState) which reads the request's overlay.
// Takes overlay (map[string][]byte) which holds the request's in-memory files.
// Takes changed (map[string]bool) which holds the roots to re-parse.
// Takes prepared (*preparedReload) which receives the reselected roots.
//
// Returns map[string]*loaderPkg which holds the re-parsed roots.
// Returns string which is the stale reason, or empty.
func (s *Session) parseWithReselection(ctx context.Context, st *typeCheckState, overlay map[string][]byte, changed map[string]bool, prepared *preparedReload) (map[string]*loaderPkg, string) {
	parsed, headerChanged, reason := s.parseChanged(ctx, st, changed, prepared.reselected)
	if reason != "" || len(headerChanged) == 0 {
		return parsed, reason
	}
	if reason := s.reselect(ctx, overlay, headerChanged, prepared); reason != "" {
		return nil, reason
	}
	again := make(map[string]bool, len(headerChanged))
	for _, path := range headerChanged {
		again[path] = true
	}
	reparsed, _, reason := s.parseChanged(ctx, st, again, prepared.reselected)
	maps.Copy(parsed, reparsed)
	return parsed, reason
}

// reselect selects the given roots' files again and applies their new metadata.
//
// Must be called with mu held.
//
// Takes overlay (map[string][]byte) which holds the request's in-memory files.
// Takes paths ([]string) which are the roots' import paths.
// Takes prepared (*preparedReload) which receives the reselected roots and records the
// metadata they replace.
//
// Returns string which is the stale reason, or empty.
func (s *Session) reselect(ctx context.Context, overlay map[string][]byte, paths []string, prepared *preparedReload) string {
	if len(paths) == 0 {
		return ""
	}
	derived, runs, reason := s.deriveRoots(ctx, overlay, paths)
	prepared.goListRuns += runs
	if reason != "" {
		return reason
	}
	metas := make(map[string]*loaderPkg, len(derived))
	for path, root := range derived {
		metas[path] = root.meta
		prepared.reselected[path] = root
	}
	return s.applyMetas(&prepared.pending, metas)
}

// diskScope decides which files on disk a reload compares.
//
// Must be called with mu held.
//
// Takes changes (*DiskChanges) which names the files the caller reports changed, or nil.
// Takes now (time.Time) which is when the comparison begins.
//
// Returns diskScope which names the files, or nil to compare every root file and
// directory when the caller named none or the last full comparison is too old.
func (s *Session) diskScope(changes *DiskChanges, now time.Time) diskScope {
	if changes == nil || s.lastFullScan.IsZero() || now.Sub(s.lastFullScan) >= s.limits.fullScanInterval {
		return nil
	}
	scope := make(diskScope, len(changes.Paths))
	for _, path := range changes.Paths {
		scope[filepath.Clean(path)] = struct{}{}
	}
	return scope
}

// recheckAndCommit re-checks the changed roots and their importers and commits the
// result.
//
// Must be called with mu held.
//
// Takes st (*typeCheckState) which re-parsed the roots.
// Takes request (ReloadRequest) which carries the overlay.
// Takes input (recheckInput) which carries the re-parsed roots and the absorbed imports.
//
// Returns []*packages.Package which holds the root packages in listing order.
// Returns ReloadResult which reports the re-checks.
// Returns error which wraps ErrSessionStale, errSlotDenied or the context's cause.
func (s *Session) recheckAndCommit(ctx context.Context, st *typeCheckState, request ReloadRequest, input recheckInput) ([]*packages.Package, ReloadResult, error) {
	committed := false
	defer func() {
		if !committed {
			input.prepared.pending.restore(s)
		}
	}()
	outcome, err := s.recheck(ctx, st, input.prepared.parsed)
	if err != nil {
		return nil, ReloadResult{}, err
	}
	if st.panicked.Load() {
		return nil, ReloadResult{}, s.staleError(reasonCheckPanicked)
	}
	if input.slotDenied.Load() {
		return nil, ReloadResult{}, errSlotDenied
	}
	recordParsedIdentities(input.nextFiles, request.Overlay, st.sources.snapshot())
	s.commit(outcome, input.nextFiles, request.Overlay)
	s.recordListingChanges(input.changes, input.prepared.reselected)
	if !input.prepared.fullScanAt.IsZero() {
		s.lastFullScan = input.prepared.fullScanAt
	}
	committed = true

	stats := st.stats()
	stats.GoListInvocations += input.prepared.goListRuns
	stats.SourceHashes = s.sourceHashes()
	return s.currentRoots(), ReloadResult{
		Rechecked:  outcome.rechecked,
		APIChanged: outcome.apiChanged,
		Reselected: slices.Sorted(maps.Keys(input.prepared.reselected)),
		Stats:      stats,
		Rebuilt:    false,
	}, nil
}

// listingErrorMoved reports whether a changed root is one go list blamed for a package it
// could not load, as the edit may have moved the position the error names.
//
// Must be called with mu held.
//
// Takes changed (map[string]bool) which holds the changed roots' import paths.
//
// Returns string which is the stale reason, or empty.
func (s *Session) listingErrorMoved(changed map[string]bool) string {
	if s.listing == nil {
		return ""
	}
	for path := range changed {
		if _, blamed := s.listing.errorImporters[path]; blamed {
			return reasonListingErrorSource
		}
	}
	return ""
}

// rebuildsOverBudget reports whether a reload refused for a budget can instead rebuild
// the graph from the session's listing, which starts a new file set and drops the
// superseded packages.
//
// Must be called with mu held.
//
// Takes reason (string) which is the reason checkUsable gave.
//
// Returns bool which is true when the session can rebuild.
func (s *Session) rebuildsOverBudget(reason string) bool {
	if reason != reasonFileSetBudget && reason != reasonMemoryBudget {
		return false
	}
	return s.staleReason == "" && s.listing != nil && !s.listing.hasErrors && !s.listing.sharedFileSet
}

// recordParsedIdentities replaces the identities a reload compared with those of the
// bytes it re-parsed, which a save between the comparison and the parse makes differ.
//
// Takes files (sessionFiles) which receives the identities.
// Takes overlay (map[string][]byte) which holds the request's in-memory files, whose
// identities are their content already.
// Takes parsed (map[string]fileIdentity) which identifies the re-parsed files. A file
// parsed before a reselection dropped it from its root is not recorded.
func recordParsedIdentities(files sessionFiles, overlay map[string][]byte, parsed map[string]fileIdentity) {
	for path, identity := range parsed {
		_, inOverlay := overlay[path]
		if _, owned := files.owner[path]; owned && !inOverlay {
			files.disk[path] = identity
		}
	}
}

// recordDenials wraps a slot acquirer so that a reload can tell when a check ran without
// its slot and so left its package unchecked.
//
// Takes acquire (SlotAcquirer) which takes the slots.
// Takes denied (*atomic.Bool) which is set when a slot could not be taken.
//
// Returns SlotAcquirer which takes slots through acquire.
func recordDenials(acquire SlotAcquirer, denied *atomic.Bool) SlotAcquirer {
	return func(ctx context.Context) (func(), error) {
		release, err := acquire(ctx)
		if err != nil {
			denied.Store(true)
		}
		return release, err
	}
}

// parseChanged reparses changed roots and reports those whose package clauses or build
// constraints no longer match the headers they were selected with. Changed imports are
// left to the caller.
//
// The caller must hold mu.
//
// Takes st (*typeCheckState) which reads the request's overlay.
// Takes changed (map[string]bool) which holds the changed roots' import paths.
// Takes reselected (map[string]*derivedRoot) which holds the roots whose files were just
// selected, whose headers need no comparison.
//
// Returns map[string]*loaderPkg which holds the re-parsed roots whose headers match,
// ready to check.
// Returns []string which lists, sorted, the roots whose headers changed.
// Returns string which is the reason the session cannot reload, or empty.
func (s *Session) parseChanged(ctx context.Context, st *typeCheckState, changed map[string]bool, reselected map[string]*derivedRoot) (map[string]*loaderPkg, []string, string) {
	parsed := make(map[string]*loaderPkg, len(changed))
	var headerChanged []string
	for _, path := range slices.Sorted(maps.Keys(changed)) {
		root := s.roots[path]
		reparsed := newRootCheck(root.meta)
		reparsed.parseFile = s.parseFile
		st.guard(ctx, reparsed, func() { reparsed.Syntax = st.parsePackageFiles(ctx, reparsed) })
		if st.panicked.Load() {
			return nil, nil, reasonCheckPanicked
		}
		if _, isReselected := reselected[path]; !isReselected && !maps.Equal(fileHeaders(s.fileSet, reparsed.Syntax), root.headers) {
			headerChanged = append(headerChanged, path)
			continue
		}
		parsed[path] = reparsed
	}
	return parsed, headerChanged, ""
}

// syntaxImports returns the resolved import paths of parsed files, sorted and without
// duplicates.
//
// Takes syntax ([]*ast.File) which holds the parsed files.
// Takes importMap (map[string]string) which resolves source imports.
//
// Returns []string which holds the import paths.
func syntaxImports(syntax []*ast.File, importMap map[string]string) []string {
	var imports []string
	for _, file := range syntax {
		for _, spec := range file.Imports {
			path, err := strconv.Unquote(spec.Path.Value)
			if err != nil {
				continue
			}
			imports = append(imports, resolveImportPath(importMap, path))
		}
	}
	slices.Sort(imports)
	return slices.Compact(imports)
}

// commit records a successful reload's checks, importees and file identities.
//
// Must be called with mu held.
//
// Takes outcome (recheckOutcome) which holds the new checks and staged importees.
// Takes files (sessionFiles) which holds the request's file identities.
// Takes overlay (map[string][]byte) which sizes the re-checked roots' sources.
func (s *Session) commit(outcome recheckOutcome, files sessionFiles, overlay map[string][]byte) {
	s.importees = outcome.importees
	s.files = files
	for path, checked := range outcome.current {
		root := s.roots[path]
		root.current = checked
		root.headers = fileHeaders(s.fileSet, checked.Syntax)
		root.sourceBytes = s.sourceSize(root, overlay)
	}
	s.wireRoots(outcome.current)
	s.supersededBytes = 0
	for path, root := range s.roots {
		if s.importees.lookup(path) != root.current.Types {
			s.supersededBytes += root.sourceBytes
		}
	}
}

// sourceSize returns a root's source size under a request's overlay.
//
// Takes root (*sessionRoot) which is the root.
// Takes overlay (map[string][]byte) which holds the in-memory files.
//
// Returns int which is the size in bytes.
func (s *Session) sourceSize(root *sessionRoot, overlay map[string][]byte) int {
	size := 0
	for _, file := range root.meta.goFiles {
		if content, ok := overlay[file]; ok {
			size += len(content)
			continue
		}
		if info, err := s.statFile(file); err == nil {
			size += int(info.Size())
		}
	}
	return size
}

// currentRoots returns the roots' latest checks in listing order.
//
// Must be called with mu held.
//
// Returns []*packages.Package which holds the roots.
func (s *Session) currentRoots() []*packages.Package {
	roots := make([]*packages.Package, 0, len(s.rootOrder))
	for _, path := range s.rootOrder {
		roots = append(roots, s.roots[path].current)
	}
	return roots
}
