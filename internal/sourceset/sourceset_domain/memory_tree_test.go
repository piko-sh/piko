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

package sourceset_domain_test

import (
	"io/fs"
	"maps"
	"path"
	"slices"
	"strings"
	"time"

	"piko.sh/piko/internal/sourceset/sourceset_domain"
)

const (
	memoryDirMode  fs.FileMode = 0o555
	memoryFileMode fs.FileMode = 0o444
)

type memoryTree struct {
	files map[string]string
}

var (
	_ sourceset_domain.SourceTreePort = (*memoryTree)(nil)
)

func newMemoryTree(files map[string]string) *memoryTree {
	return &memoryTree{files: files}
}

func (t *memoryTree) Stat(relPath string) (fs.FileInfo, error) {
	relPath = strings.Trim(relPath, "/")
	if content, ok := t.files[relPath]; ok {
		return memoryEntry{name: path.Base(relPath), size: int64(len(content)), dir: false}, nil
	}
	for file := range t.files {
		if strings.HasPrefix(file, relPath+"/") {
			return memoryEntry{name: path.Base(relPath), size: 0, dir: true}, nil
		}
	}
	return nil, &fs.PathError{Op: "stat", Path: relPath, Err: fs.ErrNotExist}
}

func (t *memoryTree) WalkDir(relPath string, walkFunction fs.WalkDirFunc) error {
	prefix := strings.Trim(relPath, "/") + "/"
	for _, file := range slices.Sorted(maps.Keys(t.files)) {
		if !strings.HasPrefix(file, prefix) {
			continue
		}
		entry := memoryEntry{name: path.Base(file), size: int64(len(t.files[file])), dir: false}
		if err := walkFunction(file, entry, nil); err != nil {
			return err
		}
	}
	return nil
}

type memoryEntry struct {
	name string
	size int64
	dir  bool
}

func (e memoryEntry) Name() string { return e.name }

func (e memoryEntry) Size() int64 { return e.size }

func (e memoryEntry) IsDir() bool { return e.dir }

func (e memoryEntry) Mode() fs.FileMode {
	if e.dir {
		return fs.ModeDir | memoryDirMode
	}
	return memoryFileMode
}

func (e memoryEntry) Type() fs.FileMode { return e.Mode().Type() }

func (memoryEntry) ModTime() time.Time { return time.Time{} }

func (memoryEntry) Sys() any { return nil }

func (e memoryEntry) Info() (fs.FileInfo, error) { return e, nil }
