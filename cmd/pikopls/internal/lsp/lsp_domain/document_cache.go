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
	"context"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"

	protocol "github.com/politepixels/golang-language-server"
)

// SourceIndexPort tracks buffer edits and file events and reports changes since a
// version.
type SourceIndexPort interface {
	// FileChanged records that a file's content changed.
	//
	// Takes path (string) which is the file's absolute path.
	FileChanged(path string)

	// FileAddedOrRemoved records that an entry appeared, disappeared or was renamed.
	//
	// Takes path (string) which is the entry's absolute path.
	FileAddedOrRemoved(path string)

	// SetCoverage declares which changes are reported.
	//
	// Takes covers (func(path string) bool) which reports whether every change to a path is
	// reported.
	// Takes reportsAdditions (bool) which is true when every addition is reported.
	SetCoverage(covers func(path string) bool, reportsAdditions bool)

	// ChangesSince returns the files reported changed after a version.
	//
	// Takes base (uint64) which is the version the caller's state reflects.
	//
	// Returns []string which lists each changed file once.
	// Returns uint64 which is the current version.
	// Returns bool which is false when the changes since base are not known.
	ChangesSince(base uint64) ([]string, uint64, bool)

	// WatchModule starts watching a module's local replace targets.
	//
	// Takes moduleRoot (string) which holds the module's go.mod.
	WatchModule(ctx context.Context, moduleRoot string)
}

// DocumentCache is a thread-safe in-memory store for open documents.
type DocumentCache struct {
	// sourceIndex receives buffer edits and file events when set.
	sourceIndex SourceIndexPort

	// content maps document URIs to their file contents.
	content map[protocol.DocumentURI][]byte

	// owners maps document URIs to the connections that hold each document open.
	owners map[protocol.DocumentURI]map[uint64]struct{}

	// coverage maps each subscribed connection to the workspace folders it watches.
	coverage map[uint64][]string

	// connections issues each connection sharing the cache its ID.
	connections atomic.Uint64

	// mu guards access to the content and owners maps.
	mu sync.Mutex

	// coverageMu guards coverage and orders the coverage declarations made to the index.
	coverageMu sync.Mutex
}

// DocumentCacheOption configures a DocumentCache.
//
// Takes cache (*DocumentCache) which receives the option during construction.
type DocumentCacheOption func(cache *DocumentCache)

// NewDocumentCache creates a cache for open documents.
//
// Takes options (...DocumentCacheOption) which configure the cache.
//
// Returns *DocumentCache which is an empty cache ready for use.
func NewDocumentCache(options ...DocumentCacheOption) *DocumentCache {
	cache := &DocumentCache{
		sourceIndex: nil,
		content:     make(map[protocol.DocumentURI][]byte),
		owners:      make(map[protocol.DocumentURI]map[uint64]struct{}),
		coverage:    make(map[uint64][]string),
		connections: atomic.Uint64{},
		mu:          sync.Mutex{},
		coverageMu:  sync.Mutex{},
	}
	for _, option := range options {
		option(cache)
	}
	return cache
}

// WithSourceIndex makes the cache report buffer edits and watched changes to a source
// index.
//
// Takes index (SourceIndexPort) which is the process's source index.
//
// Returns DocumentCacheOption which attaches the index.
func WithSourceIndex(index SourceIndexPort) DocumentCacheOption {
	return func(cache *DocumentCache) {
		cache.sourceIndex = index
	}
}

// Get retrieves a document's content from the cache by its URI.
//
// Takes uri (protocol.DocumentURI) which identifies the document to retrieve.
//
// Returns []byte which contains the document content if found.
// Returns bool which indicates whether the document was found in the cache.
//
// Safe for concurrent use.
func (c *DocumentCache) Get(uri protocol.DocumentURI) ([]byte, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	content, found := c.content[uri]
	return content, found
}

// Set stores a document's content in the cache.
//
// Takes uri (protocol.DocumentURI) which identifies the document.
// Takes content ([]byte) which is the content to store.
//
// Safe for concurrent use.
func (c *DocumentCache) Set(uri protocol.DocumentURI, content []byte) {
	c.mu.Lock()
	c.content[uri] = content
	c.mu.Unlock()
	c.reportBufferChange(uri)
}

// Delete removes a document and all of its owners from the cache.
//
// Takes uri (protocol.DocumentURI) which identifies the document to remove.
//
// Concurrency: Safe for concurrent use.
func (c *DocumentCache) Delete(uri protocol.DocumentURI) {
	c.mu.Lock()
	delete(c.content, uri)
	delete(c.owners, uri)
	c.mu.Unlock()
	c.reportBufferChange(uri)
}

// GetAllURIs returns a copy of all document URIs currently in the cache.
//
// Returns []protocol.DocumentURI which contains all cached document URIs.
//
// Safe for concurrent use.
func (c *DocumentCache) GetAllURIs() []protocol.DocumentURI {
	c.mu.Lock()
	defer c.mu.Unlock()
	uris := make([]protocol.DocumentURI, 0, len(c.content))
	for uri := range c.content {
		uris = append(uris, uri)
	}
	return uris
}

// setForConnection stores the document and records the connection as an owner.
//
// Takes connection (uint64) which identifies the connection editing the document.
// Takes uri (protocol.DocumentURI) which identifies the document.
// Takes content ([]byte) which the cache retains without copying.
//
// Concurrency: Safe for concurrent use.
func (c *DocumentCache) setForConnection(connection uint64, uri protocol.DocumentURI, content []byte) {
	c.mu.Lock()
	c.content[uri] = content
	holders, found := c.owners[uri]
	if !found {
		holders = make(map[uint64]struct{}, 1)
		c.owners[uri] = holders
	}
	holders[connection] = struct{}{}
	c.mu.Unlock()
	c.reportBufferChange(uri)
}

// closeForConnection records that a connection closed a document and removes the document
// once no connection holds it open.
//
// Takes connection (uint64) which identifies the connection closing the document.
// Takes uri (protocol.DocumentURI) which identifies the document.
//
// Concurrency: Safe for concurrent use.
func (c *DocumentCache) closeForConnection(connection uint64, uri protocol.DocumentURI) {
	c.mu.Lock()
	if holders, found := c.owners[uri]; found {
		delete(holders, connection)
		if len(holders) > 0 {
			c.mu.Unlock()
			return
		}
	}
	delete(c.owners, uri)
	delete(c.content, uri)
	c.mu.Unlock()
	c.reportBufferChange(uri)
}

// releaseConnection removes the connection's ownership of its documents and drops any
// that have no other owner.
//
// Takes connection (uint64) which identifies the ending connection.
//
// Concurrency: Safe for concurrent use.
func (c *DocumentCache) releaseConnection(connection uint64) {
	if c == nil {
		return
	}
	var removed []protocol.DocumentURI
	c.mu.Lock()
	for uri, holders := range c.owners {
		if _, held := holders[connection]; !held {
			continue
		}
		delete(holders, connection)
		if len(holders) == 0 {
			delete(c.owners, uri)
			delete(c.content, uri)
			removed = append(removed, uri)
		}
	}
	c.mu.Unlock()
	for _, uri := range removed {
		c.reportBufferChange(uri)
	}
}

// reportBufferChange records a buffer edit or a return to disk content when a buffer
// closes.
//
// Takes uri (protocol.DocumentURI) which identifies the document.
func (c *DocumentCache) reportBufferChange(uri protocol.DocumentURI) {
	if c.sourceIndex == nil {
		return
	}
	c.sourceIndex.FileChanged(uri.Filename())
}

// reportWatchedChanges tells the source index about files the client saw change on disk.
//
// Takes changes ([]*protocol.FileEvent) which are the client's watched file events.
func (c *DocumentCache) reportWatchedChanges(changes []*protocol.FileEvent) {
	if c.sourceIndex == nil {
		return
	}
	for _, change := range changes {
		if change.Type == protocol.FileChangeTypeChanged {
			c.sourceIndex.FileChanged(change.URI.Filename())
			continue
		}
		c.sourceIndex.FileAddedOrRemoved(change.URI.Filename())
	}
}

// declareWatchedCoverage adds the connection's workspace folders to the source index's
// watch coverage. The index combines coverage across connections.
//
// Takes connection (uint64) which identifies the connection declaring the coverage.
// Takes workspaceRoots ([]string) which are the absolute paths of the client's workspace
// folders.
//
// Concurrency: Safe for concurrent use.
func (c *DocumentCache) declareWatchedCoverage(connection uint64, workspaceRoots []string) {
	if c == nil || c.sourceIndex == nil {
		return
	}
	c.coverageMu.Lock()
	defer c.coverageMu.Unlock()
	c.coverage[connection] = slices.Clone(workspaceRoots)
	c.publishCoverageLocked()
}

// withdrawWatchedCoverage removes the closing connection's folders from the combined
// coverage.
//
// Takes connection (uint64) which identifies the ending connection.
//
// Concurrency: Safe for concurrent use.
func (c *DocumentCache) withdrawWatchedCoverage(connection uint64) {
	if c == nil || c.sourceIndex == nil {
		return
	}
	c.coverageMu.Lock()
	defer c.coverageMu.Unlock()
	if _, declared := c.coverage[connection]; !declared {
		return
	}
	delete(c.coverage, connection)
	c.publishCoverageLocked()
}

// newConnectionID issues the ID of a connection sharing the cache.
//
// Returns uint64 which is unique for the cache, or zero for a nil cache.
func (c *DocumentCache) newConnectionID() uint64 {
	if c == nil {
		return 0
	}
	return c.connections.Add(1)
}

// publishCoverageLocked updates the index with the folders watched by at least one
// connection. The caller holds coverageMu.
func (c *DocumentCache) publishCoverageLocked() {
	if len(c.coverage) == 0 {
		c.sourceIndex.SetCoverage(nil, false)
		return
	}
	var roots []string
	for _, connectionRoots := range c.coverage {
		roots = append(roots, connectionRoots...)
	}
	c.sourceIndex.SetCoverage(watchedSourcesCoverage(roots), true)
}

// watchedSourcesCoverage builds the coverage predicate for watched source files.
//
// Takes workspaceRoots ([]string) which lists the registered workspace folders.
//
// Returns func(path string) bool which reports whether a .pk, .pkc or .go file lies
// beneath a registered folder.
func watchedSourcesCoverage(workspaceRoots []string) func(path string) bool {
	roots := make([]string, 0, len(workspaceRoots))
	for _, root := range workspaceRoots {
		if root != "" {
			roots = append(roots, strings.TrimSuffix(filepath.Clean(root), string(filepath.Separator))+string(filepath.Separator))
		}
	}
	return func(path string) bool {
		switch filepath.Ext(path) {
		case ".pk", ".pkc", ".go":
		default:
			return false
		}
		return slices.ContainsFunc(roots, func(root string) bool { return strings.HasPrefix(path, root) })
	}
}
