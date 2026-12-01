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

package inspector_adapters

import (
	"slices"

	flatbuffers "github.com/google/flatbuffers/go"
	"piko.sh/piko/internal/inspector/inspector_dto"
	"piko.sh/piko/internal/inspector/inspector_schema/inspector_schema_gen"
	"piko.sh/piko/internal/mem"
)

// packCanonicalString omits a canonical type string equal to its plain spelling. It
// writes an explicit empty string when the plain spelling is nonempty and no canonical
// identity exists.
//
// Takes b (*flatbuffers.Builder) which receives the string.
// Takes canonical (string) which is the canonical type string.
// Takes plain (string) which is the alias-qualified type string.
//
// Returns flatbuffers.UOffsetT which is the string offset, or 0 to leave the field
// absent.
func packCanonicalString(b *flatbuffers.Builder, canonical, plain string) flatbuffers.UOffsetT {
	if canonical == plain {
		return 0
	}
	return b.CreateString(canonical)
}

// unpackCanonicalString restores a canonical type string written by packCanonicalString.
//
// Takes stored ([]byte) which is the stored field, nil when the field is absent.
// Takes plain (string) which is the decoded plain type string.
//
// Returns string which is the canonical type string.
func unpackCanonicalString(stored []byte, plain string) string {
	if stored == nil {
		return plain
	}
	return mem.String(stored)
}

// canonicalSignatureMissing reports whether a signature with parameters or results lacks
// canonical type strings.
//
// Takes canonical ([]string) which holds the canonical strings.
// Takes plain ([]string) which holds the alias-qualified strings.
//
// Returns bool which is true when canonical is empty and plain is not.
func canonicalSignatureMissing(canonical, plain []string) bool {
	return len(canonical) == 0 && len(plain) > 0
}

// packCanonicalStringSlice omits canonical strings that match the plain strings. A stored
// vector has the plain vector's length, with empty strings for missing identities.
//
// Takes b (*flatbuffers.Builder) which receives the vector.
// Takes canonical ([]string) which holds the canonical strings.
// Takes plain ([]string) which holds the alias-qualified strings.
//
// Returns flatbuffers.UOffsetT which is the vector offset, or 0 to leave the field
// absent.
func packCanonicalStringSlice(b *flatbuffers.Builder, canonical, plain []string) flatbuffers.UOffsetT {
	if len(canonical) == 0 || slices.Equal(canonical, plain) {
		return 0
	}
	if len(canonical) == len(plain) {
		return packStringSlice(b, canonical)
	}
	aligned := make([]string, len(plain))
	copy(aligned, canonical)
	return packStringSlice(b, aligned)
}

// unpackCanonicalStringSlice restores canonical parameter or result strings written by
// packCanonicalStringSlice.
//
// Takes missing (bool) which is true when the signature was stored without canonical
// strings.
// Takes length (int) which is the stored vector length, 0 when absent.
// Takes at (func(int) []byte) which reads one stored entry.
// Takes plain ([]string) which holds the decoded plain strings.
// Takes arena (*unpackArena) which provides the backing slice.
//
// Returns []string which is nil when missing is set. An absent or mismatched vector or an
// exhausted arena returns the plain slice itself.
func unpackCanonicalStringSlice(missing bool, length int, at func(int) []byte, plain []string, arena *unpackArena) []string {
	if missing {
		return nil
	}
	if length == 0 || length != len(plain) || !arena.claim(length) {
		return plain
	}
	canonical := arena.StringSlice(length)
	for index := range length {
		canonical[index] = mem.String(at(index))
	}
	return canonical
}

// restoreCanonicalSignature fills a decoded signature's canonical parameter and result
// strings.
//
// Takes fb (*inspector_schema_gen.FunctionSignature) which is the stored signature.
// Takes sig (*inspector_dto.FunctionSignature) which holds the decoded plain strings and
// receives the canonical ones.
// Takes arena (*unpackArena) which provides the backing slices.
func restoreCanonicalSignature(fb *inspector_schema_gen.FunctionSignature, sig *inspector_dto.FunctionSignature, arena *unpackArena) {
	missing := fb.CanonicalMissing()
	sig.CanonicalParams = unpackCanonicalStringSlice(missing, fb.CanonicalParamsLength(), fb.CanonicalParams, sig.Params, arena)
	sig.CanonicalResults = unpackCanonicalStringSlice(missing, fb.CanonicalResultsLength(), fb.CanonicalResults, sig.Results, arena)
}
