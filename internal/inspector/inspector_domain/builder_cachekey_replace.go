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
	"context"
	"fmt"
	"hash"
	"io/fs"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/mod/modfile"
	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/safedisk"
)

const (
	// goModFileName is the module file name.
	goModFileName = "go.mod"

	// goSumFileName is the module checksum file name.
	goSumFileName = "go.sum"
)

// replaceTargetWalk carries one fingerprint's walk state across its replace targets.
type replaceTargetWalk struct {
	// hasher receives each relevant file's identity.
	hasher hash.Hash

	// remaining is how many more directory entries may be visited.
	remaining int
}

// hashTarget walks one replace target through a read-only sandbox rooted at it.
//
// Takes target (string) which is the target module directory.
//
// Returns error when the target cannot be walked, the limit is reached or ctx ends.
func (w *replaceTargetWalk) hashTarget(ctx context.Context, target string) error {
	sandbox, err := safedisk.NewSandbox(target, safedisk.ModeReadOnly)
	if isNotExist(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("opening replace target %s: %w", target, err)
	}
	defer func() { _ = sandbox.Close() }()

	err = sandbox.WalkDir(".", func(relativePath string, entry fs.DirEntry, walkErr error) error {
		return w.visit(ctx, sandbox, target, relativePath, entry, walkErr)
	})
	if err != nil {
		return fmt.Errorf("walking replace target %s: %w", target, err)
	}
	return nil
}

// visit handles one walked entry of a replace target.
//
// Takes sandbox (safedisk.Sandbox) which is rooted at the target.
// Takes target (string) which is the target directory, for the recorded identity.
// Takes relativePath (string) which is the entry's slash path inside the target.
// Takes entry (fs.DirEntry) which describes the entry.
// Takes walkErr (error) which is the walk's error for the entry, if any.
//
// Returns error which is fs.SkipDir to prune a directory, or a failure that stops the
// walk.
func (w *replaceTargetWalk) visit(
	ctx context.Context,
	sandbox safedisk.Sandbox,
	target, relativePath string,
	entry fs.DirEntry,
	walkErr error,
) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("fingerprinting replace targets: %w", context.Cause(ctx))
	}
	w.remaining--
	if w.remaining < 0 {
		return ErrReplaceTargetTooLarge
	}
	if walkErr != nil {
		return w.recordUnreadable(ctx, target, relativePath, entry, walkErr)
	}
	if entry.IsDir() {
		if relativePath != "." && skipReplaceTargetDirectory(sandbox, relativePath, entry.Name()) {
			return fs.SkipDir
		}
		return nil
	}
	if !isReplaceTargetSource(entry.Name()) {
		return nil
	}
	info, err := entry.Info()
	if isNotExist(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("reading file info for %s: %w", relativePath, err)
	}
	_, err = fmt.Fprintf(w.hasher, "%s\x1f%d\x1f%d\n", path.Join(filepath.ToSlash(target), relativePath), info.Size(), info.ModTime().UnixNano())
	return err
}

// recordUnreadable includes unreadable entries in the digest and ignores entries removed
// during the walk.
//
// Takes target (string) which is the target directory.
// Takes relativePath (string) which is the entry's path inside the target.
// Takes entry (fs.DirEntry) which identifies the directory entry, or is nil for the root.
// Takes walkErr (error) which is the walk's error.
//
// Returns error which is fs.SkipDir for an unreadable directory, nil otherwise, or a
// failure when the marker cannot be written.
func (w *replaceTargetWalk) recordUnreadable(ctx context.Context, target, relativePath string, entry fs.DirEntry, walkErr error) error {
	if isNotExist(walkErr) {
		return nil
	}
	_, l := logger_domain.From(ctx, log)
	l.Warn("Skipping an unreadable path in a local replace target",
		logger_domain.String("target", target),
		logger_domain.String("path", relativePath),
		logger_domain.Error(walkErr))
	if _, err := fmt.Fprintf(w.hasher, "%s\x1funreadable\n", path.Join(filepath.ToSlash(target), relativePath)); err != nil {
		return fmt.Errorf("recording unreadable path %s: %w", relativePath, err)
	}
	if entry == nil || entry.IsDir() {
		return fs.SkipDir
	}
	return nil
}

// hashLocalReplaceTargets hashes metadata for each local replacement's go.mod and
// non-test Go files.
//
// The digest includes paths, sizes and modification times in stable order. The walk skips
// nested modules, vendor, testdata and hidden or underscore-prefixed directories.
//
// Takes hasher (hash.Hash) which receives the file identities.
// Takes baseDir (string) which is the directory holding go.mod.
// Takes goMod ([]byte) which is go.mod's content, nil when there is none.
// Takes maxEntries (int) which bounds the entries visited across all targets.
//
// Returns error when go.mod cannot be parsed, a target cannot be walked, the limit is
// reached or ctx ends.
func hashLocalReplaceTargets(ctx context.Context, hasher hash.Hash, baseDir string, goMod []byte, maxEntries int) error {
	targets, err := localReplaceTargets(baseDir, goMod)
	if err != nil {
		return err
	}
	walk := &replaceTargetWalk{hasher: hasher, remaining: maxEntries}
	for _, target := range targets {
		if err := walk.hashTarget(ctx, target); err != nil {
			return err
		}
	}
	return nil
}

// skipReplaceTargetDirectory reports whether a directory is outside the replacement
// module's Go packages.
//
// Takes sandbox (safedisk.Sandbox) which is rooted at the target.
// Takes relativePath (string) which is the directory's path inside the target.
// Takes name (string) which is the directory's name.
//
// Returns bool which is true when the directory is pruned.
func skipReplaceTargetDirectory(sandbox safedisk.Sandbox, relativePath, name string) bool {
	if name == "vendor" || name == "testdata" || strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_") {
		return true
	}
	_, err := sandbox.Stat(path.Join(relativePath, goModFileName))
	return err == nil
}

// isReplaceTargetSource reports whether a file is go.mod or a non-test Go source.
//
// Takes name (string) which is the file name.
//
// Returns bool which is true for those files.
func isReplaceTargetSource(name string) bool {
	return name == goModFileName || (strings.HasSuffix(name, ".go") && !strings.HasSuffix(name, "_test.go"))
}

// localReplaceTargets lists local replacement directories in sorted absolute-path order.
//
// Reading directives from the syntax tree tolerates unrelated, unfamiliar go.mod
// directives.
//
// Takes baseDir (string) which is the directory holding go.mod.
// Takes goMod ([]byte) which is go.mod's content, nil when there is none.
//
// Returns []string which holds the target directories.
// Returns error when go.mod cannot be parsed.
func localReplaceTargets(baseDir string, goMod []byte) ([]string, error) {
	if goMod == nil {
		return nil, nil
	}
	goModPath := filepath.Join(baseDir, goModFileName)
	file, err := modfile.ParseLax(goModPath, goMod, nil)
	if err != nil {
		return nil, fmt.Errorf("parsing %s: %w", goModPath, err)
	}

	var targets []string
	for _, line := range replaceLines(file.Syntax) {
		target, ok := localReplaceTarget(line.Token)
		if !ok {
			continue
		}
		if !filepath.IsAbs(target) {
			target = filepath.Join(baseDir, target)
		}
		targets = append(targets, filepath.Clean(target))
	}
	slices.Sort(targets)
	return slices.Compact(targets), nil
}

// readDependencyFile reads a module file from a directory through a read-only sandbox.
//
// Takes baseDir (string) which is the directory holding the file.
// Takes name (string) which is the file name.
// Takes factory (safedisk.Factory) which creates the sandbox, or is nil to use a sandbox
// rooted at baseDir.
//
// Returns []byte which is the content, nil when the file does not exist.
// Returns error when the sandbox cannot be opened or the file cannot be read.
func readDependencyFile(baseDir, name string, factory safedisk.Factory) ([]byte, error) {
	var sandbox safedisk.Sandbox
	var err error
	if factory != nil {
		sandbox, err = factory.Create("module files", baseDir, safedisk.ModeReadOnly)
	} else {
		sandbox, err = safedisk.NewSandbox(baseDir, safedisk.ModeReadOnly)
	}
	if isNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("opening sandbox for %s: %w", baseDir, err)
	}
	defer func() { _ = sandbox.Close() }()

	content, err := sandbox.ReadFile(name)
	if isNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", name, err)
	}
	return content, nil
}

// replaceLines returns every replace statement of a go.mod syntax tree, single-line and
// block form alike, with the replace keyword removed.
//
// Takes syntax (*modfile.FileSyntax) which provides the parsed go.mod directives, or is
// nil when none are available.
//
// Returns []*modfile.Line which holds one line per replacement.
func replaceLines(syntax *modfile.FileSyntax) []*modfile.Line {
	if syntax == nil {
		return nil
	}
	var lines []*modfile.Line
	for _, statement := range syntax.Stmt {
		switch typed := statement.(type) {
		case *modfile.Line:
			if len(typed.Token) > 1 && typed.Token[0] == "replace" {
				lines = append(lines, &modfile.Line{Token: typed.Token[1:]})
			}
		case *modfile.LineBlock:
			if len(typed.Token) == 1 && typed.Token[0] == "replace" {
				lines = append(lines, typed.Line...)
			}
		}
	}
	return lines
}

// localReplaceTarget returns the directory a replacement points at when it is a local
// path, as in "old [version] => ../dir" or "old => /abs/dir".
//
// Takes tokens ([]string) which are the replacement's tokens without the replace keyword.
//
// Returns string which is the target path, unquoted.
// Returns bool which is false for a module replacement or a malformed line.
func localReplaceTarget(tokens []string) (string, bool) {
	arrow := slices.Index(tokens, "=>")
	if arrow < 0 || arrow+1 >= len(tokens) || len(tokens) > arrow+2 {
		return "", false
	}
	target := tokens[arrow+1]
	if unquoted, err := strconv.Unquote(target); err == nil {
		target = unquoted
	}
	if !strings.HasPrefix(target, ".") && !filepath.IsAbs(target) {
		return "", false
	}
	return target, true
}
