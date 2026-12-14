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
	"fmt"
	"hash"
	"maps"
	"os"
	"runtime"
	"slices"

	"github.com/cespare/xxhash/v2"
	"piko.sh/piko/internal/inspector/inspector_dto"
)

// generateCacheKey hashes the type universe, the overlay and the user Go source digest.
// Edits with identical printed overlay text leave the overlay's contribution unchanged.
//
// Takes request (*inspector_dto.TypeBuildRequest) which carries the universe key,
// configuration and overlay.
// Takes fingerprinter (*UniverseFingerprinter) which computes the universe key when the
// request carries none.
//
// Returns string which is the hex-encoded xxhash of all inputs.
// Returns error when hashing any part fails.
func generateCacheKey(
	ctx context.Context,
	request *inspector_dto.TypeBuildRequest,
	fingerprinter *UniverseFingerprinter,
) (string, error) {
	hasher := xxhash.New()

	universe := request.Universe
	if universe.IsZero() {
		computed, err := fingerprinter.UniverseKey(ctx, request.Config)
		if err != nil {
			return "", fmt.Errorf("fingerprinting the type universe: %w", err)
		}
		universe = computed
	}
	if _, err := hasher.WriteString(universe.String()); err != nil {
		return "", fmt.Errorf("writing type universe key to hasher: %w", err)
	}
	if err := hashSourceContents(hasher, request.Overlay); err != nil {
		return "", fmt.Errorf("hashing source contents: %w", err)
	}
	if _, err := hasher.WriteString("\x00go-sources:" + request.GoSourceDigest); err != nil {
		return "", fmt.Errorf("writing the Go source digest to hasher: %w", err)
	}

	return hex.EncodeToString(hasher.Sum(nil)), nil
}

// hashEnvironmentVariables hashes the encoder's Go version and build environment. The
// loader's module-specific toolchain is hashed separately.
//
// Takes hasher (hash.Hash) which receives the variable names and values.
//
// Returns error when writing to the hasher fails.
func hashEnvironmentVariables(hasher hash.Hash) error {
	if _, err := hasher.Write([]byte("encoder-runtime=" + runtime.Version())); err != nil {
		return fmt.Errorf("writing the encoder runtime version to hasher: %w", err)
	}

	goBuildEnvVars := []string{
		"CGO_ENABLED", "GOARCH", "GODEBUG", "GOEXPERIMENT", "GOFLAGS", "GOOS", "GOPROXY", "GOTOOLCHAIN",
	}
	for _, key := range goBuildEnvVars {
		if _, err := hasher.Write([]byte(key)); err != nil {
			return fmt.Errorf("writing env var key %q to hasher: %w", key, err)
		}
		if _, err := hasher.Write([]byte(os.Getenv(key))); err != nil {
			return fmt.Errorf("writing env var value for %q to hasher: %w", key, err)
		}
	}
	return nil
}

// hashSourceContents hashes each overlay path and its length-delimited contents in stable
// order.
//
// Takes hasher (hash.Hash) which receives the path and content bytes.
// Takes sourceContents (map[string][]byte) which maps file paths to their contents.
//
// Returns error when writing to the hasher fails.
func hashSourceContents(hasher hash.Hash, sourceContents map[string][]byte) error {
	for _, path := range slices.Sorted(maps.Keys(sourceContents)) {
		if _, err := fmt.Fprintf(hasher, "%s\x00%d\x00", path, len(sourceContents[path])); err != nil {
			return fmt.Errorf("writing source path %q to hasher: %w", path, err)
		}
		if _, err := hasher.Write(sourceContents[path]); err != nil {
			return fmt.Errorf("writing source content for %q to hasher: %w", path, err)
		}
	}
	return nil
}

// hashBuildFlags adds sorted build flags to the cache key. This means changes to build
// flags (such as adding or removing analysis tags) invalidate the cache.
//
// Takes hasher (hash.Hash) which receives the flag data.
// Takes flags ([]string) which contains the build flags to hash.
//
// Returns error when writing to the hasher fails.
func hashBuildFlags(hasher hash.Hash, flags []string) error {
	if len(flags) == 0 {
		return nil
	}
	sorted := make([]string, len(flags))
	copy(sorted, flags)
	slices.Sort(sorted)
	for _, flag := range sorted {
		if _, err := hasher.Write([]byte(flag)); err != nil {
			return fmt.Errorf("writing build flag %q to hasher: %w", flag, err)
		}
	}
	return nil
}
