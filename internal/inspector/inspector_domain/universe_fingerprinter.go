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
	"path/filepath"
	"sync/atomic"

	"github.com/cespare/xxhash/v2"
	"piko.sh/piko/internal/inspector/inspector_dto"
	"piko.sh/safedisk"
)

var (
	// errExternalKeyUnstable reports module files that changed between computing the
	// universe key and reading the external key back from the memo.
	errExternalKeyUnstable = errors.New("module files changed while computing the external type universe key")
)

// UniverseFingerprinterStats counts a fingerprinter's work.
type UniverseFingerprinterStats struct {
	// Computations counts full computations, each reading module files and possibly probing
	// the toolchain.
	Computations int64

	// MemoHits counts requests answered from the memo with stats and a stat walk only.
	MemoHits int64

	// ReplaceWalks counts stat walks of the local replace targets.
	ReplaceWalks int64

	// ClosureRechecks counts grown replace closures confirmed by re-reading only the newly
	// recorded directories against the walk that computed the key.
	ClosureRechecks int64
}

// UniverseFingerprinter computes and caches module fingerprints from module files, loader
// settings, toolchain, build environment and local replacement sources.
//
// A matching watch version can replace a directory walk for the replacement roots and
// loaded packages. Newly discovered replacement directories must be verified before their
// changes can be tracked by version. Multiple callers may share the fingerprinter.
type UniverseFingerprinter struct {
	// factory opens module files through a sandbox, or is nil for one rooted at the module.
	factory safedisk.Factory

	// probe reports the toolchain the loader resolves per module.
	probe *toolchainProbe

	// memo holds the last fingerprint per module root.
	memo *universeFingerprintMemo

	// closures holds each module root's replace closure.
	closures *replaceClosures

	// settings holds the walk limits.
	settings fingerprintOptions

	// computations counts full computations.
	computations atomic.Int64

	// memoHits counts memo hits.
	memoHits atomic.Int64

	// replaceWalks counts replace-target stat walks.
	replaceWalks atomic.Int64

	// closureRechecks counts grown closures confirmed without a walk.
	closureRechecks atomic.Int64
}

// NewUniverseFingerprinter creates a fingerprinter.
//
// Takes factory (safedisk.Factory) which opens module files through a sandbox, or is nil
// to use a sandbox rooted at each module.
// Takes options (...FingerprintOption) which adjust the walk limits.
//
// Returns *UniverseFingerprinter which is ready for use.
func NewUniverseFingerprinter(factory safedisk.Factory, options ...FingerprintOption) *UniverseFingerprinter {
	settings := fingerprintOptions{replaceVersions: nil, maxReplaceTargetEntries: defaultMaxReplaceTargetEntries}
	for _, option := range options {
		option(&settings)
	}
	return &UniverseFingerprinter{
		factory:         factory,
		probe:           newToolchainProbe(),
		memo:            newUniverseFingerprintMemo(),
		closures:        newReplaceClosures(),
		computations:    atomic.Int64{},
		memoHits:        atomic.Int64{},
		replaceWalks:    atomic.Int64{},
		closureRechecks: atomic.Int64{},
		settings:        settings,
	}
}

// UniverseKey returns the type universe key of the module a configuration loads.
//
// Takes config (inspector_dto.Config) which is the loader configuration from the single
// configuration producer.
//
// Returns inspector_dto.UniverseKey which identifies the module's type universe.
// Returns error when a module file cannot be read, a replace target cannot be walked, the
// entry limit is reached, the toolchain cannot be probed or ctx ends.
func (f *UniverseFingerprinter) UniverseKey(ctx context.Context, config inspector_dto.Config) (inspector_dto.UniverseKey, error) {
	stamp, err := f.stampOf(config)
	if err != nil {
		return inspector_dto.UniverseKey{}, err
	}
	if entry, ok := f.memo.lookup(config.BaseDir, stamp); ok {
		if f.replaceTargetsUnchanged(config.BaseDir, entry) {
			f.memoHits.Add(1)
			return inspector_dto.UniverseKey{ModuleRoot: config.BaseDir, Fingerprint: entry.fingerprint}, nil
		}
		trust := f.takeReplaceTrust(ctx, config.BaseDir, entry.replaceTargets)
		replaceDigest, err := f.replaceDigest(ctx, entry.replaceTargets)
		if err != nil {
			return inspector_dto.UniverseKey{}, err
		}
		if replaceDigest == entry.replaceDigest {
			f.memo.trust(config.BaseDir, entry, trust)
			f.memoHits.Add(1)
			return inspector_dto.UniverseKey{ModuleRoot: config.BaseDir, Fingerprint: entry.fingerprint}, nil
		}
	}

	f.computations.Add(1)
	entry, err := f.compute(ctx, config, stamp)
	if err != nil {
		return inspector_dto.UniverseKey{}, err
	}
	f.memo.store(config.BaseDir, entry)
	return inspector_dto.UniverseKey{ModuleRoot: config.BaseDir, Fingerprint: entry.fingerprint}, nil
}

// Stats returns the fingerprinter's counters.
//
// Returns UniverseFingerprinterStats which holds the counts so far.
func (f *UniverseFingerprinter) Stats() UniverseFingerprinterStats {
	return UniverseFingerprinterStats{
		Computations:    f.computations.Load(),
		MemoHits:        f.memoHits.Load(),
		ReplaceWalks:    f.replaceWalks.Load(),
		ClosureRechecks: f.closureRechecks.Load(),
	}
}

// sessionChanges returns the replace-target port when its watcher can name the files it
// reported changed.
//
// Returns watchedChanges which is nil when the watcher cannot.
func (f *UniverseFingerprinter) sessionChanges() watchedChanges {
	if f == nil {
		return nil
	}
	journal, ok := f.settings.replaceVersions.(watchedChanges)
	if !ok {
		return nil
	}
	return journal
}

// externalKey fingerprints all universe inputs except local replacement sources. Changes
// to those sources leave external packages reusable.
//
// Takes config (inspector_dto.Config) which is the loader configuration.
//
// Returns string which is the external fingerprint.
// Returns []string which lists the local replacements from go.mod in a shared, read-only
// slice.
// Returns error when the module files cannot be read or the toolchain probe fails.
func (f *UniverseFingerprinter) externalKey(ctx context.Context, config inspector_dto.Config) (string, []string, error) {
	stamp, err := f.stampOf(config)
	if err != nil {
		return "", nil, err
	}
	if entry, ok := f.memo.lookup(config.BaseDir, stamp); ok {
		return entry.externalFingerprint, entry.replaceTargets, nil
	}
	if _, err := f.UniverseKey(ctx, config); err != nil {
		return "", nil, err
	}
	entry, ok := f.memo.lookup(config.BaseDir, stamp)
	if !ok {
		return "", nil, errExternalKeyUnstable
	}
	return entry.externalFingerprint, entry.replaceTargets, nil
}

// compute reads the module files, probes the toolchain and hashes every universe input.
//
// Takes config (inspector_dto.Config) which is the loader configuration.
// Takes stamp (string) which is the memo stamp taken before the reads.
//
// Returns universeMemoEntry which holds the fingerprint and what validates it.
// Returns error when an input cannot be read or hashed.
func (f *UniverseFingerprinter) compute(ctx context.Context, config inspector_dto.Config, stamp string) (universeMemoEntry, error) {
	goMod, err := readDependencyFile(config.BaseDir, goModFileName, f.factory)
	if err != nil {
		return universeMemoEntry{}, fmt.Errorf("reading go.mod: %w", err)
	}
	goSum, err := readDependencyFile(config.BaseDir, goSumFileName, f.factory)
	if err != nil {
		return universeMemoEntry{}, fmt.Errorf("reading go.sum: %w", err)
	}
	vendorManifest, err := readDependencyFile(config.BaseDir, filepath.FromSlash(vendorManifestPath), f.factory)
	if err != nil {
		return universeMemoEntry{}, fmt.Errorf("reading %s: %w", vendorManifestPath, err)
	}
	targets, err := localReplaceTargets(config.BaseDir, goMod)
	if err != nil {
		return universeMemoEntry{}, fmt.Errorf("resolving local replace targets: %w", err)
	}
	trust := f.takeReplaceTrust(ctx, config.BaseDir, targets)
	replaceDigest, directoryDigests, err := f.replaceDigestByDirectory(ctx, targets)
	if err != nil {
		return universeMemoEntry{}, err
	}
	toolchain, err := f.probe.identity(ctx, config, goMod)
	if err != nil {
		return universeMemoEntry{}, err
	}

	hasher := xxhash.New()
	if err := hashUniverseInputs(hasher, config, goMod, goSum, toolchain, replaceDigest); err != nil {
		return universeMemoEntry{}, err
	}
	if err := hashVendorManifest(hasher, vendorManifest); err != nil {
		return universeMemoEntry{}, fmt.Errorf("hashing the vendor manifest: %w", err)
	}
	externalHasher := xxhash.New()
	if err := hashExternalUniverseInputs(externalHasher, config, goMod, goSum, toolchain); err != nil {
		return universeMemoEntry{}, err
	}
	if err := hashVendorManifest(externalHasher, vendorManifest); err != nil {
		return universeMemoEntry{}, fmt.Errorf("hashing the vendor manifest: %w", err)
	}
	return universeMemoEntry{
		stamp:               stamp,
		replaceTargets:      targets,
		replaceDigest:       replaceDigest,
		fingerprint:         hex.EncodeToString(hasher.Sum(nil)),
		externalFingerprint: hex.EncodeToString(externalHasher.Sum(nil)),
		directoryDigests:    directoryDigests,
		trust:               trust,
	}, nil
}

// hashUniverseInputs writes the module files, toolchain, environment, flags, loader
// settings, encoder version and replace-target digest into the fingerprint.
//
// Takes hasher (hash.Hash) which receives the inputs.
// Takes config (inspector_dto.Config) which supplies the flags and loader settings.
// Takes goMod ([]byte) which is go.mod, nil when absent.
// Takes goSum ([]byte) which is go.sum, nil when absent.
// Takes toolchain (string) which identifies the loader's toolchain.
// Takes replaceDigest (string) which digests the replace targets' sources.
//
// Returns error when hashing fails.
func hashUniverseInputs(hasher hash.Hash, config inspector_dto.Config, goMod, goSum []byte, toolchain, replaceDigest string) error {
	if err := hashExternalUniverseInputs(hasher, config, goMod, goSum, toolchain); err != nil {
		return err
	}
	if _, err := hasher.Write([]byte("replace\x1f" + replaceDigest)); err != nil {
		return fmt.Errorf("writing the replace target digest to hasher: %w", err)
	}
	return nil
}

// hashExternalUniverseInputs hashes the module files, toolchain, environment, flags,
// loader settings and encoder version used for external packages.
//
// Takes hasher (hash.Hash) which receives the inputs.
// Takes config (inspector_dto.Config) which supplies the flags and loader settings.
// Takes goMod ([]byte) which is go.mod, nil when absent.
// Takes goSum ([]byte) which is go.sum, nil when absent.
// Takes toolchain (string) which identifies the loader's toolchain.
//
// Returns error when hashing fails.
func hashExternalUniverseInputs(hasher hash.Hash, config inspector_dto.Config, goMod, goSum []byte, toolchain string) error {
	if err := hashDependencyContents(hasher, goMod, goSum); err != nil {
		return fmt.Errorf("hashing dependency files: %w", err)
	}
	if _, err := hasher.Write([]byte("toolchain\x1f" + toolchain)); err != nil {
		return fmt.Errorf("writing the toolchain identity to hasher: %w", err)
	}
	if err := hashEnvironmentVariables(hasher); err != nil {
		return fmt.Errorf("hashing environment variables: %w", err)
	}
	if err := hashBuildFlags(hasher, config.BuildFlags); err != nil {
		return fmt.Errorf("hashing build flags: %w", err)
	}
	if err := hashLoaderConfig(hasher, config); err != nil {
		return fmt.Errorf("hashing loader configuration: %w", err)
	}
	return hashEncoderVersion(hasher)
}

// replaceDigest stat-walks the replace targets and digests their sources' identities.
//
// Takes targets ([]string) which are the sorted target directories.
//
// Returns string which is the digest.
// Returns error when a target cannot be walked, the limit is reached or ctx ends.
func (f *UniverseFingerprinter) replaceDigest(ctx context.Context, targets []string) (string, error) {
	if len(targets) > 0 {
		f.replaceWalks.Add(1)
	}
	hasher := xxhash.New()
	if err := hashReplaceTargets(ctx, hasher, targets, f.settings.maxReplaceTargetEntries); err != nil {
		return "", fmt.Errorf("hashing local replace targets: %w", err)
	}
	return hex.EncodeToString(hasher.Sum(nil)), nil
}

// replaceDigestByDirectory stat-walks the replace targets as replaceDigest does and also
// digests each walked directory's own sources.
//
// Takes targets ([]string) which are the sorted target directories.
//
// Returns string which is the digest.
// Returns map[string]uint64 which maps each readable walked directory to its digest.
// Returns error when a target cannot be walked, the limit is reached or ctx ends.
func (f *UniverseFingerprinter) replaceDigestByDirectory(ctx context.Context, targets []string) (string, map[string]uint64, error) {
	if len(targets) > 0 {
		f.replaceWalks.Add(1)
	}
	hasher := xxhash.New()
	directories, err := hashReplaceTargetsByDirectory(ctx, hasher, targets, f.settings.maxReplaceTargetEntries)
	if err != nil {
		return "", nil, fmt.Errorf("hashing local replace targets: %w", err)
	}
	return hex.EncodeToString(hasher.Sum(nil)), directories, nil
}
