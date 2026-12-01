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
	"slices"
	"strconv"
	"strings"

	"github.com/cespare/xxhash/v2"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/coordinator/coordinator_dto"
)

const (
	// fingerprintFieldSeparator separates the fields of a request fingerprint so adjacent
	// fields cannot run together.
	fingerprintFieldSeparator = "\x1e"
)

// requestFingerprint hashes the request kind, entry points and classifications, full
// target set, fault tolerance and resolver base directory.
//
// Takes request (*coordinator_dto.BuildRequest) which is fingerprinted.
//
// Returns string which is the hex-encoded digest.
func requestFingerprint(request *coordinator_dto.BuildRequest) string {
	hasher := xxhash.New()
	_, _ = hasher.WriteString(strconv.Itoa(int(request.RequestKind())))
	_, _ = hasher.WriteString(fingerprintFieldSeparator)
	_, _ = hasher.WriteString(entryPointSetIdentity(request.EntryPoints))
	_, _ = hasher.WriteString(fingerprintFieldSeparator)
	_, _ = hasher.WriteString(entryPointSetIdentity(request.AllEntryPoints))
	_, _ = hasher.WriteString(fingerprintFieldSeparator)
	_, _ = hasher.WriteString(strconv.FormatBool(request.FaultTolerant))
	_, _ = hasher.WriteString(fingerprintFieldSeparator)
	if request.Resolver != nil {
		_, _ = hasher.WriteString(request.Resolver.GetBaseDir())
	}
	return hexDigest(hasher.Sum64())
}

// entryPointSetIdentity returns a stable, order-independent identity of a set of entry
// points, including every classification flag.
//
// Takes entryPoints ([]annotator_dto.EntryPoint) which lists the entry points to
// fingerprint.
//
// Returns string which identifies it.
func entryPointSetIdentity(entryPoints []annotator_dto.EntryPoint) string {
	identities := make([]string, 0, len(entryPoints))
	for _, entryPoint := range entryPoints {
		identities = append(identities, entryPointIdentity(entryPoint)+"\x1f"+classificationIdentity(entryPoint))
	}
	slices.Sort(identities)
	return strings.Join(identities, "\n")
}

// classificationIdentity encodes an entry point's classification.
//
// Takes entryPoint (annotator_dto.EntryPoint) which is encoded.
//
// Returns string which identifies its classification.
func classificationIdentity(entryPoint annotator_dto.EntryPoint) string {
	flags := []bool{
		entryPoint.IsPage, entryPoint.IsPublic, entryPoint.IsEmail, entryPoint.IsPdf,
		entryPoint.IsE2EOnly, entryPoint.IsErrorPage, entryPoint.IsCatchAllError,
	}
	var builder strings.Builder
	for _, flag := range flags {
		if flag {
			builder.WriteByte('1')
		} else {
			builder.WriteByte('0')
		}
	}
	builder.WriteString(":" + strconv.Itoa(entryPoint.ErrorStatusCode))
	builder.WriteString(":" + strconv.Itoa(entryPoint.ErrorStatusCodeMin))
	builder.WriteString(":" + strconv.Itoa(entryPoint.ErrorStatusCodeMax))
	return builder.String()
}

// combineHashes returns the digest of two hashes taken together.
//
// Takes first (string) which is the first hash.
// Takes second (string) which is the second hash.
//
// Returns string which is the hex-encoded combined digest.
func combineHashes(first, second string) string {
	hasher := xxhash.New()
	_, _ = hasher.WriteString(first)
	_, _ = hasher.WriteString(fingerprintFieldSeparator)
	_, _ = hasher.WriteString(second)
	return hexDigest(hasher.Sum64())
}
