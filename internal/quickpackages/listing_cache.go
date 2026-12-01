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
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"golang.org/x/mod/modfile"
	"golang.org/x/tools/go/packages"
	"piko.sh/json"
	"piko.sh/piko/internal/logger/logger_domain"
)

const (
	// listingKeyVersion names the form of a persisted listing. Bump it whenever the listing
	// or the inputs recorded with it change form.
	listingKeyVersion = "quickpackages listing 1"

	// recursivePatternSuffix ends a pattern that matches every package beneath a directory.
	recursivePatternSuffix = "/..."

	// currentDirectoryPattern is the pattern naming the package in the working directory.
	currentDirectoryPattern = "."

	// relativePatternPrefix opens a pattern naming a directory beneath the working one.
	relativePatternPrefix = "./"

	// parentDirectoryElement is the path element naming a parent directory.
	parentDirectoryElement = ".."

	// volatileEnvironmentVariable is the go env variable that differs on every run, as it
	// names a temporary directory.
	volatileEnvironmentVariable = "GOGCCFLAGS"

	// moduleFileFlag is the build flag that reads the module from another file.
	moduleFileFlag = "-modfile"

	// goSumFile names a module's checksum file.
	goSumFile = "go.sum"

	// workspaceSumSuffix ends the name of a workspace's checksum file.
	workspaceSumSuffix = ".sum"

	// workspaceFileExtension ends the name of a workspace file.
	workspaceFileExtension = ".work"

	// vendorManifest names the vendored module list beneath a module root.
	vendorManifest = "vendor/modules.txt"

	// workspaceOff is the GOWORK value that disables workspace mode.
	workspaceOff = "off"

	// goCommand names the go command's executable.
	goCommand = "go"

	// defaultMaxListingDirectories bounds the directories a persisted listing records.
	defaultMaxListingDirectories = 1 << 16
)

var (
	// errListingNotPersistable reports a listing that cannot be persisted, because it holds
	// an error or a local cgo package, or an overlay file lies outside what it records.
	errListingNotPersistable = errors.New("the listing cannot be persisted")
)

// persistedListing is a go list result kept across processes with the inputs it was
// derived from.
type persistedListing struct {
	// Packages holds the listing.
	Packages []goListPkg

	// Inputs records what the listing depends on beyond its key.
	Inputs listingInputs
}

// listingStore persists one load's listing and restores it when every recorded input
// still matches.
type listingStore struct {
	// cache holds the persisted listing.
	cache *exportCache

	// config sets the directory, environment, build flags and overlay.
	config *packages.Config

	// environment holds the go command's settings.
	environment map[string]string

	// key names the listing among the cache's entries.
	key string

	// patterns are the load's patterns.
	patterns []string

	// limits bounds the listing's size and the directories it records.
	limits loadLimits
}

// restore returns the persisted listing when every input it records still matches.
//
// Returns []goListPkg which is the listing.
// Returns bool which is false when there is none or an input changed.
func (s *listingStore) restore(ctx context.Context) ([]goListPkg, bool) {
	ctx, l := logger_domain.From(ctx, log)
	data, err := s.cache.readListing(s.key, s.limits.maxGoListOutputBytes)
	if err != nil {
		return nil, false
	}
	var persisted persistedListing
	if err := json.Unmarshal(data, &persisted); err != nil {
		l.Internal(ctx, "the persisted listing does not decode; listing again", logger_domain.Error(err))
		return nil, false
	}
	if err := s.validate(ctx, persisted.Inputs); err != nil {
		l.Internal(ctx, "the persisted listing no longer holds; listing again", logger_domain.Error(err))
		return nil, false
	}
	return persisted.Packages, true
}

// persist records the inputs a fresh listing depends on and stores both.
//
// Takes listed ([]goListPkg) which is the listing.
// Takes listStart (time.Time) which is when go list started. Every input read from disk
// must predate it, or the listing is not stored.
func (s *listingStore) persist(ctx context.Context, listed []goListPkg, listStart time.Time) {
	ctx, l := logger_domain.From(ctx, log)
	inputs, err := s.record(ctx, listed, listStart)
	if err != nil {
		l.Internal(ctx, "not persisting the listing", logger_domain.Error(err))
		return
	}
	data, err := json.Marshal(persistedListing{Packages: listed, Inputs: inputs})
	if err != nil {
		l.Warn(ctx, "could not encode the listing", logger_domain.Error(err))
		return
	}
	if err := s.cache.storeListing(s.key, data); err != nil {
		l.Warn(ctx, "could not persist the listing", logger_domain.Error(err))
	}
}

// observer returns an observer of the load's inputs.
//
// Takes settledBefore (time.Time) which every input read from disk must predate, or zero
// when validating.
//
// Returns *listingObserver which reads through the overlay.
func (s *listingStore) observer(settledBefore time.Time) *listingObserver {
	return &listingObserver{
		settledBefore:  settledBefore,
		overlay:        s.config.Overlay,
		overlayEntries: overlayEntriesByDirectory(s.config.Overlay),
		headers:        processHeaderDigests,
		maxDirectories: s.limits.maxListingDirectories,
		directories:    0,
	}
}

// record observes everything a fresh listing depends on.
//
// Takes listed ([]goListPkg) which is the listing.
// Takes listStart (time.Time) which every input read from disk must predate.
//
// Returns listingInputs which records the inputs.
// Returns error when the listing cannot be persisted or an input cannot be read or is
// unsettled.
func (s *listingStore) record(ctx context.Context, listed []goListPkg, listStart time.Time) (listingInputs, error) {
	observer := s.observer(listStart)
	directories := make(map[string]*recordedDirectory)
	nested, err := s.walkPatterns(ctx, observer, directories)
	if err != nil {
		return listingInputs{}, err
	}
	local, present, err := listedLocalDirectories(listed)
	if err != nil {
		return listingInputs{}, err
	}
	if err := observeLocal(observer, local, directories); err != nil {
		return listingInputs{}, err
	}
	if !overlayWithin(s.config.Overlay, directories) {
		return listingInputs{}, fmt.Errorf("%w: an overlay file lies outside the recorded directories", errListingNotPersistable)
	}
	files, err := s.recordModuleFiles(observer, listed, nested)
	if err != nil {
		return listingInputs{}, err
	}
	return listingInputs{
		Files:       files,
		Stats:       s.toolchainStats(),
		Directories: sortedDirectories(directories),
		Present:     present,
	}, nil
}

// validate checks every recorded input against what is there now.
//
// Takes inputs (listingInputs) which records the inputs.
//
// Returns error wrapping errListingInputChanged when one no longer matches, or the error
// that stopped it being read.
func (s *listingStore) validate(ctx context.Context, inputs listingInputs) error {
	observer := s.observer(time.Time{})
	for _, recorded := range inputs.Files {
		observed, err := observer.file(recorded.Path)
		if err != nil {
			return err
		}
		if observed != recorded {
			return fmt.Errorf("%w: %s", errListingInputChanged, recorded.Path)
		}
	}
	if !slices.Equal(s.toolchainStats(), inputs.Stats) {
		return fmt.Errorf("%w: the go command", errListingInputChanged)
	}
	for _, path := range inputs.Present {
		if _, err := os.Stat(path); err != nil {
			return fmt.Errorf("%w: %s is gone", errListingInputChanged, path)
		}
	}
	return s.validateDirectories(ctx, observer, inputs.Directories)
}

// validateDirectories reads the recorded directories and those the patterns now match,
// and checks they are the same directories holding the same entries and headers.
//
// Takes observer (*listingObserver) which reads the directories.
// Takes recorded ([]recordedDirectory) which holds the directories as recorded.
//
// Returns error wrapping errListingInputChanged when they differ.
func (s *listingStore) validateDirectories(ctx context.Context, observer *listingObserver, recorded []recordedDirectory) error {
	previous := make(map[string]*recordedDirectory, len(recorded))
	for index := range recorded {
		previous[recorded[index].Path] = &recorded[index]
	}
	observed := make(map[string]*recordedDirectory, len(recorded))
	if _, err := s.walkPatternsWith(ctx, observer, observed, previous); err != nil {
		return err
	}
	for path, directory := range previous {
		if _, walked := observed[path]; walked {
			continue
		}
		current, err := observer.directory(path, directory.Mode, directory)
		if err != nil {
			return err
		}
		observed[path] = &current
	}
	if len(observed) != len(previous) {
		return fmt.Errorf("%w: the matched directories", errListingInputChanged)
	}
	for path, directory := range observed {
		if !sameDirectory(directory, previous[path]) {
			return fmt.Errorf("%w: %s", errListingInputChanged, path)
		}
	}
	if !overlayWithin(s.config.Overlay, observed) {
		return fmt.Errorf("%w: an overlay file lies outside the recorded directories", errListingInputChanged)
	}
	return nil
}

// walkPatterns reads every directory the load's patterns may match.
//
// Takes observer (*listingObserver) which reads the directories.
// Takes directories (map[string]*recordedDirectory) which receives them.
//
// Returns []string which lists the go.mod files of nested modules the walk stopped at.
// Returns error when a directory cannot be read or is unsettled.
func (s *listingStore) walkPatterns(ctx context.Context, observer *listingObserver, directories map[string]*recordedDirectory) ([]string, error) {
	return s.walkPatternsWith(ctx, observer, directories, nil)
}

// walkPatternsWith reads every directory the load's patterns may match, reusing the
// header digests of recorded directories.
//
// Takes observer (*listingObserver) which reads the directories.
// Takes directories (map[string]*recordedDirectory) which receives them.
// Takes previous (map[string]*recordedDirectory) which holds the recorded directories, or
// nil.
//
// Returns []string which lists the go.mod files of nested modules the walk stopped at.
// Returns error when a directory cannot be read or is unsettled.
func (s *listingStore) walkPatternsWith(ctx context.Context, observer *listingObserver, directories, previous map[string]*recordedDirectory) ([]string, error) {
	var nested []string
	for _, pattern := range s.patterns {
		directory, recursive := patternDirectory(s.config.Dir, pattern)
		if !recursive {
			observed, err := observer.directory(directory, recordListingEntries, previous[directory])
			if err != nil {
				return nil, err
			}
			directories[directory] = &observed
			continue
		}
		found, err := observer.walkPattern(ctx, directory, directories, previous)
		if err != nil {
			return nil, err
		}
		nested = append(nested, found...)
	}
	return nested, nil
}

// recordModuleFiles records the module and workspace files the listing depends on.
//
// These are the main module's go.mod and go.sum, the workspace files, the vendor
// manifest, the go.mod of every local module the listing or a replace directive names,
// the go.mod of every nested module the walk stopped at, and the toolchain's VERSION
// file.
//
// Takes observer (*listingObserver) which reads the files.
// Takes listed ([]goListPkg) which is the listing.
// Takes nested ([]string) which lists the nested modules' go.mod files.
//
// Returns []recordedFile which holds the digests, sorted by path.
// Returns error when a file cannot be read, parsed or is unsettled.
func (s *listingStore) recordModuleFiles(observer *listingObserver, listed []goListPkg, nested []string) ([]recordedFile, error) {
	paths, err := s.environmentModuleFiles(observer.overlay)
	if err != nil {
		return nil, err
	}
	for _, path := range nested {
		paths[path] = true
	}
	for index := range listed {
		addListedModuleFiles(paths, &listed[index])
	}
	files := make([]recordedFile, 0, len(paths))
	for _, path := range slices.Sorted(maps.Keys(paths)) {
		recorded, err := observer.file(path)
		if err != nil {
			return nil, err
		}
		files = append(files, recorded)
	}
	return files, nil
}

// environmentModuleFiles lists the toolchain VERSION file, module and workspace metadata,
// the vendor manifest and the go.mod files of local replacements and workspace members.
//
// Takes overlay (map[string][]byte) which holds the in-memory files.
//
// Returns map[string]bool which holds the paths.
// Returns error when a module or workspace file cannot be read or parsed, wrapping
// errListingNotPersistable.
func (s *listingStore) environmentModuleFiles(overlay map[string][]byte) (map[string]bool, error) {
	paths := map[string]bool{}
	if goRoot := s.environment["GOROOT"]; goRoot != "" {
		paths[filepath.Join(goRoot, goRootVersionFile)] = true
	}
	if goMod := s.environment["GOMOD"]; goMod != "" && goMod != os.DevNull {
		moduleRoot := filepath.Dir(goMod)
		paths[goMod] = true
		paths[filepath.Join(moduleRoot, goSumFile)] = true
		paths[filepath.Join(moduleRoot, filepath.FromSlash(vendorManifest))] = true
		if err := addReplaceTargets(paths, goMod, overlay); err != nil {
			return nil, err
		}
	}
	if work := s.environment["GOWORK"]; work != "" && work != workspaceOff {
		paths[work] = true
		paths[work+workspaceSumSuffix] = true
		if err := addReplaceTargets(paths, work, overlay); err != nil {
			return nil, err
		}
	}
	return paths, nil
}

// toolchainStats stats the go command the load runs and the toolchain it selects.
//
// Returns []recordedStat which holds the stats of the files that exist.
func (s *listingStore) toolchainStats() []recordedStat {
	var paths []string
	if command, err := exec.LookPath(goCommand); err == nil {
		paths = append(paths, command)
	}
	if goRoot := s.environment["GOROOT"]; goRoot != "" {
		paths = append(paths, filepath.Join(goRoot, "bin", goCommand))
	}
	stats := make([]recordedStat, 0, len(paths))
	for _, path := range paths {
		if info, err := os.Stat(path); err == nil {
			stats = append(stats, recordedStat{Path: path, ModTime: info.ModTime().UnixNano(), Size: info.Size()})
		}
	}
	return stats
}

// openListingStore prepares to persist or restore a load's listing.
//
// Takes config (*packages.Config) which sets the directory, environment, build flags and
// overlay.
// Takes options (LoadOptions) which may disable the store.
// Takes patterns ([]string) which select the root packages.
// Takes cache (*exportCache) which holds persisted listings, or nil.
//
// Returns *listingStore which persists matching listings, or nil when caching is
// disabled, the cache is absent, the directory is relative, or a pattern is not a
// relative directory pattern. An alternate module file or unreadable Go settings also
// disable persistence.
func openListingStore(ctx context.Context, config *packages.Config, options LoadOptions, patterns []string, cache *exportCache) *listingStore {
	if options.DisableListingCache || cache == nil || !filepath.IsAbs(config.Dir) || !persistablePatterns(patterns) || hasModuleFileFlag(config.BuildFlags) {
		return nil
	}
	limits := options.resolvedLimits()
	environment, err := goEnvironment(ctx, config, limits)
	if err != nil {
		_, l := logger_domain.From(ctx, log)
		l.Internal(ctx, "cannot read the go command's settings; not persisting the listing", logger_domain.Error(err))
		return nil
	}
	if strings.Contains(environment["GOFLAGS"], moduleFileFlag) {
		return nil
	}
	return &listingStore{
		cache:       cache,
		config:      config,
		environment: environment,
		key:         listingKey(config, patterns, environment),
		patterns:    patterns,
		limits:      limits,
	}
}

// goEnvironment reads the go command's settings, which cover the environment, the GOENV
// file and the selected toolchain, leaving out the one that differs on every run.
//
// Takes config (*packages.Config) which sets the directory and environment.
// Takes limits (loadLimits) which bounds the run.
//
// Returns map[string]string which maps each setting to its value.
// Returns error when the go command fails or its output does not decode.
func goEnvironment(ctx context.Context, config *packages.Config, limits loadLimits) (map[string]string, error) {
	output, err := runGoCommand(ctx, config, []string{"env", "-json"}, limits)
	if err != nil {
		return nil, fmt.Errorf("reading the go environment: %w", err)
	}
	var environment map[string]string
	if err := json.Unmarshal(output.Bytes(), &environment); err != nil {
		return nil, fmt.Errorf("decoding the go environment: %w", err)
	}
	delete(environment, volatileEnvironmentVariable)
	return environment, nil
}

// listingKey identifies a persisted listing by its format, type checker, directory,
// package patterns, build flags and Go command settings.
//
// Takes config (*packages.Config) which sets the directory and build flags.
// Takes patterns ([]string) which select the root packages.
// Takes environment (map[string]string) which holds the go command's settings.
//
// Returns string which is the hex key.
func listingKey(config *packages.Config, patterns []string, environment map[string]string) string {
	hasher := sha256.New()
	write := func(value string) {
		_, _ = fmt.Fprintf(hasher, "%d:%s\x00", len(value), value)
	}
	write(listingKeyVersion)
	write(runtime.Version())
	write(filepath.Clean(config.Dir))
	write(strings.Join(patterns, "\x00"))
	write(strings.Join(config.BuildFlags, "\x00"))
	for _, name := range slices.Sorted(maps.Keys(environment)) {
		write(name + "=" + environment[name])
	}
	return hex.EncodeToString(hasher.Sum(nil))
}

// listedLocalDirectories finds the directories of the listed packages that no immutable
// identity vouches for, and the files outside them that must still exist.
//
// Takes listed ([]goListPkg) which is the listing.
//
// Returns map[string]recordMode which maps each local directory to how much of it to
// record.
// Returns []string which lists, sorted, the files and module directories that must exist.
// Returns error when a package has an error or is a cgo package outside the standard
// library, wrapping errListingNotPersistable.
func listedLocalDirectories(listed []goListPkg) (map[string]recordMode, []string, error) {
	local := make(map[string]recordMode)
	present := make(map[string]bool)
	for index := range listed {
		if err := addListedInputs(&listed[index], local, present); err != nil {
			return nil, nil, err
		}
	}
	return local, slices.Sorted(maps.Keys(present)), nil
}

// addListedInputs records the directories and cgo output that can invalidate a package
// listing.
//
// Local packages contribute their source and embed directories. Other packages contribute
// their module directory.
//
// A cgo package of a development toolchain's standard library is recorded with the whole
// content of its directory, since its generated files depend on all of it. A cgo package
// outside the standard library may depend on headers and libraries elsewhere, so a
// listing holding one is not persisted.
//
// Takes listing (*goListPkg) which is the package.
// Takes local (map[string]recordMode) which receives the local directories.
// Takes present (map[string]bool) which receives the files that must exist.
//
// Returns error wrapping errListingNotPersistable when the package has an error or is a
// cgo package outside the standard library.
func addListedInputs(listing *goListPkg, local map[string]recordMode, present map[string]bool) error {
	if listing.Error != nil {
		return fmt.Errorf("%w: %s has an error", errListingNotPersistable, listing.ImportPath)
	}
	for _, compiled := range listing.CompiledGoFiles {
		if filepath.IsAbs(compiled) && filepath.Dir(compiled) != listing.Dir {
			present[compiled] = true
		}
	}
	if moduleDirectory, immutable := immutableListing(listing); immutable {
		if moduleDirectory != "" {
			present[moduleDirectory] = true
		}
		return nil
	}
	mode := recordListingEntries
	if len(listing.CgoFiles) > 0 {
		if !listing.Standard {
			return fmt.Errorf("%w: %s is a local cgo package", errListingNotPersistable, listing.ImportPath)
		}
		mode = recordFullContent
	}
	local[listing.Dir] = max(local[listing.Dir], mode)
	for _, embedded := range listing.EmbedFiles {
		directory := filepath.Dir(filepath.Join(listing.Dir, embedded))
		local[directory] = max(local[directory], recordAllEntries)
	}
	return nil
}

// observeLocal reads the local package directories the walk did not, and re-reads with
// every entry those holding embedded files.
//
// Takes observer (*listingObserver) which reads the directories.
// Takes local (map[string]recordMode) which maps directories to how much of them to
// record.
// Takes directories (map[string]*recordedDirectory) which receives them.
//
// Returns error when a directory cannot be read or is unsettled.
func observeLocal(observer *listingObserver, local map[string]recordMode, directories map[string]*recordedDirectory) error {
	for _, path := range slices.Sorted(maps.Keys(local)) {
		mode := local[path]
		if walked, found := directories[path]; found && walked.Mode == mode {
			continue
		}
		observed, err := observer.directory(path, mode, nil)
		if err != nil {
			return err
		}
		directories[path] = &observed
	}
	return nil
}

// immutableListing reports whether a listed package's files are vouched for by an
// identity: a released toolchain's standard library or a module cache version.
//
// Takes listing (*goListPkg) which is the package.
//
// Returns string which is the module cache directory that must still exist, or empty.
// Returns bool which is true when the package is immutable.
func immutableListing(listing *goListPkg) (string, bool) {
	if listing.Standard {
		goRoot, isStandard := strings.CutSuffix(filepath.ToSlash(listing.Dir), "/src/"+listing.ImportPath)
		return "", isStandard && goRootRelease(filepath.FromSlash(goRoot)) != ""
	}
	module := listing.Module
	if module == nil || module.Replace != nil || module.Version == "" || module.Dir == "" {
		return "", false
	}
	if !strings.HasSuffix(module.Dir, "@"+module.Version) || !strings.HasPrefix(listing.Dir, module.Dir) {
		return "", false
	}
	return module.Dir, true
}

// addListedModuleFiles adds the go.mod and go.sum of a listed package's module when the
// module is not a module cache version.
//
// Takes paths (map[string]bool) which receives the files.
// Takes listing (*goListPkg) which is the package.
func addListedModuleFiles(paths map[string]bool, listing *goListPkg) {
	module := listing.Module
	if module == nil {
		return
	}
	if module.Replace != nil {
		module = module.Replace
	}
	if module.GoMod == "" || module.Version != "" {
		return
	}
	paths[module.GoMod] = true
	paths[filepath.Join(filepath.Dir(module.GoMod), goSumFile)] = true
}

// addReplaceTargets adds the go.mod of every local directory a module or workspace file
// replaces a module with, and of every module a workspace uses.
//
// Takes paths (map[string]bool) which receives the files.
// Takes path (string) which is the go.mod or go.work file.
// Takes overlay (map[string][]byte) which holds the in-memory files.
//
// Returns error wrapping errListingNotPersistable when the file cannot be read or parsed,
// as the directories it names would then go unrecorded.
func addReplaceTargets(paths map[string]bool, path string, overlay map[string][]byte) error {
	content, inOverlay := overlay[path]
	if !inOverlay {
		read, err := os.ReadFile(path) //nolint:gosec // the module file the go command reported
		if err != nil {
			return fmt.Errorf("%w: reading %s: %w", errListingNotPersistable, path, err)
		}
		content = read
	}
	directories, err := localModuleDirectories(path, content)
	if err != nil {
		return fmt.Errorf("%w: %w", errListingNotPersistable, err)
	}
	directory := filepath.Dir(path)
	for _, target := range directories {
		if !filepath.IsAbs(target) {
			target = filepath.Join(directory, target)
		}
		paths[filepath.Join(target, goModFile)] = true
	}
	return nil
}

// localModuleDirectories lists unversioned replacement directories and workspace module
// directories.
//
// Takes path (string) which is the file's path, whose extension says which it is.
// Takes content ([]byte) which is the file's content.
//
// Returns []string which holds the directories as written.
// Returns error when the file does not parse.
func localModuleDirectories(path string, content []byte) ([]string, error) {
	var directories []string
	var replaces []*modfile.Replace
	if strings.HasSuffix(path, workspaceFileExtension) {
		work, err := modfile.ParseWork(path, content, nil)
		if err != nil {
			return nil, fmt.Errorf("parsing %s: %w", path, err)
		}
		for _, use := range work.Use {
			directories = append(directories, use.Path)
		}
		replaces = work.Replace
	} else {
		module, err := modfile.Parse(path, content, nil)
		if err != nil {
			return nil, fmt.Errorf("parsing %s: %w", path, err)
		}
		replaces = module.Replace
	}
	for _, replace := range replaces {
		if replace.New.Version == "" {
			directories = append(directories, replace.New.Path)
		}
	}
	return directories, nil
}

// overlayWithin reports whether every overlay file lies in a recorded directory.
//
// Takes overlay (map[string][]byte) which holds the in-memory files.
// Takes directories (map[string]*recordedDirectory) which holds the recorded directories.
//
// Returns bool which is true when each does.
func overlayWithin(overlay map[string][]byte, directories map[string]*recordedDirectory) bool {
	for path := range overlay {
		if _, recorded := directories[filepath.Dir(path)]; !recorded {
			return false
		}
	}
	return true
}

// sameDirectory reports whether two observations of a directory agree on its entries and
// its Go files' headers.
//
// Takes observed (*recordedDirectory) which is the current observation.
// Takes recorded (*recordedDirectory) which is the recorded one, or nil.
//
// Returns bool which is true when they agree.
func sameDirectory(observed, recorded *recordedDirectory) bool {
	if recorded == nil || observed.Mode != recorded.Mode || !slices.Equal(observed.Entries, recorded.Entries) {
		return false
	}
	return slices.EqualFunc(observed.Sources, recorded.Sources, func(a, b recordedSource) bool {
		return a.Name == b.Name && a.Header == b.Header
	})
}

// sortedDirectories returns the recorded directories sorted by path.
//
// Takes directories (map[string]*recordedDirectory) which holds them.
//
// Returns []recordedDirectory which holds them in order.
func sortedDirectories(directories map[string]*recordedDirectory) []recordedDirectory {
	sorted := make([]recordedDirectory, 0, len(directories))
	for _, path := range slices.Sorted(maps.Keys(directories)) {
		sorted = append(sorted, *directories[path])
	}
	return sorted
}

// persistablePatterns reports whether every pattern names a directory relative to the
// working directory, optionally with everything beneath it, which is all a persisted
// listing can tell has changed.
//
// Takes patterns ([]string) which select the root packages.
//
// Returns bool which is true when every pattern is such a pattern.
func persistablePatterns(patterns []string) bool {
	if len(patterns) == 0 {
		return false
	}
	for _, pattern := range patterns {
		directory := strings.TrimSuffix(pattern, recursivePatternSuffix)
		if directory != currentDirectoryPattern && !strings.HasPrefix(directory, relativePatternPrefix) {
			return false
		}
		for element := range strings.SplitSeq(directory, "/") {
			if element == parentDirectoryElement || strings.Contains(element, "...") {
				return false
			}
		}
	}
	return true
}

// patternDirectory resolves a persistable pattern to its directory.
//
// Takes workingDirectory (string) which is the directory go list runs in.
// Takes pattern (string) which is the pattern.
//
// Returns string which is the absolute directory.
// Returns bool which is true when the pattern matches everything beneath it.
func patternDirectory(workingDirectory, pattern string) (string, bool) {
	directory, recursive := strings.CutSuffix(pattern, recursivePatternSuffix)
	return filepath.Join(workingDirectory, filepath.FromSlash(directory)), recursive
}

// hasModuleFileFlag reports whether build flags read the module from another file, which
// go env does not reflect.
//
// Takes flags ([]string) which are the build flags.
//
// Returns bool which is true when one does.
func hasModuleFileFlag(flags []string) bool {
	return slices.ContainsFunc(flags, func(flag string) bool { return strings.HasPrefix(flag, moduleFileFlag) })
}
