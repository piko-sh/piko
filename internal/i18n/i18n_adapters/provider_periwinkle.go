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
	"errors"
	"fmt"
	"io/fs"

	"piko.sh/piko/internal/i18n/i18n_domain"
	"piko.sh/piko/internal/i18n/i18n_schema/i18n_pwk"
	"piko.sh/piko/internal/pwkframe"
	"piko.sh/safedisk"
)

const (
	// ManifestMaxBytes is the default limit on reading, verifying and writing one manifest,
	// 64 MiB.
	ManifestMaxBytes = 64 << 20
)

var (
	// errI18nSchemaVersionMismatch reports a manifest whose schema requires recompilation.
	errI18nSchemaVersionMismatch = errors.New("i18n manifest schema version mismatch")

	// errI18nManifestTruncated reports an incomplete translation manifest.
	errI18nManifestTruncated = errors.New("i18n manifest is truncated")

	// errI18nManifestCorrupt indicates the i18n manifest failed verification.
	errI18nManifestCorrupt = errors.New("i18n manifest is corrupt")

	// errI18nManifestTooLarge indicates the i18n manifest is larger than ManifestMaxBytes.
	errI18nManifestTooLarge = errors.New("i18n manifest is larger than its limit")
)

// manifestProvider loads a binary translation manifest from a filesystem sandbox.
type manifestProvider struct {
	// sandbox provides safe file system access for reading translation files.
	sandbox safedisk.Sandbox

	// filePath is the path to the manifest file, relative to the sandbox root.
	filePath string

	// maxBytes is the largest manifest the provider reads and verifies.
	maxBytes int64
}

// load verifies the manifest before indexing its locales and keys.
//
// The store borrows keys and strings from immutable file bytes. Each entry's expressions
// are parsed on first lookup.
//
// Returns *i18n_domain.Store which serves the manifest's translations.
// Returns error when the file path is empty, ctx is already cancelled, the file cannot be
// read, or the manifest is truncated, corrupt, or encoded with an incompatible schema.
func (p *manifestProvider) load(ctx context.Context) (*i18n_domain.Store, error) {
	if p.filePath == "" {
		return nil, errors.New("i18n manifest provider requires a valid file path")
	}
	if err := context.Cause(ctx); err != nil {
		return nil, fmt.Errorf("loading i18n manifest %s: %w", p.filePath, err)
	}

	data, _, err := p.sandbox.ReadFileLimit(p.filePath, p.maxBytes)
	if err != nil {
		return nil, describeReadError(p.filePath, p.maxBytes, err)
	}

	i18nManifestDefault.Ensure()
	view, err := i18n_pwk.OpenI18nManifest(data, nil)
	if err != nil {
		return nil, describeOpenError(p.filePath, data, err)
	}

	return newManifestStore(&view), nil
}

// newManifestProvider creates a translation provider for a sandbox-relative path.
//
// Takes sandbox (safedisk.Sandbox) which gives access to the file system.
// Takes filePath (string) which sets the path relative to the sandbox root.
// Takes maxBytes (int64) which is the largest manifest to read and verify.
//
// Returns *manifestProvider which is ready for use after calling load.
func newManifestProvider(sandbox safedisk.Sandbox, filePath string, maxBytes int64) *manifestProvider {
	return &manifestProvider{
		sandbox:  sandbox,
		filePath: filePath,
		maxBytes: maxBytes,
	}
}

// describeReadError wraps a failure to read the manifest file.
//
// Takes filePath (string) which names the manifest in the message.
// Takes maxBytes (int64) which is the size limit that applied.
// Takes err (error) which is the read failure.
//
// Returns error which wraps errI18nManifestTooLarge for an oversized file and err
// otherwise.
func describeReadError(filePath string, maxBytes int64, err error) error {
	if errors.Is(err, safedisk.ErrFileExceedsLimit) {
		return fmt.Errorf("%w at %s (%d bytes): %w", errI18nManifestTooLarge, filePath, maxBytes, err)
	}
	if errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("i18n manifest file not found at %s: %w", filePath, err)
	}
	return fmt.Errorf("failed to read i18n manifest file %s: %w", filePath, err)
}

// describeOpenError distinguishes a schema mismatch from a damaged manifest.
//
// Takes filePath (string) which names the manifest in the message.
// Takes data ([]byte) which is the manifest that failed to open.
// Takes err (error) which is the verification failure from Periwinkle.
//
// Returns error which wraps errI18nManifestTruncated, errI18nSchemaVersionMismatch or
// errI18nManifestCorrupt, together with err.
func describeOpenError(filePath string, data []byte, err error) error {
	switch {
	case pwkframe.IsTruncated(data, err):
		return fmt.Errorf("%w at %s (recompile to rewrite it): %w", errI18nManifestTruncated, filePath, err)
	case pwkframe.IsSchemaMismatch(err):
		return fmt.Errorf("%w at %s (recompile required): %w", errI18nSchemaVersionMismatch, filePath, err)
	default:
		return fmt.Errorf("%w at %s: %w", errI18nManifestCorrupt, filePath, err)
	}
}

// newManifestStore serves translations on demand from a verified manifest.
//
// Keep the manifest bytes unchanged for the lifetime of the store.
//
// Takes view (*i18n_pwk.I18nManifestView) which is the verified manifest.
//
// Returns *i18n_domain.Store which holds every locale of the manifest.
func newManifestStore(view *i18n_pwk.I18nManifestView) *i18n_domain.Store {
	store := i18n_domain.NewStore(view.DefaultLocalePinned())
	sources := make(map[string]i18n_domain.EntrySource, view.LocalesLen())
	for localeView := range view.Locales() {
		sources[localeView.LocalePinned()] = newManifestLocaleEntries(localeView)
	}
	store.AddLocaleSources(sources)
	return store
}

// decodeEntry reads a translation entry without parsing its expressions.
//
// An entry with plural forms is a plural entry. A plural entry without parts of its own
// uses the parts of its first form.
//
// Takes entryView (i18n_pwk.TranslationEntryView) which is the verified entry.
//
// Returns *i18n_domain.Entry which contains the decoded template, parts, and plural
// forms.
func decodeEntry(entryView i18n_pwk.TranslationEntryView) *i18n_domain.Entry {
	formCount := entryView.PluralFormsLen()
	entry := &i18n_domain.Entry{
		Template:         entryView.TemplatePinned(),
		Parts:            decodeTemplateParts(entryView.PartsLen(), entryView.PartsAt),
		PluralForms:      nil,
		PluralFormsParts: nil,
		HasPlurals:       formCount > 0,
	}
	if formCount == 0 {
		return entry
	}

	entry.PluralForms = make([]string, formCount)
	entry.PluralFormsParts = make([][]i18n_domain.TemplatePart, formCount)
	for index := range formCount {
		formView := entryView.PluralFormsAt(index)
		entry.PluralForms[index] = formView.TextPinned()
		entry.PluralFormsParts[index] = decodeTemplateParts(formView.PartsLen(), formView.PartsAt)
	}
	if len(entry.Parts) == 0 {
		entry.Parts = entry.PluralFormsParts[0]
	}

	return entry
}

// decodeTemplateParts extracts a list of template parts, from an entry or a plural form.
//
// Takes partCount (int) which is the number of parts.
// Takes partAt (func(int) i18n_pwk.TemplatePartView) which returns the part at an index.
//
// Returns []i18n_domain.TemplatePart which contains the decoded parts, or nil if there
// are none.
func decodeTemplateParts(partCount int, partAt func(int) i18n_pwk.TemplatePartView) []i18n_domain.TemplatePart {
	if partCount == 0 {
		return nil
	}

	parts := make([]i18n_domain.TemplatePart, partCount)
	for index := range partCount {
		parts[index] = decodeTemplatePart(partAt(index))
	}

	return parts
}

// decodeTemplatePart converts one verified union value into a domain part.
//
// A missing value decodes as an empty literal.
//
// Takes partView (i18n_pwk.TemplatePartView) which is the verified union value.
//
// Returns i18n_domain.TemplatePart which holds the text in the field for its kind.
func decodeTemplatePart(partView i18n_pwk.TemplatePartView) i18n_domain.TemplatePart {
	part := i18n_domain.TemplatePart{Expression: nil, Literal: "", ExprSource: "", LinkedKey: "", Kind: i18n_domain.PartLiteral}
	if source, ok := partView.AsExpressionPinned(); ok {
		part.Kind = i18n_domain.PartExpression
		part.ExprSource = source
		return part
	}
	if linkedKey, ok := partView.AsLinkedMessagePinned(); ok {
		part.Kind = i18n_domain.PartLinkedMessage
		part.LinkedKey = linkedKey
		return part
	}
	if literal, ok := partView.AsLiteralPinned(); ok {
		part.Literal = literal
	}
	return part
}
