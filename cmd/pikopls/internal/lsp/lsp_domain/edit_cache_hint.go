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

package lsp_domain

import (
	"bytes"
	"context"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/cespare/xxhash/v2"
	protocol "github.com/politepixels/golang-language-server"
	"piko.sh/piko/internal/mem"
	"piko.sh/piko/internal/resolver/resolver_domain"
	"piko.sh/piko/internal/sfcparser"
)

const (
	// analysedContentDigestCount bounds the number of committed contents remembered per
	// document.
	analysedContentDigestCount = 4

	// minimumScriptBurstDelay sets the shortest script-edit debounce interval before the
	// edit delay cap applies.
	minimumScriptBurstDelay = 20 * time.Millisecond
)

// analysedContentDigests is a ring of the digests of the last contents an analysis
// committed for one document.
type analysedContentDigests struct {
	// digests holds the committed digests in the first count slots.
	digests [analysedContentDigestCount]uint64

	// next is the slot the next digest is written to.
	next int

	// count is how many slots are set.
	count int
}

// remember records a digest, replacing the oldest once the ring is full.
//
// Takes digest (uint64) which is the committed content's digest.
func (d *analysedContentDigests) remember(digest uint64) {
	if d.contains(digest) {
		return
	}
	d.digests[d.next] = digest
	d.next = (d.next + 1) % analysedContentDigestCount
	d.count = min(d.count+1, analysedContentDigestCount)
}

// contains reports whether the ring holds a digest.
//
// Takes digest (uint64) which is the digest to look for.
//
// Returns bool which is true when the digest was remembered.
func (d *analysedContentDigests) contains(digest uint64) bool {
	for index := range d.count {
		if d.digests[index] == digest {
			return true
		}
	}
	return false
}

// contentSpan is a byte range of a document.
type contentSpan struct {
	// start is the first byte of the range.
	start int

	// end is one past the last byte of the range.
	end int
}

// rememberAnalysedContentLocked records the content an analysis just committed for a
// document.
//
// The caller holds mu for writing.
//
// Takes uri (protocol.DocumentURI) which identifies the document.
// Takes content ([]byte) which is the committed content.
func (w *workspace) rememberAnalysedContentLocked(uri protocol.DocumentURI, content []byte) {
	if content == nil {
		return
	}
	if w.analysedContents == nil {
		w.analysedContents = make(map[protocol.DocumentURI]*analysedContentDigests)
	}
	remembered, exists := w.analysedContents[uri]
	if !exists {
		remembered = &analysedContentDigests{digests: [analysedContentDigestCount]uint64{}, next: 0, count: 0}
		w.analysedContents[uri] = remembered
	}
	remembered.remember(xxhash.Sum64(content))
}

// recordEditGap records an edit's arrival and measures the time since the document's
// previous edit.
//
// Takes uri (protocol.DocumentURI) which identifies the edited document.
// Takes now (time.Time) which is the edit's arrival time.
//
// Returns editGap which holds the gap since the previous edit and when the document's
// first edit not yet covered by a started analysis arrived.
//
// Concurrency: Safe for concurrent use. Acquires the workspace mutex.
func (w *workspace) recordEditGap(uri protocol.DocumentURI, now time.Time) editGap {
	w.mu.Lock()
	defer w.mu.Unlock()
	previous, seen := w.lastEditAt[uri]
	w.lastEditAt[uri] = now
	burstStart, bursting := w.burstStart[uri]
	if !bursting {
		burstStart = now
		w.burstStart[uri] = now
	}
	return editGap{gap: now.Sub(previous), seen: seen, burstStart: burstStart}
}

// scriptBurstDelay scales the previous gap by one and a half, applies
// minimumScriptBurstDelay and caps the result at editDelay.
//
// Takes gap (time.Duration) which is the gap since the previous edit.
// Takes editDelay (time.Duration) which is the edit analysis delay.
//
// Returns time.Duration which is the wait.
func scriptBurstDelay(gap, editDelay time.Duration) time.Duration {
	return min(max(gap+gap/2, minimumScriptBurstDelay), editDelay)
}

// scriptOnlyEdit reports whether an edit changes only the Go script of a component
// against its last analysed content.
//
// Takes uri (protocol.DocumentURI) which identifies the edited document.
// Takes content ([]byte) which is the edited content.
//
// Returns bool which is false for a document that is not a component or not analysed.
//
// Concurrency: Safe for concurrent use. Acquires the workspace read lock briefly.
func (w *workspace) scriptOnlyEdit(uri protocol.DocumentURI, content []byte) bool {
	if !strings.HasSuffix(string(uri), pkFileExtension) {
		return false
	}
	w.mu.RLock()
	var previous []byte
	if document, exists := w.documents[uri]; exists {
		previous = document.Content
	}
	w.mu.RUnlock()
	return previous != nil && scriptOnlyChange(previous, content)
}

// answerableFromCache identifies edits eligible to skip the analysis delay. Recently
// committed contents and script edits with the same interface can reuse cached work.
//
// Takes uri (protocol.DocumentURI) which identifies the edited document.
// Takes content ([]byte) which is the edited content.
//
// Returns bool which is true when the analysis need not wait.
//
// Concurrency: Safe for concurrent use. Acquires the workspace read lock briefly.
func (w *workspace) answerableFromCache(ctx context.Context, uri protocol.DocumentURI, content []byte) bool {
	digest := xxhash.Sum64(content)
	w.mu.RLock()
	remembered := w.analysedContents[uri]
	returned := remembered != nil && remembered.contains(digest)
	var previous []byte
	if document, exists := w.documents[uri]; exists {
		previous = document.Content
	}
	w.mu.RUnlock()

	if returned {
		return true
	}
	if previous == nil || !strings.HasSuffix(string(uri), pkFileExtension) || !scriptOnlyChange(previous, content) {
		return false
	}
	return w.sameScriptInterface(ctx, uri, previous, content)
}

// sameScriptInterface checks whether both versions have matching Go script interfaces and
// inputs to type inspection.
//
// Takes uri (protocol.DocumentURI) which identifies the component.
// Takes previous ([]byte) which is the last analysed content.
// Takes current ([]byte) which is the edited content.
//
// Returns bool which is false when either content's facts are unavailable.
func (w *workspace) sameScriptInterface(ctx context.Context, uri protocol.DocumentURI, previous, current []byte) bool {
	if w.componentFacts == nil {
		return false
	}
	path, err := uriToPath(uri)
	if err != nil {
		return false
	}
	resolver := w.moduleResolverFor(ctx, path)
	before, err := w.componentFacts.ComponentFacts(ctx, resolver, path, previous)
	if err != nil {
		return false
	}
	after, err := w.componentFacts.ComponentFacts(ctx, resolver, path, current)
	if err != nil {
		return false
	}
	return before.InterfaceDigest != "" && before.InterfaceDigest == after.InterfaceDigest &&
		before.Phase1Digest == after.Phase1Digest
}

// moduleResolverFor finds the resolver for the module that builds a file.
//
// Takes path (string) which is the file path.
//
// Returns resolver_domain.ResolverPort which is the module's resolver, or nil when the
// module is unknown.
func (w *workspace) moduleResolverFor(ctx context.Context, path string) resolver_domain.ResolverPort {
	if w.moduleManager == nil {
		return nil
	}
	moduleCtx, err := w.moduleManager.GetContextForFile(ctx, path)
	if err != nil || moduleCtx == nil {
		return nil
	}
	return moduleCtx.Resolver
}

// scriptOnlyChange reports whether two contents of a component differ only inside its Go
// script block.
//
// Takes previous ([]byte) which is the earlier content.
// Takes current ([]byte) which is the later content.
//
// Returns bool which is false when either content has no Go script, the scripts are
// equal, or anything outside the script differs.
func scriptOnlyChange(previous, current []byte) bool {
	before, ok := goScriptSpan(previous)
	if !ok {
		return false
	}
	after, ok := goScriptSpan(current)
	if !ok {
		return false
	}
	return !bytes.Equal(previous[before.start:before.end], current[after.start:after.end]) &&
		bytes.Equal(previous[:before.start], current[:after.start]) &&
		bytes.Equal(previous[before.end:], current[after.end:])
}

// goScriptSpan locates the content of a component's Go script block.
//
// Takes content ([]byte) which is the component's content.
//
// Returns contentSpan which is the script content's byte range.
// Returns bool which is false when the component has no Go script or its position cannot
// be confirmed.
func goScriptSpan(content []byte) (contentSpan, bool) {
	result, err := sfcparser.ParseScriptsAndStyles(content)
	if err != nil {
		return contentSpan{}, false
	}
	script, ok := result.GoScript()
	if !ok {
		return contentSpan{}, false
	}
	start, ok := offsetOfLocation(content, script.ContentLocation)
	if !ok || !strings.HasPrefix(mem.String(content[start:]), script.Content) {
		return contentSpan{}, false
	}
	return contentSpan{start: start, end: start + len(script.Content)}, true
}

// offsetOfLocation converts a 1-based line and rune column to a byte offset.
//
// Takes content ([]byte) which is the document.
// Takes location (sfcparser.Location) which is the position.
//
// Returns int which is the byte offset.
// Returns bool which is false when the position lies outside the content.
func offsetOfLocation(content []byte, location sfcparser.Location) (int, bool) {
	if location.Line < 1 || location.Column < 1 {
		return 0, false
	}
	offset := 0
	for line := 1; line < location.Line; line++ {
		newline := bytes.IndexByte(content[offset:], '\n')
		if newline < 0 {
			return 0, false
		}
		offset += newline + 1
	}
	for column := 1; column < location.Column; column++ {
		if offset >= len(content) || content[offset] == '\n' {
			return 0, false
		}
		_, size := utf8.DecodeRune(content[offset:])
		offset += size
	}
	return offset, true
}
