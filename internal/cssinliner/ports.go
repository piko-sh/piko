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

package cssinliner

import (
	"context"
	"io/fs"
	"path/filepath"
	"time"
)

const (
	// memoryFileMode gives an in-memory file the mode of a read-only regular file.
	memoryFileMode fs.FileMode = 0o444
)

// FSReaderPort defines the contract for reading files from the filesystem.
type FSReaderPort interface {
	// ReadFile reads the contents of the file at the given path.
	//
	// Takes filePath (string) which is the path to the file to read.
	//
	// Returns []byte which contains the file contents.
	// Returns error when the file cannot be read.
	ReadFile(ctx context.Context, filePath string) ([]byte, error)

	// StatFile describes the file at the given path without reading its contents.
	//
	// Takes filePath (string) which is the path to the file to describe.
	//
	// Returns fs.FileInfo which describes the file.
	// Returns error which wraps fs.ErrNotExist when the file does not exist.
	StatFile(ctx context.Context, filePath string) (fs.FileInfo, error)
}

// memoryFileInfo describes a regular file held in memory, such as an unsaved editor
// buffer, which has no modification time of its own.
type memoryFileInfo struct {
	// name is the base name of the file.
	name string

	// size is the length of the file's contents in bytes.
	size int64
}

// Name returns the base name of the file.
//
// Returns string which is the base name.
func (i memoryFileInfo) Name() string { return i.name }

// Size returns the length of the file's contents in bytes.
//
// Returns int64 which is the size.
func (i memoryFileInfo) Size() int64 { return i.size }

// Mode reports a read-only regular file.
//
// Returns fs.FileMode which is the file mode.
func (memoryFileInfo) Mode() fs.FileMode { return memoryFileMode }

// ModTime returns the zero time because in-memory contents carry no modification time.
//
// Returns time.Time which is the zero time.
func (memoryFileInfo) ModTime() time.Time { return time.Time{} }

// IsDir reports false because an in-memory file is never a directory.
//
// Returns bool which is always false.
func (memoryFileInfo) IsDir() bool { return false }

// Sys returns nil because no underlying data source exists.
//
// Returns any which is always nil.
func (memoryFileInfo) Sys() any { return nil }

// NewMemoryFileInfo describes a regular file whose contents are held in memory.
//
// Takes filePath (string) which is the path of the file.
// Takes content ([]byte) which is the file's contents.
//
// Returns fs.FileInfo which reports the base name, the content length and a read-only
// regular file mode.
func NewMemoryFileInfo(filePath string, content []byte) fs.FileInfo {
	return memoryFileInfo{name: filepath.Base(filePath), size: int64(len(content))}
}
