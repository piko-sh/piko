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

package lsp_adapters

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	protocol "github.com/politepixels/golang-language-server"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.lsp.dev/uri"
	"piko.sh/piko/cmd/pikopls/internal/lsp/lsp_domain"
	"piko.sh/safedisk"
)

func TestNewLspFSReader(t *testing.T) {
	t.Parallel()

	t.Run("returns reader when both dependencies are non-nil", func(t *testing.T) {
		t.Parallel()

		docCache := lsp_domain.NewDocumentCache()
		fallback := NewOsFSReader()

		reader, err := NewLspFSReader(docCache, fallback)

		require.NoError(t, err)
		require.NotNil(t, reader)
	})

	t.Run("returns error when docCache is nil", func(t *testing.T) {
		t.Parallel()

		reader, err := NewLspFSReader(nil, NewOsFSReader())

		require.Error(t, err)
		assert.Nil(t, reader)
		assert.Contains(t, err.Error(), "docCache cannot be nil")
	})

	t.Run("returns error when fallback is nil", func(t *testing.T) {
		t.Parallel()

		reader, err := NewLspFSReader(lsp_domain.NewDocumentCache(), nil)

		require.Error(t, err)
		assert.Nil(t, reader)
		assert.Contains(t, err.Error(), "fallback reader cannot be nil")
	})
}

func TestNewOsFSReader(t *testing.T) {
	t.Parallel()

	t.Run("creates reader with default sandbox behaviour", func(t *testing.T) {
		t.Parallel()

		reader := NewOsFSReader()

		require.NotNil(t, reader)

		osReader, ok := reader.(*osFSReader)
		require.True(t, ok, "expected *osFSReader")
		assert.Nil(t, osReader.sandbox)
	})

	t.Run("creates reader with injected sandbox", func(t *testing.T) {
		t.Parallel()

		sandbox := safedisk.NewMockSandbox("/test", safedisk.ModeReadOnly)
		defer func() { _ = sandbox.Close() }()

		reader := NewOsFSReader(WithOsFSReaderSandbox(sandbox))

		require.NotNil(t, reader)
		osReader, ok := reader.(*osFSReader)
		require.True(t, ok, "expected *osFSReader")
		assert.Equal(t, sandbox, osReader.sandbox)
	})
}

func TestOsFSReader_ReadFile(t *testing.T) {
	t.Parallel()

	t.Run("reads file using injected sandbox", func(t *testing.T) {
		t.Parallel()

		sandbox := safedisk.NewMockSandbox("/test", safedisk.ModeReadWrite)
		defer func() { _ = sandbox.Close() }()
		require.NoError(t, sandbox.WriteFile("test.txt", []byte("hello world"), 0600))

		reader := NewOsFSReader(WithOsFSReaderSandbox(sandbox))

		content, err := reader.ReadFile(t.Context(), "/test/test.txt")

		require.NoError(t, err)
		assert.Equal(t, []byte("hello world"), content)
	})

	t.Run("returns error when ReadFile fails with injected sandbox", func(t *testing.T) {
		t.Parallel()

		sandbox := safedisk.NewMockSandbox("/test", safedisk.ModeReadOnly)
		defer func() { _ = sandbox.Close() }()
		sandbox.ReadFileErr = errors.New("disk read error")

		reader := NewOsFSReader(WithOsFSReaderSandbox(sandbox))

		_, err := reader.ReadFile(t.Context(), "/test/missing.txt")

		require.Error(t, err)
		assert.Contains(t, err.Error(), "osFSReader failed to read file")
		assert.Contains(t, err.Error(), "disk read error")
	})

	t.Run("returns error when file not found with injected sandbox", func(t *testing.T) {
		t.Parallel()

		sandbox := safedisk.NewMockSandbox("/test", safedisk.ModeReadOnly)
		defer func() { _ = sandbox.Close() }()

		reader := NewOsFSReader(WithOsFSReaderSandbox(sandbox))

		_, err := reader.ReadFile(t.Context(), "/test/nonexistent.txt")

		require.Error(t, err)
		assert.Contains(t, err.Error(), "osFSReader failed to read file")
	})
}

func TestOsFSReader_ReadFileWithoutInjectedSandbox(t *testing.T) {
	t.Parallel()

	directory := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(directory, "page.pk"), []byte("<template></template>"), 0o600))
	cancelled, cancel := context.WithCancelCause(t.Context())
	cancel(errors.New("editor closed the document"))

	testCases := []struct {
		ctx         context.Context
		name        string
		filePath    string
		wantErr     string
		wantContent string
	}{
		{
			name:        "reads a file from its directory",
			ctx:         t.Context(),
			filePath:    filepath.Join(directory, "page.pk"),
			wantContent: "<template></template>",
		},
		{
			name:     "reports a missing directory",
			ctx:      t.Context(),
			filePath: filepath.Join(directory, "absent", "page.pk"),
			wantErr:  "failed to create sandbox",
		},
		{
			name:     "reports the cancellation cause",
			ctx:      cancelled,
			filePath: filepath.Join(directory, "page.pk"),
			wantErr:  "editor closed the document",
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			content, err := NewOsFSReader().ReadFile(testCase.ctx, testCase.filePath)

			if testCase.wantErr != "" {
				require.Error(t, err)
				assert.Contains(t, err.Error(), testCase.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, testCase.wantContent, string(content))
		})
	}
}

func TestOsFSReader_StatFile(t *testing.T) {
	t.Parallel()

	directory := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(directory, "logo.png"), []byte("image"), 0o600))
	cancelled, cancel := context.WithCancelCause(t.Context())
	cancel(errors.New("editor closed the document"))

	testCases := []struct {
		ctx         context.Context
		name        string
		filePath    string
		wantErr     string
		wantMissing bool
		wantSize    int64
	}{
		{
			name:     "describes a file without reading it",
			ctx:      t.Context(),
			filePath: filepath.Join(directory, "logo.png"),
			wantSize: int64(len("image")),
		},
		{
			name:        "reports a missing file",
			ctx:         t.Context(),
			filePath:    filepath.Join(directory, "absent.png"),
			wantErr:     "osFSReader failed to describe file",
			wantMissing: true,
		},
		{
			name:     "reports the cancellation cause",
			ctx:      cancelled,
			filePath: filepath.Join(directory, "logo.png"),
			wantErr:  "editor closed the document",
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			info, err := NewOsFSReader().StatFile(testCase.ctx, testCase.filePath)

			if testCase.wantErr != "" {
				require.Error(t, err)
				assert.Contains(t, err.Error(), testCase.wantErr)
				assert.Equal(t, testCase.wantMissing, errors.Is(err, fs.ErrNotExist))
				return
			}
			require.NoError(t, err)
			assert.Equal(t, testCase.wantSize, info.Size())
			assert.True(t, info.Mode().IsRegular())
		})
	}
}

func TestLspFSReader_StatFile(t *testing.T) {
	t.Parallel()

	directory := t.TempDir()
	diskPath := filepath.Join(directory, "logo.png")
	require.NoError(t, os.WriteFile(diskPath, []byte("on disk"), 0o600))
	bufferPath := filepath.Join(directory, "unsaved.css")
	docCache := lsp_domain.NewDocumentCache()
	docCache.Set(protocol.DocumentURI(uri.File(bufferPath)), []byte("a{}"))
	reader, err := NewLspFSReader(docCache, NewOsFSReader())
	require.NoError(t, err)

	t.Run("describes an open buffer from memory", func(t *testing.T) {
		t.Parallel()

		info, err := reader.StatFile(t.Context(), bufferPath)

		require.NoError(t, err)
		assert.Equal(t, "unsaved.css", info.Name())
		assert.Equal(t, int64(len("a{}")), info.Size())
		assert.True(t, info.Mode().IsRegular())
	})

	t.Run("falls back to the disk for other files", func(t *testing.T) {
		t.Parallel()

		info, err := reader.StatFile(t.Context(), diskPath)

		require.NoError(t, err)
		assert.Equal(t, int64(len("on disk")), info.Size())
	})
}

func TestLspFSReader_DirtyFiles(t *testing.T) {
	t.Parallel()

	t.Run("reports no dirty files without open buffers", func(t *testing.T) {
		t.Parallel()
		reader, err := NewLspFSReader(lsp_domain.NewDocumentCache(), NewOsFSReader())
		require.NoError(t, err)

		dirty, known := reader.(*lspFSReader).DirtyFiles()

		assert.True(t, known)
		assert.Empty(t, dirty)
	})

	t.Run("reports every open buffer by file path", func(t *testing.T) {
		t.Parallel()
		docCache := lsp_domain.NewDocumentCache()
		docCache.Set("file:///project/pages/index.pk", []byte("<template></template>"))
		docCache.Set("file:///project/models/user.go", []byte("package models\n"))
		reader, err := NewLspFSReader(docCache, NewOsFSReader())
		require.NoError(t, err)

		dirty, known := reader.(*lspFSReader).DirtyFiles()

		assert.True(t, known)
		assert.Equal(t, map[string]struct{}{"/project/pages/index.pk": {}, "/project/models/user.go": {}}, dirty)
	})
}

func TestLspFSReader_ReadFile(t *testing.T) {
	directory := t.TempDir()
	onDisk := filepath.Join(directory, "saved.pk")
	require.NoError(t, os.WriteFile(onDisk, []byte("saved on disk"), 0o600))
	open := filepath.Join(directory, "open.pk")
	require.NoError(t, os.WriteFile(open, []byte("stale on disk"), 0o600))
	docCache := lsp_domain.NewDocumentCache()
	docCache.Set(protocol.DocumentURI(uri.File(open)), []byte("unsaved in the editor"))
	reader, err := NewLspFSReader(docCache, NewOsFSReader())
	require.NoError(t, err)

	testCases := []struct {
		name string
		path string
		want string
	}{
		{name: "an open document is read from the editor's buffer", path: open, want: "unsaved in the editor"},
		{name: "a closed file is read from disk", path: onDisk, want: "saved on disk"},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			content, err := reader.ReadFile(t.Context(), testCase.path)

			require.NoError(t, err)
			assert.Equal(t, testCase.want, string(content))
		})
	}
}

func TestOsFSReader_ReadFileThroughAFactory(t *testing.T) {
	directory := t.TempDir()
	path := filepath.Join(directory, "page.pk")
	require.NoError(t, os.WriteFile(path, []byte("content"), 0o600))
	allowed, err := safedisk.NewFactory(safedisk.FactoryConfig{CWD: directory, AllowedPaths: []string{directory}, Enabled: true})
	require.NoError(t, err)
	other := t.TempDir()
	refusing, err := safedisk.NewFactory(safedisk.FactoryConfig{CWD: other, AllowedPaths: []string{other}, Enabled: true})
	require.NoError(t, err)

	content, err := NewOsFSReader(WithOsFSReaderFactory(allowed)).ReadFile(t.Context(), path)
	require.NoError(t, err)
	assert.Equal(t, "content", string(content))

	_, err = NewOsFSReader(WithOsFSReaderFactory(refusing)).ReadFile(t.Context(), path)
	require.Error(t, err, "a factory that refuses the directory refuses the read")
}
