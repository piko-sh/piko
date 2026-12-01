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
	"piko.sh/piko/internal/boundedmemo"
)

const (
	// recentContentsMaxEntries bounds the remembered files.
	recentContentsMaxEntries = 20_000

	// DefaultRecentContentsBytes bounds the remembered bytes of a build or development
	// coordinator.
	DefaultRecentContentsBytes = 256 << 20

	// EditorRecentContentsBytes bounds the remembered bytes of an editor's coordinator,
	// which must stay small.
	EditorRecentContentsBytes = 16 << 20
)

// recentContent is a file's content as last read, with its hash.
type recentContent struct {
	// hash is the content's hash.
	hash string

	// content holds the file bytes shared read-only by builds.
	content []byte
}

// recentContents remembers the bytes earlier builds read, so a build whose snapshot has
// already vouched for a file's hash takes those bytes instead of reading the file again.
//
// It is bounded in bytes and entries and evicts the least recently used files. A file
// larger than the byte bound is not remembered. Safe for concurrent use.
type recentContents struct {
	// memo maps a path to its last read content, or nil to remember nothing.
	memo *boundedmemo.Memo[string, recentContent]
}

// newRecentContents creates the memo.
//
// Takes maxBytes (int64) which bounds the remembered bytes.
//
// Returns recentContents which remembers nothing yet.
func newRecentContents(maxBytes int64) recentContents {
	return recentContents{memo: boundedmemo.New(
		boundedmemo.WithMaxEntries[string, recentContent](recentContentsMaxEntries),
		boundedmemo.WithMaxBytes(maxBytes, recentContentBytes),
	)}
}

// get returns a file's remembered bytes when they have the given hash.
//
// Takes path (string) which is the file.
// Takes hash (string) which is the hash the build trusts for it.
//
// Returns []byte which is the content.
// Returns bool which is false when nothing matching is remembered.
func (r *recentContents) get(path, hash string) ([]byte, bool) {
	if r == nil || r.memo == nil {
		return nil, false
	}
	entry, ok := r.memo.Get(path)
	if !ok || entry.hash != hash {
		return nil, false
	}
	return entry.content, true
}

// put remembers a file's bytes and hash, evicting the least recently used files beyond
// the bounds. A file larger than the byte bound is not remembered.
//
// Takes path (string) which is the file.
// Takes hash (string) which is the content's hash.
// Takes content ([]byte) which is the content, kept read-only.
func (r *recentContents) put(path, hash string, content []byte) {
	if r == nil || r.memo == nil {
		return
	}
	_ = r.memo.Put(path, recentContent{hash: hash, content: content})
}

// WithRecentContentsBytes bounds the source bytes the coordinator remembers between
// builds. An editor keeps this small.
//
// Takes limit (int64) which is the bound in bytes. A non-positive limit keeps the
// default.
//
// Returns CoordinatorOption which sets the bound.
func WithRecentContentsBytes(limit int64) CoordinatorOption {
	return func(o *coordinatorOptions) {
		if limit > 0 {
			o.recentContentsBytes = limit
		}
	}
}

// recentContentBytes is the memory a remembered file holds.
//
// Takes path (string) which is the file.
// Takes entry (recentContent) which is its content and hash.
//
// Returns int64 which is the size in bytes.
func recentContentBytes(path string, entry recentContent) int64 {
	return int64(len(path) + len(entry.hash) + len(entry.content))
}
