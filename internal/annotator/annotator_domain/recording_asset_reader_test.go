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
	"fmt"
	"io/fs"
	"testing"
	"testing/fstest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/cssinliner"
)

type assetStateReader struct {
	errors      map[string]error
	directories map[string]struct{}
}

func (r assetStateReader) ReadFile(_ context.Context, filePath string) ([]byte, error) {
	if err, failed := r.errors[filePath]; failed {
		return nil, err
	}
	return []byte("asset"), nil
}

func (r assetStateReader) StatFile(_ context.Context, filePath string) (fs.FileInfo, error) {
	if err, failed := r.errors[filePath]; failed {
		return nil, err
	}
	if _, isDirectory := r.directories[filePath]; isDirectory {
		return fstest.MapFS{"directory/file": {}}.Stat("directory")
	}
	return cssinliner.NewMemoryFileInfo(filePath, []byte("asset")), nil
}

func TestRecordingAssetReaderRecordsEveryCheckInOrder(t *testing.T) {
	t.Parallel()

	reader := newRecordingAssetReader(assetStateReader{errors: map[string]error{
		"/project/missing.png":    fmt.Errorf("reading: %w", fs.ErrNotExist),
		"/project/forbidden.png":  fmt.Errorf("reading: %w", fs.ErrPermission),
		"/project/unexpected.png": errors.New("device not ready"),
	}})
	assert.Nil(t, reader.recordedChecks())

	for _, path := range []string{"/project/present.png", "/project/missing.png", "/project/forbidden.png", "/project/unexpected.png"} {
		_, _ = reader.ReadFile(t.Context(), path)
	}

	assert.Equal(t, []annotator_dto.AssetCheck{
		{Path: "/project/present.png", State: annotator_dto.AssetPresent},
		{Path: "/project/missing.png", State: annotator_dto.AssetMissing},
		{Path: "/project/forbidden.png", State: annotator_dto.AssetUnreadable},
		{Path: "/project/unexpected.png", State: annotator_dto.AssetUnreadable},
	}, reader.recordedChecks())
}

func TestRecordingAssetReaderPassesContentAndErrorThrough(t *testing.T) {
	t.Parallel()

	failure := fmt.Errorf("reading: %w", fs.ErrNotExist)
	reader := newRecordingAssetReader(assetStateReader{errors: map[string]error{"/project/missing.png": failure}})

	content, err := reader.ReadFile(t.Context(), "/project/present.png")
	require.NoError(t, err)
	assert.Equal(t, []byte("asset"), content)

	_, err = reader.ReadFile(t.Context(), "/project/missing.png")
	assert.ErrorIs(t, err, failure)
}

func TestRecordingAssetReaderRecordsEveryStatInOrder(t *testing.T) {
	t.Parallel()

	reader := newRecordingAssetReader(assetStateReader{
		errors: map[string]error{
			"/project/missing.png":   fmt.Errorf("describing: %w", fs.ErrNotExist),
			"/project/forbidden.png": fmt.Errorf("describing: %w", fs.ErrPermission),
		},
		directories: map[string]struct{}{"/project/images": {}},
	})

	for _, path := range []string{"/project/present.png", "/project/missing.png", "/project/forbidden.png", "/project/images"} {
		_, _ = reader.StatFile(t.Context(), path)
	}

	assert.Equal(t, []annotator_dto.AssetCheck{
		{Path: "/project/present.png", State: annotator_dto.AssetPresent},
		{Path: "/project/missing.png", State: annotator_dto.AssetMissing},
		{Path: "/project/forbidden.png", State: annotator_dto.AssetUnreadable},
		{Path: "/project/images", State: annotator_dto.AssetUnreadable},
	}, reader.recordedChecks())
}

func TestRecordingAssetReaderPassesStatAndErrorThrough(t *testing.T) {
	t.Parallel()

	failure := fmt.Errorf("describing: %w", fs.ErrNotExist)
	reader := newRecordingAssetReader(assetStateReader{errors: map[string]error{"/project/missing.png": failure}})

	info, err := reader.StatFile(t.Context(), "/project/present.png")
	require.NoError(t, err)
	assert.Equal(t, int64(len("asset")), info.Size())

	_, err = reader.StatFile(t.Context(), "/project/missing.png")
	assert.ErrorIs(t, err, failure)
}
