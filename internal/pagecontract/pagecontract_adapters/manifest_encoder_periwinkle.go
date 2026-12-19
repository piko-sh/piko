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
	"errors"
	"fmt"

	"piko.sh/periwinkle/wire"
	"piko.sh/piko/internal/i18n/i18n_domain"
	"piko.sh/piko/internal/pagecontract/pagecontract_dto"
	"piko.sh/piko/internal/pagecontract/pagecontract_schema/manifest_pwk"
	"piko.sh/safeconv"
)

const (
	// minErrorPageStatusCode is the lowest status code an error page may handle.
	minErrorPageStatusCode = 100

	// maxErrorPageStatusCode is the highest status code an error page may handle.
	maxErrorPageStatusCode = 599
)

var (
	// ErrNilManifest is returned when EncodeManifest receives a nil manifest.
	ErrNilManifest = errors.New("manifest must not be nil")

	// ErrUnknownI18nStrategy is returned when a page names an i18n strategy the binary
	// manifest cannot store.
	ErrUnknownI18nStrategy = errors.New("unknown i18n strategy")

	// ErrInvalidErrorPageStatus is returned when an error page's status codes are outside
	// 100-599 or its range is reversed.
	ErrInvalidErrorPageStatus = errors.New("invalid error page status")

	// i18nStrategiesByName maps i18n strategy names to their binary form.
	i18nStrategiesByName = map[string]manifest_pwk.I18nStrategy{
		"":                                      manifest_pwk.I18nStrategyUnspecified,
		i18n_domain.StrategyPrefix:              manifest_pwk.I18nStrategyPrefix,
		i18n_domain.StrategyPrefixExceptDefault: manifest_pwk.I18nStrategyPrefixExceptDefault,
		i18n_domain.StrategyQueryOnly:           manifest_pwk.I18nStrategyQueryOnly,
		i18n_domain.StrategyDisabled:            manifest_pwk.I18nStrategyDisabled,
	}

	// i18nStrategyNames maps binary i18n strategies back to their names, indexed by value.
	i18nStrategyNames = [...]string{
		manifest_pwk.I18nStrategyUnspecified:         "",
		manifest_pwk.I18nStrategyPrefix:              i18n_domain.StrategyPrefix,
		manifest_pwk.I18nStrategyPrefixExceptDefault: i18n_domain.StrategyPrefixExceptDefault,
		manifest_pwk.I18nStrategyQueryOnly:           i18n_domain.StrategyQueryOnly,
		manifest_pwk.I18nStrategyDisabled:            i18n_domain.StrategyDisabled,
	}
)

// EncodeManifest writes a checksummed binary manifest with map keys in deterministic
// order.
//
// The frame is verified against the limits registered for the manifest provider, so a
// manifest the server could not load fails the build instead.
//
// Takes manifest (*pagecontract_dto.Manifest) which contains the data to serialise.
//
// Returns []byte which is the encoded Periwinkle frame.
// Returns error which is ErrNilManifest when manifest is nil, wraps
// ErrUnknownI18nStrategy or ErrInvalidErrorPageStatus for values the format cannot hold,
// or wraps an encoding failure when a string is not valid UTF-8 or the frame exceeds the
// reader's limits.
func EncodeManifest(manifest *pagecontract_dto.Manifest) ([]byte, error) {
	if manifest == nil {
		return nil, ErrNilManifest
	}
	record, err := buildManifestRecord(manifest)
	if err != nil {
		return nil, fmt.Errorf("encoding manifest: %w", err)
	}
	manifestDefault.Ensure()
	encoded, err := manifest_pwk.EncodeManifest(nil, &record, wire.WithChecksum(true))
	if err != nil {
		return nil, fmt.Errorf("encoding manifest: %w", err)
	}
	return encoded, nil
}

// buildManifestRecord converts a manifest into the generated root record.
//
// Takes manifest (*pagecontract_dto.Manifest) which holds the pages, partials, emails,
// PDFs and error pages to convert.
//
// Returns manifest_pwk.Manifest which is ready to encode.
// Returns error when a page or error page holds a value the format cannot store.
func buildManifestRecord(manifest *pagecontract_dto.Manifest) (manifest_pwk.Manifest, error) {
	pages, err := convertMapErr(manifest.Pages, buildPageEntry)
	if err != nil {
		return manifest_pwk.Manifest{}, err
	}
	errorPages, err := convertMapErr(manifest.ErrorPages, buildErrorPageEntry)
	if err != nil {
		return manifest_pwk.Manifest{}, err
	}
	return manifest_pwk.Manifest{
		Pages:                    pages,
		Partials:                 convertMap(manifest.Partials, buildPartialEntry),
		Emails:                   convertMap(manifest.Emails, buildEmailEntry),
		Pdfs:                     convertMap(manifest.Pdfs, buildPdfEntry),
		ErrorPages:               errorPages,
		PartialScripts:           manifest.PartialScripts,
		WebsiteConfigFingerprint: manifest.WebsiteConfigFingerprint,
	}, nil
}

// buildPageEntry converts a page entry into its generated record.
//
// Takes entry (*pagecontract_dto.ManifestPageEntry) which is the page to convert.
//
// Returns manifest_pwk.ManifestPageEntry which holds the same fields.
// Returns error which wraps ErrUnknownI18nStrategy when the strategy is not recognised.
func buildPageEntry(entry *pagecontract_dto.ManifestPageEntry) (manifest_pwk.ManifestPageEntry, error) {
	strategy, known := i18nStrategiesByName[entry.I18nStrategy]
	if !known {
		return manifest_pwk.ManifestPageEntry{}, fmt.Errorf("page %q: %w %q", entry.OriginalSourcePath, ErrUnknownI18nStrategy, entry.I18nStrategy)
	}
	return manifest_pwk.ManifestPageEntry{
		PackagePath:                  entry.PackagePath,
		OriginalSourcePath:           entry.OriginalSourcePath,
		RoutePatterns:                entry.RoutePatterns,
		I18nStrategy:                 strategy,
		StyleBlock:                   entry.StyleBlock,
		AssetReferences:              buildAssetReferences(entry.AssetRefs),
		CustomTags:                   entry.CustomTags,
		JavaScriptArtefactIDs:        entry.JSArtefactIDs,
		CachePolicyFunctionName:      optionalFuncName(entry.HasCachePolicy, entry.CachePolicyFuncName),
		MiddlewareFunctionName:       optionalFuncName(entry.HasMiddleware, entry.MiddlewareFuncName),
		SupportedLocalesFunctionName: optionalFuncName(entry.HasSupportedLocales, entry.SupportedLocalesFuncName),
		LocalTranslations:            buildLocalTranslations(entry.LocalTranslations),
		IsE2EOnly:                    entry.IsE2EOnly,
		HasPreview:                   entry.HasPreview,
		UsesCaptcha:                  entry.UsesCaptcha,
		AuthPolicyFunctionName:       optionalFuncName(entry.HasAuthPolicy, entry.AuthPolicyFuncName),
	}, nil
}

// buildPartialEntry converts a partial entry into its generated record.
//
// Takes entry (*pagecontract_dto.ManifestPartialEntry) which is the partial to convert.
//
// Returns manifest_pwk.ManifestPartialEntry which holds the same fields.
func buildPartialEntry(entry *pagecontract_dto.ManifestPartialEntry) manifest_pwk.ManifestPartialEntry {
	return manifest_pwk.ManifestPartialEntry{
		PackagePath:          entry.PackagePath,
		OriginalSourcePath:   entry.OriginalSourcePath,
		PartialName:          entry.PartialName,
		PartialSource:        entry.PartialSrc,
		RoutePattern:         entry.RoutePattern,
		StyleBlock:           entry.StyleBlock,
		JavaScriptArtefactID: entry.JSArtefactID,
		IsE2EOnly:            entry.IsE2EOnly,
		HasPreview:           entry.HasPreview,
	}
}

// buildEmailEntry converts an email entry into its generated record.
//
// Takes entry (*pagecontract_dto.ManifestEmailEntry) which is the email to convert.
//
// Returns manifest_pwk.ManifestEmailEntry which holds the same fields.
func buildEmailEntry(entry *pagecontract_dto.ManifestEmailEntry) manifest_pwk.ManifestEmailEntry {
	return manifest_pwk.ManifestEmailEntry{
		PackagePath:         entry.PackagePath,
		OriginalSourcePath:  entry.OriginalSourcePath,
		StyleBlock:          entry.StyleBlock,
		HasSupportedLocales: entry.HasSupportedLocales,
		LocalTranslations:   buildLocalTranslations(entry.LocalTranslations),
		HasPreview:          entry.HasPreview,
	}
}

// buildPdfEntry converts a PDF entry into its generated record.
//
// Takes entry (*pagecontract_dto.ManifestPdfEntry) which is the PDF template to convert.
//
// Returns manifest_pwk.ManifestPdfEntry which holds the same fields.
func buildPdfEntry(entry *pagecontract_dto.ManifestPdfEntry) manifest_pwk.ManifestPdfEntry {
	return manifest_pwk.ManifestPdfEntry{
		PackagePath:         entry.PackagePath,
		OriginalSourcePath:  entry.OriginalSourcePath,
		StyleBlock:          entry.StyleBlock,
		HasSupportedLocales: entry.HasSupportedLocales,
		LocalTranslations:   buildLocalTranslations(entry.LocalTranslations),
		HasPreview:          entry.HasPreview,
	}
}

// buildErrorPageEntry converts an error page into its generated record.
//
// Takes entry (*pagecontract_dto.ManifestErrorPageEntry) which is the error page to
// convert.
//
// Returns manifest_pwk.ManifestErrorPageEntry which holds the same fields.
// Returns error which wraps ErrInvalidErrorPageStatus when the status codes are not
// valid.
func buildErrorPageEntry(entry *pagecontract_dto.ManifestErrorPageEntry) (manifest_pwk.ManifestErrorPageEntry, error) {
	status, err := buildErrorPageStatus(entry)
	if err != nil {
		return manifest_pwk.ManifestErrorPageEntry{}, fmt.Errorf("error page %q: %w", entry.OriginalSourcePath, err)
	}
	return manifest_pwk.ManifestErrorPageEntry{
		PackagePath:           entry.PackagePath,
		OriginalSourcePath:    entry.OriginalSourcePath,
		ScopePath:             entry.ScopePath,
		StyleBlock:            entry.StyleBlock,
		JavaScriptArtefactIDs: entry.JSArtefactIDs,
		CustomTags:            entry.CustomTags,
		Status:                status,
		IsE2EOnly:             entry.IsE2EOnly,
	}, nil
}

// buildErrorPageStatus selects the catch-all, range or exact form of an error page's
// status codes.
//
// Takes entry (*pagecontract_dto.ManifestErrorPageEntry) which holds the status codes.
//
// Returns manifest_pwk.ErrorPageStatus which is the selected form.
// Returns error which wraps ErrInvalidErrorPageStatus when a code is outside 100-599 or
// the range is reversed.
func buildErrorPageStatus(entry *pagecontract_dto.ManifestErrorPageEntry) (manifest_pwk.ErrorPageStatus, error) {
	switch {
	case entry.IsCatchAll:
		return manifest_pwk.ErrorPageStatusAny{Value: &manifest_pwk.AnyStatus{}}, nil
	case entry.StatusCodeMin != 0 || entry.StatusCodeMax != 0:
		if !validErrorPageStatusCode(entry.StatusCodeMin) || !validErrorPageStatusCode(entry.StatusCodeMax) ||
			entry.StatusCodeMin > entry.StatusCodeMax {
			return nil, fmt.Errorf("%w: range %d-%d", ErrInvalidErrorPageStatus, entry.StatusCodeMin, entry.StatusCodeMax)
		}
		return manifest_pwk.ErrorPageStatusRange{Value: &manifest_pwk.StatusRange{
			Min: safeconv.IntToUint16(entry.StatusCodeMin),
			Max: safeconv.IntToUint16(entry.StatusCodeMax),
		}}, nil
	default:
		if !validErrorPageStatusCode(entry.StatusCode) {
			return nil, fmt.Errorf("%w: code %d", ErrInvalidErrorPageStatus, entry.StatusCode)
		}
		return manifest_pwk.ErrorPageStatusExact{Value: &manifest_pwk.ExactStatus{Code: safeconv.IntToUint16(entry.StatusCode)}}, nil
	}
}

// validErrorPageStatusCode reports whether code is a status code an error page may
// handle.
//
// Takes code (int) which is the code to check.
//
// Returns bool which is true for 100-599.
func validErrorPageStatusCode(code int) bool {
	return code >= minErrorPageStatusCode && code <= maxErrorPageStatusCode
}

// optionalFuncName stores a function name only when the component declares the function.
//
// Takes declared (bool) which reports whether the component declares the function.
// Takes name (string) which is the function's name.
//
// Returns *string which points to name, or nil when the function is not declared.
func optionalFuncName(declared bool, name string) *string {
	if !declared {
		return nil
	}
	return new(name)
}

// buildAssetReferences converts asset references into generated records.
//
// Takes references ([]pagecontract_dto.AssetRef) which lists the assets.
//
// Returns []manifest_pwk.AssetReference which holds the converted references, or nil
// when references is empty.
func buildAssetReferences(references []pagecontract_dto.AssetRef) []manifest_pwk.AssetReference {
	if len(references) == 0 {
		return nil
	}
	records := make([]manifest_pwk.AssetReference, len(references))
	for index, reference := range references {
		records[index] = manifest_pwk.AssetReference{Kind: reference.Kind, Path: reference.Path}
	}
	return records
}

// buildLocalTranslations converts per-locale translations into generated records.
//
// Takes translations (i18n_domain.Translations) which maps locale codes to key-value
// translations.
//
// Returns map[string]manifest_pwk.LocaleTranslations which holds the same data, or nil
// when translations is empty.
func buildLocalTranslations(translations i18n_domain.Translations) map[string]manifest_pwk.LocaleTranslations {
	if len(translations) == 0 {
		return nil
	}
	records := make(map[string]manifest_pwk.LocaleTranslations, len(translations))
	for locale, keyValues := range translations {
		records[locale] = manifest_pwk.LocaleTranslations{Translations: keyValues}
	}
	return records
}

// convertMap converts every value of a keyed collection with convert.
//
// Takes source (map[string]V) which is the collection to convert.
// Takes convert (func(*V) R) which converts one value.
//
// Returns map[string]R which holds the converted values under the same keys, or nil when
// source is empty.
func convertMap[V any, R any](source map[string]V, convert func(*V) R) map[string]R {
	if len(source) == 0 {
		return nil
	}
	converted := make(map[string]R, len(source))
	for key, value := range source {
		converted[key] = convert(&value)
	}
	return converted
}

// convertMapErr converts a map without changing its keys.
//
// Takes source (map[string]V) which holds the entries to convert.
// Takes convert (func(*V) (R, error)) which receives a pointer to a copy of each value.
//
// Returns map[string]R which is nil for an empty source or a failed conversion.
// Returns error which is the first conversion error encountered in map iteration order.
func convertMapErr[V any, R any](source map[string]V, convert func(*V) (R, error)) (map[string]R, error) {
	if len(source) == 0 {
		return nil, nil
	}
	converted := make(map[string]R, len(source))
	for key, value := range source {
		result, err := convert(&value)
		if err != nil {
			return nil, err
		}
		converted[key] = result
	}
	return converted, nil
}
