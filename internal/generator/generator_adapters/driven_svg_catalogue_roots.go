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
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"piko.sh/piko/internal/logger/logger_domain"
)

const (
	// svgOutsideRootsExampleLimit caps the number of paths in the outside-root warning.
	svgOutsideRootsExampleLimit = 5

	// svgOutsideRootsHint tells the developer how to bring an SVG back into the build-time
	// catalogue.
	svgOutsideRootsHint = "a dynamic piko:svg :src that names one is not inlined at build time and falls back to " +
		"a runtime lookup, which in a production build only finds SVGs under the asset and component source " +
		"directories; add their directories with WithSVGProjectRoots (PIKO_SVG_PROJECT_ROOTS)"

	// svgOutsideRootsListSeparator joins file paths in the summary log attributes.
	svgOutsideRootsListSeparator = ","
)

var (
	// errSVGProjectRootOutsideSandbox reports an SVG project root that is absolute or climbs
	// out of the project with "..".
	errSVGProjectRootOutsideSandbox = errors.New("svg project root must be a relative path inside the project")

	// errStopOutsideRootsWalk stops the scan for SVGs outside the project roots once it has
	// found as many as the project catalogue may hold.
	errStopOutsideRootsWalk = errors.New("stop outside roots svg walk")
)

// warnAboutSVGsOutsideRootsOnce warns, on the first project catalogue load of this
// adapter, about the SVG files that lie outside the configured project roots. Nothing is
// scanned when no roots are configured, because the whole project is then catalogued.
func (a *SVGCatalogueAdapter) warnAboutSVGsOutsideRootsOnce(ctx context.Context) {
	if a.outsideRootsScan == nil || len(a.projectRoots) == 0 {
		return
	}
	a.outsideRootsScan.Do(func() {
		a.warnAboutSVGsOutsideRoots(ctx)
	})
}

// warnAboutSVGsOutsideRoots lists previously unreported SVG paths outside project roots.
//
// The scan reads directory entries without opening SVG files. The warning gives a lower
// bound when the scan reaches its file limit. Debug output lists every reported path.
func (a *SVGCatalogueAdapter) warnAboutSVGsOutsideRoots(ctx context.Context) {
	ctx, l := logger_domain.From(ctx, log)
	files, truncated, err := a.collectSVGsOutsideRoots(ctx)
	if err != nil {
		l.Debug(ctx, "Could not list the SVGs outside the SVG project roots", logger_domain.Error(err))
		return
	}
	unreported := make([]string, 0, len(files))
	for _, file := range files {
		if a.outsideRootsWarnings.firstTime(file) {
			unreported = append(unreported, file)
		}
	}
	if len(unreported) == 0 {
		return
	}
	roots := strings.Join(a.projectRoots, svgOutsideRootsListSeparator)
	l.Warn(ctx, "SVGs are outside the scanned SVG project roots; "+svgOutsideRootsHint,
		logger_domain.Int("count", len(unreported)),
		logger_domain.Bool("count_is_lower_bound", truncated),
		logger_domain.String("examples", summariseOutsideRootsExamples(unreported)),
		logger_domain.String("svg_project_roots", roots))
	l.Debug(ctx, "SVGs outside the scanned SVG project roots",
		logger_domain.String("files", strings.Join(unreported, svgOutsideRootsListSeparator)),
		logger_domain.String("svg_project_roots", roots))
}

// collectSVGsOutsideRoots lists the SVG files a src could resolve to that the project
// catalogue does not scan.
//
// Only the source directories a src can resolve into (the asset and component source
// directories and the module's lib, as set by WithSVGSourceDirectories) are walked, and
// one that is a project root or lies inside one is skipped. Hidden directories, the
// project roots and known non-source directories (build output, VCS, vendored packages
// and test fixtures) are not entered. The walk stops once it has found maxProjectSVGs
// files.
//
// Returns []string which lists the files in sorted order.
// Returns bool which is true when the walk stopped at the cap, so more files may exist.
// Returns error which reports a walk failure.
func (a *SVGCatalogueAdapter) collectSVGsOutsideRoots(ctx context.Context) ([]string, bool, error) {
	limit := a.maxProjectSVGs
	if limit <= 0 {
		limit = defaultSVGMaxProjectSVGs
	}
	var files []string
	truncated := false
	for _, directory := range a.sourceDirectories {
		if truncated {
			break
		}
		if a.isWithinProjectRoot(directory) {
			continue
		}
		walkErr := a.sandbox.WalkDir(directory, func(entryPath string, entry fs.DirEntry, inErr error) error {
			return a.visitOutsideRootsEntry(ctx, directory, entryPath, entry, inErr, limit, &files)
		})
		if errors.Is(walkErr, errStopOutsideRootsWalk) {
			truncated = true
			continue
		}
		if walkErr != nil && !errors.Is(walkErr, fs.ErrNotExist) {
			return nil, false, fmt.Errorf("listing svgs under %q: %w", directory, walkErr)
		}
	}
	slices.Sort(files)
	return slices.Compact(files), truncated, nil
}

// visitOutsideRootsEntry records SVG files and skips excluded subdirectories.
//
// Takes directory (string) which names the source directory being walked.
// Takes entryPath (string) which names the current entry.
// Takes entry (fs.DirEntry) which describes the current entry.
// Takes inErr (error) which reports a failure visiting the entry.
// Takes limit (int) which caps the number of files recorded.
// Takes files (*[]string) which receives sandbox-relative SVG paths.
//
// Returns error which is fs.SkipDir for an excluded subdirectory, errStopOutsideRootsWalk
// at the file limit, the context's cause on cancellation, or inErr.
func (a *SVGCatalogueAdapter) visitOutsideRootsEntry(
	ctx context.Context,
	directory string,
	entryPath string,
	entry fs.DirEntry,
	inErr error,
	limit int,
	files *[]string,
) error {
	if ctx.Err() != nil {
		return context.Cause(ctx)
	}
	if inErr != nil {
		return inErr
	}
	relativePath := strings.TrimPrefix(filepath.ToSlash(entryPath), "./")
	if entry.IsDir() {
		if relativePath != directory && (isOutsideRootsSkippedDir(entry.Name()) || a.isWithinProjectRoot(relativePath)) {
			return fs.SkipDir
		}
		return nil
	}
	if !isSVGFilename(entry.Name()) {
		return nil
	}
	if len(*files) >= limit {
		return errStopOutsideRootsWalk
	}
	*files = append(*files, relativePath)
	return nil
}

// warnAboutMissingProjectRoot warns, once per adapter, that a configured project root
// does not exist. Nothing is logged when no roots are configured, because the whole
// project is then scanned.
//
// Takes root (string) which is the missing root.
func (a *SVGCatalogueAdapter) warnAboutMissingProjectRoot(ctx context.Context, root string) {
	if len(a.projectRoots) == 0 || !a.missingRootWarnings.firstTime(root) {
		return
	}
	ctx, l := logger_domain.From(ctx, log)
	l.Warn(ctx, "A configured SVG project root does not exist, so no SVGs are catalogued from it",
		logger_domain.String("svg_project_root", root))
}

// isWithinProjectRoot reports whether a sandbox-relative directory is a project root or
// lies inside one.
//
// Takes directory (string) which is the slash-separated sandbox-relative path.
//
// Returns bool which is true when the project catalogue already scans the directory.
func (a *SVGCatalogueAdapter) isWithinProjectRoot(directory string) bool {
	for _, root := range a.projectRoots {
		if directory == root || strings.HasPrefix(directory, root+"/") {
			return true
		}
	}
	return false
}

// isOutsideRootsSkippedDir checks whether the SVG scan excludes a directory by name.
//
// Takes name (string) which is the directory's base name.
//
// Returns bool which is true for hidden directories or excluded trees such as vendor and
// testdata.
func isOutsideRootsSkippedDir(name string) bool {
	if strings.HasPrefix(name, ".") || shouldSkipProjectSVGDir(name) {
		return true
	}
	switch name {
	case "vendor", "testdata":
		return true
	default:
		return false
	}
}

// summariseOutsideRootsExamples names the first few files and says how many more there
// are.
//
// Takes files ([]string) which lists the files, in order.
//
// Returns string which joins up to svgOutsideRootsExampleLimit files and, when there are
// more, ends with "and N more".
func summariseOutsideRootsExamples(files []string) string {
	examples := strings.Join(files[:min(len(files), svgOutsideRootsExampleLimit)], svgOutsideRootsListSeparator)
	if remaining := len(files) - svgOutsideRootsExampleLimit; remaining > 0 {
		return examples + " and " + strconv.Itoa(remaining) + " more"
	}
	return examples
}

// WithSVGProjectRoots limits the whole-project SVG catalogue scan to the given
// sandbox-relative directories, such as the project's asset source directory, so SVGs
// elsewhere in the tree (fixtures, documentation, vendored packages) are not embedded.
//
// Each root is cleaned. Empty or blank roots are ignored, repeated roots are kept once,
// and a root inside another root is dropped because the outer root already covers it.
// With no roots the whole project is scanned. An absolute root, or one that climbs out of
// the project with "..", makes NewSVGCatalogueAdapter fail.
//
// Takes roots (...string) which lists the directories to scan.
//
// Returns SVGCatalogueOption which applies the setting.
func WithSVGProjectRoots(roots ...string) SVGCatalogueOption {
	return func(adapter *SVGCatalogueAdapter) {
		cleanedRoots := make([]string, 0, len(roots))
		for _, root := range roots {
			cleaned, err := cleanSVGProjectRoot(root)
			if err != nil {
				adapter.optionErr = errors.Join(adapter.optionErr, err)
				continue
			}
			if cleaned != "" {
				cleanedRoots = append(cleanedRoots, cleaned)
			}
		}
		adapter.projectRoots = outermostSVGProjectRoots(cleanedRoots)
	}
}

// cleanSVGProjectRoot turns one configured project root into a slash-separated path
// relative to the project.
//
// Takes root (string) which is the configured root.
//
// Returns string which is the cleaned root, or empty when root names the project itself
// or is blank.
// Returns error which wraps errSVGProjectRootOutsideSandbox when root is absolute or
// climbs out of the project.
func cleanSVGProjectRoot(root string) (string, error) {
	trimmed := strings.TrimSpace(root)
	if trimmed == "" {
		return "", nil
	}
	slashed := filepath.ToSlash(trimmed)
	if filepath.IsAbs(trimmed) || strings.HasPrefix(slashed, "/") {
		return "", fmt.Errorf("svg project root %q: %w", root, errSVGProjectRootOutsideSandbox)
	}
	cleaned := path.Clean(slashed)
	if cleaned == svgParentSegment || strings.HasPrefix(cleaned, svgParentSegment+"/") {
		return "", fmt.Errorf("svg project root %q: %w", root, errSVGProjectRootOutsideSandbox)
	}
	if cleaned == "." {
		return "", nil
	}
	return cleaned, nil
}

// outermostSVGProjectRoots sorts and de-duplicates roots and drops each root that lies
// inside another, so no directory is scanned twice.
//
// Takes roots ([]string) which are cleaned, slash-separated relative roots.
//
// Returns []string which holds the remaining roots in sorted order.
func outermostSVGProjectRoots(roots []string) []string {
	sorted := slices.Compact(slices.Sorted(slices.Values(roots)))
	outermost := make([]string, 0, len(sorted))
	for _, root := range sorted {
		insideAnother := slices.ContainsFunc(sorted, func(other string) bool {
			return strings.HasPrefix(root, other+"/")
		})
		if !insideAnother {
			outermost = append(outermost, root)
		}
	}
	return outermost
}
