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
	"fmt"
	"path/filepath"

	"piko.sh/piko/internal/i18n/i18n_domain"
	"piko.sh/safedisk"
)

const (
	testManifestDirectoryPermission = 0o750
	testManifestFilePermission      = 0o600
)

type testEmitter struct {
	sandbox safedisk.Sandbox
}

func newTestEmitter(sandbox safedisk.Sandbox) *testEmitter {
	return &testEmitter{sandbox: sandbox}
}

func (e *testEmitter) Emit(ctx context.Context, store *i18n_domain.Store, defaultLocale, outputPath string) error {
	encoded, err := encodeStore(ctx, store, defaultLocale)
	if err != nil {
		return err
	}
	relativePath := e.sandbox.RelPath(outputPath)
	if err := e.sandbox.MkdirAll(filepath.Dir(relativePath), testManifestDirectoryPermission); err != nil {
		return fmt.Errorf("creating manifest directory: %w", err)
	}
	if err := e.sandbox.WriteFileAtomic(relativePath, encoded, testManifestFilePermission); err != nil {
		return fmt.Errorf("writing manifest: %w", err)
	}
	return nil
}

func syntheticTranslations(locales, keys int) i18n_domain.Translations {
	sections := []string{"nav", "cart", "checkout", "account", "product", "blog", "footer", "errors"}
	localeCodes := []string{"en-GB", "en-US", "fr-FR", "de-DE", "es-ES", "it-IT", "nl-NL", "pt-BR", "pl-PL", "sv-SE"}
	translations := make(i18n_domain.Translations, locales)
	for localeIndex := range locales {
		locale := localeCodes[localeIndex%len(localeCodes)]
		entries := make(map[string]string, keys)
		for keyIndex := range keys {
			key := fmt.Sprintf("%s.%s_%d", sections[keyIndex%len(sections)], []string{"title", "label", "hint", "body"}[keyIndex%4], keyIndex)
			entries[key] = syntheticTemplate(keyIndex, locale)
		}
		translations[locale] = entries
	}
	return translations
}

func syntheticTemplate(keyIndex int, locale string) string {
	switch keyIndex % 20 {
	case 0, 1:
		return fmt.Sprintf("You have one item in %s|You have ${count} items in %s", locale, locale)
	case 2:
		return "@nav.title_0 and more"
	case 3, 4, 5, 6, 7:
		return fmt.Sprintf("Hello ${user.name}, your order %d ships on ${date}", keyIndex)
	case 8:
		return "None|One|${broken"
	case 9:
		return ""
	case 10:
		return "Größe ${size} été 日本 ${n * 2} @footer.title_6"
	default:
		return fmt.Sprintf("Translated string number %d in %s", keyIndex, locale)
	}
}
