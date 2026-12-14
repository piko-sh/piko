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

package generator_adapters

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"strings"

	"piko.sh/piko/internal/generator/generator_domain"
	"piko.sh/piko/internal/i18n/i18n_adapters"
	"piko.sh/piko/internal/i18n/i18n_domain"
	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/safedisk"
)

const (
	// i18nOutputName names the encoded i18n binary in log messages and template warnings.
	i18nOutputName = "dist/i18n.bin"
)

// I18nEmitterConfig holds the settings needed by the i18n emitter.
type I18nEmitterConfig struct {
	// BaseDir is the project root used to resolve relative paths.
	BaseDir string

	// I18nSourceDir is the directory containing translation JSON files.
	I18nSourceDir string

	// DefaultLocale is the fallback locale when none is specified.
	DefaultLocale string
}

// DrivenI18nEmitter encodes the project's JSON translations into the binary i18n manifest
// for the staged generation.
type DrivenI18nEmitter struct {
	// sourceSandbox is the sandbox for reading i18n source files.
	sourceSandbox safedisk.Sandbox

	// config holds settings for path resolution and i18n defaults.
	config I18nEmitterConfig
}

var (
	_ generator_domain.I18nEmitterPort = (*DrivenI18nEmitter)(nil)
)

// NewDrivenI18nEmitter creates a new i18n emitter instance.
//
// Takes config (I18nEmitterConfig) which provides the i18n settings.
// Takes sourceSandbox (safedisk.Sandbox) which gives read access to i18n source files in
// the project root.
//
// Returns *DrivenI18nEmitter which is ready for use.
func NewDrivenI18nEmitter(
	config I18nEmitterConfig,
	sourceSandbox safedisk.Sandbox,
) *DrivenI18nEmitter {
	return &DrivenI18nEmitter{
		config:        config,
		sourceSandbox: sourceSandbox,
	}
}

// EmitI18n loads translations and encodes them to the binary i18n manifest.
//
// Returns []byte which is the encoded binary, or nil when no source directory is
// configured or there are no translations.
// Returns error when reading the translation directory or encoding fails.
func (e *DrivenI18nEmitter) EmitI18n(ctx context.Context) ([]byte, error) {
	ctx, l := logger_domain.From(ctx, log)
	if e.config.I18nSourceDir == "" {
		l.Internal(ctx, "i18n source directory not configured, skipping i18n manifest emission.")
		return nil, nil
	}

	dirPath := e.resolveI18nSourceDir()

	translations, err := e.loadTranslationFiles(ctx, dirPath)
	if err != nil {
		return nil, fmt.Errorf("loading translation files from %q: %w", dirPath, err)
	}

	if len(translations) == 0 {
		l.Internal(ctx, "No translations found, skipping i18n manifest emission.")
		return nil, nil
	}

	return e.encodeManifest(ctx, translations)
}

// resolveI18nSourceDir builds the full path to the i18n source folder.
//
// Returns string which is the resolved folder path.
func (e *DrivenI18nEmitter) resolveI18nSourceDir() string {
	dirPath := e.config.I18nSourceDir
	if e.config.BaseDir != "" && e.config.BaseDir != "." {
		dirPath = filepath.Join(e.config.BaseDir, e.config.I18nSourceDir)
	}
	return dirPath
}

// loadTranslationFiles reads all JSON translation files from the given directory.
//
// Takes dirPath (string) which is the directory to scan for translation files.
//
// Returns i18n_domain.Translations which contains all loaded translations.
// Returns error when reading the directory fails, except for non-existent directories
// which return nil.
func (e *DrivenI18nEmitter) loadTranslationFiles(ctx context.Context, dirPath string) (i18n_domain.Translations, error) {
	ctx, l := logger_domain.From(ctx, log)
	files, err := e.sourceSandbox.ReadDir(dirPath)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			l.Internal(ctx, "i18n source directory does not exist, skipping i18n manifest emission.",
				logger_domain.String("path", dirPath))
			return nil, nil
		}
		return nil, fmt.Errorf("reading i18n source directory %q: %w", dirPath, err)
	}

	translations := make(i18n_domain.Translations)
	for _, file := range files {
		if ctx.Err() != nil {
			return translations, ctx.Err()
		}

		if file.IsDir() || !strings.HasSuffix(file.Name(), ".json") {
			continue
		}
		e.loadSingleTranslationFile(ctx, dirPath, file.Name(), translations)
	}
	return translations, nil
}

// loadSingleTranslationFile loads and parses a single translation JSON file.
//
// Takes dirPath (string) which is the directory containing the file.
// Takes fileName (string) which is the name of the JSON file.
// Takes translations (i18n_domain.Translations) which receives the parsed translations.
func (e *DrivenI18nEmitter) loadSingleTranslationFile(
	ctx context.Context,
	dirPath string,
	fileName string,
	translations i18n_domain.Translations,
) {
	locale := strings.TrimSuffix(fileName, ".json")
	filePath := filepath.Join(dirPath, fileName)

	_, l := logger_domain.From(ctx, log)
	content, err := e.sourceSandbox.ReadFile(filePath)
	if err != nil {
		l.Error(ctx, "Failed to read i18n file",
			logger_domain.String("path", filePath),
			logger_domain.Error(err))
		return
	}

	localeTranslations, err := i18n_domain.ParseAndFlatten(content)
	if err != nil {
		l.Error(ctx, "Failed to parse and flatten i18n JSON file",
			logger_domain.String("path", filePath),
			logger_domain.Error(err))
		return
	}

	translations[locale] = localeTranslations
	l.Internal(ctx, "Loaded translations for i18n manifest emission",
		logger_domain.String("locale", locale),
		logger_domain.Int("keys", len(localeTranslations)))
}

// encodeManifest serialises translations to the binary i18n manifest.
//
// Takes translations (i18n_domain.Translations) which contains the translations to emit.
//
// Returns []byte which is the encoded binary.
// Returns error when a translation cannot be encoded, such as invalid UTF-8.
func (e *DrivenI18nEmitter) encodeManifest(ctx context.Context, translations i18n_domain.Translations) ([]byte, error) {
	ctx, l := logger_domain.From(ctx, log)
	defaultLocale := cmp.Or(e.config.DefaultLocale, "en")

	encoded, err := i18n_adapters.EncodeTranslations(ctx, translations, defaultLocale, i18nOutputName)
	if err != nil {
		return nil, fmt.Errorf("encoding %s: %w", i18nOutputName, err)
	}

	l.Internal(ctx, "i18n manifest encoded successfully",
		logger_domain.String("output", i18nOutputName),
		logger_domain.Int("locale_count", len(translations)))

	return encoded, nil
}
