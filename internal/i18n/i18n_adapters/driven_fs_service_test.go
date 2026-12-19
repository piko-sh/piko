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

package i18n_adapters

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/i18n/i18n_domain"
	"piko.sh/safedisk"
)

func TestNewEmptyService(t *testing.T) {
	t.Parallel()

	service := newEmptyService("en-GB")
	assert.NotNil(t, service)
	assert.Equal(t, "en-GB", service.DefaultLocale())
	assert.Nil(t, service.GetStore())
	assert.Nil(t, service.GetStrBufPool())
}

func TestNewEmptyService_CustomLocale(t *testing.T) {
	t.Parallel()

	service := newEmptyService("ja-JP")
	assert.Equal(t, "ja-JP", service.DefaultLocale())
}

func TestFsService_GetStore(t *testing.T) {
	t.Parallel()

	store := i18n_domain.NewStore("en")
	service := &fsService{
		store:         store,
		defaultLocale: "en",
	}

	assert.Equal(t, store, service.GetStore())
}

func TestFsService_GetStore_Nil(t *testing.T) {
	t.Parallel()

	service := &fsService{
		store:         nil,
		defaultLocale: "en",
	}

	assert.Nil(t, service.GetStore())
}

func TestFsService_GetStrBufPool(t *testing.T) {
	t.Parallel()

	pool := i18n_domain.NewStrBufPool(256)
	service := &fsService{
		strBufPool:    pool,
		defaultLocale: "en",
	}

	assert.Equal(t, pool, service.GetStrBufPool())
}

func TestFsService_GetStrBufPool_Nil(t *testing.T) {
	t.Parallel()

	service := &fsService{
		strBufPool:    nil,
		defaultLocale: "en",
	}

	assert.Nil(t, service.GetStrBufPool())
}

func TestFsService_DefaultLocale(t *testing.T) {
	t.Parallel()

	service := &fsService{
		defaultLocale: "fr-FR",
	}

	assert.Equal(t, "fr-FR", service.DefaultLocale())
}

func TestNewFSServiceFromDir_EmptyDirPath(t *testing.T) {
	t.Parallel()

	sandbox, _ := safedisk.NewNoOpSandbox(t.TempDir(), safedisk.ModeReadWrite)
	defer func() { _ = sandbox.Close() }()

	service, err := newFSServiceFromDir(context.Background(), sandbox, "", "en", resolveServiceOptions(nil))
	require.NoError(t, err)
	require.NotNil(t, service)
	assert.Equal(t, "en", service.DefaultLocale())
}

func TestNewFSServiceFromDir_NonexistentDir(t *testing.T) {
	t.Parallel()

	sandbox, _ := safedisk.NewNoOpSandbox(t.TempDir(), safedisk.ModeReadWrite)
	defer func() { _ = sandbox.Close() }()

	service, err := newFSServiceFromDir(context.Background(), sandbox, "nonexistent", "en", resolveServiceOptions(nil))
	require.NoError(t, err)
	require.NotNil(t, service)
}

func TestNewFSServiceFromDir_ValidDir(t *testing.T) {
	t.Parallel()

	tempDir := t.TempDir()
	i18nDir := filepath.Join(tempDir, "i18n")
	require.NoError(t, os.MkdirAll(i18nDir, 0o750))

	enJSON := `{"greeting": "Hello", "farewell": "Goodbye"}`
	require.NoError(t, os.WriteFile(filepath.Join(i18nDir, "en.json"), []byte(enJSON), 0o600))

	frJSON := `{"greeting": "Bonjour"}`
	require.NoError(t, os.WriteFile(filepath.Join(i18nDir, "fr.json"), []byte(frJSON), 0o600))

	sandbox, _ := safedisk.NewNoOpSandbox(tempDir, safedisk.ModeReadWrite)
	defer func() { _ = sandbox.Close() }()

	service, err := newFSServiceFromDir(context.Background(), sandbox, "i18n", "en", resolveServiceOptions(nil))
	require.NoError(t, err)
	require.NotNil(t, service)

	store := service.GetStore()
	require.NotNil(t, store)

	entry, found := store.Get(t.Context(), "en", "greeting")
	require.True(t, found)
	assert.Equal(t, "Hello", entry.Template)

	entry, found = store.Get(t.Context(), "fr", "greeting")
	require.True(t, found)
	assert.Equal(t, "Bonjour", entry.Template)
}

func TestNewFSServiceFromDir_SkipsNonJSON(t *testing.T) {
	t.Parallel()

	tempDir := t.TempDir()
	i18nDir := filepath.Join(tempDir, "i18n")
	require.NoError(t, os.MkdirAll(i18nDir, 0o750))

	require.NoError(t, os.WriteFile(filepath.Join(i18nDir, "en.json"), []byte(`{"test": "value"}`), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(i18nDir, "readme.txt"), []byte("not json"), 0o600))
	require.NoError(t, os.MkdirAll(filepath.Join(i18nDir, "subdir"), 0o750))

	sandbox, _ := safedisk.NewNoOpSandbox(tempDir, safedisk.ModeReadWrite)
	defer func() { _ = sandbox.Close() }()

	service, err := newFSServiceFromDir(context.Background(), sandbox, "i18n", "en", resolveServiceOptions(nil))
	require.NoError(t, err)
	require.NotNil(t, service)

	store := service.GetStore()
	require.NotNil(t, store)
	assert.Len(t, store.Locales(), 1)
	assert.Contains(t, store.Locales(), "en")
}

func TestNewManifestProvider(t *testing.T) {
	t.Parallel()

	sandbox, _ := safedisk.NewNoOpSandbox(t.TempDir(), safedisk.ModeReadWrite)
	defer func() { _ = sandbox.Close() }()

	provider := newManifestProvider(sandbox, "i18n.bin", ManifestMaxBytes)
	require.NotNil(t, provider)
	assert.Equal(t, "i18n.bin", provider.filePath)
	assert.Equal(t, int64(ManifestMaxBytes), provider.maxBytes)
}

func TestEncodeTranslations(t *testing.T) {
	t.Parallel()

	tempDir := t.TempDir()
	sandbox, _ := safedisk.NewNoOpSandbox(tempDir, safedisk.ModeReadWrite)
	defer func() { _ = sandbox.Close() }()

	translations := i18n_domain.Translations{
		"en": {"hello": "Hello, World!", "bye": "Goodbye!"},
		"fr": {"hello": "Bonjour le monde!"},
	}

	encoded, err := EncodeTranslations(t.Context(), translations, "en", "test_output.bin")
	require.NoError(t, err)
	require.NoError(t, sandbox.WriteFile("test_output.bin", encoded, 0o600))

	provider := newManifestProvider(sandbox, "test_output.bin", ManifestMaxBytes)
	store, err := provider.load(context.Background())
	require.NoError(t, err)

	entry, found := store.Get(t.Context(), "en", "hello")
	require.True(t, found)
	assert.Equal(t, "Hello, World!", entry.Template)

	entry, found = store.Get(t.Context(), "fr", "hello")
	require.True(t, found)
	assert.Equal(t, "Bonjour le monde!", entry.Template)
}

func TestEmitter_EmptyStore(t *testing.T) {
	t.Parallel()

	tempDir := t.TempDir()
	sandbox, _ := safedisk.NewNoOpSandbox(tempDir, safedisk.ModeReadWrite)
	defer func() { _ = sandbox.Close() }()

	store := i18n_domain.NewStore("en")
	emitter := newTestEmitter(sandbox)
	err := emitter.Emit(context.Background(), store, "en", "empty.bin")
	require.NoError(t, err)

	provider := newManifestProvider(sandbox, "empty.bin", ManifestMaxBytes)
	loadedStore, err := provider.load(context.Background())
	require.NoError(t, err)
	assert.Empty(t, loadedStore.Locales())
}

func TestManifestRoundTrip_LinkedMessages(t *testing.T) {
	store := i18n_domain.NewStore("en")
	store.AddTranslations(t.Context(), "en", map[string]string{
		"greeting": "Hello",
		"welcome":  "@:greeting, welcome!",
	})

	tempDir := t.TempDir()
	sandbox, _ := safedisk.NewNoOpSandbox(tempDir, safedisk.ModeReadWrite)
	defer func() { _ = sandbox.Close() }()

	emitter := newTestEmitter(sandbox)
	err := emitter.Emit(context.Background(), store, "en", "linked.bin")
	require.NoError(t, err)

	provider := newManifestProvider(sandbox, "linked.bin", ManifestMaxBytes)
	loadedStore, err := provider.load(context.Background())
	require.NoError(t, err)

	entry, found := loadedStore.Get(t.Context(), "en", "welcome")
	require.True(t, found)
	assert.Equal(t, "@:greeting, welcome!", entry.Template)
}

func TestLoadJSONFile_Success(t *testing.T) {
	t.Parallel()

	tempDir := t.TempDir()
	filePath := filepath.Join(tempDir, "en.json")
	require.NoError(t, os.WriteFile(filePath, []byte(`{"key1": "value1", "key2": "value2"}`), 0o600))

	sandbox, _ := safedisk.NewNoOpSandbox(tempDir, safedisk.ModeReadWrite)
	defer func() { _ = sandbox.Close() }()

	translations, err := loadJSONFile(sandbox, "en.json", defaultJSONFileMaxBytes)
	require.NoError(t, err)
	assert.Equal(t, "value1", translations["key1"])
	assert.Equal(t, "value2", translations["key2"])
}

func TestLoadJSONFile_FileNotFound(t *testing.T) {
	t.Parallel()

	sandbox, _ := safedisk.NewNoOpSandbox(t.TempDir(), safedisk.ModeReadWrite)
	defer func() { _ = sandbox.Close() }()

	_, err := loadJSONFile(sandbox, "nonexistent.json", defaultJSONFileMaxBytes)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "reading i18n JSON file")
}

func TestLoadJSONFile_InvalidJSON(t *testing.T) {
	t.Parallel()

	tempDir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(tempDir, "bad.json"), []byte("{invalid}"), 0o600))

	sandbox, _ := safedisk.NewNoOpSandbox(tempDir, safedisk.ModeReadWrite)
	defer func() { _ = sandbox.Close() }()

	_, err := loadJSONFile(sandbox, "bad.json", defaultJSONFileMaxBytes)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "parsing and flattening")
}

func TestI18nAdapterConstants(t *testing.T) {
	t.Parallel()

	assert.Equal(t, 512, defaultStrBufPoolCapacity)
	assert.Equal(t, "i18n.bin", manifestFileName)
	assert.Equal(t, 64<<20, ManifestMaxBytes)
}

type failingStatSandbox struct {
	safedisk.Sandbox
	statErr error
}

func (s *failingStatSandbox) Stat(_ string) (fs.FileInfo, error) {
	return nil, s.statErr
}

func TestNewService_PropagatesStatErrors(t *testing.T) {
	t.Parallel()

	base := safedisk.NewMockSandbox(t.TempDir(), safedisk.ModeReadOnly)
	sandbox := &failingStatSandbox{Sandbox: base, statErr: fs.ErrPermission}

	service, err := NewService(t.Context(), sandbox, "en", "i18n")
	require.ErrorIs(t, err, fs.ErrPermission)
	assert.Nil(t, service)
}

func TestFSService_ReportsTemplateProblems(t *testing.T) {
	t.Parallel()

	sandbox, err := safedisk.NewNoOpSandbox(t.TempDir(), safedisk.ModeReadWrite)
	require.NoError(t, err)
	defer func() { _ = sandbox.Close() }()
	require.NoError(t, sandbox.MkdirAll("i18n", 0o750))
	require.NoError(t, sandbox.WriteFile("i18n/en-GB.json", []byte(`{"ok": "Hello ${name}", "broken": "Hello ${name"}`), 0o600))

	ctx, logOutput := captureLogs()

	service, err := NewFSService(ctx, sandbox, "en-GB", "i18n")
	require.NoError(t, err)
	store := service.GetStore()

	entry, found := store.Get(t.Context(), "en-GB", "broken")
	require.True(t, found)
	require.Len(t, entry.Parts, 1)
	assert.Equal(t, "Hello ${name", entry.Parts[0].Literal)
	assert.Contains(t, logOutput.String(), "en-GB:broken: Unterminated expression")
	assert.NotContains(t, logOutput.String(), "en-GB:ok")
}

func TestResolveServiceOptionsAppliesOverrides(t *testing.T) {
	t.Parallel()

	defaults := resolveServiceOptions(nil)
	assert.Equal(t, int64(ManifestMaxBytes), defaults.manifestMaxBytes)
	assert.Equal(t, int64(defaultJSONFileMaxBytes), defaults.jsonFileMaxBytes)

	custom := resolveServiceOptions([]ServiceOption{nil, WithManifestMaxBytes(2048), WithJSONFileMaxBytes(1024)})
	assert.Equal(t, int64(2048), custom.manifestMaxBytes)
	assert.Equal(t, int64(1024), custom.jsonFileMaxBytes)

	ignored := resolveServiceOptions([]ServiceOption{WithManifestMaxBytes(0), WithJSONFileMaxBytes(-1)})
	assert.Equal(t, defaults, ignored)
}

func TestNewFSServiceSkipsJSONFilesOverTheLimit(t *testing.T) {
	t.Parallel()

	sandbox, err := safedisk.NewNoOpSandbox(t.TempDir(), safedisk.ModeReadWrite)
	require.NoError(t, err)
	defer func() { _ = sandbox.Close() }()
	require.NoError(t, sandbox.MkdirAll("i18n", 0o750))
	require.NoError(t, sandbox.WriteFile("i18n/en.json", []byte(`{"hello": "Hello there, this file is too large"}`), 0o600))

	service, err := NewFSService(t.Context(), sandbox, "en", "i18n", WithJSONFileMaxBytes(8))
	require.NoError(t, err)
	_, found := service.GetStore().Get(t.Context(), "en", "hello")
	assert.False(t, found)

	_, err = loadJSONFile(sandbox, "i18n/en.json", 8)
	assert.ErrorIs(t, err, safedisk.ErrFileExceedsLimit)
}

func TestNewServiceAppliesTheManifestLimit(t *testing.T) {
	t.Parallel()

	sandbox, err := safedisk.NewNoOpSandbox(t.TempDir(), safedisk.ModeReadWrite)
	require.NoError(t, err)
	defer func() { _ = sandbox.Close() }()

	store := i18n_domain.NewStore("en")
	store.AddTranslations(t.Context(), "en", map[string]string{"hello": "Hello"})
	require.NoError(t, newTestEmitter(sandbox).Emit(t.Context(), store, "en", "dist/i18n.bin"))

	_, err = NewService(t.Context(), sandbox, "en", "", WithManifestMaxBytes(16))
	require.ErrorIs(t, err, errI18nManifestTooLarge)

	service, err := NewService(t.Context(), sandbox, "en", "")
	require.NoError(t, err)
	_, found := service.GetStore().Get(t.Context(), "en", "hello")
	assert.True(t, found)
}
