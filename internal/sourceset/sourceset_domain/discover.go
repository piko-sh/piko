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

package sourceset_domain

import (
	"context"
	"errors"
	"fmt"
	"io/fs"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/sourceset/sourceset_dto"
)

// Discoverer finds a project's entry points by walking its source tree and classifying
// every file.
type Discoverer struct {
	// classifier decides each file's entry point.
	classifier *Classifier

	// tree reads the source tree.
	tree SourceTreePort

	// maxEntries bounds how many walked entries one discovery visits.
	maxEntries int
}

const (
	// defaultMaxDiscoveryEntries limits the number of entries visited during source
	// discovery.
	defaultMaxDiscoveryEntries = 1_000_000
)

var (
	// errTooManySourceEntries reports that discovery exceeded its directory entry limit.
	errTooManySourceEntries = errors.New("source tree has more entries than the discovery limit")
)

// NewDiscoverer creates a discoverer.
//
// Takes classifier (*Classifier) which decides each file's entry point.
// Takes tree (SourceTreePort) which reads the source tree.
// Takes options (...DiscovererOption) which adjust its limits.
//
// Returns *Discoverer which discovers entry points.
func NewDiscoverer(classifier *Classifier, tree SourceTreePort, options ...DiscovererOption) *Discoverer {
	discoverer := &Discoverer{classifier: classifier, tree: tree, maxEntries: defaultMaxDiscoveryEntries}
	for _, option := range options {
		option(discoverer)
	}
	return discoverer
}

// DiscovererOption configures a Discoverer.
type DiscovererOption func(*Discoverer)

// walkPolicy names how one discovery operation treats missing directories and walk
// errors.
type walkPolicy struct {
	// onMissingPages handles a missing pages directory, which discovery skips when the
	// callback is nil.
	onMissingPages func(ctx context.Context, absDir string) error

	// onWalkError handles an unreadable entry, which discovery skips when the callback is
	// nil.
	onWalkError func(ctx context.Context, relPath string, err error) error

	// onStatError handles a directory lookup failure, which discovery skips when the
	// callback is nil.
	onStatError func(ctx context.Context, relDir string, err error) error

	// onMisnamed handles an invalid error-page name, defaulting to the classifier's error.
	onMisnamed func(ctx context.Context, relPath string, err error) error
}

// discover walks every entry-point directory in classification order and collects the
// entry points.
//
// Takes policy (walkPolicy) which decides how missing directories and walk errors are
// treated.
//
// Returns []annotator_dto.EntryPoint which lists discovered entry points in walk order.
// Returns error when the policy rejects an entry, the walk fails or exceeds its entry
// limit, or discovery is cancelled.
func (d *Discoverer) discover(ctx context.Context, policy walkPolicy) ([]annotator_dto.EntryPoint, error) {
	var entryPoints []annotator_dto.EntryPoint
	remaining := d.maxEntries
	for _, rule := range d.classifier.rules {
		exists, err := d.dirExists(ctx, rule, policy)
		if err != nil {
			return nil, err
		}
		if !exists {
			continue
		}
		found, err := d.walkDir(ctx, rule.dir, policy, &remaining)
		if err != nil {
			return nil, err
		}
		entryPoints = append(entryPoints, found...)
	}
	return entryPoints, nil
}

// dirExists checks a configured directory and applies the discovery policy if the path is
// missing or inaccessible.
//
// Takes rule (kindRule) which names the directory.
// Takes policy (walkPolicy) which decides what a missing pages directory means.
//
// Returns bool which is true when the directory exists.
// Returns error when the policy rejects a missing pages directory or an unreadable one.
func (d *Discoverer) dirExists(ctx context.Context, rule kindRule, policy walkPolicy) (bool, error) {
	_, err := d.tree.Stat(rule.dir)
	switch {
	case err == nil:
		return true, nil
	case errors.Is(err, fs.ErrNotExist):
		if rule.kind == sourceset_dto.KindPage && policy.onMissingPages != nil {
			return false, policy.onMissingPages(ctx, d.absDir(rule.dir))
		}
		return false, nil
	case policy.onStatError != nil:
		return false, policy.onStatError(ctx, rule.dir, err)
	default:
		return false, nil
	}
}

// walkDir collects the entry points of one directory.
//
// Takes dir (string) which is the directory relative to the project root.
// Takes policy (walkPolicy) which decides what a walk error means.
// Takes remaining (*int) which counts down the entries the discovery may still visit.
//
// Returns []annotator_dto.EntryPoint which lists the directory's entry points.
// Returns error when the walk fails, the policy rejects a path, cancellation is observed
// or another entry would exceed the limit.
func (d *Discoverer) walkDir(ctx context.Context, dir string, policy walkPolicy, remaining *int) ([]annotator_dto.EntryPoint, error) {
	var found []annotator_dto.EntryPoint
	err := d.tree.WalkDir(dir, func(relPath string, entry fs.DirEntry, walkErr error) error {
		if *remaining <= 0 {
			return fmt.Errorf("%w (%d)", errTooManySourceEntries, d.maxEntries)
		}
		*remaining--
		entryPoint, ok, err := d.visit(ctx, policy, relPath, entry, walkErr)
		if ok {
			found = append(found, entryPoint)
		}
		return err
	})
	if err != nil {
		return nil, fmt.Errorf("discovering entry points in %q: %w", dir, err)
	}
	return found, nil
}

// visit classifies one walked path.
//
// Takes policy (walkPolicy) which decides what a walk error or misnamed file means.
// Takes relPath (string) which is the walked path.
// Takes entry (fs.DirEntry) which describes it.
// Takes walkErr (error) which is the walk's error for the path, if any.
//
// Returns annotator_dto.EntryPoint which is the path's entry point.
// Returns bool which is true when the path is an entry point.
// Returns error which stops the walk.
func (d *Discoverer) visit(
	ctx context.Context,
	policy walkPolicy,
	relPath string,
	entry fs.DirEntry,
	walkErr error,
) (annotator_dto.EntryPoint, bool, error) {
	if err := ctx.Err(); err != nil {
		return annotator_dto.EntryPoint{}, false, fmt.Errorf("context cancelled during directory walk: %w", err)
	}
	if walkErr != nil {
		if policy.onWalkError == nil {
			return annotator_dto.EntryPoint{}, false, nil
		}
		return annotator_dto.EntryPoint{}, false, policy.onWalkError(ctx, relPath, walkErr)
	}
	if entry.IsDir() {
		return annotator_dto.EntryPoint{}, false, nil
	}
	entryPoint, _, ok, err := d.classifier.Classify(relPath)
	if err != nil {
		if policy.onMisnamed == nil {
			return annotator_dto.EntryPoint{}, false, err
		}
		return annotator_dto.EntryPoint{}, false, policy.onMisnamed(ctx, relPath, err)
	}
	return entryPoint, ok, nil
}

// absDir returns a layout directory as an absolute-looking path for messages.
//
// Takes dir (string) which is the directory relative to the project root.
//
// Returns string which is the directory joined to the project root.
func (d *Discoverer) absDir(dir string) string {
	base := d.classifier.layout.BaseDir
	if base == "" {
		return dir
	}
	return base + "/" + dir
}

// WithMaxDiscoveryEntries limits the number of entries visited per discovery. Nonpositive
// limits use the default of 1,000,000.
//
// Takes limit (int) which is the most entries visited.
//
// Returns DiscovererOption which applies it.
func WithMaxDiscoveryEntries(limit int) DiscovererOption {
	return func(d *Discoverer) {
		if limit > 0 {
			d.maxEntries = limit
		}
	}
}
