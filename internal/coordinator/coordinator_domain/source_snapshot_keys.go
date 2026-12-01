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

package coordinator_domain

import (
	"context"
	"fmt"
	"io"

	"github.com/cespare/xxhash/v2"
	"piko.sh/piko/internal/pathutil"
)

// snapshotInputHash hashes each supplied path and its snapshot hash in order.
//
// Takes snapshot (*sourceSnapshot) which records the hashes.
// Takes sortedPaths ([]string) which lists the build's input files.
//
// Returns string which is the hex-encoded input hash.
// Returns error when a file cannot be hashed.
func (s *coordinatorService) snapshotInputHash(ctx context.Context, snapshot *sourceSnapshot, sortedPaths []string) (string, error) {
	if err := s.hashSnapshotPaths(ctx, snapshot, sortedPaths); err != nil {
		return "", err
	}
	hasher := xxhash.New()
	for _, path := range sortedPaths {
		fileHash, err := recordedHash(snapshot, path)
		if err != nil {
			return "", err
		}
		writeKeyFields(hasher, path, fileHash)
	}
	return hexDigest(hasher.Sum64()), nil
}

// snapshotIntrospectionHash hashes Go sources, component scripts, template inputs to
// introspection and the type universe fingerprint.
//
// Takes snapshot (*sourceSnapshot) which records hashes and contents.
// Takes sortedPaths ([]string) which lists every .pk and .go file of the project.
//
// Returns string which is the hex-encoded key.
// Returns map[string]string which maps .pk paths with a script to their script hashes.
// Returns error when a file cannot be hashed, read or parsed, or the type universe cannot
// be fingerprinted.
func (s *coordinatorService) snapshotIntrospectionHash(ctx context.Context, snapshot *sourceSnapshot, sortedPaths []string) (string, map[string]string, error) {
	hasher := xxhash.New()
	if s.typeUniverse != nil {
		fingerprint, err := s.typeUniverse.TypeUniverseFingerprint(ctx)
		if err != nil {
			return "", nil, fmt.Errorf("fingerprinting the type universe: %w", err)
		}
		writeKeyFields(hasher, fingerprint)
	}

	if err := s.hashSnapshotPaths(ctx, snapshot, sortedPaths); err != nil {
		return "", nil, err
	}
	scriptHashes := make(map[string]string)
	for _, path := range sortedPaths {
		if err := s.writeIntrospectionFields(ctx, hasher, snapshot, path, scriptHashes); err != nil {
			return "", nil, err
		}
	}
	return hexDigest(hasher.Sum64()), scriptHashes, nil
}

// writeIntrospectionFields adds a Go file's content hash or a component's script and
// template introspection hashes to the key.
//
// Takes hasher (io.StringWriter) which receives the fields.
// Takes snapshot (*sourceSnapshot) which holds the file's hash and content.
// Takes path (string) which identifies the source contributing to the key.
// Takes scriptHashes (map[string]string) which collects .pk script hashes.
//
// Returns error when the file's hash is missing or its script cannot be parsed.
func (s *coordinatorService) writeIntrospectionFields(
	ctx context.Context,
	hasher io.StringWriter,
	snapshot *sourceSnapshot,
	path string,
	scriptHashes map[string]string,
) error {
	switch {
	case pathutil.HasSuffixFold(path, ".pk"):
		facts, err := s.scriptFactsOf(ctx, snapshot, path)
		if err != nil {
			return fmt.Errorf("failed to extract script from '%s': %w", path, err)
		}
		if facts.scriptHash != "" {
			scriptHashes[path] = facts.scriptHash
		}
		writeKeyFields(hasher, path, facts.scriptHash, facts.phase1Digest)
	case pathutil.HasSuffixFold(path, ".go"):
		fileHash, err := recordedHash(snapshot, path)
		if err != nil {
			return err
		}
		writeKeyFields(hasher, path, fileHash)
	}
	return nil
}

// recordedHash returns the hash the snapshot recorded for a path.
//
// Takes snapshot (*sourceSnapshot) which holds the hashes.
// Takes path (string) which identifies the hashed source file.
//
// Returns string which is the hash.
// Returns error when no hash was recorded, which means the path was never hashed.
func recordedHash(snapshot *sourceSnapshot, path string) (string, error) {
	fileHash, ok := snapshot.hashOf(path)
	if !ok {
		return "", fmt.Errorf("no hash recorded for %s", path)
	}
	return fileHash, nil
}

// writeKeyFields writes fields to a key hasher, each followed by the field separator so
// adjacent fields cannot run together.
//
// Takes hasher (io.StringWriter) which receives the fields.
// Takes fields (...string) which are written in order.
func writeKeyFields(hasher io.StringWriter, fields ...string) {
	for _, field := range fields {
		_, _ = hasher.WriteString(field)
		_, _ = hasher.WriteString(fingerprintFieldSeparator)
	}
}
