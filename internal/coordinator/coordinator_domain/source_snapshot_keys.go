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
	"piko.sh/piko/internal/resolver/resolver_domain"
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
// introspection and the type universe key the snapshot carries.
//
// Takes snapshot (*sourceSnapshot) which records hashes, contents and the universe key.
// Takes resolver (resolver_domain.ResolverPort) which identifies the module.
// Takes sortedPaths ([]string) which lists every .pk and .go file of the project.
//
// Returns string which is the hex-encoded key.
// Returns error when a file cannot be hashed, read or parsed, or the type universe cannot
// be fingerprinted.
func (s *coordinatorService) snapshotIntrospectionHash(
	ctx context.Context,
	snapshot *sourceSnapshot,
	resolver resolver_domain.ResolverPort,
	sortedPaths []string,
) (string, error) {
	hasher := xxhash.New()
	universe, err := s.buildInputsKeyOf(ctx, snapshot, resolver)
	if err != nil {
		return "", err
	}
	writeKeyFields(hasher, universe)

	if err := s.hashSnapshotPaths(ctx, snapshot, sortedPaths); err != nil {
		return "", err
	}
	for _, path := range sortedPaths {
		if err := s.writeIntrospectionFields(ctx, hasher, snapshot, resolver, path); err != nil {
			return "", err
		}
	}
	return hexDigest(hasher.Sum64()), nil
}

// writeIntrospectionFields adds a Go file's content hash or a component's script and
// template introspection hashes to the key.
//
// Takes hasher (io.StringWriter) which receives the fields.
// Takes snapshot (*sourceSnapshot) which holds the file's hash and content.
// Takes resolver (resolver_domain.ResolverPort) which identifies the module.
// Takes path (string) which identifies the source contributing to the key.
//
// Returns error when the file's hash is missing or its script cannot be parsed.
func (s *coordinatorService) writeIntrospectionFields(
	ctx context.Context,
	hasher io.StringWriter,
	snapshot *sourceSnapshot,
	resolver resolver_domain.ResolverPort,
	path string,
) error {
	switch {
	case pathutil.HasSuffixFold(path, ".pk"):
		facts, err := s.scriptFactsOf(ctx, snapshot, resolver, path)
		if err != nil {
			return fmt.Errorf("failed to extract script from '%s': %w", path, err)
		}
		writeKeyFields(hasher, path, introspectionScriptKey(facts), facts.phase1Digest)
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

// introspectionScriptKey returns a script's interface digest, falling back to its content
// hash when no digest is available.
//
// Takes facts (scriptFacts) which are the component's facts.
//
// Returns string which is the key field.
func introspectionScriptKey(facts scriptFacts) string {
	if facts.interfaceDigest != "" {
		return "interface:" + facts.interfaceDigest
	}
	return facts.scriptHash
}
