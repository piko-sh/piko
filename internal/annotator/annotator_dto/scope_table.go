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

package annotator_dto

import (
	"cmp"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"path/filepath"
	"slices"
)

const (
	// scopeTokenDomainPrefix domain-separates scope token hashes from other digests.
	scopeTokenDomainPrefix = "piko-scope-v1:"

	// scopeTokenPrefix starts every generated short scope token so it is always a valid CSS
	// identifier.
	scopeTokenPrefix = "s"

	// scopeTokenAlphabet lists the base-36 digits used for short scope tokens.
	scopeTokenAlphabet = "0123456789abcdefghijklmnopqrstuvwxyz"

	// scopeTokenBase36Radix is the base used when encoding scope token digits.
	scopeTokenBase36Radix = 36

	// scopeTokenWidth4 is the default digit count for 5-byte tokens (s + 4 digits).
	scopeTokenWidth4 = 4

	// scopeTokenWidth5 is the widened digit count for 6-byte tokens (s + 5 digits).
	scopeTokenWidth5 = 5

	// scopeTokenSpace4 is 36^4 = 1,679,616 slots for default 5-byte tokens.
	scopeTokenSpace4 uint64 = 1_679_616

	// scopeTokenSpace5 is 36^5 = 60,466,176 slots for widened 6-byte tokens.
	scopeTokenSpace5 uint64 = 60_466_176

	// scopeTokenMaxLinearProbes is the maximum number of 5-byte slots probed before widening
	// to 6 bytes.
	scopeTokenMaxLinearProbes uint64 = 16

	// scopeTokenWideHashOffset is the byte offset into the SHA-256 digest used for widened
	// 6-byte tokens.
	scopeTokenWideHashOffset = 8

	// closureFingerprintDomainPrefix domain-separates closure fingerprints.
	closureFingerprintDomainPrefix = "piko-closure-v1:"

	// closureFingerprintFieldSeparator separates a member hashed name from its token.
	closureFingerprintFieldSeparator = "\x1f"
)

// ScopeTable maps component hashed names to deterministic short CSS-safe scope tokens and
// supports reverse lookup and closure fingerprinting.
type ScopeTable struct {
	// hashedToToken maps each component's HashedName to its short scope token.
	hashedToToken map[string]string

	// tokenToHashed maps each short scope token back to its component's HashedName.
	tokenToHashed map[string]string
}

// scopeTableEntry pairs a component's canonical path and hashed name for deterministic
// sorting before token assignment.
type scopeTableEntry struct {
	// canonicalPath is the slash-normalised canonical path used as hash input.
	canonicalPath string

	// hashedName is the component's HashedName.
	hashedName string
}

// TokenFor returns the short scope token assigned to hashedName, or an empty string when
// the table is nil or does not contain hashedName.
//
// Takes hashedName (string) which is the component's hashed name.
//
// Returns string which is the short scope token, or empty when absent.
func (t *ScopeTable) TokenFor(hashedName string) string {
	if t == nil || hashedName == "" {
		return ""
	}
	return t.hashedToToken[hashedName]
}

// Resolve maps a short scope token back to its component's hashed name.
//
// Takes token (string) which is the short scope token.
//
// Returns string which is the component's hashed name.
// Returns bool which is true when the token exists in the table.
func (t *ScopeTable) Resolve(token string) (string, bool) {
	if t == nil || token == "" {
		return "", false
	}
	hashedName, found := t.tokenToHashed[token]
	return hashedName, found
}

// ClosureFingerprint computes a deterministic SHA-256 hex digest over the sorted,
// deduplicated members of closure and their assigned short scope tokens.
//
// Takes closure ([]string) which lists the hashed names in a component's import closure.
//
// Returns string which is the hex-encoded SHA-256 fingerprint.
func (t *ScopeTable) ClosureFingerprint(closure []string) string {
	sorted := slices.Clone(closure)
	slices.Sort(sorted)
	sorted = slices.Compact(sorted)

	hasher := sha256.New()
	_, _ = hasher.Write([]byte(closureFingerprintDomainPrefix))
	for _, member := range sorted {
		token := t.TokenFor(member)
		_, _ = hasher.Write([]byte(member))
		_, _ = hasher.Write([]byte(closureFingerprintFieldSeparator))
		_, _ = hasher.Write([]byte(token))
		_, _ = hasher.Write([]byte{'\n'})
	}
	return hex.EncodeToString(hasher.Sum(nil))
}

// BuildScopeTable constructs a deterministic ScopeTable for components.
//
// Components are sorted by canonical path and hashed name before assignment so the
// resulting table is independent of input order.
//
// Takes components ([]*VirtualComponent) which are the project's virtual components.
//
// Returns *ScopeTable which maps every valid component's hashed name to a unique short
// scope token.
func BuildScopeTable(components []*VirtualComponent) *ScopeTable {
	return buildScopeTableWithHash(components, hashScopeCanonicalPath)
}

// buildScopeTableWithHash builds a ScopeTable using a custom hash function so tests can
// exercise collision probing and 6-byte widening deterministically.
//
// Takes components ([]*VirtualComponent) which are the project's virtual components.
// Takes hashFunc (func(string) [sha256.Size]byte) which digests each canonical path.
//
// Returns *ScopeTable which holds the assigned mappings.
func buildScopeTableWithHash(components []*VirtualComponent, hashFunc func(string) [sha256.Size]byte) *ScopeTable {
	entries := collectSortedScopeEntries(components)
	table := &ScopeTable{
		hashedToToken: make(map[string]string, len(entries)),
		tokenToHashed: make(map[string]string, len(entries)),
	}
	for _, entry := range entries {
		if _, exists := table.hashedToToken[entry.hashedName]; exists {
			continue
		}
		digest := hashFunc(entry.canonicalPath)
		token := assignScopeToken(digest, table.tokenToHashed)
		table.hashedToToken[entry.hashedName] = token
		table.tokenToHashed[token] = entry.hashedName
	}
	return table
}

// collectSortedScopeEntries extracts and deterministically sorts valid components for
// scope token assignment.
//
// Takes components ([]*VirtualComponent) which may contain nil entries.
//
// Returns []scopeTableEntry which is sorted by canonical path then hashed name.
func collectSortedScopeEntries(components []*VirtualComponent) []scopeTableEntry {
	entries := make([]scopeTableEntry, 0, len(components))
	for _, component := range components {
		if component == nil || component.HashedName == "" {
			continue
		}
		entries = append(entries, scopeTableEntry{
			canonicalPath: canonicalScopePath(component),
			hashedName:    component.HashedName,
		})
	}
	slices.SortFunc(entries, func(left, right scopeTableEntry) int {
		return cmp.Or(
			cmp.Compare(left.canonicalPath, right.canonicalPath),
			cmp.Compare(left.hashedName, right.hashedName),
		)
	})
	return entries
}

// canonicalScopePath chooses the stable slash-normalised path string for hashing a
// component's scope token.
//
// Takes component (*VirtualComponent) which is the component to identify.
//
// Returns string which is the canonical path or hashed name fallback.
func canonicalScopePath(component *VirtualComponent) string {
	if component.Source != nil {
		if component.Source.ModuleImportPath != "" {
			return filepath.ToSlash(component.Source.ModuleImportPath)
		}
		if component.Source.SourcePath != "" {
			return filepath.ToSlash(component.Source.SourcePath)
		}
	}
	return component.HashedName
}

// hashScopeCanonicalPath computes the domain-separated SHA-256 digest of a canonical
// component path.
//
// Takes canonicalPath (string) which is the slash-normalised component path.
//
// Returns [sha256.Size]byte which is the SHA-256 digest.
func hashScopeCanonicalPath(canonicalPath string) [sha256.Size]byte {
	return sha256.Sum256([]byte(scopeTokenDomainPrefix + canonicalPath))
}

// assignScopeToken picks the first unclaimed short scope token for digest, linearly
// probing up to 16 5-byte slots before widening to a 6-byte token.
//
// Takes digest ([sha256.Size]byte) which is the hash of the component's canonical path.
// Takes claimed (map[string]string) which holds already-assigned tokens.
//
// Returns string which is the newly assigned unique scope token.
func assignScopeToken(digest [sha256.Size]byte, claimed map[string]string) string {
	base4 := binary.BigEndian.Uint64(digest[:scopeTokenWideHashOffset]) % scopeTokenSpace4
	for probe := range scopeTokenMaxLinearProbes {
		candidate := formatScopeToken((base4+probe)%scopeTokenSpace4, scopeTokenWidth4)
		if _, taken := claimed[candidate]; !taken {
			return candidate
		}
	}

	base5 := binary.BigEndian.Uint64(digest[scopeTokenWideHashOffset:scopeTokenWideHashOffset*2]) % scopeTokenSpace5
	for probe := range scopeTokenSpace5 {
		candidate := formatScopeToken((base5+probe)%scopeTokenSpace5, scopeTokenWidth5)
		if _, taken := claimed[candidate]; !taken {
			return candidate
		}
	}

	return scopeTokenPrefix + hex.EncodeToString(digest[:scopeTokenWideHashOffset])
}

// formatScopeToken encodes slot as a fixed-width lowercase base-36 string prefixed with
// "s".
//
// Takes slot (uint64) which is the slot number within the token space.
// Takes width (int) which is the number of base-36 digits to write.
//
// Returns string which is the formatted token.
func formatScopeToken(slot uint64, width int) string {
	buffer := make([]byte, len(scopeTokenPrefix)+width)
	copy(buffer, scopeTokenPrefix)
	value := slot
	for index := len(buffer) - 1; index >= len(scopeTokenPrefix); index-- {
		buffer[index] = scopeTokenAlphabet[value%scopeTokenBase36Radix]
		value /= scopeTokenBase36Radix
	}
	return string(buffer)
}

// ResolveShortScopeToken maps a canonical hashed scope name to its short scope token.
//
// The scope table wins, then the component's own effective short scope ID, and the hashed
// name itself is the fallback. The scope-shortening pass and the generator's scoped CSS
// rewriting both resolve tokens through it, so markup and CSS always agree.
//
// Takes hashedName (string) which names the original component scope.
// Takes scopeTable (*ScopeTable) which holds the project-wide short tokens, or nil.
// Takes components (map[string]*VirtualComponent) which indexes components by hashed
// name, or nil.
//
// Returns string which is the resolved token, or hashedName when unknown.
func ResolveShortScopeToken(hashedName string, scopeTable *ScopeTable, components map[string]*VirtualComponent) string {
	if token := scopeTable.TokenFor(hashedName); token != "" {
		return token
	}
	if component := components[hashedName]; component != nil {
		return component.EffectiveScopeID(true)
	}
	return hashedName
}
