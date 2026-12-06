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

	"piko.sh/piko/internal/fbs"
	"piko.sh/piko/internal/i18n/i18n_domain"
	"piko.sh/piko/internal/mem"
	"piko.sh/piko/internal/pagecontract/pagecontract_domain"
	"piko.sh/piko/internal/pagecontract/pagecontract_dto"
	"piko.sh/piko/internal/pagecontract/pagecontract_schema"
	gen_fb "piko.sh/piko/internal/pagecontract/pagecontract_schema/pagecontract_schema_gen"
	"piko.sh/piko/wdk/goroutine"
	"piko.sh/safedisk"
)

// FlatBufferManifestProvider is a driven adapter that loads a project manifest from a
// binary FlatBuffers file on disk.
type FlatBufferManifestProvider struct {
	// sandbox provides read access to the manifest file within a safe file system.
	sandbox safedisk.Sandbox

	// factory creates sandboxes with validated paths. When set and sandbox is nil, the
	// factory is used before falling back to a directory-rooted sandbox.
	factory safedisk.Factory

	// sandboxErr is why the sandbox could not be created, reported by Load.
	sandboxErr error

	// manifestFileName is the path to the manifest file within the sandbox.
	manifestFileName string

	// data, when non-nil, holds the manifest bytes directly, for example from an //go:embed
	// of dist/manifest.bin.
	data []byte

	// maxBytes is the largest manifest file Load reads.
	maxBytes int64
}

var (
	_ pagecontract_domain.ManifestProviderPort = (*FlatBufferManifestProvider)(nil)
)

// FlatBufferManifestProviderOption sets options for a FlatBufferManifestProvider when it
// is created.
type FlatBufferManifestProviderOption func(*FlatBufferManifestProvider)

const (
	// flatBufferManifestComponent names the FlatBuffers manifest decoder in panic logs.
	flatBufferManifestComponent = "pagecontract_adapters.FlatBufferManifestProvider.Load"
)

var (
	// errManifestSchemaVersionMismatch indicates the manifest was serialised with a
	// different schema version. This typically occurs when upgrading Piko and requires
	// recompilation.
	errManifestSchemaVersionMismatch = fbs.ErrSchemaVersionMismatch
)

// NewFlatBufferManifestProvider creates a provider that reads from a manifest file at the
// given path.
//
// Takes manifestPath (string) which specifies the path to the manifest file.
// Takes opts (...FlatBufferManifestProviderOption) which provides optional configuration
// such as WithFlatBufferManifestSandbox for testing.
//
// Returns *FlatBufferManifestProvider which is ready for use. If the sandbox cannot be
// set up, Load reports why.
func NewFlatBufferManifestProvider(manifestPath string, opts ...FlatBufferManifestProviderOption) *FlatBufferManifestProvider {
	p := &FlatBufferManifestProvider{
		sandbox:          nil,
		factory:          nil,
		sandboxErr:       nil,
		manifestFileName: filepath.Base(manifestPath),
		data:             nil,
		maxBytes:         DefaultManifestMaxBytes,
	}

	for _, opt := range opts {
		opt(p)
	}

	if p.sandbox == nil {
		p.sandbox, p.sandboxErr = createManifestSandbox(manifestPath, p.factory, "FlatBuffer manifest provider")
	}

	return p
}

// NewFlatBufferManifestProviderFromBytes creates a provider that reads the manifest from
// in-memory bytes (typically an //go:embed of dist/manifest.bin) rather than from disk.
// This is used for single-binary deployments where no manifest file exists on the
// filesystem.
//
// Takes data ([]byte) which is the raw FlatBuffers manifest content.
//
// Returns *FlatBufferManifestProvider which serves the embedded manifest.
func NewFlatBufferManifestProviderFromBytes(data []byte) *FlatBufferManifestProvider {
	return &FlatBufferManifestProvider{
		sandbox:          nil,
		factory:          nil,
		sandboxErr:       nil,
		manifestFileName: "",
		data:             data,
		maxBytes:         DefaultManifestMaxBytes,
	}
}

// Load decodes a binary manifest from embedded bytes or a size-limited file.
//
// Manifest strings refer to the input bytes and keep them alive.
//
// Returns *pagecontract_dto.Manifest which contains the decoded manifest.
// Returns error when the file cannot be read or the data cannot be decoded. A schema
// mismatch wraps errManifestSchemaVersionMismatch.
func (p *FlatBufferManifestProvider) Load(ctx context.Context) (*pagecontract_dto.Manifest, error) {
	if len(p.data) > 0 {
		return parseFlatBufferManifest(ctx, p.data, "embedded manifest")
	}

	data, err := readManifestFile(p.sandbox, p.sandboxErr, p.manifestFileName, p.maxBytes)
	if err != nil {
		return nil, err
	}

	return parseFlatBufferManifest(ctx, data, p.manifestFileName)
}

// parseFlatBufferManifest decodes a binary manifest whose strings share the input bytes.
//
// Keep the bytes unmodified while the manifest is in use. A panic while reading corrupt
// data is logged and returned as an error.
//
// Takes data ([]byte) which is the raw FlatBuffers manifest content to unpack.
// Takes source (string) which names the origin and is used only in error messages.
//
// Returns *pagecontract_dto.Manifest which holds the unpacked manifest.
// Returns error when the bytes cannot be unpacked or are corrupt, wrapping
// ErrCorruptManifest for a corrupt payload.
func parseFlatBufferManifest(ctx context.Context, data []byte, source string) (*pagecontract_dto.Manifest, error) {
	payload, err := pagecontract_schema.Unpack(data)
	if err != nil {
		if errors.Is(err, fbs.ErrSchemaVersionMismatch) {
			return nil, fmt.Errorf("manifest schema version mismatch at %s (recompile required): %w", source, errManifestSchemaVersionMismatch)
		}
		return nil, fmt.Errorf("failed to unpack versioned manifest at %s: %w", source, err)
	}

	const minRootSize = 4
	if len(payload) < minRootSize {
		return nil, fmt.Errorf("%w at %s: payload too short (%d bytes)", ErrCorruptManifest, source, len(payload))
	}
	manifest, err := goroutine.SafeCall1(ctx, flatBufferManifestComponent, func() (*pagecontract_dto.Manifest, error) {
		return unpackManifest(gen_fb.GetRootAsManifestFB(payload, 0)), nil
	})
	if err != nil {
		return nil, fmt.Errorf("%w at %s: %w", ErrCorruptManifest, source, err)
	}
	return manifest, nil
}

// WithFlatBufferManifestFactory sets the sandbox factory for the FlatBuffer manifest
// provider. When no sandbox is injected, the factory is tried before falling back to a
// read-only sandbox rooted at the manifest directory.
//
// Takes factory (safedisk.Factory) which creates sandboxes with validated paths.
//
// Returns FlatBufferManifestProviderOption which configures the provider with the
// factory.
func WithFlatBufferManifestFactory(factory safedisk.Factory) FlatBufferManifestProviderOption {
	return func(p *FlatBufferManifestProvider) {
		p.factory = factory
	}
}

// WithFlatBufferManifestMaxBytes sets the largest manifest file the provider reads.
//
// Takes limit (int64) which is the size limit in bytes. Zero or less keeps the default.
//
// Returns FlatBufferManifestProviderOption which sets the limit.
func WithFlatBufferManifestMaxBytes(limit int64) FlatBufferManifestProviderOption {
	return func(p *FlatBufferManifestProvider) {
		if limit > 0 {
			p.maxBytes = limit
		}
	}
}

// WithFlatBufferManifestSandbox sets a custom sandbox for the FlatBuffer manifest
// provider. Inject a mock sandbox to test filesystem operations.
//
// If not provided, a read-only sandbox rooted at the manifest directory is used.
//
// Takes sandbox (safedisk.Sandbox) which provides filesystem access for reading the
// manifest file.
//
// Returns FlatBufferManifestProviderOption which configures the provider with the given
// sandbox.
func WithFlatBufferManifestSandbox(sandbox safedisk.Sandbox) FlatBufferManifestProviderOption {
	return func(p *FlatBufferManifestProvider) {
		p.sandbox = sandbox
	}
}

// unpackManifest converts a FlatBuffers manifest into a domain manifest.
//
// Takes fb (*gen_fb.ManifestFB) which is the FlatBuffers data to convert.
//
// Returns *pagecontract_dto.Manifest which contains the unpacked pages, partials, and
// emails.
func unpackManifest(fb *gen_fb.ManifestFB) *pagecontract_dto.Manifest {
	return &pagecontract_dto.Manifest{
		Pages:                    unpackMap(fb.PagesLength(), fb.Pages, unpackPageEntryMapItem),
		Partials:                 unpackMap(fb.PartialsLength(), fb.Partials, unpackPartialEntryMapItem),
		Emails:                   unpackMap(fb.EmailsLength(), fb.Emails, unpackEmailEntryMapItem),
		Pdfs:                     unpackMap(fb.PdfsLength(), fb.Pdfs, unpackPdfEntryMapItem),
		ErrorPages:               unpackMap(fb.ErrorPagesLength(), fb.ErrorPages, unpackErrorPageEntryMapItem),
		PartialScripts:           unpackMap(fb.PartialScriptsLength(), fb.PartialScripts, unpackPartialScriptMapItem),
		WebsiteConfigFingerprint: string(fb.WebsiteConfigFingerprint()),
	}
}

// unpackPageEntryMapItem extracts a key-value pair from a FlatBuffer page entry map item.
//
// Takes fb (*gen_fb.PageEntryMapItemFB) which is the FlatBuffer map item to unpack.
//
// Returns string which is the page entry key.
// Returns pagecontract_dto.ManifestPageEntry which is the unpacked page entry.
func unpackPageEntryMapItem(fb *gen_fb.PageEntryMapItemFB) (string, pagecontract_dto.ManifestPageEntry) {
	var entry gen_fb.ManifestPageEntryFB
	return mem.String(fb.Key()), unpackPageEntry(fb.Value(&entry))
}

// unpackPartialEntryMapItem extracts a key-value pair from a FlatBuffers map item.
//
// Takes fb (*gen_fb.PartialEntryMapItemFB) which is the FlatBuffers map item to read
// from.
//
// Returns string which is the map key.
// Returns pagecontract_dto.ManifestPartialEntry which is the extracted entry.
func unpackPartialEntryMapItem(fb *gen_fb.PartialEntryMapItemFB) (string, pagecontract_dto.ManifestPartialEntry) {
	var entry gen_fb.ManifestPartialEntryFB
	return mem.String(fb.Key()), unpackPartialEntry(fb.Value(&entry))
}

// unpackPartialScriptMapItem reads the partial name of one partial script from a
// FlatBuffers map item.
//
// Takes fb (*gen_fb.PartialScriptMapItemFB) which is the FlatBuffers map item to read
// from.
//
// Returns string which is the JS artefact ID of the partial's script.
// Returns string which is the name of the partial.
func unpackPartialScriptMapItem(fb *gen_fb.PartialScriptMapItemFB) (jsArtefactID string, partialName string) {
	return mem.String(fb.JavascriptArtefactId()), mem.String(fb.PartialName())
}

// unpackPageEntry converts a FlatBuffer page entry into a domain object.
//
// Takes fb (*gen_fb.ManifestPageEntryFB) which is the serialised page entry.
//
// Returns pagecontract_dto.ManifestPageEntry which contains the unpacked page data.
func unpackPageEntry(fb *gen_fb.ManifestPageEntryFB) pagecontract_dto.ManifestPageEntry {
	return pagecontract_dto.ManifestPageEntry{
		PackagePath:              mem.String(fb.PackagePath()),
		OriginalSourcePath:       mem.String(fb.OriginalSourcePath()),
		RoutePatterns:            unpackRoutePatterns(fb.RoutePatternsLength(), fb.RoutePatterns),
		I18nStrategy:             mem.String(fb.I18nStrategy()),
		StyleBlock:               mem.String(fb.StyleBlock()),
		AssetRefs:                unpackSlice(fb.AssetRefsLength(), fb.AssetRefs, unpackAssetRef),
		CustomTags:               unpackStringSlice(fb.CustomTagsLength(), fb.CustomTags),
		JSArtefactIDs:            unpackStringSlice(fb.JavascriptArtefactIdsLength(), fb.JavascriptArtefactIds),
		HasCachePolicy:           fb.HasCachePolicy(),
		CachePolicyFuncName:      mem.String(fb.CachePolicyFuncName()),
		HasMiddleware:            fb.HasMiddleware(),
		MiddlewareFuncName:       mem.String(fb.MiddlewareFuncName()),
		HasSupportedLocales:      fb.HasSupportedLocales(),
		SupportedLocalesFuncName: mem.String(fb.SupportedLocalesFuncName()),
		HasAuthPolicy:            fb.HasAuthPolicy(),
		AuthPolicyFuncName:       mem.String(fb.AuthPolicyFuncName()),
		LocalTranslations:        unpackLocaleTranslations(fb.LocalTranslationsLength(), fb.LocalTranslations),
		IsE2EOnly:                fb.IsE2eOnly(),
		HasPreview:               fb.HasPreview(),
		UsesCaptcha:              fb.UsesCaptcha(),
	}
}

// unpackPartialEntry converts a FlatBuffer partial entry to a domain object.
//
// Takes fb (*gen_fb.ManifestPartialEntryFB) which is the serialised entry to convert.
//
// Returns pagecontract_dto.ManifestPartialEntry which holds the converted data.
func unpackPartialEntry(fb *gen_fb.ManifestPartialEntryFB) pagecontract_dto.ManifestPartialEntry {
	return pagecontract_dto.ManifestPartialEntry{
		PackagePath:        mem.String(fb.PackagePath()),
		OriginalSourcePath: mem.String(fb.OriginalSourcePath()),
		PartialName:        mem.String(fb.PartialName()),
		PartialSrc:         mem.String(fb.PartialSource()),
		RoutePattern:       mem.String(fb.RoutePattern()),
		StyleBlock:         mem.String(fb.StyleBlock()),
		JSArtefactID:       mem.String(fb.JavascriptArtefactId()),
		IsE2EOnly:          fb.IsE2eOnly(),
		HasPreview:         fb.HasPreview(),
	}
}

// unpackEmailEntryMapItem extracts a key-value pair from a FlatBuffer email entry map
// item.
//
// Takes fb (*gen_fb.EmailEntryMapItemFB) which is the FlatBuffer map item to unpack.
//
// Returns string which is the email entry key.
// Returns pagecontract_dto.ManifestEmailEntry which is the unpacked email entry.
func unpackEmailEntryMapItem(fb *gen_fb.EmailEntryMapItemFB) (string, pagecontract_dto.ManifestEmailEntry) {
	var entry gen_fb.ManifestEmailEntryFB
	return mem.String(fb.Key()), unpackEmailEntry(fb.Value(&entry))
}

// unpackEmailEntry converts a FlatBuffer email entry into a domain DTO.
//
// Takes fb (*gen_fb.ManifestEmailEntryFB) which is the FlatBuffer data to convert.
//
// Returns pagecontract_dto.ManifestEmailEntry which holds the email template details.
func unpackEmailEntry(fb *gen_fb.ManifestEmailEntryFB) pagecontract_dto.ManifestEmailEntry {
	return pagecontract_dto.ManifestEmailEntry{
		PackagePath:         mem.String(fb.PackagePath()),
		OriginalSourcePath:  mem.String(fb.OriginalSourcePath()),
		StyleBlock:          mem.String(fb.StyleBlock()),
		HasSupportedLocales: fb.HasSupportedLocales(),
		LocalTranslations:   unpackLocaleTranslations(fb.LocalTranslationsLength(), fb.LocalTranslations),
		HasPreview:          fb.HasPreview(),
	}
}

// unpackPdfEntryMapItem extracts a key-value pair from a FlatBuffer PDF entry map item.
//
// Takes fb (*gen_fb.PdfEntryMapItemFB) which is the FlatBuffer map item to unpack.
//
// Returns string which is the PDF entry key.
// Returns pagecontract_dto.ManifestPdfEntry which is the unpacked PDF entry.
func unpackPdfEntryMapItem(fb *gen_fb.PdfEntryMapItemFB) (string, pagecontract_dto.ManifestPdfEntry) {
	var entry gen_fb.ManifestPdfEntryFB
	return mem.String(fb.Key()), unpackPdfEntry(fb.Value(&entry))
}

// unpackPdfEntry converts a FlatBuffer PDF entry into a domain DTO.
//
// Takes fb (*gen_fb.ManifestPdfEntryFB) which is the FlatBuffer data to convert.
//
// Returns pagecontract_dto.ManifestPdfEntry which holds the PDF template details.
func unpackPdfEntry(fb *gen_fb.ManifestPdfEntryFB) pagecontract_dto.ManifestPdfEntry {
	return pagecontract_dto.ManifestPdfEntry{
		PackagePath:         mem.String(fb.PackagePath()),
		OriginalSourcePath:  mem.String(fb.OriginalSourcePath()),
		StyleBlock:          mem.String(fb.StyleBlock()),
		HasSupportedLocales: fb.HasSupportedLocales(),
		LocalTranslations:   unpackLocaleTranslations(fb.LocalTranslationsLength(), fb.LocalTranslations),
		HasPreview:          fb.HasPreview(),
	}
}

// unpackErrorPageEntryMapItem extracts a key-value pair from a FlatBuffer error page
// entry map item.
//
// Takes fb (*gen_fb.ErrorPageEntryMapItemFB) which is the FlatBuffer map item to unpack.
//
// Returns string which is the error page entry key.
// Returns pagecontract_dto.ManifestErrorPageEntry which is the unpacked error page entry.
func unpackErrorPageEntryMapItem(fb *gen_fb.ErrorPageEntryMapItemFB) (string, pagecontract_dto.ManifestErrorPageEntry) {
	var entry gen_fb.ManifestErrorPageEntryFB
	return mem.String(fb.Key()), unpackErrorPageEntry(fb.Value(&entry))
}

// unpackErrorPageEntry converts a FlatBuffer error page entry into a domain DTO.
//
// Takes fb (*gen_fb.ManifestErrorPageEntryFB) which is the FlatBuffer data to convert.
//
// Returns pagecontract_dto.ManifestErrorPageEntry which holds the error page details.
func unpackErrorPageEntry(fb *gen_fb.ManifestErrorPageEntryFB) pagecontract_dto.ManifestErrorPageEntry {
	return pagecontract_dto.ManifestErrorPageEntry{
		PackagePath:        mem.String(fb.PackagePath()),
		OriginalSourcePath: mem.String(fb.OriginalSourcePath()),
		ScopePath:          mem.String(fb.ScopePath()),
		StyleBlock:         mem.String(fb.StyleBlock()),
		JSArtefactIDs:      unpackStringSlice(fb.JavascriptArtefactIdsLength(), fb.JavascriptArtefactIds),
		CustomTags:         unpackStringSlice(fb.CustomTagsLength(), fb.CustomTags),
		StatusCode:         int(fb.StatusCode()),
		StatusCodeMin:      int(fb.StatusCodeMin()),
		StatusCodeMax:      int(fb.StatusCodeMax()),
		IsCatchAll:         fb.IsCatchAll(),
		IsE2EOnly:          fb.IsE2eOnly(),
	}
}

// unpackAssetRef converts a FlatBuffer asset reference to a DTO.
//
// Takes fb (*gen_fb.AssetRefFB) which is the FlatBuffer asset reference.
//
// Returns pagecontract_dto.AssetRef which holds the kind and path values.
func unpackAssetRef(fb *gen_fb.AssetRefFB) pagecontract_dto.AssetRef {
	return pagecontract_dto.AssetRef{
		Kind: mem.String(fb.Kind()),
		Path: mem.String(fb.Path()),
	}
}

// unpackRoutePatterns unpacks a vector of RoutePatternMapItemFB into a Go map.
//
// Takes length (int) which is the number of items in the vector.
// Takes getItem (func(...)) which gets each item by index from the vector.
//
// Returns map[string]string which maps locale codes to their route patterns, or nil when
// length is zero.
func unpackRoutePatterns(length int, getItem func(*gen_fb.RoutePatternMapItemFB, int) bool) map[string]string {
	if length == 0 {
		return nil
	}
	patterns := make(map[string]string, length)
	var item gen_fb.RoutePatternMapItemFB
	for i := range length {
		if getItem(&item, i) {
			locale := mem.String(item.Locale())
			pattern := mem.String(item.Pattern())
			patterns[locale] = pattern
		}
	}
	return patterns
}

// unpackLocaleTranslations converts a list of LocaleTranslationsFB items into a Go map.
//
// Takes length (int) which specifies the number of items in the list.
// Takes getItem (func(...)) which gets each LocaleTranslationsFB by index.
//
// Returns i18n_domain.Translations which maps locale codes to their translation key-value
// pairs, or nil if length is zero.
func unpackLocaleTranslations(length int, getItem func(*gen_fb.LocaleTranslationsFB, int) bool) i18n_domain.Translations {
	if length == 0 {
		return nil
	}
	translations := make(i18n_domain.Translations, length)
	var item gen_fb.LocaleTranslationsFB
	for i := range length {
		if getItem(&item, i) {
			locale := mem.String(item.Locale())
			translations[locale] = unpackTranslationKeyValueMap(item.TranslationsLength(), item.Translations)
		}
	}
	return translations
}

// unpackTranslationKeyValueMap converts a FlatBuffer translation vector into a Go map.
//
// Takes length (int) which specifies the number of items in the vector.
// Takes getItem (func(...)) which retrieves each item by index.
//
// Returns map[string]string which contains the key-value pairs, or nil if length is zero.
func unpackTranslationKeyValueMap(length int, getItem func(*gen_fb.TranslationKeyValueFB, int) bool) map[string]string {
	if length == 0 {
		return nil
	}
	kvMap := make(map[string]string, length)
	var item gen_fb.TranslationKeyValueFB
	for i := range length {
		if getItem(&item, i) {
			key := mem.String(item.Key())
			value := mem.String(item.Value())
			kvMap[key] = value
		}
	}
	return kvMap
}

// unpackMap builds a map by fetching items and extracting key-value pairs.
//
// Takes length (int) which specifies how many items to process.
// Takes getItem (func(*T, int) bool) which fetches an item at the given index into the
// pointer and returns true on success.
// Takes unpacker (func(*T) (K, V)) which extracts a key and value from an item.
//
// Returns map[K]V which contains the extracted pairs, or nil if length is zero.
func unpackMap[T any, K comparable, V any](length int, getItem func(*T, int) bool, unpacker func(*T) (K, V)) map[K]V {
	if length == 0 {
		return nil
	}
	m := make(map[K]V, length)
	var item T
	for i := range length {
		if getItem(&item, i) {
			k, v := unpacker(&item)
			m[k] = v
		}
	}
	return m
}

// unpackSlice converts a sequence of items into a slice of unpacked values.
//
// Takes length (int) which specifies the number of items to process.
// Takes getItem (func(...)) which retrieves an item by index into the pointer.
// Takes unpacker (func(...)) which converts an item to the desired output type.
//
// Returns []U which contains the unpacked values, or nil if length is zero.
func unpackSlice[T any, U any](length int, getItem func(*T, int) bool, unpacker func(*T) U) []U {
	if length == 0 {
		return nil
	}
	s := make([]U, length)
	var item T
	for i := range length {
		if getItem(&item, i) {
			s[i] = unpacker(&item)
		}
	}
	return s
}

// unpackStringSlice converts a list of byte slices into a slice of strings.
//
// Takes length (int) which specifies how many items to convert.
// Takes getItem (func(int) []byte) which returns each item by its index.
//
// Returns []string which contains the converted strings, or nil if length is zero.
func unpackStringSlice(length int, getItem func(int) []byte) []string {
	if length == 0 {
		return nil
	}
	s := make([]string, length)
	for i := range length {
		s[i] = mem.String(getItem(i))
	}
	return s
}
