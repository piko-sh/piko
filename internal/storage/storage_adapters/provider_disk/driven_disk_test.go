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

package provider_disk

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/piko/internal/storage/storage_domain"
	"piko.sh/piko/internal/storage/storage_dto"
	"piko.sh/safedisk"
)

func TestNewDiskProvider(t *testing.T) {
	t.Parallel()

	t.Run("creates provider with sandbox", func(t *testing.T) {
		t.Parallel()

		sandbox := safedisk.NewMockSandbox("/sandbox", safedisk.ModeReadWrite)
		defer func() { _ = sandbox.Close() }()
		provider, err := NewDiskProvider(Config{Sandbox: sandbox})

		require.NoError(t, err)
		assert.NotNil(t, provider)
	})

	t.Run("returns error when no sandbox or base directory", func(t *testing.T) {
		t.Parallel()

		_, err := NewDiskProvider(Config{})

		require.Error(t, err)
		assert.Contains(t, err.Error(), "baseDirectory or sandbox must be provided")
	})
}

func TestDiskProvider_Put(t *testing.T) {
	t.Parallel()

	t.Run("writes file successfully", func(t *testing.T) {
		t.Parallel()

		sandbox := safedisk.NewMockSandbox("/sandbox", safedisk.ModeReadWrite)
		defer func() { _ = sandbox.Close() }()
		provider, _ := NewDiskProvider(Config{Sandbox: sandbox})

		params := &storage_dto.PutParams{
			Repository: "repo",
			Key:        "test.txt",
			Reader:     bytes.NewReader([]byte("hello world")),
		}

		err := provider.Put(context.Background(), params)

		require.NoError(t, err)
	})

	t.Run("returns error for empty key", func(t *testing.T) {
		t.Parallel()

		sandbox := safedisk.NewMockSandbox("/sandbox", safedisk.ModeReadWrite)
		defer func() { _ = sandbox.Close() }()
		provider, _ := NewDiskProvider(Config{Sandbox: sandbox})

		params := &storage_dto.PutParams{
			Repository: "repo",
			Key:        "",
			Reader:     bytes.NewReader([]byte("data")),
		}

		err := provider.Put(context.Background(), params)

		require.Error(t, err)
		assert.Contains(t, err.Error(), "object key cannot be empty")
	})

	t.Run("returns error when MkdirAll fails", func(t *testing.T) {
		t.Parallel()

		sandbox := safedisk.NewMockSandbox("/sandbox", safedisk.ModeReadWrite)
		defer func() { _ = sandbox.Close() }()
		sandbox.MkdirAllErr = errors.New("mkdir failed")
		provider, _ := NewDiskProvider(Config{Sandbox: sandbox})

		params := &storage_dto.PutParams{
			Repository: "repo",
			Key:        "file.txt",
			Reader:     bytes.NewReader([]byte("data")),
		}

		err := provider.Put(context.Background(), params)

		require.Error(t, err)
		assert.Contains(t, err.Error(), "failed to create directories")
	})

	t.Run("returns error when CreateTemp fails", func(t *testing.T) {
		t.Parallel()

		sandbox := safedisk.NewMockSandbox("/sandbox", safedisk.ModeReadWrite)
		defer func() { _ = sandbox.Close() }()
		sandbox.CreateTempErr = errors.New("disk full")
		provider, _ := NewDiskProvider(Config{Sandbox: sandbox})

		params := &storage_dto.PutParams{
			Repository: "repo",
			Key:        "file.txt",
			Reader:     bytes.NewReader([]byte("data")),
		}

		err := provider.Put(context.Background(), params)

		require.Error(t, err)
		assert.Contains(t, err.Error(), "failed to create temporary file")
	})

	t.Run("returns error when Rename fails", func(t *testing.T) {
		t.Parallel()

		sandbox := safedisk.NewMockSandbox("/sandbox", safedisk.ModeReadWrite)
		defer func() { _ = sandbox.Close() }()
		sandbox.RenameErr = errors.New("rename failed")
		provider, _ := NewDiskProvider(Config{Sandbox: sandbox})

		params := &storage_dto.PutParams{
			Repository: "repo",
			Key:        "file.txt",
			Reader:     bytes.NewReader([]byte("data")),
		}

		err := provider.Put(context.Background(), params)

		require.Error(t, err)
		assert.Contains(t, err.Error(), "failed to atomically move file")
	})
}

func TestDiskProvider_Get(t *testing.T) {
	t.Parallel()

	t.Run("gets file successfully", func(t *testing.T) {
		t.Parallel()

		sandbox := safedisk.NewMockSandbox("/sandbox", safedisk.ModeReadWrite)
		defer func() { _ = sandbox.Close() }()
		sandbox.AddFile("repo/test.txt", []byte("hello world"))
		provider, _ := NewDiskProvider(Config{Sandbox: sandbox})

		params := storage_dto.GetParams{
			Repository: "repo",
			Key:        "test.txt",
		}

		reader, err := provider.Get(context.Background(), params)

		require.NoError(t, err)
		defer func() { _ = reader.Close() }()

		data, _ := io.ReadAll(reader)
		assert.Equal(t, "hello world", string(data))
	})

	t.Run("returns error for empty key", func(t *testing.T) {
		t.Parallel()

		sandbox := safedisk.NewMockSandbox("/sandbox", safedisk.ModeReadWrite)
		defer func() { _ = sandbox.Close() }()
		provider, _ := NewDiskProvider(Config{Sandbox: sandbox})

		params := storage_dto.GetParams{
			Repository: "repo",
			Key:        "",
		}

		_, err := provider.Get(context.Background(), params)

		require.Error(t, err)
		assert.Contains(t, err.Error(), "object key cannot be empty")
	})

	t.Run("returns error when file not found", func(t *testing.T) {
		t.Parallel()

		sandbox := safedisk.NewMockSandbox("/sandbox", safedisk.ModeReadWrite)
		defer func() { _ = sandbox.Close() }()
		provider, _ := NewDiskProvider(Config{Sandbox: sandbox})

		params := storage_dto.GetParams{
			Repository: "repo",
			Key:        "nonexistent.txt",
		}

		_, err := provider.Get(context.Background(), params)

		require.Error(t, err)
		assert.Contains(t, err.Error(), "object not found")
	})

	t.Run("returns error when Open fails", func(t *testing.T) {
		t.Parallel()

		sandbox := safedisk.NewMockSandbox("/sandbox", safedisk.ModeReadWrite)
		defer func() { _ = sandbox.Close() }()
		sandbox.AddFile("repo/test.txt", []byte("data"))
		sandbox.OpenErr = errors.New("permission denied")
		provider, _ := NewDiskProvider(Config{Sandbox: sandbox})

		params := storage_dto.GetParams{
			Repository: "repo",
			Key:        "test.txt",
		}

		_, err := provider.Get(context.Background(), params)

		require.Error(t, err)
		assert.Contains(t, err.Error(), "failed to open file")
	})
}

func TestDiskProvider_Stat(t *testing.T) {
	t.Parallel()

	t.Run("returns file info", func(t *testing.T) {
		t.Parallel()

		sandbox := safedisk.NewMockSandbox("/sandbox", safedisk.ModeReadWrite)
		defer func() { _ = sandbox.Close() }()
		sandbox.AddFile("repo/test.txt", []byte("hello"))
		provider, _ := NewDiskProvider(Config{Sandbox: sandbox})

		params := storage_dto.GetParams{
			Repository: "repo",
			Key:        "test.txt",
		}

		info, err := provider.Stat(context.Background(), params)

		require.NoError(t, err)
		assert.Equal(t, int64(5), info.Size)
	})

	t.Run("returns error for empty key", func(t *testing.T) {
		t.Parallel()

		sandbox := safedisk.NewMockSandbox("/sandbox", safedisk.ModeReadWrite)
		defer func() { _ = sandbox.Close() }()
		provider, _ := NewDiskProvider(Config{Sandbox: sandbox})

		params := storage_dto.GetParams{
			Repository: "repo",
			Key:        "",
		}

		_, err := provider.Stat(context.Background(), params)

		require.Error(t, err)
	})

	t.Run("returns error when file not found", func(t *testing.T) {
		t.Parallel()

		sandbox := safedisk.NewMockSandbox("/sandbox", safedisk.ModeReadWrite)
		defer func() { _ = sandbox.Close() }()
		provider, _ := NewDiskProvider(Config{Sandbox: sandbox})

		params := storage_dto.GetParams{
			Repository: "repo",
			Key:        "nonexistent.txt",
		}

		_, err := provider.Stat(context.Background(), params)

		require.Error(t, err)
		assert.Contains(t, err.Error(), "object not found")
	})

	t.Run("returns error when Stat fails", func(t *testing.T) {
		t.Parallel()

		sandbox := safedisk.NewMockSandbox("/sandbox", safedisk.ModeReadWrite)
		defer func() { _ = sandbox.Close() }()
		sandbox.AddFile("repo/test.txt", []byte("data"))
		sandbox.StatErr = errors.New("io error")
		provider, _ := NewDiskProvider(Config{Sandbox: sandbox})

		params := storage_dto.GetParams{
			Repository: "repo",
			Key:        "test.txt",
		}

		_, err := provider.Stat(context.Background(), params)

		require.Error(t, err)
		assert.Contains(t, err.Error(), "failed to stat file")
	})
}

func TestDiskProvider_Remove(t *testing.T) {
	t.Parallel()

	t.Run("removes file successfully", func(t *testing.T) {
		t.Parallel()

		sandbox := safedisk.NewMockSandbox("/sandbox", safedisk.ModeReadWrite)
		defer func() { _ = sandbox.Close() }()
		sandbox.AddFile("repo/test.txt", []byte("data"))
		provider, _ := NewDiskProvider(Config{Sandbox: sandbox})

		params := storage_dto.GetParams{
			Repository: "repo",
			Key:        "test.txt",
		}

		err := provider.Remove(context.Background(), params)

		require.NoError(t, err)
	})

	t.Run("returns error for empty key", func(t *testing.T) {
		t.Parallel()

		sandbox := safedisk.NewMockSandbox("/sandbox", safedisk.ModeReadWrite)
		defer func() { _ = sandbox.Close() }()
		provider, _ := NewDiskProvider(Config{Sandbox: sandbox})

		params := storage_dto.GetParams{
			Repository: "repo",
			Key:        "",
		}

		err := provider.Remove(context.Background(), params)

		require.Error(t, err)
	})

	t.Run("returns error when Remove fails", func(t *testing.T) {
		t.Parallel()

		sandbox := safedisk.NewMockSandbox("/sandbox", safedisk.ModeReadWrite)
		defer func() { _ = sandbox.Close() }()
		sandbox.AddFile("repo/test.txt", []byte("data"))
		sandbox.RemoveErr = errors.New("permission denied")
		provider, _ := NewDiskProvider(Config{Sandbox: sandbox})

		params := storage_dto.GetParams{
			Repository: "repo",
			Key:        "test.txt",
		}

		err := provider.Remove(context.Background(), params)

		require.Error(t, err)
		assert.Contains(t, err.Error(), "failed to remove file")
	})
}

func TestDiskProvider_Exists(t *testing.T) {
	t.Parallel()

	t.Run("returns true for existing file", func(t *testing.T) {
		t.Parallel()

		sandbox := safedisk.NewMockSandbox("/sandbox", safedisk.ModeReadWrite)
		defer func() { _ = sandbox.Close() }()
		sandbox.AddFile("repo/test.txt", []byte("data"))
		provider, _ := NewDiskProvider(Config{Sandbox: sandbox})

		params := storage_dto.GetParams{
			Repository: "repo",
			Key:        "test.txt",
		}

		exists, err := provider.Exists(context.Background(), params)

		require.NoError(t, err)
		assert.True(t, exists)
	})

	t.Run("returns false for non-existing file", func(t *testing.T) {
		t.Parallel()

		sandbox := safedisk.NewMockSandbox("/sandbox", safedisk.ModeReadWrite)
		defer func() { _ = sandbox.Close() }()
		provider, _ := NewDiskProvider(Config{Sandbox: sandbox})

		params := storage_dto.GetParams{
			Repository: "repo",
			Key:        "nonexistent.txt",
		}

		exists, err := provider.Exists(context.Background(), params)

		require.NoError(t, err)
		assert.False(t, exists)
	})

	t.Run("returns error for empty key", func(t *testing.T) {
		t.Parallel()

		sandbox := safedisk.NewMockSandbox("/sandbox", safedisk.ModeReadWrite)
		defer func() { _ = sandbox.Close() }()
		provider, _ := NewDiskProvider(Config{Sandbox: sandbox})

		params := storage_dto.GetParams{
			Repository: "repo",
			Key:        "",
		}

		_, err := provider.Exists(context.Background(), params)

		require.Error(t, err)
	})

	t.Run("returns error when Stat fails unexpectedly", func(t *testing.T) {
		t.Parallel()

		sandbox := safedisk.NewMockSandbox("/sandbox", safedisk.ModeReadWrite)
		defer func() { _ = sandbox.Close() }()
		sandbox.AddFile("repo/test.txt", []byte("data"))
		sandbox.StatErr = errors.New("io error")
		provider, _ := NewDiskProvider(Config{Sandbox: sandbox})

		params := storage_dto.GetParams{
			Repository: "repo",
			Key:        "test.txt",
		}

		_, err := provider.Exists(context.Background(), params)

		require.Error(t, err)
		assert.Contains(t, err.Error(), "failed to stat")
	})
}

func TestDiskProvider_Rename(t *testing.T) {
	t.Parallel()

	t.Run("renames file successfully", func(t *testing.T) {
		t.Parallel()

		sandbox := safedisk.NewMockSandbox("/sandbox", safedisk.ModeReadWrite)
		defer func() { _ = sandbox.Close() }()
		sandbox.AddFile("repo/old.txt", []byte("data"))
		provider, _ := NewDiskProvider(Config{Sandbox: sandbox})

		err := provider.Rename(context.Background(), "repo", "old.txt", "new.txt")

		require.NoError(t, err)
	})

	t.Run("returns error when MkdirAll fails", func(t *testing.T) {
		t.Parallel()

		sandbox := safedisk.NewMockSandbox("/sandbox", safedisk.ModeReadWrite)
		defer func() { _ = sandbox.Close() }()
		sandbox.AddFile("repo/old.txt", []byte("data"))
		sandbox.MkdirAllErr = errors.New("mkdir failed")
		provider, _ := NewDiskProvider(Config{Sandbox: sandbox})

		err := provider.Rename(context.Background(), "repo", "old.txt", "subdir/new.txt")

		require.Error(t, err)
		assert.Contains(t, err.Error(), "failed to create destination directories")
	})

	t.Run("returns error when Rename fails", func(t *testing.T) {
		t.Parallel()

		sandbox := safedisk.NewMockSandbox("/sandbox", safedisk.ModeReadWrite)
		defer func() { _ = sandbox.Close() }()
		sandbox.AddFile("repo/old.txt", []byte("data"))
		sandbox.RenameErr = errors.New("rename failed")
		provider, _ := NewDiskProvider(Config{Sandbox: sandbox})

		err := provider.Rename(context.Background(), "repo", "old.txt", "new.txt")

		require.Error(t, err)
		assert.Contains(t, err.Error(), "failed to rename")
	})
}

func TestDiskProvider_Copy(t *testing.T) {
	t.Parallel()

	t.Run("copies file successfully", func(t *testing.T) {
		t.Parallel()

		sandbox := safedisk.NewMockSandbox("/sandbox", safedisk.ModeReadWrite)
		defer func() { _ = sandbox.Close() }()
		sandbox.AddFile("repo/src.txt", []byte("content"))
		provider, _ := NewDiskProvider(Config{Sandbox: sandbox})

		err := provider.Copy(context.Background(), "repo", "src.txt", "dst.txt")

		require.NoError(t, err)
	})

	t.Run("returns error when source file not found", func(t *testing.T) {
		t.Parallel()

		sandbox := safedisk.NewMockSandbox("/sandbox", safedisk.ModeReadWrite)
		defer func() { _ = sandbox.Close() }()
		provider, _ := NewDiskProvider(Config{Sandbox: sandbox})

		err := provider.Copy(context.Background(), "repo", "nonexistent.txt", "dst.txt")

		require.Error(t, err)
		assert.Contains(t, err.Error(), "failed to open source file")
	})

	t.Run("returns error when CreateTemp fails", func(t *testing.T) {
		t.Parallel()

		sandbox := safedisk.NewMockSandbox("/sandbox", safedisk.ModeReadWrite)
		defer func() { _ = sandbox.Close() }()
		sandbox.AddFile("repo/src.txt", []byte("content"))
		sandbox.CreateTempErr = errors.New("disk full")
		provider, _ := NewDiskProvider(Config{Sandbox: sandbox})

		err := provider.Copy(context.Background(), "repo", "src.txt", "dst.txt")

		require.Error(t, err)
		assert.Contains(t, err.Error(), "failed to create temporary file")
	})

	t.Run("returns error when MkdirAll fails", func(t *testing.T) {
		t.Parallel()

		sandbox := safedisk.NewMockSandbox("/sandbox", safedisk.ModeReadWrite)
		defer func() { _ = sandbox.Close() }()
		sandbox.AddFile("repo/src.txt", []byte("content"))
		sandbox.MkdirAllErr = errors.New("permission denied")
		provider, _ := NewDiskProvider(Config{Sandbox: sandbox})

		err := provider.Copy(context.Background(), "repo", "src.txt", "dst.txt")

		require.Error(t, err)
		assert.Contains(t, err.Error(), "failed to create destination directories")
	})

	t.Run("returns error when Rename fails during copy", func(t *testing.T) {
		t.Parallel()

		sandbox := safedisk.NewMockSandbox("/sandbox", safedisk.ModeReadWrite)
		defer func() { _ = sandbox.Close() }()
		sandbox.AddFile("repo/src.txt", []byte("content"))
		sandbox.RenameErr = errors.New("cross-device link")
		provider, _ := NewDiskProvider(Config{Sandbox: sandbox})

		err := provider.Copy(context.Background(), "repo", "src.txt", "dst.txt")

		require.Error(t, err)
		assert.Contains(t, err.Error(), "failed to atomically move file")
	})
}

func TestDiskProvider_Put_WriteFailure(t *testing.T) {
	t.Parallel()

	t.Run("returns error when temp file write fails", func(t *testing.T) {
		t.Parallel()

		sandbox := safedisk.NewMockSandbox("/sandbox", safedisk.ModeReadWrite)
		defer func() { _ = sandbox.Close() }()
		sandbox.NextTempFileWriteErr = errors.New("disk full during write")
		provider, _ := NewDiskProvider(Config{Sandbox: sandbox})

		params := &storage_dto.PutParams{
			Repository: "repo",
			Key:        "file.txt",
			Reader:     bytes.NewReader([]byte("data")),
		}

		err := provider.Put(context.Background(), params)

		require.Error(t, err)
		assert.Contains(t, err.Error(), "failed to write data to temporary file")
	})

	t.Run("returns error when temp file fsync fails", func(t *testing.T) {
		t.Parallel()

		sandbox := safedisk.NewMockSandbox("/sandbox", safedisk.ModeReadWrite)
		defer func() { _ = sandbox.Close() }()
		sandbox.NextTempFileSyncErr = errors.New("fsync failed")
		provider, _ := NewDiskProvider(Config{Sandbox: sandbox})

		params := &storage_dto.PutParams{
			Repository: "repo",
			Key:        "file.txt",
			Reader:     bytes.NewReader([]byte("data")),
		}

		err := provider.Put(context.Background(), params)

		require.Error(t, err)
		assert.Contains(t, err.Error(), "failed to fsync temporary file")
	})
}

func TestDiskProvider_Get_ByteRange(t *testing.T) {
	t.Parallel()

	t.Run("returns partial content for byte range", func(t *testing.T) {
		t.Parallel()

		sandbox := safedisk.NewMockSandbox("/sandbox", safedisk.ModeReadWrite)
		defer func() { _ = sandbox.Close() }()
		sandbox.AddFile("repo/data.txt", []byte("0123456789ABCDEF"))
		provider, _ := NewDiskProvider(Config{Sandbox: sandbox})

		params := storage_dto.GetParams{
			Repository: "repo",
			Key:        "data.txt",
			ByteRange:  &storage_dto.ByteRange{Start: 5, End: 9},
		}

		reader, err := provider.Get(context.Background(), params)

		require.NoError(t, err)
		defer func() { _ = reader.Close() }()

		data, _ := io.ReadAll(reader)
		assert.Equal(t, "56789", string(data))
	})

	t.Run("returns content from offset to end for open-ended range", func(t *testing.T) {
		t.Parallel()

		sandbox := safedisk.NewMockSandbox("/sandbox", safedisk.ModeReadWrite)
		defer func() { _ = sandbox.Close() }()
		sandbox.AddFile("repo/data.txt", []byte("0123456789ABCDEF"))
		provider, _ := NewDiskProvider(Config{Sandbox: sandbox})

		params := storage_dto.GetParams{
			Repository: "repo",
			Key:        "data.txt",
			ByteRange:  &storage_dto.ByteRange{Start: 10, End: -1},
		}

		reader, err := provider.Get(context.Background(), params)

		require.NoError(t, err)
		defer func() { _ = reader.Close() }()

		data, _ := io.ReadAll(reader)
		assert.Equal(t, "ABCDEF", string(data))
	})

	t.Run("returns single byte for single-byte range", func(t *testing.T) {
		t.Parallel()

		sandbox := safedisk.NewMockSandbox("/sandbox", safedisk.ModeReadWrite)
		defer func() { _ = sandbox.Close() }()
		sandbox.AddFile("repo/data.txt", []byte("ABCDEFGHIJ"))
		provider, _ := NewDiskProvider(Config{Sandbox: sandbox})

		params := storage_dto.GetParams{
			Repository: "repo",
			Key:        "data.txt",
			ByteRange:  &storage_dto.ByteRange{Start: 3, End: 3},
		}

		reader, err := provider.Get(context.Background(), params)

		require.NoError(t, err)
		defer func() { _ = reader.Close() }()

		data, _ := io.ReadAll(reader)
		assert.Equal(t, "D", string(data))
	})
}

func TestDiskProvider_GetHash(t *testing.T) {
	t.Parallel()

	t.Run("returns hash for existing file", func(t *testing.T) {
		t.Parallel()

		sandbox := safedisk.NewMockSandbox("/sandbox", safedisk.ModeReadWrite)
		defer func() { _ = sandbox.Close() }()
		sandbox.AddFile("repo/file.txt", []byte("hash me"))
		provider, _ := NewDiskProvider(Config{Sandbox: sandbox})

		hash, err := provider.GetHash(context.Background(), storage_dto.GetParams{
			Repository: "repo",
			Key:        "file.txt",
		})

		require.NoError(t, err)
		assert.NotEmpty(t, hash)
		assert.Len(t, hash, 64, "SHA256 hex should be 64 characters")
	})

	t.Run("returns error for non-existent file", func(t *testing.T) {
		t.Parallel()

		sandbox := safedisk.NewMockSandbox("/sandbox", safedisk.ModeReadWrite)
		defer func() { _ = sandbox.Close() }()
		provider, _ := NewDiskProvider(Config{Sandbox: sandbox})

		_, err := provider.GetHash(context.Background(), storage_dto.GetParams{
			Repository: "repo",
			Key:        "missing.txt",
		})

		require.Error(t, err)
		assert.Contains(t, err.Error(), "not found")
	})

	t.Run("returns error for empty key", func(t *testing.T) {
		t.Parallel()

		sandbox := safedisk.NewMockSandbox("/sandbox", safedisk.ModeReadWrite)
		defer func() { _ = sandbox.Close() }()
		provider, _ := NewDiskProvider(Config{Sandbox: sandbox})

		_, err := provider.GetHash(context.Background(), storage_dto.GetParams{
			Repository: "repo",
			Key:        "",
		})

		require.Error(t, err)
		assert.Contains(t, err.Error(), "object key cannot be empty")
	})
}

func TestDiskProvider_Metadata(t *testing.T) {
	t.Parallel()

	t.Run("writes and reads metadata sidecar", func(t *testing.T) {
		t.Parallel()

		sandbox := safedisk.NewMockSandbox("/sandbox", safedisk.ModeReadWrite)
		defer func() { _ = sandbox.Close() }()
		provider, _ := NewDiskProvider(Config{Sandbox: sandbox})

		params := &storage_dto.PutParams{
			Repository: "repo",
			Key:        "with-meta.txt",
			Reader:     bytes.NewReader([]byte("data")),
			Metadata:   map[string]string{"x-custom": "value", "author": "test"},
		}

		err := provider.Put(context.Background(), params)
		require.NoError(t, err)

		info, err := provider.Stat(context.Background(), storage_dto.GetParams{
			Repository: "repo",
			Key:        "with-meta.txt",
		})
		require.NoError(t, err)
		assert.Equal(t, "value", info.Metadata["x-custom"])
		assert.Equal(t, "test", info.Metadata["author"])
	})

	t.Run("nil metadata does not create sidecar", func(t *testing.T) {
		t.Parallel()

		sandbox := safedisk.NewMockSandbox("/sandbox", safedisk.ModeReadWrite)
		defer func() { _ = sandbox.Close() }()
		provider, _ := NewDiskProvider(Config{Sandbox: sandbox})

		params := &storage_dto.PutParams{
			Repository: "repo",
			Key:        "no-meta.txt",
			Reader:     bytes.NewReader([]byte("data")),
		}

		err := provider.Put(context.Background(), params)
		require.NoError(t, err)

		info, err := provider.Stat(context.Background(), storage_dto.GetParams{
			Repository: "repo",
			Key:        "no-meta.txt",
		})
		require.NoError(t, err)
		assert.Nil(t, info.Metadata)
	})
}

func TestDiskProvider_CopyToAnotherRepository(t *testing.T) {
	t.Parallel()

	t.Run("copies between repositories", func(t *testing.T) {
		t.Parallel()

		sandbox := safedisk.NewMockSandbox("/sandbox", safedisk.ModeReadWrite)
		defer func() { _ = sandbox.Close() }()
		sandbox.AddFile("src-repo/file.txt", []byte("cross-repo data"))
		provider, _ := NewDiskProvider(Config{Sandbox: sandbox})

		err := provider.CopyToAnotherRepository(
			context.Background(),
			"src-repo", "file.txt", "dst-repo", "copied.txt",
		)

		require.NoError(t, err)
	})

	t.Run("returns error for empty source key", func(t *testing.T) {
		t.Parallel()

		sandbox := safedisk.NewMockSandbox("/sandbox", safedisk.ModeReadWrite)
		defer func() { _ = sandbox.Close() }()
		provider, _ := NewDiskProvider(Config{Sandbox: sandbox})

		err := provider.CopyToAnotherRepository(
			context.Background(),
			"src-repo", "", "dst-repo", "dst.txt",
		)

		require.Error(t, err)
		assert.Contains(t, err.Error(), "invalid source key")
	})

	t.Run("returns error for empty destination key", func(t *testing.T) {
		t.Parallel()

		sandbox := safedisk.NewMockSandbox("/sandbox", safedisk.ModeReadWrite)
		defer func() { _ = sandbox.Close() }()
		provider, _ := NewDiskProvider(Config{Sandbox: sandbox})

		err := provider.CopyToAnotherRepository(
			context.Background(),
			"src-repo", "file.txt", "dst-repo", "",
		)

		require.Error(t, err)
		assert.Contains(t, err.Error(), "invalid destination key")
	})
}

func TestDiskProvider_PutMany(t *testing.T) {
	t.Parallel()

	t.Run("uploads batch successfully", func(t *testing.T) {
		t.Parallel()

		sandbox := safedisk.NewMockSandbox("/sandbox", safedisk.ModeReadWrite)
		defer func() { _ = sandbox.Close() }()
		provider, _ := NewDiskProvider(Config{Sandbox: sandbox})

		objects := make([]storage_dto.PutObjectSpec, 3)
		for i := range 3 {
			objects[i] = storage_dto.PutObjectSpec{
				Key:         fmt.Sprintf("batch/%d.txt", i),
				Reader:      strings.NewReader(fmt.Sprintf("content %d", i)),
				Size:        int64(len(fmt.Sprintf("content %d", i))),
				ContentType: "text/plain",
			}
		}

		result, err := provider.PutMany(context.Background(), &storage_dto.PutManyParams{
			Repository:      "repo",
			Objects:         objects,
			Concurrency:     3,
			ContinueOnError: true,
		})

		require.NoError(t, err)
		assert.Equal(t, 3, result.TotalRequested)
		assert.Equal(t, 3, result.TotalSuccessful)
		assert.Equal(t, 0, result.TotalFailed)
		assert.Len(t, result.SuccessfulKeys, 3)
	})

	t.Run("returns empty result for empty batch", func(t *testing.T) {
		t.Parallel()

		sandbox := safedisk.NewMockSandbox("/sandbox", safedisk.ModeReadWrite)
		defer func() { _ = sandbox.Close() }()
		provider, _ := NewDiskProvider(Config{Sandbox: sandbox})

		result, err := provider.PutMany(context.Background(), &storage_dto.PutManyParams{
			Repository:      "repo",
			Objects:         nil,
			ContinueOnError: true,
		})

		require.NoError(t, err)
		assert.Equal(t, 0, result.TotalRequested)
		assert.Equal(t, 0, result.TotalSuccessful)
	})

	t.Run("continues on error when ContinueOnError is true", func(t *testing.T) {
		t.Parallel()

		sandbox := safedisk.NewMockSandbox("/sandbox", safedisk.ModeReadWrite)
		defer func() { _ = sandbox.Close() }()
		provider, _ := NewDiskProvider(Config{Sandbox: sandbox})

		objects := []storage_dto.PutObjectSpec{
			{Key: "good.txt", Reader: strings.NewReader("data"), Size: 4, ContentType: "text/plain"},
			{Key: "", Reader: strings.NewReader("data"), Size: 4, ContentType: "text/plain"},
			{Key: "also-good.txt", Reader: strings.NewReader("data"), Size: 4, ContentType: "text/plain"},
		}

		result, err := provider.PutMany(context.Background(), &storage_dto.PutManyParams{
			Repository:      "repo",
			Objects:         objects,
			ContinueOnError: true,
		})

		require.NoError(t, err)
		assert.Equal(t, 3, result.TotalRequested)
		assert.Equal(t, 2, result.TotalSuccessful)
		assert.Equal(t, 1, result.TotalFailed)
		assert.Len(t, result.FailedKeys, 1)
	})

	t.Run("stops on first error when ContinueOnError is false", func(t *testing.T) {
		t.Parallel()

		sandbox := safedisk.NewMockSandbox("/sandbox", safedisk.ModeReadWrite)
		defer func() { _ = sandbox.Close() }()
		provider, _ := NewDiskProvider(Config{Sandbox: sandbox})

		objects := []storage_dto.PutObjectSpec{
			{Key: "", Reader: strings.NewReader("data"), Size: 4, ContentType: "text/plain"},
			{Key: "never-reached.txt", Reader: strings.NewReader("data"), Size: 4, ContentType: "text/plain"},
		}

		result, err := provider.PutMany(context.Background(), &storage_dto.PutManyParams{
			Repository:      "repo",
			Objects:         objects,
			ContinueOnError: false,
		})

		require.NoError(t, err)
		assert.Equal(t, 2, result.TotalRequested)
		assert.Equal(t, 0, result.TotalSuccessful)
		assert.Equal(t, 1, result.TotalFailed, "should stop after first failure")
	})
}

func TestDiskProvider_RemoveMany(t *testing.T) {
	t.Parallel()

	t.Run("removes batch successfully", func(t *testing.T) {
		t.Parallel()

		sandbox := safedisk.NewMockSandbox("/sandbox", safedisk.ModeReadWrite)
		defer func() { _ = sandbox.Close() }()
		for i := range 3 {
			sandbox.AddFile(fmt.Sprintf("repo/%d.txt", i), []byte("data"))
		}
		provider, _ := NewDiskProvider(Config{Sandbox: sandbox})

		result, err := provider.RemoveMany(context.Background(), storage_dto.RemoveManyParams{
			Repository:      "repo",
			Keys:            []string{"0.txt", "1.txt", "2.txt"},
			ContinueOnError: true,
		})

		require.NoError(t, err)
		assert.Equal(t, 3, result.TotalRequested)
		assert.Equal(t, 3, result.TotalSuccessful)
		assert.Equal(t, 0, result.TotalFailed)
	})

	t.Run("returns empty result for empty batch", func(t *testing.T) {
		t.Parallel()

		sandbox := safedisk.NewMockSandbox("/sandbox", safedisk.ModeReadWrite)
		defer func() { _ = sandbox.Close() }()
		provider, _ := NewDiskProvider(Config{Sandbox: sandbox})

		result, err := provider.RemoveMany(context.Background(), storage_dto.RemoveManyParams{
			Repository:      "repo",
			Keys:            nil,
			ContinueOnError: true,
		})

		require.NoError(t, err)
		assert.Equal(t, 0, result.TotalRequested)
	})

	t.Run("continues on error when ContinueOnError is true", func(t *testing.T) {
		t.Parallel()

		sandbox := safedisk.NewMockSandbox("/sandbox", safedisk.ModeReadWrite)
		defer func() { _ = sandbox.Close() }()
		sandbox.AddFile("repo/good.txt", []byte("data"))
		sandbox.AddFile("repo/also-good.txt", []byte("data"))
		provider, _ := NewDiskProvider(Config{Sandbox: sandbox})

		result, err := provider.RemoveMany(context.Background(), storage_dto.RemoveManyParams{
			Repository:      "repo",
			Keys:            []string{"good.txt", "", "also-good.txt"},
			ContinueOnError: true,
		})

		require.NoError(t, err)
		assert.Equal(t, 3, result.TotalRequested)
		assert.Equal(t, 2, result.TotalSuccessful)
		assert.Equal(t, 1, result.TotalFailed)
	})
}

func TestDiskProvider_Remove_Idempotent(t *testing.T) {
	t.Parallel()

	sandbox := safedisk.NewMockSandbox("/sandbox", safedisk.ModeReadWrite)
	defer func() { _ = sandbox.Close() }()
	provider, _ := NewDiskProvider(Config{Sandbox: sandbox})

	err := provider.Remove(context.Background(), storage_dto.GetParams{
		Repository: "repo",
		Key:        "never-existed.txt",
	})
	assert.NoError(t, err, "removing non-existent file should succeed silently")
}

func TestDiskProvider_PresignURL(t *testing.T) {
	t.Parallel()

	sandbox := safedisk.NewMockSandbox("/sandbox", safedisk.ModeReadWrite)
	defer func() { _ = sandbox.Close() }()
	provider, _ := NewDiskProvider(Config{Sandbox: sandbox})

	_, err := provider.PresignURL(context.Background(), storage_dto.PresignParams{
		Repository: "repo",
		Key:        "file.txt",
	})
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "not supported")
}

func TestDiskProvider_PresignDownloadURL(t *testing.T) {
	t.Parallel()

	sandbox := safedisk.NewMockSandbox("/sandbox", safedisk.ModeReadWrite)
	defer func() { _ = sandbox.Close() }()
	provider, _ := NewDiskProvider(Config{Sandbox: sandbox})

	_, err := provider.PresignDownloadURL(context.Background(), storage_dto.PresignDownloadParams{
		Repository: "repo",
		Key:        "file.txt",
	})
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "not supported")
}

func TestDiskProvider_Capabilities(t *testing.T) {
	t.Parallel()

	sandbox := safedisk.NewMockSandbox("/sandbox", safedisk.ModeReadWrite)
	defer func() { _ = sandbox.Close() }()
	provider, _ := NewDiskProvider(Config{Sandbox: sandbox})

	assert.False(t, provider.SupportsMultipart())
	assert.False(t, provider.SupportsBatchOperations())
	assert.False(t, provider.SupportsRetry())
	assert.False(t, provider.SupportsCircuitBreaking())
	assert.False(t, provider.SupportsRateLimiting())
	assert.False(t, provider.SupportsPresignedURLs())
}

func TestDiskProvider_Close(t *testing.T) {
	t.Parallel()

	t.Run("closes sandbox successfully", func(t *testing.T) {
		t.Parallel()

		sandbox := safedisk.NewMockSandbox("/sandbox", safedisk.ModeReadWrite)
		defer func() { _ = sandbox.Close() }()
		provider, _ := NewDiskProvider(Config{Sandbox: sandbox})

		err := provider.Close(context.Background())
		assert.NoError(t, err)
	})

	t.Run("returns error when sandbox close fails", func(t *testing.T) {
		t.Parallel()

		sandbox := safedisk.NewMockSandbox("/sandbox", safedisk.ModeReadWrite)
		defer func() { _ = sandbox.Close() }()
		sandbox.CloseErr = errors.New("close failed")
		provider, _ := NewDiskProvider(Config{Sandbox: sandbox})

		err := provider.Close(context.Background())
		assert.Error(t, err)
	})
}

func TestDiskProvider_MetadataSidecar(t *testing.T) {
	t.Parallel()

	sandbox := safedisk.NewMockSandbox("/sandbox", safedisk.ModeReadWrite)
	defer func() { _ = sandbox.Close() }()
	port, err := NewDiskProvider(Config{Sandbox: sandbox})
	require.NoError(t, err)
	provider, ok := port.(*DiskProvider)
	require.True(t, ok)

	provider.writeMetadataSidecar(t.Context(), "repo/a.txt", map[string]string{"k": "v"})
	metadata, err := provider.readMetadataSidecar(t.Context(), "repo/a.txt")
	require.NoError(t, err)
	assert.Equal(t, map[string]string{"k": "v"}, metadata)

	require.NoError(t, sandbox.WriteFile("repo/b.txt"+metadataSidecarSuffix, []byte(`{"old":"json"}`), filePermissions))
	_, err = provider.readMetadataSidecar(t.Context(), "repo/b.txt")
	require.Error(t, err, "a sidecar in an older format is rejected")

	_, err = provider.readMetadataSidecar(t.Context(), "repo/missing.txt")
	require.Error(t, err)

	provider.writeMetadataSidecar(t.Context(), "repo/c.txt", map[string]string{"bad": "\xff"})
	_, err = provider.readMetadataSidecar(t.Context(), "repo/c.txt")
	require.Error(t, err, "an unencodable map writes no sidecar")
}

func TestDiskProvider_MetadataSidecar_RejectsAnOversizedSidecar(t *testing.T) {
	t.Parallel()

	sandbox := safedisk.NewMockSandbox("/sandbox", safedisk.ModeReadWrite)
	defer func() { _ = sandbox.Close() }()
	port, err := NewDiskProvider(Config{Sandbox: sandbox})
	require.NoError(t, err)
	provider, ok := port.(*DiskProvider)
	require.True(t, ok)

	oversized := bytes.Repeat([]byte{0}, int(defaultMaxSidecarBytes)+1)
	require.NoError(t, sandbox.WriteFile("repo/big.txt"+metadataSidecarSuffix, oversized, filePermissions))

	_, err = provider.readMetadataSidecar(t.Context(), "repo/big.txt")
	require.ErrorIs(t, err, storage_domain.ErrDiskObjectTooLarge)
}

func TestDiskProvider_MetadataSidecar_SkipsEmptyMetadata(t *testing.T) {
	t.Parallel()

	sandbox := safedisk.NewMockSandbox("/sandbox", safedisk.ModeReadWrite)
	defer func() { _ = sandbox.Close() }()
	port, err := NewDiskProvider(Config{Sandbox: sandbox})
	require.NoError(t, err)
	provider, ok := port.(*DiskProvider)
	require.True(t, ok)

	provider.writeMetadataSidecar(t.Context(), "repo/empty.txt", nil)

	_, err = provider.readMetadataSidecar(t.Context(), "repo/empty.txt")
	require.Error(t, err, "no sidecar is written for empty metadata")
}

// blockingReader returns some data, then blocks until release is closed and ends the
// stream. started is closed on the first read.
type blockingReader struct {
	started chan struct{}
	release chan struct{}
	sent    bool
}

// Read returns the data on the first call, and afterwards waits for release.
func (r *blockingReader) Read(p []byte) (int, error) {
	if !r.sent {
		r.sent = true
		close(r.started)
		return copy(p, "data"), nil
	}
	<-r.release
	return 0, io.EOF
}

// cancellingReader returns some data and cancels the put's context on its first read.
type cancellingReader struct {
	cancel context.CancelFunc
	sent   bool
}

// Read cancels the context and returns data on the first call, and ends the stream after.
func (r *cancellingReader) Read(p []byte) (int, error) {
	if r.sent {
		return 0, io.EOF
	}
	r.sent = true
	r.cancel()
	return copy(p, "data"), nil
}

// isClosing reports whether Close has started.
func (d *DiskProvider) isClosing() bool {
	d.writesMu.Lock()
	defer d.writesMu.Unlock()
	return d.closing
}

func TestDiskProvider_Close_WaitsForAPutInFlight(t *testing.T) {
	t.Parallel()

	baseDirectory := t.TempDir()
	provider := newRealDiskProvider(t, baseDirectory)
	reader := newBlockingReader()

	putDone := make(chan error, 1)
	go func() {
		putDone <- provider.Put(t.Context(), &storage_dto.PutParams{
			Repository: "repo",
			Key:        "tmp/task",
			Reader:     reader,
		})
	}()
	<-reader.started
	require.Len(t, tempFilesUnder(t, baseDirectory), 1, "the put must be writing its temporary file")

	closeDone := make(chan error, 1)
	go func() { closeDone <- provider.Close(t.Context()) }()
	require.Eventually(t, provider.isClosing, 5*time.Second, time.Millisecond)

	select {
	case err := <-closeDone:
		require.FailNow(t, "Close returned while a put was in flight", "error: %v", err)
	default:
	}

	close(reader.release)
	require.NoError(t, <-putDone)
	require.NoError(t, <-closeDone)

	assert.Empty(t, tempFilesUnder(t, baseDirectory), "no temporary file may be left behind")
	assert.FileExists(t, filepath.Join(baseDirectory, "repo", "tmp", "task"))
}

func TestDiskProvider_Close_StopsWaitingWhenItsContextEnds(t *testing.T) {
	t.Parallel()

	provider := newRealDiskProvider(t, t.TempDir())
	reader := newBlockingReader()

	putDone := make(chan error, 1)
	go func() {
		putDone <- provider.Put(t.Context(), &storage_dto.PutParams{
			Repository: "repo",
			Key:        "file.txt",
			Reader:     reader,
		})
	}()
	<-reader.started

	ctx, cancel := context.WithCancelCause(t.Context())
	closeAbandoned := errors.New("close abandoned while writes are in flight")
	cancel(closeAbandoned)
	err := provider.Close(ctx)

	require.Error(t, err)
	require.ErrorIs(t, err, closeAbandoned)
	assert.Contains(t, err.Error(), "waiting for disk writes in flight")

	close(reader.release)
	assert.Error(t, <-putDone, "a put whose sandbox was closed cannot finish")
}

func TestDiskProvider_Put_RemovesItsTemporaryFileWhenCancelled(t *testing.T) {
	t.Parallel()

	baseDirectory := t.TempDir()
	provider := newRealDiskProvider(t, baseDirectory)

	ctx, cancel := context.WithCancel(t.Context())
	err := provider.Put(ctx, &storage_dto.PutParams{
		Repository: "repo",
		Key:        "tmp/task",
		Reader:     &cancellingReader{cancel: cancel},
	})

	require.Error(t, err)
	require.ErrorIs(t, err, context.Canceled)
	assert.Empty(t, tempFilesUnder(t, baseDirectory), "a cancelled put must remove its temporary file")
	assert.NoFileExists(t, filepath.Join(baseDirectory, "repo", "tmp", "task"))
}

func TestDiskProvider_WritesAfterClose(t *testing.T) {
	t.Parallel()

	baseDirectory := t.TempDir()
	provider := newRealDiskProvider(t, baseDirectory)
	require.NoError(t, provider.Put(t.Context(), &storage_dto.PutParams{
		Repository: "repo",
		Key:        "source.txt",
		Reader:     strings.NewReader("data"),
	}))
	require.NoError(t, provider.Close(t.Context()))
	require.NoError(t, provider.Close(t.Context()), "a second Close does nothing")

	t.Run("put is refused", func(t *testing.T) {
		t.Parallel()

		err := provider.Put(t.Context(), &storage_dto.PutParams{
			Repository: "repo",
			Key:        "file.txt",
			Reader:     strings.NewReader("data"),
		})
		require.ErrorIs(t, err, errDiskProviderClosed)
	})

	t.Run("copy is refused", func(t *testing.T) {
		t.Parallel()

		err := provider.Copy(t.Context(), "repo", "source.txt", "copy.txt")
		require.ErrorIs(t, err, errDiskProviderClosed)
	})
}

func TestDiskProvider_Copy_RemovesItsTemporaryFileWhenCancelled(t *testing.T) {
	t.Parallel()

	baseDirectory := t.TempDir()
	provider := newRealDiskProvider(t, baseDirectory)
	require.NoError(t, provider.Put(t.Context(), &storage_dto.PutParams{
		Repository: "repo",
		Key:        "source.txt",
		Reader:     strings.NewReader("data"),
	}))

	ctx, cancel := context.WithCancelCause(t.Context())
	cancel(errors.New("copy cancelled before it starts"))
	err := provider.Copy(ctx, "repo", "source.txt", "copy.txt")

	require.ErrorIs(t, err, context.Canceled)
	assert.Empty(t, tempFilesUnder(t, baseDirectory))
	assert.NoFileExists(t, filepath.Join(baseDirectory, "repo", "copy.txt"))
}

func TestDiskProvider_RemoveTempFile_LogsAFailure(t *testing.T) {
	t.Parallel()

	sandbox := safedisk.NewMockSandbox("/sandbox", safedisk.ModeReadWrite)
	defer func() { _ = sandbox.Close() }()
	sandbox.RemoveErr = errors.New("remove failed")
	provider, err := NewDiskProvider(Config{Sandbox: sandbox})
	require.NoError(t, err)
	diskProvider, ok := provider.(*DiskProvider)
	require.True(t, ok)

	assert.NotPanics(t, func() { diskProvider.removeTempFile(t.Context(), "file.tmp") })
}

func newBlockingReader() *blockingReader {
	return &blockingReader{started: make(chan struct{}), release: make(chan struct{})}
}

// newRealDiskProvider returns a disk provider over a real sandbox rooted at baseDirectory.
func newRealDiskProvider(t *testing.T, baseDirectory string) *DiskProvider {
	t.Helper()

	provider, err := NewDiskProvider(Config{BaseDirectory: baseDirectory})
	require.NoError(t, err)
	diskProvider, ok := provider.(*DiskProvider)
	require.True(t, ok)
	t.Cleanup(func() { _ = diskProvider.Close(context.Background()) })
	return diskProvider
}

// tempFilesUnder returns every temporary file below directory.
func tempFilesUnder(t *testing.T, directory string) []string {
	t.Helper()

	var found []string
	err := filepath.WalkDir(directory, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if !entry.IsDir() && strings.HasSuffix(path, ".tmp") {
			found = append(found, path)
		}
		return nil
	})
	require.NoError(t, err)
	return found
}

func TestTempFileName_MarksOnlyWriteTemporaryFiles(t *testing.T) {
	t.Parallel()

	pattern := tempFilePattern("repository/object.txt")
	assert.Equal(t, "object.txt"+tempFileMarker+"*"+tempFileSuffix, pattern)
	assert.True(t, isTempFileName("object.txt"+tempFileMarker+"abc123"+tempFileSuffix))
	assert.False(t, isTempFileName("report.tmp"), "an object whose name ends in .tmp is not a temporary file")
	assert.False(t, isTempFileName("object.txt"))
}

func TestNewDiskProvider_RemovesStaleTemporaryFiles(t *testing.T) {
	t.Parallel()

	directory := t.TempDir()
	repository := filepath.Join(directory, "repository")
	require.NoError(t, os.MkdirAll(repository, 0o750))
	stale := filepath.Join(repository, "object"+tempFileMarker+"old"+tempFileSuffix)
	fresh := filepath.Join(repository, "object"+tempFileMarker+"new"+tempFileSuffix)
	userObject := filepath.Join(repository, "report.tmp")
	for _, path := range []string{stale, fresh, userObject} {
		require.NoError(t, os.WriteFile(path, []byte("data"), 0o600))
	}
	old := time.Now().Add(-2 * staleTempFileAge)
	require.NoError(t, os.Chtimes(stale, old, old))
	require.NoError(t, os.Chtimes(userObject, old, old))

	newRealDiskProvider(t, directory)

	assert.NoFileExists(t, stale, "a stale temporary file is removed")
	assert.FileExists(t, fresh, "a temporary file a write may still hold is kept")
	assert.FileExists(t, userObject, "a stored object is never removed")
}

func TestDiskProvider_WritesTemporaryFilesWithTheMarker(t *testing.T) {
	t.Parallel()

	directory := t.TempDir()
	provider := newRealDiskProvider(t, directory)
	reader := newBlockingReader()
	done := make(chan error, 1)
	go func() {
		done <- provider.Put(t.Context(), &storage_dto.PutParams{
			Repository: "repository", Key: "object.txt", Reader: reader,
		})
	}()
	select {
	case <-reader.started:
	case <-time.After(5 * time.Second):
		require.FailNow(t, "the write did not start")
	}

	temporary := tempFilesUnder(t, directory)
	require.Len(t, temporary, 1)
	assert.True(t, isTempFileName(filepath.Base(temporary[0])))

	close(reader.release)
	select {
	case err := <-done:
		require.NoError(t, err)
	case <-time.After(5 * time.Second):
		require.FailNow(t, "the write did not finish")
	}
	assert.Empty(t, tempFilesUnder(t, directory))
}

func TestDiskProvider_RemoveAndRenameRefuseAfterClose(t *testing.T) {
	t.Parallel()

	provider := newRealDiskProvider(t, t.TempDir())
	require.NoError(t, provider.Put(t.Context(), &storage_dto.PutParams{
		Repository: "repository", Key: "object.txt", Reader: bytes.NewReader([]byte("data")),
	}))
	require.NoError(t, provider.Close(t.Context()))

	err := provider.Remove(t.Context(), storage_dto.GetParams{Repository: "repository", Key: "object.txt"})
	require.ErrorIs(t, err, errDiskProviderClosed)
	err = provider.Rename(t.Context(), "repository", "object.txt", "moved.txt")
	require.ErrorIs(t, err, errDiskProviderClosed)
}

func TestDiskProvider_CopyWithImmediateDurability(t *testing.T) {
	t.Parallel()

	provider := newRealDiskProvider(t, t.TempDir())
	require.Equal(t, DurabilityImmediate, provider.durability)
	require.NoError(t, provider.Put(t.Context(), &storage_dto.PutParams{
		Repository: "repository", Key: "source.txt", Reader: bytes.NewReader([]byte("data")),
	}))

	require.NoError(t, provider.Copy(t.Context(), "repository", "source.txt", "copy.txt"))

	reader, err := provider.Get(t.Context(), storage_dto.GetParams{Repository: "repository", Key: "copy.txt"})
	require.NoError(t, err)
	t.Cleanup(func() { _ = reader.Close() })
	content := new(bytes.Buffer)
	_, err = content.ReadFrom(reader)
	require.NoError(t, err)
	assert.Equal(t, "data", content.String())
}
