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
	"maps"
	"slices"

	"piko.sh/piko/internal/annotator/annotator_domain"
	"piko.sh/piko/internal/annotator/annotator_dto"
)

// entrySeamFacts holds the per-entry annotator seam facts captured alongside an entry
// result.
type entrySeamFacts struct {
	// pureRenderSummary holds a bounded syntactic pure-value expression summary of the
	// component's side-effect-free Render Response fields, or nil when unavailable.
	pureRenderSummary *annotator_dto.PureRenderSummary

	// shortScopeID is the component's deterministic short scope token.
	shortScopeID string

	// closureFingerprint digests the short scope tokens of the component's import closure.
	closureFingerprint string

	// renderPurity holds syntactic purity facts for the component's Render function.
	renderPurity annotator_dto.RenderPurityFacts

	// clientRuntimeActive reports whether the project activates the client runtime.
	clientRuntimeActive bool
}

// entryResultKeys returns the entry-result key of every component whose closure sources
// are all known.
//
// A component's key covers its hashed name, the hashed names and source contents of every
// component in its import closure, the surface key (everything else its annotation
// depends on, see entrySurfaceKey) and the request fingerprint. Stylesheets imported
// through CSS @import are checked separately when an entry is served, because they are
// only known after annotation.
//
// Takes virtualModule (*annotator_dto.VirtualModule) which holds the components and their
// resolved imports.
// Takes surfaceKey (string) which is the build's surface key.
// Takes fingerprint (string) which identifies the request.
// Takes contents (map[string][]byte) which holds the build's source contents by path.
//
// Returns map[string]string which maps hashed names to keys. Components with an unknown
// source in their closure have none.
func entryResultKeys(
	virtualModule *annotator_dto.VirtualModule,
	surfaceKey, fingerprint string,
	contents map[string][]byte,
) map[string]string {
	if virtualModule == nil || surfaceKey == "" {
		return nil
	}
	contentHashes := componentContentHashes(virtualModule, contents)
	keys := make(map[string]string, len(virtualModule.ComponentsByHash))
	for hashedName := range virtualModule.ComponentsByHash {
		if key, ok := entryResultKey(virtualModule, hashedName, surfaceKey, fingerprint, contentHashes); ok {
			keys[hashedName] = key
		}
	}
	return keys
}

// entryResultKey hashes one component's closure.
//
// Takes virtualModule (*annotator_dto.VirtualModule) which holds the components.
// Takes hashedName (string) which names the entry component.
// Takes surfaceKey (string) which is the build's surface key.
// Takes fingerprint (string) which identifies the request.
// Takes contentHashes (map[string]string) which holds each component's content hash.
//
// Returns string which is the 128-bit key in hex.
// Returns bool which is false when a closure member has no known content.
func entryResultKey(
	virtualModule *annotator_dto.VirtualModule,
	hashedName, surfaceKey, fingerprint string,
	contentHashes map[string]string,
) (string, bool) {
	closure := entryClosure(virtualModule, hashedName)
	closureFingerprint := virtualModule.ScopeTable.ClosureFingerprint(closure)
	seamKey := annotator_domain.AnnotationSeamKey(surfaceKey, closureFingerprint, virtualModule.ClientRuntimeActive)

	hasher := newDurableKeyHasher()
	writeKeyFields(hasher, seamKey, fingerprint, hashedName)
	for _, member := range closure {
		contentHash, known := contentHashes[member]
		if !known {
			return "", false
		}
		writeKeyFields(hasher, member, contentHash)
	}
	return hasher.hexSum(), true
}

// entrySeamFactsOf extracts the annotator seam facts for one component from
// virtualModule.
//
// Takes virtualModule (*annotator_dto.VirtualModule) which may be nil.
// Takes hashedName (string) which identifies the entry component.
//
// Returns entrySeamFacts carrying the component's scope, purity, and runtime facts.
func entrySeamFactsOf(virtualModule *annotator_dto.VirtualModule, hashedName string) entrySeamFacts {
	if virtualModule == nil {
		return entrySeamFacts{
			pureRenderSummary:  nil,
			shortScopeID:       "",
			closureFingerprint: "",
			renderPurity: annotator_dto.RenderPurityFacts{
				SafeStringFields: nil,
				IsDefaultRender:  false,
				ReturnsEmptyMeta: false,
				ReturnsNilError:  false,
				IsSideEffectFree: false,
			},
			clientRuntimeActive: false,
		}
	}
	var shortScopeID string
	var renderPurity annotator_dto.RenderPurityFacts
	var pureRenderSummary *annotator_dto.PureRenderSummary
	if component := virtualModule.ComponentsByHash[hashedName]; component != nil {
		shortScopeID = component.ShortScopeID
		renderPurity = component.RenderPurity
		pureRenderSummary = component.PureRenderSummary
	}
	var closureFingerprint string
	if virtualModule.ScopeTable != nil {
		closureFingerprint = virtualModule.ScopeTable.ClosureFingerprint(entryClosure(virtualModule, hashedName))
	}
	return entrySeamFacts{
		pureRenderSummary:   pureRenderSummary,
		shortScopeID:        shortScopeID,
		closureFingerprint:  closureFingerprint,
		renderPurity:        renderPurity,
		clientRuntimeActive: virtualModule.ClientRuntimeActive,
	}
}

// entryClosure returns a component and every component it imports, directly or
// transitively, sorted by hashed name.
//
// Takes virtualModule (*annotator_dto.VirtualModule) which holds the resolved imports.
// Takes hashedName (string) which names the entry component.
//
// Returns []string which lists the closure's hashed names.
func entryClosure(virtualModule *annotator_dto.VirtualModule, hashedName string) []string {
	visited := map[string]struct{}{hashedName: {}}
	queue := []string{hashedName}
	for len(queue) > 0 {
		current := queue[0]
		queue = queue[1:]
		component := virtualModule.ComponentsByHash[current]
		if component == nil {
			continue
		}
		for _, imported := range component.PikoAliasToHash {
			if _, seen := visited[imported]; seen {
				continue
			}
			visited[imported] = struct{}{}
			queue = append(queue, imported)
		}
	}
	return slices.Sorted(maps.Keys(visited))
}

// componentContentHashes hashes each component's source as the build read it.
//
// Takes virtualModule (*annotator_dto.VirtualModule) which holds the components.
// Takes contents (map[string][]byte) which holds the build's source contents by path.
//
// Returns map[string]string which maps hashed names to content hashes. Components whose
// source the build did not read are absent.
func componentContentHashes(virtualModule *annotator_dto.VirtualModule, contents map[string][]byte) map[string]string {
	hashes := make(map[string]string, len(virtualModule.ComponentsByHash))
	for hashedName, component := range virtualModule.ComponentsByHash {
		if component == nil || component.Source == nil {
			continue
		}
		content, ok := contents[component.Source.SourcePath]
		if !ok {
			continue
		}
		hashes[hashedName] = hashBytes(content)
	}
	return hashes
}
