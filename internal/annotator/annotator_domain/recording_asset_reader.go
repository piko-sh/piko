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
	"errors"
	"io/fs"
	"sync"

	"piko.sh/piko/internal/annotator/annotator_dto"
)

// recordingAssetReader wraps an FSReaderPort and records every static asset file the
// final transformations check, with what each check found.
//
// Asset dependency collection describes a file only to check that it exists, so the
// recorded checks are every file system fact a component's asset diagnostics rest on. A
// cache of annotation results verifies them before serving a result again. Safe for
// concurrent use.
type recordingAssetReader struct {
	// inner is the underlying reader that performs the actual I/O.
	inner FSReaderPort

	// checks lists the recorded checks in the order made, under mu.
	checks []annotator_dto.AssetCheck

	// mu guards checks.
	mu sync.Mutex
}

// newRecordingAssetReader wraps inner so that every check it serves is recorded.
//
// Takes inner (FSReaderPort) which performs the underlying file reads.
//
// Returns *recordingAssetReader which is ready to use as an FSReaderPort.
func newRecordingAssetReader(inner FSReaderPort) *recordingAssetReader {
	return &recordingAssetReader{inner: inner, checks: nil, mu: sync.Mutex{}}
}

// ReadFile delegates to the inner reader and records the path with what the read found.
//
// Takes filePath (string) which is the asset file to read.
//
// Returns []byte which holds the file contents.
// Returns error which is the inner reader's error.
//
// Concurrency: Safe for concurrent use under mu.
func (r *recordingAssetReader) ReadFile(ctx context.Context, filePath string) ([]byte, error) {
	content, err := r.inner.ReadFile(ctx, filePath)
	r.mu.Lock()
	r.checks = append(r.checks, annotator_dto.AssetCheck{Path: filePath, State: assetCheckStateOf(err)})
	r.mu.Unlock()
	return content, err
}

// StatFile delegates to the inner reader and records the path with what the description
// found.
//
// Takes filePath (string) which is the asset file to describe.
//
// Returns fs.FileInfo which describes the file.
// Returns error which is the inner reader's error.
//
// Concurrency: Safe for concurrent use under mu.
func (r *recordingAssetReader) StatFile(ctx context.Context, filePath string) (fs.FileInfo, error) {
	info, err := r.inner.StatFile(ctx, filePath)
	r.mu.Lock()
	r.checks = append(r.checks, annotator_dto.AssetCheck{Path: filePath, State: assetStatStateOf(info, err)})
	r.mu.Unlock()
	return info, err
}

// recordedChecks returns a copy of the recorded checks in the order made.
//
// Returns []annotator_dto.AssetCheck which is nil when nothing was checked.
//
// Concurrency: Safe for concurrent use under mu.
func (r *recordingAssetReader) recordedChecks() []annotator_dto.AssetCheck {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.checks) == 0 {
		return nil
	}
	return append([]annotator_dto.AssetCheck(nil), r.checks...)
}

// assetCheckStateOf classifies the outcome of reading an asset file.
//
// Takes err (error) which is the read's error, or nil.
//
// Returns annotator_dto.AssetCheckState which is AssetPresent without an error,
// AssetMissing when the file does not exist and AssetUnreadable otherwise.
func assetCheckStateOf(err error) annotator_dto.AssetCheckState {
	switch {
	case err == nil:
		return annotator_dto.AssetPresent
	case errors.Is(err, fs.ErrNotExist):
		return annotator_dto.AssetMissing
	default:
		return annotator_dto.AssetUnreadable
	}
}

// assetStatStateOf classifies the outcome of describing an asset file.
//
// Takes info (fs.FileInfo) which describes the file when err is nil.
// Takes err (error) which is the description's error, or nil.
//
// Returns annotator_dto.AssetCheckState which is AssetPresent for a regular file,
// AssetMissing when the file does not exist and AssetUnreadable otherwise, including for
// a directory or other non-regular file.
func assetStatStateOf(info fs.FileInfo, err error) annotator_dto.AssetCheckState {
	if err != nil {
		return assetCheckStateOf(err)
	}
	if info == nil || !info.Mode().IsRegular() {
		return annotator_dto.AssetUnreadable
	}
	return annotator_dto.AssetPresent
}
