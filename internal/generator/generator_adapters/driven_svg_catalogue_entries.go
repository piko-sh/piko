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
	"context"
	"strings"
	"sync"

	"piko.sh/piko/internal/boundedmemo"
	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/piko/internal/midend/midend_dto"
	"piko.sh/piko/internal/svgasset"
	"piko.sh/piko/wdk/goroutine"
	"piko.sh/safeconv"
)

// svgWarningRecord remembers which warnings were already logged, so each is logged once.
type svgWarningRecord struct {
	// logged holds the keys of the warnings already logged.
	logged *boundedmemo.Memo[string, struct{}]

	// mu makes the check and the record one step, so two loads that meet the same warning at
	// once do not both log it.
	mu sync.Mutex
}

// firstTime records a warning key and reports whether the warning can be logged.
//
// Takes key (string) which identifies the warning.
//
// Returns bool which is true for a new key, a missing record or a key that cannot be
// stored.
//
// Concurrency: Concurrent calls can log a stored warning key only once while it is
// cached.
func (r *svgWarningRecord) firstTime(key string) bool {
	if r == nil || r.logged == nil {
		return true
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, found := r.logged.Get(key); found {
		return false
	}
	if err := r.logged.Put(key, struct{}{}); err != nil {
		return true
	}
	return true
}

// parseSVG parses raw with the parse function set for tests, or with svgasset.Parse.
//
// Takes raw ([]byte) which contains the SVG source bytes.
// Takes options (...svgasset.ParseOption) which configure the parse.
//
// Returns *svgasset.ParsedSVG which is the parsed SVG.
// Returns error when the SVG cannot be parsed.
func (a *SVGCatalogueAdapter) parseSVG(raw []byte, options ...svgasset.ParseOption) (*svgasset.ParsedSVG, error) {
	if a.parseFunc != nil {
		return a.parseFunc(raw, options...)
	}
	return svgasset.Parse(raw, options...)
}

// loadKey returns the key that collapses concurrent builds of this entry.
//
// Returns string which joins the digest, asset and path with NUL separators.
func (key svgEntryCacheKey) loadKey() string {
	return key.digest + "\x00" + key.assetID + "\x00" + key.relativePath
}

// parseSVGEntry parses raw SVG bytes using svgasset and builds an SVGAssetEntry.
// Malformed SVG files log a warning and return Valid false so compilation falls back to
// SvgHole.
//
// Entries are cached by asset, path and content digest across snapshot loads, so each
// component that references the same unchanged file reuses one parse and minify, and each
// fallback warning is logged once per file content. Concurrent loads that miss the cache
// for the same key share one build through entryLoads, so the components the generator
// loads at once do not each parse, minify and warn about the same file.
//
// Takes assetID (string) which identifies the asset in the catalogue.
// Takes relativePath (string) which identifies the file within the lookup directory.
// Takes raw ([]byte) which contains the SVG source bytes.
// Takes digest (string) which identifies the original file contents.
//
// Returns midend_dto.SVGAssetEntry which holds the parsed asset or marks malformed source
// as invalid.
func (a *SVGCatalogueAdapter) parseSVGEntry(
	ctx context.Context,
	assetID string,
	relativePath string,
	raw []byte,
	digest string,
) midend_dto.SVGAssetEntry {
	if a.entryCache == nil || a.entryLoads == nil {
		return a.buildSVGEntry(ctx, assetID, relativePath, raw, digest)
	}
	key := svgEntryCacheKey{assetID: assetID, relativePath: relativePath, digest: digest}
	if cached, found := a.entryCache.Get(key); found {
		return cached
	}
	loaded, _, _ := a.entryLoads.Do(key.loadKey(), func() (any, error) {
		return a.buildAndCacheSVGEntry(ctx, key, raw), nil
	})
	entry, ok := loaded.(midend_dto.SVGAssetEntry)
	if !ok {
		_, l := logger_domain.From(ctx, log)
		l.Debug(ctx, "Shared SVG entry build returned an unexpected type; building it again",
			logger_domain.String(svgLogKeyAssetID, assetID))
		return a.buildSVGEntry(ctx, assetID, relativePath, raw, digest)
	}
	return entry
}

// buildAndCacheSVGEntry builds the entry for key unless another load cached it first, and
// stores it in entryCache. An entry the cache refuses, such as one larger than its byte
// bound, is still returned.
//
// The build runs behind a panic guard, because it runs inside the shared build that
// several loads wait on. A panic gives an invalid entry, so the SVG falls back to the
// runtime lookup, and the guard logs the panic and its stack once. An entry from a
// panicked build is not cached, so a later load tries again.
//
// Takes key (svgEntryCacheKey) which names the asset, path and content digest.
// Takes raw ([]byte) which contains the SVG source bytes.
//
// Returns midend_dto.SVGAssetEntry which is the cached or freshly built entry.
func (a *SVGCatalogueAdapter) buildAndCacheSVGEntry(ctx context.Context, key svgEntryCacheKey, raw []byte) midend_dto.SVGAssetEntry {
	if cached, found := a.entryCache.Get(key); found {
		return cached
	}
	entry, err := goroutine.SafeCall1(ctx, "generator_adapters.buildSVGEntry", func() (midend_dto.SVGAssetEntry, error) {
		return a.buildSVGEntry(ctx, key.assetID, key.relativePath, raw, key.digest), nil
	})
	if err != nil {
		return invalidSVGAssetEntry(key.assetID, key.relativePath, key.digest)
	}
	if err := a.entryCache.Put(key, entry); err != nil {
		_, l := logger_domain.From(ctx, log)
		l.Trace(ctx, "SVG entry too large to cache",
			logger_domain.String(svgLogKeyAssetID, key.assetID),
			logger_domain.Error(err))
	}
	return entry
}

// firstWarningForContent reports whether a fallback warning has not yet been logged for
// the file content with the given digest, and records that it now has been.
//
// Takes warning (string) which names the warning.
// Takes digest (string) which identifies the file contents.
//
// Returns bool which is true the first time the pair is seen, or always when the adapter
// keeps no record.
func (a *SVGCatalogueAdapter) firstWarningForContent(warning, digest string) bool {
	return a.contentWarnings.firstTime(warning + "\x00" + digest)
}

// buildSVGEntry parses, minifies and symbolises raw SVG bytes into an SVGAssetEntry,
// logging a warning for each fallback it takes.
//
// Takes assetID (string) which identifies the asset in the catalogue.
// Takes relativePath (string) which identifies the file within the lookup directory.
// Takes raw ([]byte) which contains the SVG source bytes.
// Takes digest (string) which identifies the original file contents.
//
// Returns midend_dto.SVGAssetEntry which holds the parsed asset or marks malformed source
// as invalid.
func (a *SVGCatalogueAdapter) buildSVGEntry(
	ctx context.Context,
	assetID string,
	relativePath string,
	raw []byte,
	digest string,
) midend_dto.SVGAssetEntry {
	ctx, l := logger_domain.From(ctx, log)
	maxInputBytes := safeconv.Int64ToInt(a.maxFileBytes)
	parsed, err := a.parseSVG(raw, svgasset.WithMaxInputBytes(maxInputBytes))
	if err != nil {
		if a.firstWarningForContent(svgWarningMalformed, digest) {
			l.Warn(ctx, svgWarningMalformed,
				logger_domain.String(svgLogKeyAssetID, assetID),
				logger_domain.Error(err))
		}
		return invalidSVGAssetEntry(assetID, relativePath, digest)
	}

	unminified := parsed
	parsed = a.minifyAndReparseSVG(ctx, assetID, raw, maxInputBytes, parsed)
	symbolResult := svgasset.BuildSymbolAndDefs(assetID, parsed, svgasset.WithMaxInputBytes(maxInputBytes))
	if symbolResult.FellBack && parsed != unminified {
		unminifiedResult := svgasset.BuildSymbolAndDefs(assetID, unminified, svgasset.WithMaxInputBytes(maxInputBytes))
		if !unminifiedResult.FellBack {
			l.Warn(ctx, svgWarningMinifiedSymbolFellBack,
				logger_domain.String(svgLogKeyAssetID, assetID))
			parsed, symbolResult = unminified, unminifiedResult
		}
	}
	if symbolResult.FellBack && a.firstWarningForContent(svgWarningSymbolFellBack, digest) {
		l.Warn(ctx, svgWarningSymbolFellBack,
			logger_domain.String(svgLogKeyAssetID, assetID))
	}

	escapedID := symbolResult.EscapedArtefactID
	if escapedID == "" {
		escapedID = svgasset.FormatEscapedArtefactID(assetID)
	}

	return midend_dto.SVGAssetEntry{
		AssetID:      assetID,
		RelativePath: relativePath,
		EscapedID:    escapedID,
		Digest:       digest,
		OpenTagAttrs: strings.TrimPrefix(svgasset.FormatMergedSVGAttributes(parsed.RootAttributes, nil), " "),
		SymbolMarkup: symbolResult.Symbol,
		DefsMarkup:   symbolResult.Defs,
		ViewBox:      parsed.ViewBox,
		Width:        parsed.Width,
		Height:       parsed.Height,
		Valid:        true,
	}
}

// newSVGWarningRecord creates an empty, bounded record of logged warnings.
//
// Returns *svgWarningRecord which has logged nothing yet.
func newSVGWarningRecord() *svgWarningRecord {
	return &svgWarningRecord{
		logged: boundedmemo.New(boundedmemo.WithMaxEntries[string, struct{}](svgWarningRecordMaxEntries)),
		mu:     sync.Mutex{},
	}
}
