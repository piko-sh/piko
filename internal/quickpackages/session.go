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
	"go/ast"
	"go/build"
	"go/token"
	"go/types"
	"maps"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/tools/go/packages"
	"piko.sh/piko/wdk/clock"
)

// SessionOptions holds the settings of a session.
type SessionOptions struct {
	// Universe is the caller's type universe key. A reload under another key is stale.
	Universe string

	// Load carries the settings of the seeding load.
	Load LoadOptions

	// MaxFileSetGrowth bounds how far the file set may grow past the seed, in file set
	// offsets. Zero takes the default.
	MaxFileSetGrowth int

	// MaxSupersededBytes bounds the source size of root packages whose latest check is kept
	// beside an older importee. Zero takes the default.
	MaxSupersededBytes int

	// FullScanInterval bounds how long reloads may trust a caller's change set before one
	// compares every root file and directory again. Zero takes the default.
	FullScanInterval time.Duration
}

// sessionRoot is one root package of a session.
type sessionRoot struct {
	// meta holds the files, imports and import map reported by go list.
	meta *loaderPkg

	// current is the package's latest check, its imports wired to the latest checks of the
	// root packages it imports.
	current *packages.Package

	// headers maps each file to its package clause and build constraint lines.
	headers map[string]string

	// sourceBytes is the size of the package's sources at its latest check.
	sourceBytes int
}

// Session keeps one module's loaded package graph and type-checked roots in memory so
// that an edit re-checks only the packages it affects, without running go list or
// decoding export data again.
//
// Sessions are for long-lived processes (the language server and the development
// daemons). One-shot builds use Load. Nothing a session holds is persisted. Each reload
// is serialised by the session's mutex. Independent sessions reload in parallel.
type Session struct {
	// fileSet is the file set every package of the session was parsed or decoded into.
	fileSet *token.FileSet

	// sizes provides type size information for the target architecture.
	sizes types.Sizes

	// parseFile parses root package files.
	parseFile parseFileFunc

	// readFile reads files from disk.
	readFile fileReader

	// statFile stats files on disk.
	statFile func(name string) (os.FileInfo, error)

	// clock supplies the time file stats are taken at.
	clock clock.Clock

	// lastFullScan is when the latest comparison of every root file and directory began.
	lastFullScan time.Time

	// buildContext mirrors the go command's file selection, or is nil until a reload first
	// selects a root's files.
	buildContext *build.Context

	// externalSources maps the source files of dependency packages parsed at the seed to the
	// hashes of the bytes parsed. Dependencies are never re-parsed.
	externalSources map[string]uint64

	// external holds dependencies by import path. The session does not recheck them.
	external map[string]*loaderPkg

	// roots holds the root packages by import path.
	roots map[string]*sessionRoot

	// importees holds the identity-stable importee of every path.
	importees *importeeTable

	// listing holds the seed's listing, so a reload can rebuild the graph without listing
	// the whole pattern again, or nil when the session cannot rebuild.
	listing *sessionListing

	// universe is the universe key the session was seeded under.
	universe string

	// staleReason says why the session can no longer reload, or empty while it can.
	staleReason string

	// files records the identity of the roots' input files.
	files sessionFiles

	// rootOrder lists the root import paths in listing order.
	rootOrder []string

	// rootDirectories lists the root package directories, sorted.
	rootDirectories []string

	// exportFiles lists the dependencies' export files in sorted order.
	exportFiles []string

	// levels groups the root import paths by dependency depth among roots.
	levels [][]string

	// limits holds the budgets past which the session goes stale.
	limits sessionLimits

	// seedFileSetBase is the file set base after the seed.
	seedFileSetBase int

	// supersededBytes is the source size of roots kept beside an older importee.
	supersededBytes int

	// exportCursor is where the next reload's export file check starts.
	exportCursor int

	// mu serialises reloads.
	mu sync.Mutex
}

// NewSession seeds a session with a full load.
//
// Takes config (*packages.Config) which provides the loading configuration. Its overlay
// seeds the session's file identities and is not retained.
// Takes options (SessionOptions) which carries the universe key, load settings and
// budgets.
// Takes patterns (...string) which specifies the packages to load.
//
// Returns *Session which reloads incrementally. It may already be stale when the graph is
// not supported or a type-check slot could not be taken, in which case its first Reload
// says why.
// Returns []*packages.Package which holds the loaded root packages.
// Returns LoadStats which counts the seeding load's work.
// Returns error when the load fails.
func NewSession(ctx context.Context, config *packages.Config, options SessionOptions, patterns ...string) (*Session, []*packages.Package, LoadStats, error) {
	if config == nil {
		config = &packages.Config{}
	}
	var slotDenied atomic.Bool
	options.Load.AcquireTypeCheckSlot = recordDenials(options.Load.typeCheckSlots(), &slotDenied)
	graph, err := loadGraph(ctx, config, options.Load, patterns, true)
	if err != nil {
		return nil, nil, LoadStats{}, err
	}
	session := newSessionFromGraph(graph, config, options, nil)
	if slotDenied.Load() && session.staleReason == "" {
		session.staleReason = reasonSeedSlotDenied
	}
	return session, graph.roots, graph.stats, nil
}

// newSessionFromGraph builds a session over a completed load.
//
// The file identities come from the bytes the load parsed, never from a later read, so a
// file saved while the seed was loading is seen as changed by the first reload.
//
// Takes graph (*loadedGraph) which is the load.
// Takes config (*packages.Config) which supplies the overlay and parse callback.
// Takes options (SessionOptions) which carries the universe key and budgets.
// Takes excluded (map[string]fileIdentity) which holds excluded files' identities known
// to match the listing, or nil.
//
// Returns *Session which holds the graph.
func newSessionFromGraph(graph *loadedGraph, config *packages.Config, options SessionOptions, excluded map[string]fileIdentity) *Session {
	sessionClock := clock.RealClock()
	session := &Session{
		fileSet:         graph.fileSet,
		sizes:           graph.sizes,
		parseFile:       selectParseInitial(config.ParseFile),
		readFile:        os.ReadFile,
		statFile:        os.Stat,
		clock:           sessionClock,
		lastFullScan:    graph.listedAt,
		buildContext:    nil,
		externalSources: make(map[string]uint64),
		external:        make(map[string]*loaderPkg, len(graph.packagesByPath)),
		roots:           make(map[string]*sessionRoot, len(graph.roots)),
		importees:       newImporteeTable(graph.packagesByPath),
		universe:        options.Universe,
		staleReason:     "",
		files:           sessionFiles{},
		rootOrder:       make([]string, 0, len(graph.roots)),
		rootDirectories: nil,
		exportFiles:     nil,
		levels:          nil,
		limits:          newSessionLimits(options),
		seedFileSetBase: graph.fileSet.Base(),
		supersededBytes: 0,
		exportCursor:    0,
		listing:         nil,
		mu:              sync.Mutex{},
	}
	if graph.listed != nil {
		session.listing = newSessionListing(graph.listed, config, options.Load)
	}
	session.addGraphPackages(graph)
	session.levels = rootLevels(session.roots)
	if session.externalImportsRoot() {
		session.staleReason = reasonUnsupportedGraph
	}
	files, reason := recordSessionFiles(session.roots, seedFiles{
		listedAt: graph.listedAt,
		overlay:  config.Overlay,
		parsed:   graph.sources,
		excluded: excluded,
		disk:     diskAccess{readFile: session.readFile, statFile: session.statFile, clock: sessionClock},
	})
	session.files = files
	session.rootDirectories = slices.Sorted(maps.Keys(files.directoryRoots))
	if reason != "" && session.staleReason == "" {
		session.staleReason = reason
	}
	session.recordExternalSources(graph)
	session.recordSourceBytes(config.Overlay)
	return session
}

// RootDirectories returns the directories of the session's root packages, so a caller can
// tell whether its file watcher reports every change in them.
//
// Returns []string which holds the directories, sorted.
//
// Concurrency: Takes the session's mutex, so it waits for a reload in progress.
func (s *Session) RootDirectories() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.rootDirectories)
}

// addGraphPackages sorts a load's packages into the session's roots and dependencies.
//
// Takes graph (*loadedGraph) which is the load.
func (s *Session) addGraphPackages(graph *loadedGraph) {
	for path, listed := range graph.packagesByPath {
		if !listed.initial {
			s.external[path] = listed
			continue
		}
		s.roots[path] = &sessionRoot{
			meta:        listed,
			current:     listed.Package,
			headers:     fileHeaders(graph.fileSet, listed.Syntax),
			sourceBytes: 0,
		}
	}
	for _, root := range graph.roots {
		s.rootOrder = append(s.rootOrder, root.PkgPath)
	}
}

// recordExternalSources keeps the dependencies' parsed source hashes and export files.
//
// Takes graph (*loadedGraph) which is the seeding load.
func (s *Session) recordExternalSources(graph *loadedGraph) {
	for path, identity := range graph.sources {
		if _, isRootFile := s.files.owner[path]; !isRootFile {
			s.externalSources[path] = identity.hash
		}
	}
	for _, listed := range s.external {
		if listed.exportFile != "" && listed.Types != nil {
			s.exportFiles = append(s.exportFiles, listed.exportFile)
		}
	}
	slices.Sort(s.exportFiles)
}

// sourceHashes returns the hash of every source file the session's packages were parsed
// from.
//
// Must be called with mu held.
//
// Returns map[string]uint64 which maps file paths to the hashes of their parsed bytes.
func (s *Session) sourceHashes() map[string]uint64 {
	hashes := s.files.hashes()
	for path, hash := range s.externalSources {
		if _, recorded := hashes[path]; !recorded {
			hashes[path] = hash
		}
	}
	return hashes
}

// externalImportsRoot reports whether a dependency package imports a root package.
//
// Returns bool which is true when one does.
func (s *Session) externalImportsRoot() bool {
	for _, listed := range s.external {
		for _, imported := range listed.Imports {
			if _, isRoot := s.roots[imported.PkgPath]; isRoot {
				return true
			}
		}
	}
	return false
}

// recordSourceBytes records each root's source size under the seed's overlay.
//
// Takes overlay (map[string][]byte) which holds the in-memory files.
func (s *Session) recordSourceBytes(overlay map[string][]byte) {
	for _, root := range s.roots {
		root.sourceBytes = s.sourceSize(root, overlay)
	}
}

// fileHeaders records each parsed file's package clause and build constraint lines.
//
// Takes fileSet (*token.FileSet) which names the files.
// Takes syntax ([]*ast.File) which holds the parsed files.
//
// Returns map[string]string which maps file names to their headers.
func fileHeaders(fileSet *token.FileSet, syntax []*ast.File) map[string]string {
	headers := make(map[string]string, len(syntax))
	for _, file := range syntax {
		if tokenFile := fileSet.File(file.Pos()); tokenFile != nil {
			headers[tokenFile.Name()] = fileHeader(file)
		}
	}
	return headers
}

// fileHeader returns a parsed file's package name and the build constraint lines above
// its package clause, which decide whether go list includes the file.
//
// Takes file (*ast.File) which is the parsed file.
//
// Returns string which is the header.
func fileHeader(file *ast.File) string {
	var header strings.Builder
	if file.Name != nil {
		header.WriteString(file.Name.Name)
	}
	for _, group := range file.Comments {
		if group.End() >= file.Package {
			break
		}
		for _, comment := range group.List {
			if strings.HasPrefix(comment.Text, "//go:build") || strings.HasPrefix(comment.Text, "// +build") {
				_, _ = fmt.Fprintf(&header, "\n%s", comment.Text)
			}
		}
	}
	return header.String()
}
