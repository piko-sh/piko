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

package pagecontract_adapters

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"sync"

	"piko.sh/periwinkle/wire"
	"piko.sh/piko/internal/i18n/i18n_domain"
	"piko.sh/piko/internal/pagecontract/pagecontract_domain"
	"piko.sh/piko/internal/pagecontract/pagecontract_dto"
	"piko.sh/piko/internal/pagecontract/pagecontract_schema/manifest_pwk"
	"piko.sh/piko/internal/pwkframe"
	"piko.sh/safedisk"
)

// PeriwinkleManifestProvider loads a binary project manifest from disk or memory.
type PeriwinkleManifestProvider struct {
	// sandbox provides read access to the manifest file within a safe file system.
	sandbox safedisk.Sandbox

	// factory creates the sandbox when no explicit sandbox is supplied.
	factory safedisk.Factory

	// sandboxErr is why the sandbox could not be created, reported by Load.
	sandboxErr error

	// closeErr caches the error returned by closing an owned sandbox.
	closeErr error

	// manifestFileName is the path to the manifest file within the sandbox.
	manifestFileName string

	// data holds the embedded manifest bytes when fromBytes is true.
	data []byte

	// maxBytes is the largest manifest Load accepts.
	maxBytes int64

	// closeOnce ensures Close releases an owned sandbox at most once.
	closeOnce sync.Once

	// ownsSandbox is true when this provider created its sandbox and must close it.
	ownsSandbox bool

	// fromBytes is true when this provider reads from data instead of disk.
	fromBytes bool
}

// PeriwinkleManifestProviderOption sets options for a PeriwinkleManifestProvider when it
// is created.
type PeriwinkleManifestProviderOption func(*PeriwinkleManifestProvider)

var (
	_ pagecontract_domain.ManifestProviderPort = (*PeriwinkleManifestProvider)(nil)

	// ErrManifestSchemaVersionMismatch identifies a manifest that needs recompiling for the
	// current schema.
	ErrManifestSchemaVersionMismatch = errors.New("manifest schema version mismatch")

	// ErrManifestTruncated reports an incomplete manifest.
	ErrManifestTruncated = errors.New("manifest is truncated")
)

// NewPeriwinkleManifestProvider creates a file-backed manifest provider.
//
// Load reports any error encountered while setting up the sandbox. Call Close when done
// to release any sandbox created by the provider.
//
// Takes manifestPath (string) which specifies the path to the manifest file.
// Takes opts (...PeriwinkleManifestProviderOption) which configure the provider.
//
// Returns *PeriwinkleManifestProvider which reads the specified manifest.
func NewPeriwinkleManifestProvider(manifestPath string, opts ...PeriwinkleManifestProviderOption) *PeriwinkleManifestProvider {
	p := &PeriwinkleManifestProvider{
		sandbox:          nil,
		factory:          nil,
		sandboxErr:       nil,
		closeErr:         nil,
		manifestFileName: filepath.Base(manifestPath),
		data:             nil,
		maxBytes:         DefaultManifestMaxBytes,
		closeOnce:        sync.Once{},
		ownsSandbox:      false,
		fromBytes:        false,
	}

	for _, opt := range opts {
		opt(p)
	}

	if p.sandbox == nil {
		p.sandbox, p.sandboxErr = createManifestSandbox(manifestPath, p.factory, "Periwinkle manifest provider")
		if p.sandbox != nil && p.sandboxErr == nil {
			p.ownsSandbox = true
		}
	}

	return p
}

// NewPeriwinkleManifestProviderFromBytes reads a manifest from memory without copying it.
//
// Takes data ([]byte) which is the encoded manifest, never modified afterwards.
// Takes opts (...PeriwinkleManifestProviderOption) which configure limits on the
// provider.
//
// Returns *PeriwinkleManifestProvider which serves the embedded manifest.
func NewPeriwinkleManifestProviderFromBytes(data []byte, opts ...PeriwinkleManifestProviderOption) *PeriwinkleManifestProvider {
	p := &PeriwinkleManifestProvider{
		sandbox:          nil,
		factory:          nil,
		sandboxErr:       nil,
		closeErr:         nil,
		manifestFileName: "",
		data:             data,
		maxBytes:         DefaultManifestMaxBytes,
		closeOnce:        sync.Once{},
		ownsSandbox:      false,
		fromBytes:        true,
	}

	for _, opt := range opts {
		opt(p)
	}

	return p
}

// Load verifies and decodes a binary manifest from embedded bytes or a size-limited file.
//
// Manifest strings borrow the input bytes and keep them alive.
//
// Schema errors wrap ErrManifestSchemaVersionMismatch. Truncation errors wrap
// ErrManifestTruncated. Oversized manifests wrap ErrManifestTooLarge. Other damage wraps
// ErrCorruptManifest.
//
// Returns *pagecontract_dto.Manifest which contains the decoded manifest.
// Returns error when the file cannot be read or the data cannot be decoded.
func (p *PeriwinkleManifestProvider) Load(_ context.Context) (*pagecontract_dto.Manifest, error) {
	if p.fromBytes {
		if int64(len(p.data)) > p.maxBytes {
			return nil, fmt.Errorf("embedded manifest: %w (%d bytes)", ErrManifestTooLarge, p.maxBytes)
		}
		return parsePeriwinkleManifest(p.data, "embedded manifest")
	}

	data, err := readManifestFile(p.sandbox, p.sandboxErr, p.manifestFileName, p.maxBytes)
	if err != nil {
		return nil, err
	}

	return parsePeriwinkleManifest(data, p.manifestFileName)
}

// Close releases any sandbox the provider created.
//
// Injected sandboxes are left open for their owner. Repeated calls are idempotent and
// return the same result.
//
// Returns error when closing the owned sandbox fails.
func (p *PeriwinkleManifestProvider) Close() error {
	p.closeOnce.Do(func() {
		if p.ownsSandbox && p.sandbox != nil {
			p.closeErr = p.sandbox.Close()
		}
	})
	return p.closeErr
}

// parsePeriwinkleManifest verifies a binary manifest and decodes it with strings that
// borrow from the input bytes.
//
// Keep the bytes unmodified while the manifest is in use.
//
// Takes data ([]byte) which is the encoded manifest.
// Takes source (string) which names the origin and is used only in error messages.
//
// Returns *pagecontract_dto.Manifest which holds the decoded manifest.
// Returns error when the frame fails verification, classified as described on Load.
func parsePeriwinkleManifest(data []byte, source string) (*pagecontract_dto.Manifest, error) {
	manifestDefault.Ensure()
	view, err := manifest_pwk.OpenManifest(data, nil)
	if err != nil {
		return nil, describeManifestOpenError(source, data, err)
	}
	var decoder manifest_pwk.ManifestDecoder
	decoder.SetStrings(wire.PinStrings)
	var record manifest_pwk.Manifest
	view.DecodeInto(&record, &decoder)
	return decodeManifest(&record), nil
}

// describeManifestOpenError distinguishes an incompatible schema from a damaged manifest.
//
// Takes source (string) which names the manifest in the message.
// Takes data ([]byte) which is the manifest that failed to open.
// Takes err (error) which is the verification failure from Periwinkle.
//
// Returns error which wraps ErrManifestTruncated, ErrManifestSchemaVersionMismatch or
// ErrCorruptManifest, together with err.
func describeManifestOpenError(source string, data []byte, err error) error {
	switch {
	case pwkframe.IsTruncated(data, err):
		return fmt.Errorf("%w at %s (recompile to rewrite it): %w", ErrManifestTruncated, source, err)
	case pwkframe.IsSchemaMismatch(err):
		return fmt.Errorf("%w at %s (recompile required): %w", ErrManifestSchemaVersionMismatch, source, err)
	default:
		return fmt.Errorf("%w at %s: %w", ErrCorruptManifest, source, err)
	}
}

// WithPeriwinkleManifestFactory supplies a sandbox factory for providers without an
// explicit sandbox.
//
// Takes factory (safedisk.Factory) which creates sandboxes with validated paths.
//
// Returns PeriwinkleManifestProviderOption which configures the provider with the
// factory.
func WithPeriwinkleManifestFactory(factory safedisk.Factory) PeriwinkleManifestProviderOption {
	return func(p *PeriwinkleManifestProvider) {
		p.factory = factory
	}
}

// WithPeriwinkleManifestMaxBytes sets the largest manifest file the provider reads.
//
// Takes limit (int64) which sets the byte limit or uses the default if nonpositive.
//
// Returns PeriwinkleManifestProviderOption which sets the limit.
func WithPeriwinkleManifestMaxBytes(limit int64) PeriwinkleManifestProviderOption {
	return func(p *PeriwinkleManifestProvider) {
		if limit > 0 {
			p.maxBytes = limit
		}
	}
}

// WithPeriwinkleManifestSandbox sets the sandbox used to read the binary manifest.
//
// Takes sandbox (safedisk.Sandbox) which provides filesystem access for reading the
// manifest file.
//
// Returns PeriwinkleManifestProviderOption which configures the provider with the given
// sandbox.
func WithPeriwinkleManifestSandbox(sandbox safedisk.Sandbox) PeriwinkleManifestProviderOption {
	return func(p *PeriwinkleManifestProvider) {
		p.sandbox = sandbox
	}
}

// decodeManifest converts a decoded manifest record into a domain manifest.
//
// Takes record (*manifest_pwk.Manifest) which is the decoded manifest.
//
// Returns *pagecontract_dto.Manifest which contains the pages, partials, emails, PDFs and
// error pages.
func decodeManifest(record *manifest_pwk.Manifest) *pagecontract_dto.Manifest {
	return &pagecontract_dto.Manifest{
		Pages:                    convertMap(record.Pages, decodePageEntry),
		Partials:                 convertMap(record.Partials, decodePartialEntry),
		Emails:                   convertMap(record.Emails, decodeEmailEntry),
		Pdfs:                     convertMap(record.Pdfs, decodePdfEntry),
		ErrorPages:               convertMap(record.ErrorPages, decodeErrorPageEntry),
		PartialScripts:           emptyMapAsNil(record.PartialScripts),
		WebsiteConfigFingerprint: record.WebsiteConfigFingerprint,
	}
}

// decodePageEntry converts a page record into a domain object.
//
// Takes entry (*manifest_pwk.ManifestPageEntry) which is the decoded page.
//
// Returns pagecontract_dto.ManifestPageEntry which contains the page data.
func decodePageEntry(entry *manifest_pwk.ManifestPageEntry) pagecontract_dto.ManifestPageEntry {
	return pagecontract_dto.ManifestPageEntry{
		PackagePath:              entry.PackagePath,
		OriginalSourcePath:       entry.OriginalSourcePath,
		RoutePatterns:            emptyMapAsNil(entry.RoutePatterns),
		I18nStrategy:             i18nStrategyName(entry.I18nStrategy),
		StyleBlock:               entry.StyleBlock,
		AssetRefs:                decodeAssetReferences(entry.AssetReferences),
		CustomTags:               emptySliceAsNil(entry.CustomTags),
		JSArtefactIDs:            emptySliceAsNil(entry.JavaScriptArtefactIDs),
		HasCachePolicy:           entry.CachePolicyFunctionName != nil,
		CachePolicyFuncName:      funcNameOrEmpty(entry.CachePolicyFunctionName),
		HasMiddleware:            entry.MiddlewareFunctionName != nil,
		MiddlewareFuncName:       funcNameOrEmpty(entry.MiddlewareFunctionName),
		HasSupportedLocales:      entry.SupportedLocalesFunctionName != nil,
		SupportedLocalesFuncName: funcNameOrEmpty(entry.SupportedLocalesFunctionName),
		HasAuthPolicy:            entry.AuthPolicyFunctionName != nil,
		AuthPolicyFuncName:       funcNameOrEmpty(entry.AuthPolicyFunctionName),
		LocalTranslations:        decodeLocalTranslations(entry.LocalTranslations),
		IsE2EOnly:                entry.IsE2EOnly,
		HasPreview:               entry.HasPreview,
		UsesCaptcha:              entry.UsesCaptcha,
	}
}

// decodePartialEntry converts a partial record into a domain object.
//
// Takes entry (*manifest_pwk.ManifestPartialEntry) which is the decoded partial.
//
// Returns pagecontract_dto.ManifestPartialEntry which holds the partial data.
func decodePartialEntry(entry *manifest_pwk.ManifestPartialEntry) pagecontract_dto.ManifestPartialEntry {
	return pagecontract_dto.ManifestPartialEntry{
		PackagePath:        entry.PackagePath,
		OriginalSourcePath: entry.OriginalSourcePath,
		PartialName:        entry.PartialName,
		PartialSrc:         entry.PartialSource,
		RoutePattern:       entry.RoutePattern,
		StyleBlock:         entry.StyleBlock,
		JSArtefactID:       entry.JavaScriptArtefactID,
		IsE2EOnly:          entry.IsE2EOnly,
		HasPreview:         entry.HasPreview,
	}
}

// decodeEmailEntry converts an email record into a domain object.
//
// Takes entry (*manifest_pwk.ManifestEmailEntry) which is the decoded email.
//
// Returns pagecontract_dto.ManifestEmailEntry which holds the email template details.
func decodeEmailEntry(entry *manifest_pwk.ManifestEmailEntry) pagecontract_dto.ManifestEmailEntry {
	return pagecontract_dto.ManifestEmailEntry{
		PackagePath:         entry.PackagePath,
		OriginalSourcePath:  entry.OriginalSourcePath,
		StyleBlock:          entry.StyleBlock,
		HasSupportedLocales: entry.HasSupportedLocales,
		LocalTranslations:   decodeLocalTranslations(entry.LocalTranslations),
		HasPreview:          entry.HasPreview,
	}
}

// decodePdfEntry converts a PDF record into a domain object.
//
// Takes entry (*manifest_pwk.ManifestPdfEntry) which is the decoded PDF template.
//
// Returns pagecontract_dto.ManifestPdfEntry which holds the PDF template details.
func decodePdfEntry(entry *manifest_pwk.ManifestPdfEntry) pagecontract_dto.ManifestPdfEntry {
	return pagecontract_dto.ManifestPdfEntry{
		PackagePath:         entry.PackagePath,
		OriginalSourcePath:  entry.OriginalSourcePath,
		StyleBlock:          entry.StyleBlock,
		HasSupportedLocales: entry.HasSupportedLocales,
		LocalTranslations:   decodeLocalTranslations(entry.LocalTranslations),
		HasPreview:          entry.HasPreview,
	}
}

// decodeErrorPageEntry converts an error page record into a domain object.
//
// Takes entry (*manifest_pwk.ManifestErrorPageEntry) which is the decoded error page.
//
// Returns pagecontract_dto.ManifestErrorPageEntry which holds the error page details.
func decodeErrorPageEntry(entry *manifest_pwk.ManifestErrorPageEntry) pagecontract_dto.ManifestErrorPageEntry {
	decoded := pagecontract_dto.ManifestErrorPageEntry{
		PackagePath:        entry.PackagePath,
		OriginalSourcePath: entry.OriginalSourcePath,
		ScopePath:          entry.ScopePath,
		StyleBlock:         entry.StyleBlock,
		JSArtefactIDs:      emptySliceAsNil(entry.JavaScriptArtefactIDs),
		CustomTags:         emptySliceAsNil(entry.CustomTags),
		StatusCode:         0,
		StatusCodeMin:      0,
		StatusCodeMax:      0,
		IsCatchAll:         false,
		IsE2EOnly:          entry.IsE2EOnly,
	}
	switch status := entry.Status.(type) {
	case manifest_pwk.ErrorPageStatusExact:
		if status.Value != nil {
			decoded.StatusCode = int(status.Value.Code)
		}
	case manifest_pwk.ErrorPageStatusRange:
		if status.Value != nil {
			decoded.StatusCodeMin = int(status.Value.Min)
			decoded.StatusCodeMax = int(status.Value.Max)
		}
	case manifest_pwk.ErrorPageStatusAny:
		decoded.IsCatchAll = true
	}
	return decoded
}

// decodeAssetReferences converts asset reference records into domain objects.
//
// Takes records ([]manifest_pwk.AssetReference) which are the decoded references.
//
// Returns []pagecontract_dto.AssetRef which holds the references, or nil when there are
// none.
func decodeAssetReferences(records []manifest_pwk.AssetReference) []pagecontract_dto.AssetRef {
	if len(records) == 0 {
		return nil
	}
	references := make([]pagecontract_dto.AssetRef, len(records))
	for index, record := range records {
		references[index] = pagecontract_dto.AssetRef{Kind: record.Kind, Path: record.Path}
	}
	return references
}

// decodeLocalTranslations converts per-locale translation records into a Go map. A locale
// with no translations decodes to a nil inner map.
//
// Takes records (map[string]manifest_pwk.LocaleTranslations) which are the decoded
// translations.
//
// Returns i18n_domain.Translations which maps locale codes to their key-value pairs, or
// nil when there are none.
func decodeLocalTranslations(records map[string]manifest_pwk.LocaleTranslations) i18n_domain.Translations {
	return convertMap(records, func(record *manifest_pwk.LocaleTranslations) map[string]string {
		return emptyMapAsNil(record.Translations)
	})
}

// i18nStrategyName returns the name of a binary i18n strategy.
//
// Takes strategy (manifest_pwk.I18nStrategy) which is the decoded strategy.
//
// Returns string which is the strategy name, or empty when it is unspecified or unknown.
func i18nStrategyName(strategy manifest_pwk.I18nStrategy) string {
	if int(strategy) >= len(i18nStrategyNames) {
		return ""
	}
	return i18nStrategyNames[strategy]
}

// funcNameOrEmpty returns a declared function name, or empty when none is declared.
//
// Takes name (*string) which is the decoded name, or nil.
//
// Returns string which is the name or empty.
func funcNameOrEmpty(name *string) string {
	if name == nil {
		return ""
	}
	return *name
}

// emptyMapAsNil returns nil for an empty map so decoded manifests match encoded ones.
//
// Takes source (map[string]V) which is the decoded map.
//
// Returns map[string]V which is source, or nil when it is empty.
func emptyMapAsNil[V any](source map[string]V) map[string]V {
	if len(source) == 0 {
		return nil
	}
	return source
}

// emptySliceAsNil returns nil for an empty slice so decoded manifests match encoded ones.
//
// Takes source ([]V) which is the decoded slice.
//
// Returns []V which is source, or nil when it is empty.
func emptySliceAsNil[V any](source []V) []V {
	if len(source) == 0 {
		return nil
	}
	return source
}
