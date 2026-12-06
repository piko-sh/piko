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

package wasm_adapters

import (
	"context"
	"fmt"
	"io/fs"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"piko.sh/piko/internal/annotator/annotator_domain"
	"piko.sh/piko/internal/cssinliner"
	"piko.sh/piko/internal/generator/generator_domain"
)

const (
	// pathSep is the forward slash used to separate parts of normalised paths.
	pathSep = "/"
)

// InMemoryFSReader implements FSReaderPort using an in-memory file map. It is used for
// WASM contexts where file system access is not available.
//
// The reader supports both exact path matches and path normalisation, making it flexible
// for different path formats used by callers.
type InMemoryFSReader struct {
	// files maps file paths to their content as byte slices.
	files map[string][]byte

	// mu guards access to files for safe concurrent reads and writes.
	mu sync.RWMutex
}

var (
	_ annotator_domain.FSReaderPort = (*InMemoryFSReader)(nil)

	_ generator_domain.FSReaderPort = (*InMemoryFSReader)(nil)

	_ generator_domain.GeneratedFileListerPort = (*InMemoryFSWriter)(nil)
)

// NewInMemoryFSReader creates a new in-memory file reader from a map of file paths to
// their contents.
//
// Takes files (map[string]string) which maps file paths to their contents.
//
// Returns *InMemoryFSReader which is ready for reading files.
func NewInMemoryFSReader(files map[string]string) *InMemoryFSReader {
	byteFiles := make(map[string][]byte, len(files))
	for path, content := range files {
		normalised := filepath.ToSlash(filepath.Clean(path))
		byteFiles[normalised] = []byte(content)
	}
	return &InMemoryFSReader{files: byteFiles, mu: sync.RWMutex{}}
}

// NewInMemoryFSReaderFromBytes creates an in-memory file reader from a map of file paths
// to their byte contents.
//
// Takes files (map[string][]byte) which maps file paths to their contents.
//
// Returns *InMemoryFSReader which is ready for reading files.
func NewInMemoryFSReaderFromBytes(files map[string][]byte) *InMemoryFSReader {
	byteFiles := make(map[string][]byte, len(files))
	for path, content := range files {
		normalised := filepath.ToSlash(filepath.Clean(path))
		byteFiles[normalised] = content
	}
	return &InMemoryFSReader{files: byteFiles, mu: sync.RWMutex{}}
}

// ReadFile reads the contents of a file from the in-memory file system.
//
// Takes filePath (string) which is the path to the file to read.
//
// Returns []byte which contains the file contents.
// Returns error which wraps fs.ErrNotExist when the file is not found.
func (r *InMemoryFSReader) ReadFile(_ context.Context, filePath string) ([]byte, error) {
	content, ok := r.lookup(filePath)
	if !ok {
		return nil, fmt.Errorf("file not found in in-memory FS: %s: %w", filePath, fs.ErrNotExist)
	}
	return content, nil
}

// StatFile describes a file in the in-memory file system.
//
// Takes filePath (string) which is the path to the file to describe.
//
// Returns fs.FileInfo which reports the file's name and size.
// Returns error which wraps fs.ErrNotExist when the file is not found.
func (r *InMemoryFSReader) StatFile(_ context.Context, filePath string) (fs.FileInfo, error) {
	content, ok := r.lookup(filePath)
	if !ok {
		return nil, fmt.Errorf("file not found in in-memory FS: %s: %w", filePath, fs.ErrNotExist)
	}
	return cssinliner.NewMemoryFileInfo(filePath, content), nil
}

// AddFile adds or updates a file in the in-memory file system.
//
// Takes path (string) which is the file path.
// Takes content ([]byte) which is the file content.
//
// Safe for concurrent use.
func (r *InMemoryFSReader) AddFile(path string, content []byte) {
	r.mu.Lock()
	defer r.mu.Unlock()

	normalised := filepath.ToSlash(filepath.Clean(path))
	r.files[normalised] = content
}

// GetFiles returns a copy of all files in the in-memory file system.
//
// Returns map[string][]byte which maps paths to contents.
//
// Safe for concurrent use.
func (r *InMemoryFSReader) GetFiles() map[string][]byte {
	r.mu.RLock()
	defer r.mu.RUnlock()

	result := make(map[string][]byte, len(r.files))
	maps.Copy(result, r.files)
	return result
}

// lookup finds a file's contents, accepting the path with or without a leading slash.
//
// Takes filePath (string) which is the path to find.
//
// Returns []byte which is the file's contents.
// Returns bool which is false when no file matches.
//
// Concurrency: Safe for concurrent use.
func (r *InMemoryFSReader) lookup(filePath string) ([]byte, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	normalised := filepath.ToSlash(filepath.Clean(filePath))

	if content, ok := r.files[normalised]; ok {
		return content, true
	}

	withoutLeading := strings.TrimPrefix(normalised, "/")
	if content, ok := r.files[withoutLeading]; ok {
		return content, true
	}

	content, ok := r.files["/"+withoutLeading]
	return content, ok
}

// InMemoryFSWriter implements FSWriterPort using an in-memory file map. It captures
// written files for retrieval in WASM or testing contexts.
type InMemoryFSWriter struct {
	// written maps file paths to their contents.
	written map[string][]byte

	// mu guards concurrent access to the written map.
	mu sync.RWMutex
}

// NewInMemoryFSWriter creates a new in-memory file writer.
//
// Returns *InMemoryFSWriter which is ready to capture file writes.
func NewInMemoryFSWriter() *InMemoryFSWriter {
	return &InMemoryFSWriter{
		written: make(map[string][]byte),
		mu:      sync.RWMutex{},
	}
}

// WriteFile writes data to the in-memory file system.
//
// Takes filePath (string) which specifies the destination file path.
// Takes data ([]byte) which contains the content to write.
//
// Returns error which is always nil for in-memory writes.
//
// Safe for concurrent use.
func (w *InMemoryFSWriter) WriteFile(_ context.Context, filePath string, data []byte) error {
	w.mu.Lock()
	defer w.mu.Unlock()

	normalised := filepath.ToSlash(filepath.Clean(filePath))
	contentCopy := make([]byte, len(data))
	copy(contentCopy, data)
	w.written[normalised] = contentCopy
	return nil
}

// ListFiles lists the written files under a directory.
//
// Takes path (string) which names the directory to list.
//
// Returns []string which holds the slash-separated file paths in sorted order.
// Returns error which is always nil.
//
// Concurrency: Safe for concurrent use.
func (w *InMemoryFSWriter) ListFiles(path string) ([]string, error) {
	w.mu.RLock()
	defer w.mu.RUnlock()

	prefix := strings.TrimSuffix(filepath.ToSlash(filepath.Clean(path)), pathSep) + pathSep
	var files []string
	for written := range w.written {
		if strings.HasPrefix(written, prefix) {
			files = append(files, written)
		}
	}
	slices.Sort(files)
	return files, nil
}

// GetWrittenFiles returns a copy of all files written to the in-memory file system.
//
// Returns map[string][]byte which maps paths to contents.
//
// Safe for concurrent use.
func (w *InMemoryFSWriter) GetWrittenFiles() map[string][]byte {
	w.mu.RLock()
	defer w.mu.RUnlock()

	result := make(map[string][]byte, len(w.written))
	maps.Copy(result, w.written)
	return result
}

// GetWrittenFile returns the content of a single written file.
//
// Takes path (string) which is the file path to retrieve.
//
// Returns []byte which contains the file content.
// Returns bool which is true if the file exists.
//
// Safe for concurrent use.
func (w *InMemoryFSWriter) GetWrittenFile(path string) ([]byte, bool) {
	w.mu.RLock()
	defer w.mu.RUnlock()

	normalised := filepath.ToSlash(filepath.Clean(path))
	content, ok := w.written[normalised]
	return content, ok
}

// Clear removes all written files from the in-memory file system.
//
// Safe for concurrent use.
func (w *InMemoryFSWriter) Clear() {
	w.mu.Lock()
	defer w.mu.Unlock()

	w.written = make(map[string][]byte)
}
