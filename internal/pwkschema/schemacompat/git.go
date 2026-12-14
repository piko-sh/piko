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

package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"path/filepath"
	"strings"
)

const (
	// maxListingBytes limits the listing of all paths at the base revision to 64 MiB.
	maxListingBytes = 64 << 20
)

var (
	// errOutputTooLarge reports git output larger than the allowed size.
	errOutputTooLarge = errors.New("git output exceeds the size limit")

	// errInvalidRoot reports a repository root that is not an absolute path.
	errInvalidRoot = errors.New("repository root must be an absolute path")

	// errInvalidRevision reports a revision that is empty or could be read as an option.
	errInvalidRevision = errors.New("revision must not be empty or start with a dash")
)

// gitSource reads files from a base revision with the git command.
type gitSource struct {
	// root is the repository root that git runs in.
	root string

	// base is the Git revision to read.
	base string
}

// newGitSource creates a reader for a Git revision.
//
// Takes root (string) which is the repository root.
// Takes base (string) which identifies the revision to read.
//
// Returns baseSource which reads the revision with git.
func newGitSource(root, base string) baseSource {
	return &gitSource{root: root, base: base}
}

// ReadFile returns the content of a file at the base revision.
//
// Takes name (string) which is the slash-separated repository path.
// Takes maxBytes (int64) which limits the file size in bytes.
//
// Returns []byte which is the file content.
// Returns error which wraps a Git failure or errOutputTooLarge for an oversized file.
func (g *gitSource) ReadFile(ctx context.Context, name string, maxBytes int64) ([]byte, error) {
	if !validSchemaPath(name) {
		return nil, fmt.Errorf("%w: %q", errInvalidPath, name)
	}
	return g.output(ctx, maxBytes, "show", "--end-of-options", g.base+":"+name)
}

// ListSchemaFiles returns the paths of every schema file at the base revision.
//
// Returns []string which holds slash-separated repository paths.
// Returns error which wraps a Git failure or errOutputTooLarge for an oversized listing.
func (g *gitSource) ListSchemaFiles(ctx context.Context) ([]string, error) {
	listing, err := g.output(ctx, maxListingBytes, "ls-tree", "-r", "-z", "--name-only", "--end-of-options", g.base)
	if err != nil {
		return nil, err
	}
	var names []string
	for name := range bytes.SplitSeq(listing, []byte{0}) {
		if text := string(name); strings.HasSuffix(text, schemaExtension) {
			names = append(names, text)
		}
	}
	return names, nil
}

// validate checks that the repository root is absolute and the revision cannot be read
// as an option, so neither can change what the git command does.
//
// Returns error which wraps errInvalidRoot or errInvalidRevision.
func (g *gitSource) validate() error {
	if !filepath.IsAbs(g.root) {
		return fmt.Errorf("%w: %q", errInvalidRoot, g.root)
	}
	if g.base == "" || strings.HasPrefix(g.base, "-") {
		return fmt.Errorf("%w: %q", errInvalidRevision, g.base)
	}
	return nil
}

// output runs git in the repository root and rejects responses over the byte limit.
//
// A validation failure stops git from running. A read failure takes precedence over a
// command failure. Both take precedence over the size limit.
//
// Takes maxBytes (int64) which limits the size of standard output in bytes.
// Takes arguments (...string) which start with the git subcommand.
//
// Returns []byte which holds standard output, or nil on error.
// Returns error which wraps a validation, read or command failure, or errOutputTooLarge.
func (g *gitSource) output(ctx context.Context, maxBytes int64, arguments ...string) ([]byte, error) {
	if err := g.validate(); err != nil {
		return nil, err
	}
	subcommand := arguments[0]
	//nolint:gosec // G204: Only validated revisions and paths vary in the git arguments.
	command := exec.CommandContext(ctx, "git", arguments...)
	command.Dir = g.root
	var stderr bytes.Buffer
	command.Stderr = &stderr
	stdout, err := command.StdoutPipe()
	if err != nil {
		return nil, fmt.Errorf("git %s: %w", subcommand, err)
	}
	if err := command.Start(); err != nil {
		return nil, fmt.Errorf("git %s: %w", subcommand, err)
	}
	content, readErr := io.ReadAll(io.LimitReader(stdout, maxBytes+1))
	tooLarge := int64(len(content)) > maxBytes
	if tooLarge {
		_, _ = io.Copy(io.Discard, stdout)
	}
	waitErr := command.Wait()
	switch {
	case readErr != nil:
		return nil, fmt.Errorf("git %s: %w", subcommand, readErr)
	case waitErr != nil:
		return nil, fmt.Errorf("git %s: %w: %s", subcommand, waitErr, strings.TrimSpace(stderr.String()))
	case tooLarge:
		return nil, fmt.Errorf("git %s: %w of %d bytes", subcommand, errOutputTooLarge, maxBytes)
	}
	return content, nil
}
