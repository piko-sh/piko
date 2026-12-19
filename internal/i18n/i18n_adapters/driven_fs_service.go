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
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"strings"

	"piko.sh/piko/internal/i18n/i18n_domain"
	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/safedisk"
)

const (
	// defaultStrBufPoolCapacity is the initial capacity for the string buffer pool.
	defaultStrBufPoolCapacity = 512

	// manifestFileName is the name of the pre-compiled binary i18n manifest.
	manifestFileName = "i18n.bin"

	// defaultJSONFileMaxBytes is the default cap on the size of a single JSON translation
	// file read from disk, 16 MiB.
	defaultJSONFileMaxBytes = 16 << 20
)

// ServiceOption configures the size limits a translation service applies to the files it
// reads.
type ServiceOption func(*serviceOptions)

// serviceOptions holds the resolved size limits of a translation service.
type serviceOptions struct {
	// manifestMaxBytes is the largest binary manifest read and verified.
	manifestMaxBytes int64

	// jsonFileMaxBytes is the largest JSON translation file read.
	jsonFileMaxBytes int64
}

// fsService implements i18n_domain.Service using the file system.
type fsService struct {
	// store holds the loaded translations; nil if no translations are loaded.
	store *i18n_domain.Store

	// strBufPool provides pooled string buffers for zero-allocation rendering.
	strBufPool *i18n_domain.StrBufPool

	// defaultLocale is the fallback locale used when no other locale matches.
	defaultLocale string
}

// GetStore returns the translation Store for zero-allocation lookups.
//
// Returns *i18n_domain.Store which is the loaded translation store, or nil if no
// translations are loaded.
func (s *fsService) GetStore() *i18n_domain.Store {
	return s.store
}

// GetStrBufPool returns a shared buffer pool for zero-allocation string rendering.
//
// Returns *i18n_domain.StrBufPool which is the shared buffer pool, or nil if not
// initialised.
func (s *fsService) GetStrBufPool() *i18n_domain.StrBufPool {
	return s.strBufPool
}

// DefaultLocale returns the default locale for fallback resolution.
//
// Returns string which is the locale code used when no other locale matches.
func (s *fsService) DefaultLocale() string {
	return s.defaultLocale
}

// WithManifestMaxBytes sets the largest binary manifest the service reads and verifies.
// Zero or negative uses the default, 64 MiB.
//
// Takes maxBytes (int64) which is the limit in bytes.
//
// Returns ServiceOption which applies the limit.
func WithManifestMaxBytes(maxBytes int64) ServiceOption {
	return func(options *serviceOptions) {
		if maxBytes > 0 {
			options.manifestMaxBytes = maxBytes
		}
	}
}

// WithJSONFileMaxBytes sets the largest JSON translation file the service reads. Zero or
// negative uses the default, 16 MiB.
//
// Takes maxBytes (int64) which is the limit in bytes.
//
// Returns ServiceOption which applies the limit.
func WithJSONFileMaxBytes(maxBytes int64) ServiceOption {
	return func(options *serviceOptions) {
		if maxBytes > 0 {
			options.jsonFileMaxBytes = maxBytes
		}
	}
}

// NewService loads dist/i18n.bin when the sandbox can locate it and otherwise reads JSON
// files.
//
// A manifest that fails verification returns an error without falling back to JSON.
//
// Takes sandbox (safedisk.Sandbox) which handles all file operations.
// Takes defaultLocale (string) which specifies the fallback locale.
// Takes i18nSourceDir (string) which specifies the path to i18n JSON files.
// Takes overrides (...ServiceOption) which change the file size limits.
//
// Returns i18n_domain.Service which is the configured i18n service.
// Returns error when the service cannot be initialised.
func NewService(ctx context.Context, sandbox safedisk.Sandbox, defaultLocale, i18nSourceDir string, overrides ...ServiceOption) (i18n_domain.Service, error) {
	ctx, l := logger_domain.From(ctx, log)
	options := resolveServiceOptions(overrides)
	manifestPath := filepath.Join("dist", manifestFileName)
	_, err := sandbox.Stat(manifestPath)
	if err == nil {
		l.Internal(ctx, "Found pre-compiled i18n manifest, loading...",
			logger_domain.String("path", manifestPath))
		return newManifestService(ctx, sandbox, manifestPath, defaultLocale, options)
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("checking i18n manifest %q: %w", manifestPath, err)
	}

	l.Internal(ctx, "No pre-compiled i18n manifest found, loading from JSON files.")
	return newFSServiceFromDir(ctx, sandbox, i18nSourceDir, cmp.Or(defaultLocale, "en"), options)
}

// newManifestService creates a translation service from a verified binary manifest.
//
// Takes sandbox (safedisk.Sandbox) which provides filesystem access.
// Takes filePath (string) which is the path relative to the sandbox root.
// Takes defaultLocale (string) which sets the fallback locale and defaults to "en".
// Takes options (serviceOptions) which hold the size limits.
//
// Returns i18n_domain.Service which is the ready-to-use translation service.
// Returns error when the manifest cannot be loaded.
func newManifestService(ctx context.Context, sandbox safedisk.Sandbox, filePath, defaultLocale string, options serviceOptions) (i18n_domain.Service, error) {
	ctx, l := logger_domain.From(ctx, log)
	defaultLocale = cmp.Or(defaultLocale, "en")

	provider := newManifestProvider(sandbox, filePath, options.manifestMaxBytes)
	store, err := provider.load(ctx)
	if err != nil {
		return nil, fmt.Errorf("loading i18n manifest from %q: %w", filePath, err)
	}

	pool := i18n_domain.NewStrBufPool(defaultStrBufPoolCapacity)

	l.Internal(ctx, "Loaded i18n from binary manifest",
		logger_domain.Int("locale_count", len(store.Locales())))

	return &fsService{
		store:         store,
		strBufPool:    pool,
		defaultLocale: defaultLocale,
	}, nil
}

// NewFSService creates a translation service that loads from JSON files.
//
// When the translation folder is not set up or does not exist, this returns an empty
// service.
//
// Takes sandbox (safedisk.Sandbox) which provides safe file system access.
// Takes defaultLocale (string) which specifies the fallback locale; uses "en" if empty.
// Takes i18nSourceDir (string) which specifies the path to i18n JSON files.
// Takes overrides (...ServiceOption) which change the file size limits.
//
// Returns i18n_domain.Service which looks up translations.
// Returns error when the service cannot be set up.
func NewFSService(ctx context.Context, sandbox safedisk.Sandbox, defaultLocale, i18nSourceDir string, overrides ...ServiceOption) (i18n_domain.Service, error) {
	return newFSServiceFromDir(ctx, sandbox, i18nSourceDir, cmp.Or(defaultLocale, "en"), resolveServiceOptions(overrides))
}

// resolveServiceOptions applies options over the default size limits.
//
// Takes overrides ([]ServiceOption) which change the defaults.
//
// Returns serviceOptions which holds the resolved limits.
func resolveServiceOptions(overrides []ServiceOption) serviceOptions {
	options := serviceOptions{
		manifestMaxBytes: ManifestMaxBytes,
		jsonFileMaxBytes: defaultJSONFileMaxBytes,
	}
	for _, override := range overrides {
		if override != nil {
			override(&options)
		}
	}
	return options
}

// newFSServiceFromDir creates an i18n service from a specific directory path.
//
// Takes sandbox (safedisk.Sandbox) which provides safe file system access.
// Takes dirPath (string) which is the path relative to the sandbox root.
// Takes defaultLocale (string) which specifies the fallback locale.
// Takes options (serviceOptions) which hold the size limits.
//
// Returns i18n_domain.Service which is the configured translation service.
// Returns error when service creation fails.
func newFSServiceFromDir(ctx context.Context, sandbox safedisk.Sandbox, dirPath, defaultLocale string, options serviceOptions) (i18n_domain.Service, error) {
	ctx, l := logger_domain.From(ctx, log)
	translations := make(i18n_domain.Translations)

	if dirPath == "" {
		l.Internal(ctx, "i18n source directory not configured, skipping global translations.")
		return newEmptyService(defaultLocale), nil
	}

	files, err := sandbox.ReadDir(dirPath)
	if err != nil {
		l.Internal(ctx, "i18n source directory does not exist, skipping global translations.",
			logger_domain.String("path", dirPath))
		return newEmptyService(defaultLocale), nil
	}

	loadJSONFiles(ctx, sandbox, files, dirPath, translations, options.jsonFileMaxBytes)

	store := i18n_domain.NewStore(defaultLocale)
	i18n_domain.ReportTemplateProblems(ctx, dirPath, store.AddAllTranslations(ctx, translations))
	pool := i18n_domain.NewStrBufPool(defaultStrBufPoolCapacity)

	return &fsService{
		store:         store,
		strBufPool:    pool,
		defaultLocale: defaultLocale,
	}, nil
}

// newEmptyService creates an empty i18n service with no translations.
//
// Takes defaultLocale (string) which specifies the fallback locale to use.
//
// Returns *fsService which is an uninitialised service with empty translations and nil
// store.
func newEmptyService(defaultLocale string) *fsService {
	return &fsService{
		store:         nil,
		strBufPool:    nil,
		defaultLocale: defaultLocale,
	}
}

// loadJSONFiles loads all JSON translation files from a directory.
//
// Takes sandbox (safedisk.Sandbox) which provides safe file system access.
// Takes files ([]fs.DirEntry) which contains the directory entries to check.
// Takes dirPath (string) which specifies the path to the translation folder.
// Takes translations (i18n_domain.Translations) which stores the loaded translations by
// locale.
// Takes maxBytes (int64) which is the largest file read.
func loadJSONFiles(ctx context.Context, sandbox safedisk.Sandbox, files []fs.DirEntry, dirPath string, translations i18n_domain.Translations, maxBytes int64) {
	_, l := logger_domain.From(ctx, log)
	for _, file := range files {
		if file.IsDir() || !strings.HasSuffix(file.Name(), ".json") {
			continue
		}

		locale := strings.TrimSuffix(file.Name(), ".json")
		filePath := filepath.Join(dirPath, file.Name())

		localeTranslations, err := loadJSONFile(sandbox, filePath, maxBytes)
		if err != nil {
			l.Error(ctx, "Failed to load i18n file",
				logger_domain.String("path", filePath),
				logger_domain.Error(err))
			continue
		}

		translations[locale] = localeTranslations
		l.Internal(ctx, "Loaded global translations",
			logger_domain.String("locale", locale),
			logger_domain.Int("keys", len(localeTranslations)))
	}
}

// loadJSONFile reads and parses a single JSON translation file.
//
// Takes sandbox (safedisk.Sandbox) which provides safe file system access.
// Takes filePath (string) which specifies the path to the JSON file.
// Takes maxBytes (int64) which is the largest file read.
//
// Returns map[string]string which contains the flattened translation keys and values.
// Returns error when the file cannot be read, is larger than maxBytes or the JSON is not
// valid.
func loadJSONFile(sandbox safedisk.Sandbox, filePath string, maxBytes int64) (map[string]string, error) {
	content, _, err := sandbox.ReadFileLimit(filePath, maxBytes)
	if err != nil {
		return nil, fmt.Errorf("reading i18n JSON file %q: %w", filePath, err)
	}
	translations, err := i18n_domain.ParseAndFlatten(content)
	if err != nil {
		return nil, fmt.Errorf("parsing and flattening i18n JSON file %q: %w", filePath, err)
	}
	return translations, nil
}
