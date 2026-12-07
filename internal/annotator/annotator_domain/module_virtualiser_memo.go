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

package annotator_domain

import (
	"context"
	goast "go/ast"
	"maps"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/boundedmemo"
	"piko.sh/piko/internal/logger/logger_domain"
)

const (
	// defaultVirtualisationMemoEntries bounds how many rewritten components the memo keeps.
	defaultVirtualisationMemoEntries = 1024

	// defaultVirtualisationMemoBytes bounds the estimated resident size of the memo.
	defaultVirtualisationMemoBytes = 64 << 20

	// syntaxBytesPerSourceByte estimates the memory used by a parsed Go syntax tree per byte
	// of source.
	syntaxBytesPerSourceByte = 10

	// declarationSourceMapEntryBytes estimates the memory for two declaration positions and
	// their map entry.
	declarationSourceMapEntryBytes = 48
)

// virtualisedComponent stores a rewritten component whose syntax tree and bytes are
// shared read-only by builds.
type virtualisedComponent struct {
	// rewritten is the rewritten script syntax tree.
	rewritten *goast.File

	// pikoAliasToHash maps the component's Piko import aliases to hashed package names.
	pikoAliasToHash map[string]string

	// printed is the virtual Go file's source.
	printed []byte

	// sourceMap maps the names printed declares to their script positions.
	sourceMap annotator_dto.DeclarationSourceMap

	// shadowedAliases lists Piko import aliases a local declaration shadows, sorted.
	shadowedAliases []string

	// pureRenderSummary holds a bounded pure-value expression summary of Render's Response
	// fields when Render is side-effect-free, or nil otherwise.
	pureRenderSummary *annotator_dto.PureRenderSummary

	// renderPurity holds syntactic purity facts for the component's Render function.
	renderPurity annotator_dto.RenderPurityFacts

	// hasPrimitiveQueryProps records whether Props has a named field with a parsable
	// primitive type name and a non-empty query tag.
	hasPrimitiveQueryProps bool
}

// virtualisationMemo remembers rewritten components across builds, so a build rewrites
// and prints only the components whose inputs changed. Safe for concurrent use.
type virtualisationMemo struct {
	// rewrites holds rewrites by key, bounded by count and estimated bytes.
	rewrites *boundedmemo.Memo[string, *virtualisedComponent]
}

// newVirtualisationMemo creates a memo holding at most capacity components and at most
// maximumBytes of estimated rewrites.
//
// Takes capacity (int) which bounds the entry count. Values below one use the default.
// Takes maximumBytes (int64) which bounds the estimated size. Values below one use the
// default.
//
// Returns *virtualisationMemo which is empty.
func newVirtualisationMemo(capacity int, maximumBytes int64) *virtualisationMemo {
	if capacity < 1 {
		capacity = defaultVirtualisationMemoEntries
	}
	if maximumBytes < 1 {
		maximumBytes = defaultVirtualisationMemoBytes
	}
	return &virtualisationMemo{rewrites: boundedmemo.New(
		boundedmemo.WithMaxEntries[string, *virtualisedComponent](capacity),
		boundedmemo.WithMaxBytes(maximumBytes, virtualisedComponentSize),
	)}
}

// lookup returns a memoised rewrite.
//
// Takes key (string) which identifies the component's rewrite inputs. An empty key always
// misses.
//
// Returns *virtualisedComponent which must not be modified.
// Returns bool which is false on a miss.
func (m *virtualisationMemo) lookup(key string) (*virtualisedComponent, bool) {
	if m == nil || key == "" {
		return nil, false
	}
	return m.rewrites.Get(key)
}

// store records a rewrite, evicting the least recently used entries beyond the bounds.
//
// A rewrite larger than the whole byte bound is not kept. That is logged, and the
// component is rewritten again by the next build.
//
// Takes key (string) which identifies the rewrite inputs. An empty key is ignored.
// Takes entry (*virtualisedComponent) which must not be modified afterwards.
func (m *virtualisationMemo) store(ctx context.Context, key string, entry *virtualisedComponent) {
	if m == nil || key == "" {
		return
	}
	if err := m.rewrites.Put(key, entry); err != nil {
		_, l := logger_domain.From(ctx, log)
		l.Warn(ctx, "Component rewrite is too large to memoise; it is rewritten on every build", logger_domain.Error(err))
	}
}

// aliasMap returns a copy of the memoised alias map for a build's component.
//
// Returns map[string]string which the caller owns.
func (c *virtualisedComponent) aliasMap() map[string]string {
	return maps.Clone(c.pikoAliasToHash)
}

// virtualisedComponentSize estimates the memory held by the rewrite's source, syntax tree
// and alias names.
//
// Takes entry (*virtualisedComponent) which is the rewrite.
//
// Returns int64 which is the estimate.
func virtualisedComponentSize(_ string, entry *virtualisedComponent) int64 {
	size := int64(len(entry.printed)) * (1 + syntaxBytesPerSourceByte)
	for alias, hashed := range entry.pikoAliasToHash {
		size += int64(len(alias) + len(hashed))
	}
	for _, alias := range entry.shadowedAliases {
		size += int64(len(alias))
	}
	size += int64(len(entry.sourceMap)) * declarationSourceMapEntryBytes
	return size
}
