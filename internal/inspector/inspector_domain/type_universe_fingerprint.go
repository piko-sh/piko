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
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io/fs"

	"github.com/cespare/xxhash/v2"
	"piko.sh/piko/internal/inspector/inspector_dto"
	"piko.sh/safedisk"
)

const (
	// defaultMaxReplaceTargetEntries bounds how many directory entries one fingerprint
	// visits across all local replace targets.
	defaultMaxReplaceTargetEntries = 250_000
)

var (
	// ErrReplaceTargetTooLarge reports a set of local replace targets with more entries than
	// the fingerprint may visit.
	ErrReplaceTargetTooLarge = errors.New("local replace targets exceed the fingerprint entry limit")
)

// FingerprintOption configures TypeUniverseFingerprint.
type FingerprintOption func(*fingerprintOptions)

// fingerprintOptions holds the fingerprint's limits.
type fingerprintOptions struct {
	// maxReplaceTargetEntries limits how many directory entries the fingerprint can visit
	// across replace targets.
	maxReplaceTargetEntries int
}

// WithMaxReplaceTargetEntries sets how many directory entries the fingerprint may visit
// across all local replace targets before failing with ErrReplaceTargetTooLarge.
//
// Takes limit (int) which bounds the walk. Values below one retain the default.
//
// Returns FingerprintOption which applies the limit.
func WithMaxReplaceTargetEntries(limit int) FingerprintOption {
	return func(options *fingerprintOptions) {
		if limit > 0 {
			options.maxReplaceTargetEntries = limit
		}
	}
}

// TypeUniverseFingerprint hashes external inputs to Go type resolution.
//
// The digest includes the toolchain, build environment, go.mod, go.sum, flags and loader
// settings. Local replacements contribute file paths, sizes and modification times.
//
// Takes config (inspector_dto.Config) which provides the base directory, build flags and
// loader settings.
// Takes factory (safedisk.Factory) which opens module files through a sandbox, defaulting
// to one rooted at the base directory.
// Takes options (...FingerprintOption) which adjust the walk limits.
//
// Returns string which is the hex-encoded digest.
// Returns error when a dependency file cannot be read, a replace target cannot be walked,
// the entry limit is reached or ctx ends.
func TypeUniverseFingerprint(ctx context.Context, config inspector_dto.Config, factory safedisk.Factory, options ...FingerprintOption) (string, error) {
	settings := fingerprintOptions{maxReplaceTargetEntries: defaultMaxReplaceTargetEntries}
	for _, option := range options {
		option(&settings)
	}

	goMod, err := readDependencyFile(config.BaseDir, goModFileName, factory)
	if err != nil {
		return "", fmt.Errorf("reading go.mod: %w", err)
	}
	goSum, err := readDependencyFile(config.BaseDir, goSumFileName, factory)
	if err != nil {
		return "", fmt.Errorf("reading go.sum: %w", err)
	}

	hasher := xxhash.New()
	if err := hashDependencyContents(hasher, goMod, goSum); err != nil {
		return "", fmt.Errorf("hashing dependency files: %w", err)
	}
	if err := hashEnvironmentVariables(hasher); err != nil {
		return "", fmt.Errorf("hashing environment variables: %w", err)
	}
	if err := hashBuildFlags(hasher, config.BuildFlags); err != nil {
		return "", fmt.Errorf("hashing build flags: %w", err)
	}
	if err := hashLoaderConfig(hasher, config); err != nil {
		return "", fmt.Errorf("hashing loader configuration: %w", err)
	}
	if err := hashLocalReplaceTargets(ctx, hasher, config.BaseDir, goMod, settings.maxReplaceTargetEntries); err != nil {
		return "", fmt.Errorf("hashing local replace targets: %w", err)
	}
	return hex.EncodeToString(hasher.Sum(nil)), nil
}

// hashDependencyContents writes go.mod and go.sum, each length-prefixed so an empty or
// missing file cannot shift the other.
//
// Takes hasher (hash.Hash) which receives the contents.
// Takes goMod ([]byte) which is go.mod, nil when missing.
// Takes goSum ([]byte) which is go.sum, nil when missing.
//
// Returns error when writing to the hasher fails.
func hashDependencyContents(hasher hash.Hash, goMod, goSum []byte) error {
	for _, content := range [][]byte{goMod, goSum} {
		if _, err := fmt.Fprintf(hasher, "%d\x1f", len(content)); err != nil {
			return fmt.Errorf("writing dependency file length: %w", err)
		}
		if _, err := hasher.Write(content); err != nil {
			return fmt.Errorf("writing dependency file content: %w", err)
		}
	}
	return nil
}

// isNotExist reports whether err means the file or directory is absent.
//
// Takes err (error) which is the error to classify.
//
// Returns bool which is true for fs.ErrNotExist.
func isNotExist(err error) bool {
	return errors.Is(err, fs.ErrNotExist)
}
