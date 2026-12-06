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

package files

import (
	"sync"
	"time"
)

// FileRecord represents a file that has been uploaded to S3 storage.
type FileRecord struct {
	Key         string `json:"key"`
	FileName    string `json:"file_name"`
	Size        int64  `json:"size"`
	ContentType string `json:"content_type"`
	UploadedAt  string `json:"uploaded_at"`
	Method      string `json:"method"` // "direct" or "presigned"
}

type fileStore struct {
	mu    sync.RWMutex
	files []FileRecord
}

var fileRegistry = &fileStore{}

// Add appends a file record to the registry.
func (s *fileStore) Add(r FileRecord) {
	if r.UploadedAt == "" {
		r.UploadedAt = time.Now().Format(time.RFC3339)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.files = append(s.files, r)
}

// All returns a copy of all file records.
func (s *fileStore) All() []FileRecord {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]FileRecord, len(s.files))
	copy(out, s.files)
	return out
}

// AllFiles returns a copy of all uploaded file records.
func AllFiles() []FileRecord {
	return fileRegistry.All()
}
