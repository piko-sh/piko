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
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"sync"

	"github.com/cespare/xxhash/v2"
	"piko.sh/piko/internal/inspector/inspector_dto"
	"piko.sh/safedisk"
)

const (
	// maxUniverseMemoEntries bounds how many module roots the memo remembers.
	maxUniverseMemoEntries = 64

	// fingerprintFieldSeparator separates the fields of a fingerprint identity.
	fingerprintFieldSeparator = "\x1f"
)

// universeMemoEntry is one module's memoised fingerprint and what validates it.
type universeMemoEntry struct {
	// directoryDigests records each walked directory's immediate source digest for checking
	// newly watched directories. The map is read-only once stored.
	directoryDigests map[string]uint64

	// stamp hashes the module file metadata, loader settings, environment and Go executable
	// used to validate the fingerprint.
	stamp string

	// replaceDigest is the replace-target stat walk digest at computation time.
	replaceDigest string

	// fingerprint is the memoised universe fingerprint.
	fingerprint string

	// externalFingerprint is the fingerprint without the replace-target digest.
	externalFingerprint string

	// replaceTargets lists the replace targets resolved from go.mod.
	replaceTargets []string

	// trust is the change version that vouches for the replace targets since the last walk
	// that confirmed replaceDigest.
	trust replaceTrust
}

// universeFingerprintMemo remembers the last fingerprint per module root. Entries are
// replaced whole and never mutated.
type universeFingerprintMemo struct {
	// entries holds the memo by module root.
	entries map[string]universeMemoEntry

	// mu guards entries.
	mu sync.Mutex
}

// newUniverseFingerprintMemo creates an empty memo.
//
// Returns *universeFingerprintMemo which is ready for use.
func newUniverseFingerprintMemo() *universeFingerprintMemo {
	return &universeFingerprintMemo{entries: make(map[string]universeMemoEntry), mu: sync.Mutex{}}
}

// lookup returns the module's entry when its stamp matches.
//
// Takes moduleRoot (string) which selects the module.
// Takes stamp (string) which is the current validation stamp.
//
// Returns universeMemoEntry which is the memoised entry.
// Returns bool which is false when there is no entry or the stamp differs.
//
// Concurrency: The memo lock protects fingerprint entries and their trust state.
func (m *universeFingerprintMemo) lookup(moduleRoot, stamp string) (universeMemoEntry, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	entry, ok := m.entries[moduleRoot]
	if !ok || entry.stamp != stamp {
		return universeMemoEntry{}, false
	}
	return entry, true
}

// store records a module's entry, clearing the memo when it is full.
//
// Takes moduleRoot (string) which selects the module.
// Takes entry (universeMemoEntry) which is the new entry.
//
// Concurrency: The memo lock protects fingerprint entries and their trust state.
func (m *universeFingerprintMemo) store(moduleRoot string, entry universeMemoEntry) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, exists := m.entries[moduleRoot]; !exists && len(m.entries) >= maxUniverseMemoEntries {
		clear(m.entries)
	}
	m.entries[moduleRoot] = entry
}

// trust replaces the trust of the module's entry when it still holds the given
// fingerprint and stamp, so a confirming walk never overwrites a newer computation.
//
// Takes moduleRoot (string) which selects the module.
// Takes confirmed (universeMemoEntry) which is the entry the walk confirmed.
// Takes trust (replaceTrust) which was taken before the walk.
//
// Concurrency: The memo lock protects fingerprint entries and their trust state.
func (m *universeFingerprintMemo) trust(moduleRoot string, confirmed universeMemoEntry, trust replaceTrust) {
	m.mu.Lock()
	defer m.mu.Unlock()
	current, ok := m.entries[moduleRoot]
	if !ok || current.fingerprint != confirmed.fingerprint || current.stamp != confirmed.stamp {
		return
	}
	current.trust = trust
	m.entries[moduleRoot] = current
}

// forget drops the module's entry when it still holds the given fingerprint, after a walk
// found its replace targets changed.
//
// Takes moduleRoot (string) which selects the module.
// Takes fingerprint (string) which is the stale fingerprint.
//
// Concurrency: The memo lock protects fingerprint entries and their trust state.
func (m *universeFingerprintMemo) forget(moduleRoot, fingerprint string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if current, ok := m.entries[moduleRoot]; ok && current.fingerprint == fingerprint {
		delete(m.entries, moduleRoot)
	}
}

// stampOf digests the cheap validation inputs of a module's memo entry.
//
// Takes config (inspector_dto.Config) which is the loader configuration.
//
// Returns string which is the stamp.
// Returns error when a module file cannot be statted or hashing fails.
func (f *UniverseFingerprinter) stampOf(config inspector_dto.Config) (string, error) {
	hasher := xxhash.New()
	if err := writeModuleFileIdentities(hasher, config.BaseDir, f.factory); err != nil {
		return "", err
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
	_, _ = hasher.WriteString("GOCACHE=" + config.GOCACHE + "\x1eGOMODCACHE=" + config.GOMODCACHE + "\x1e")
	_, _ = hasher.WriteString("go=" + f.goCommandIdentity() + "\x1e")
	return hex.EncodeToString(hasher.Sum(nil)), nil
}

// goCommandIdentity describes the go command on PATH by path and modification time.
//
// Returns string which is empty when no go command is found.
func (f *UniverseFingerprinter) goCommandIdentity() string {
	goBinary, err := f.probe.goCommand()
	if err != nil {
		return ""
	}
	return goBinary + fingerprintFieldSeparator + fileStatIdentity(goBinary)
}

// writeModuleFileIdentities writes the identity of go.mod, go.sum and the vendor manifest
// into a stamp, through one sandbox on the module root.
//
// Takes hasher (*xxhash.Digest) which receives the identities.
// Takes baseDir (string) which is the module root.
// Takes factory (safedisk.Factory) which opens the sandbox, or is nil.
//
// Returns error when the sandbox cannot be opened or a file cannot be statted for a
// reason other than its absence.
func writeModuleFileIdentities(hasher *xxhash.Digest, baseDir string, factory safedisk.Factory) error {
	names := []string{goModFileName, goSumFileName, filepath.FromSlash(vendorManifestPath)}
	sandbox, err := openModuleSandbox(baseDir, factory)
	if isNotExist(err) {
		for _, name := range names {
			_, _ = hasher.WriteString(name + "\x1fabsent\x1e")
		}
		return nil
	}
	if err != nil {
		return fmt.Errorf("opening sandbox for %s: %w", baseDir, err)
	}
	defer func() { _ = sandbox.Close() }()
	for _, name := range names {
		identity, err := moduleFileIdentity(sandbox, name)
		if err != nil {
			return err
		}
		_, _ = hasher.WriteString(name + fingerprintFieldSeparator + identity + "\x1e")
	}
	return nil
}

// moduleFileIdentity describes a module file by size and modification time.
//
// Takes sandbox (safedisk.Sandbox) which is rooted at the module.
// Takes name (string) which is the file's path relative to it.
//
// Returns string which is "absent" when the file does not exist.
// Returns error when the file cannot be statted for another reason.
func moduleFileIdentity(sandbox safedisk.Sandbox, name string) (string, error) {
	info, err := sandbox.Stat(name)
	if errors.Is(err, fs.ErrNotExist) {
		return "absent", nil
	}
	if err != nil {
		return "", fmt.Errorf("statting %s: %w", name, err)
	}
	return strconv.FormatInt(info.Size(), 10) + fingerprintFieldSeparator + strconv.FormatInt(info.ModTime().UnixNano(), 10), nil
}

// fileStatIdentity describes a file outside any module by size and modification time.
//
// Takes path (string) which is the file's absolute path.
//
// Returns string which is empty when the file cannot be statted.
func fileStatIdentity(path string) string {
	info, err := os.Stat(path)
	if err != nil {
		return ""
	}
	return strconv.FormatInt(info.Size(), 10) + fingerprintFieldSeparator + strconv.FormatInt(info.ModTime().UnixNano(), 10)
}
