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

package generator_domain

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"hash"
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync"

	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/boundedmemo"
	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/piko/internal/midend/midend_domain"
	"piko.sh/piko/internal/midend/midend_dto"
)

const (
	// svgCatalogueHelperPackageName is the Go package name of the shared dynamic SVG lookup
	// helper staged under dist/svgcatalogue/.
	svgCatalogueHelperPackageName = "svgcatalogue"

	// svgCatalogueHelperStagedPath is the project-relative path of the shared generated
	// dynamic SVG lookup helper file.
	svgCatalogueHelperStagedPath = distDir + "/" + svgCatalogueHelperPackageName + "/svg_catalogue_gen.go"

	// svgSrcAttrName is the source attribute name on <piko:svg>.
	svgSrcAttrName = "src"

	// svgTruncatedDigestKey marks truncated SVG catalogue snapshots in digest maps so their
	// cache key never matches a component without SVG dependencies.
	svgTruncatedDigestKey = "__svg_catalogue_truncated__"

	// svgSnapshotDigestKey records the derived digest of a directly injected
	// SVGCatalogueSnapshot in page output keys.
	svgSnapshotDigestKey = "__svg_catalogue_snapshot__"

	// svgLimitWarningsMaxEntries caps the number of remembered catalogue warnings.
	svgLimitWarningsMaxEntries = 16
)

var (
	_ SVGCatalogueLoaderPort         = noopSVGCatalogueLoader{}

	_ midend_domain.SVGCataloguePort = staticSVGCataloguePort{}

	// ErrSVGCatalogueTotalBytesExceeded reports cumulative SVG reads exceeding the total
	// byte cap.
	ErrSVGCatalogueTotalBytesExceeded = errors.New("svg catalogue exceeds maximum total byte limit")

	// ErrSVGCatalogueEntriesExceeded reports loaded SVG entries exceeding the configured
	// entry cap.
	ErrSVGCatalogueEntriesExceeded = errors.New("svg catalogue exceeds maximum entry limit")

	// ErrSVGDynamicDirectoryLimitExceeded reports a dynamic SVG directory holding more SVG
	// files than the per-prefix cap.
	ErrSVGDynamicDirectoryLimitExceeded = errors.New("svg dynamic directory exceeds per-prefix entry limit")

	// ErrSVGProjectCatalogueLimitExceeded reports a project holding more SVG files than the
	// whole-project SVG catalogue cap.
	ErrSVGProjectCatalogueLimitExceeded = errors.New("svg project catalogue exceeds maximum entry limit")

	// errSVGCatalogueOtherLimit groups a truncation error that matches none of the known
	// limits, so it is still reported only once.
	errSVGCatalogueOtherLimit = errors.New("svg catalogue exceeds a limit")

	// svgCatalogueLimitSentinels lists the limits a loader can truncate a snapshot at, in
	// the order they are matched.
	svgCatalogueLimitSentinels = []error{
		ErrSVGCatalogueTotalBytesExceeded,
		ErrSVGCatalogueEntriesExceeded,
		ErrSVGDynamicDirectoryLimitExceeded,
		ErrSVGProjectCatalogueLimitExceeded,
	}
)

// svgLimitWarnings records which SVG catalogue limits were already reported, so each
// limit is logged once rather than once per component.
type svgLimitWarnings struct {
	// reported holds the limit sentinels already logged.
	reported *boundedmemo.Memo[error, struct{}]

	// mu makes the check and the record one step, so two components that hit the same limit
	// at once do not both log it.
	mu sync.Mutex
}

// noopSVGCatalogueLoader is the named no-op loader used when build-time SVG inlining is
// disabled (for example in the WASM playground or unit tests without disk access).
type noopSVGCatalogueLoader struct{}

// LoadSnapshot returns an empty snapshot without touching disk.
//
// Returns *midend_dto.SVGCatalogueSnapshot which is nil because loading is disabled.
// Returns map[string]string which is nil because no digests were collected.
// Returns error which is always nil.
func (noopSVGCatalogueLoader) LoadSnapshot(
	_ context.Context,
	_ []string,
	_ []string,
) (*midend_dto.SVGCatalogueSnapshot, map[string]string, error) {
	return nil, nil, nil
}

// LoadProjectSnapshot returns an empty snapshot without touching disk.
//
// Returns *midend_dto.SVGCatalogueSnapshot which is nil because loading is disabled.
// Returns map[string]string which is nil because no digests were collected.
// Returns error which is always nil.
func (noopSVGCatalogueLoader) LoadProjectSnapshot(
	_ context.Context,
	_ []string,
	_ []string,
) (*midend_dto.SVGCatalogueSnapshot, map[string]string, error) {
	return nil, nil, nil
}

// staticSVGCataloguePort wraps one immutable build-time SVG snapshot for midend
// compilation.
type staticSVGCataloguePort struct {
	// snapshot holds the immutable SVG assets and dynamic directories for one component.
	snapshot *midend_dto.SVGCatalogueSnapshot
}

// Snapshot returns the wrapped SVG snapshot.
//
// Returns *midend_dto.SVGCatalogueSnapshot which holds the wrapped snapshot.
func (p staticSVGCataloguePort) Snapshot() *midend_dto.SVGCatalogueSnapshot {
	return p.snapshot
}

// IsEnabled reports whether the wrapped snapshot is non-nil.
//
// Returns bool which is false when there is no snapshot to read.
func (p staticSVGCataloguePort) IsEnabled() bool {
	return p.snapshot != nil
}

// firstReport records a limit error and reports whether the limit can be logged.
//
// Errors are grouped by the limit sentinel they wrap, so different values for the same
// limit share a warning record.
//
// Takes err (error) which is the limit error.
//
// Returns bool which is true for a new limit or when no warning record exists.
//
// Concurrency: Calls check and record warnings atomically.
func (w *svgLimitWarnings) firstReport(err error) bool {
	if w == nil || w.reported == nil {
		return true
	}
	key := svgCatalogueLimitKey(err)
	w.mu.Lock()
	defer w.mu.Unlock()
	if _, found := w.reported.Get(key); found {
		return false
	}
	_ = w.reported.Put(key, struct{}{})
	return true
}

// dynamicSVGCollector gathers dynamic SVG directory snapshots discovered across parallel
// component emissions within a single generation.
type dynamicSVGCollector struct {
	// directories maps normalised directory prefixes to their bounded directory snapshots.
	directories map[string]midend_dto.SVGDynamicDirectoryEntry

	// mu guards directories across concurrent component workers.
	mu sync.Mutex
}

// record merges snapshot.DynamicDirectories into the collector.
//
// Takes snapshot (*midend_dto.SVGCatalogueSnapshot) which supplies dynamic directory
// entries.
//
// Concurrency: Safe to call concurrently with record and snapshot.
func (c *dynamicSVGCollector) record(snapshot *midend_dto.SVGCatalogueSnapshot) {
	if c == nil || snapshot == nil || len(snapshot.DynamicDirectories) == 0 {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.directories == nil {
		c.directories = make(map[string]midend_dto.SVGDynamicDirectoryEntry, len(snapshot.DynamicDirectories))
	}
	maps.Copy(c.directories, snapshot.DynamicDirectories)
}

// snapshot copies the collected dynamic directory entries.
//
// Returns *midend_dto.SVGCatalogueSnapshot which contains a copy of the directory map or
// is nil when empty.
//
// Concurrency: Safe to call concurrently with record and snapshot.
func (c *dynamicSVGCollector) snapshot() *midend_dto.SVGCatalogueSnapshot {
	if c == nil {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.directories) == 0 {
		return nil
	}
	copied := make(map[string]midend_dto.SVGDynamicDirectoryEntry, len(c.directories))
	maps.Copy(copied, c.directories)
	return &midend_dto.SVGCatalogueSnapshot{
		Assets:              nil,
		DynamicDirectories:  copied,
		TotalBytes:          0,
		MaxEntries:          0,
		MaxDynamicPerPrefix: 0,
		Truncated:           false,
	}
}

// stageDynamicSVGCatalogueHelper stages dist/svgcatalogue/svg_catalogue_gen.go when any
// component used a dynamic <piko:svg :src> directory lookup.
//
// Takes stage (*generationStage) which receives generated files.
// Takes dynamicSVGs (*dynamicSVGCollector) which collects dynamic directories for shared
// lookup helpers.
//
// Returns error when helper generation or staging fails.
func (s *generatorService) stageDynamicSVGCatalogueHelper(
	stage *generationStage,
	dynamicSVGs *dynamicSVGCollector,
) error {
	if s.svgCatalogueHelperEmitter == nil || dynamicSVGs == nil {
		return nil
	}
	snapshot := dynamicSVGs.snapshot()
	if snapshot == nil {
		return nil
	}
	content, err := s.svgCatalogueHelperEmitter(svgCatalogueHelperPackageName, snapshot)
	if err != nil {
		return err
	}
	if len(content) == 0 {
		return nil
	}
	return stage.putFile(svgCatalogueHelperStagedPath, content)
}

// newDynamicSVGCollector creates an empty collector for one generation.
//
// Returns *dynamicSVGCollector which collects dynamic SVG directories for one generation.
func newDynamicSVGCollector() *dynamicSVGCollector {
	return &dynamicSVGCollector{
		directories: nil,
		mu:          sync.Mutex{},
	}
}

// WithSVGCatalogueLoader configures the per-component build-time SVG catalogue loader.
//
// Takes loader (SVGCatalogueLoaderPort) which loads SVG snapshots and source digests, or
// nil to disable build-time SVG loading.
//
// Returns GeneratorServiceOption which configures the service.
func WithSVGCatalogueLoader(loader SVGCatalogueLoaderPort) GeneratorServiceOption {
	return func(o *generatorServiceOptions) {
		o.svgCatalogueLoader = loader
	}
}

// WithSVGCatalogueHelperEmitter configures the shared
// dist/svgcatalogue/svg_catalogue_gen.go lookup helper emitter used when components
// reference dynamic <piko:svg :src> directories.
//
// Takes emitter (SVGCatalogueHelperEmitter) which formats the helper source, or nil to
// disable helper staging.
//
// Returns GeneratorServiceOption which configures the service.
func WithSVGCatalogueHelperEmitter(emitter SVGCatalogueHelperEmitter) GeneratorServiceOption {
	return func(o *generatorServiceOptions) {
		o.svgCatalogueHelperEmitter = emitter
	}
}

// disabledSVGCatalogueLoader returns a loader that performs no disk reads and disables
// build-time SVG inlining.
//
// Returns SVGCatalogueLoaderPort which always returns empty snapshots.
func disabledSVGCatalogueLoader() SVGCatalogueLoaderPort {
	return noopSVGCatalogueLoader{}
}

// orDisabledSVGCatalogueLoader returns loader when non-nil, or
// disabledSVGCatalogueLoader().
//
// Takes loader (SVGCatalogueLoaderPort) which supplies the configured SVG loader.
//
// Returns SVGCatalogueLoaderPort which provides the loader or a disabled fallback.
func orDisabledSVGCatalogueLoader(loader SVGCatalogueLoaderPort) SVGCatalogueLoaderPort {
	if loader == nil {
		return disabledSVGCatalogueLoader()
	}
	return loader
}

// loadComponentSVGCatalogue scans template for <piko:svg> references and loads a bounded
// SVG snapshot and source digest map through loader.
//
// When loader hits a configured cap and returns a truncated partial snapshot alongside a
// limit error, the warning is logged once per limit through limitWarnings, not once per
// component, and the partial snapshot is used so uncatalogued icons fall back cleanly to
// runtime lookup.
//
// Takes loader (SVGCatalogueLoaderPort) which reads SVG assets through the project
// sandbox.
// Takes limitWarnings (*svgLimitWarnings) which records the limits already reported.
// Takes template (*ast_domain.TemplateAST) which is scanned for <piko:svg> tags.
//
// Returns *midend_dto.SVGCatalogueSnapshot holding parsed SVG entries, or nil when
// unused.
// Returns map[string]string mapping normalised paths and dynamic directories to SHA-256
// digests.
// Returns error on cancellation, path traversal or unexpected I/O failure.
func loadComponentSVGCatalogue(
	ctx context.Context,
	loader SVGCatalogueLoaderPort,
	limitWarnings *svgLimitWarnings,
	template *ast_domain.TemplateAST,
) (*midend_dto.SVGCatalogueSnapshot, map[string]string, error) {
	if loader == nil || template == nil {
		return nil, nil, nil
	}
	if _, disabled := loader.(noopSVGCatalogueLoader); disabled {
		return nil, nil, nil
	}
	staticPaths, dynamicDirectories, needsProjectCatalogue := collectTemplateSVGReferences(template)
	if len(staticPaths) == 0 && len(dynamicDirectories) == 0 && !needsProjectCatalogue {
		return nil, nil, nil
	}
	var (
		snapshot *midend_dto.SVGCatalogueSnapshot
		digests  map[string]string
		err      error
	)
	if needsProjectCatalogue {
		snapshot, digests, err = loader.LoadProjectSnapshot(ctx, staticPaths, dynamicDirectories)
	} else {
		snapshot, digests, err = loader.LoadSnapshot(ctx, staticPaths, dynamicDirectories)
	}
	if err != nil {
		return acceptTruncatedSVGCatalogue(ctx, limitWarnings, snapshot, digests, err)
	}
	return snapshot, digests, nil
}

// acceptTruncatedSVGCatalogue keeps a snapshot a loader truncated at a configured limit,
// warning once per limit and marking the digests as truncated, and fails for any other
// load error.
//
// Takes limitWarnings (*svgLimitWarnings) which records the limits already reported.
// Takes snapshot (*midend_dto.SVGCatalogueSnapshot) which is the partial snapshot, or
// nil.
// Takes digests (map[string]string) which holds the digests loaded so far.
// Takes err (error) which is the load error.
//
// Returns *midend_dto.SVGCatalogueSnapshot which is the partial snapshot, or nil.
// Returns map[string]string which holds the digests with the truncation marker.
// Returns error which is err when the snapshot was not truncated.
func acceptTruncatedSVGCatalogue(
	ctx context.Context,
	limitWarnings *svgLimitWarnings,
	snapshot *midend_dto.SVGCatalogueSnapshot,
	digests map[string]string,
	err error,
) (*midend_dto.SVGCatalogueSnapshot, map[string]string, error) {
	if snapshot == nil || !snapshot.Truncated {
		return nil, nil, err
	}
	if limitWarnings.firstReport(err) {
		_, l := logger_domain.From(ctx, log)
		l.Warn(ctx, "SVG catalogue hit configured limit; remaining icons fall back to runtime rendering",
			logger_domain.Error(err))
	}
	if digests == nil {
		digests = make(map[string]string, 1)
	}
	digests[svgTruncatedDigestKey] = "true"
	return snapshot, digests, nil
}

// digestsFromSVGCatalogueSnapshot derives a deterministic digest map from an injected
// SVGCatalogueSnapshot so PageOutputKey invalidates whenever the snapshot changes.
//
// Takes snapshot (*midend_dto.SVGCatalogueSnapshot) which contains the catalogue entries
// to hash.
//
// Returns map[string]string which maps lookup keys to deterministic digests.
func digestsFromSVGCatalogueSnapshot(snapshot *midend_dto.SVGCatalogueSnapshot) map[string]string {
	hasher := sha256.New()
	if snapshot == nil {
		writePageOutputKeyFields(hasher, "svg_snapshot=nil")
		return map[string]string{
			svgSnapshotDigestKey: "sha256:" + hex.EncodeToString(hasher.Sum(nil)),
		}
	}

	writePageOutputKeyFields(hasher, "truncated="+strconv.FormatBool(snapshot.Truncated))
	assetKeys := slices.Sorted(maps.Keys(snapshot.Assets))
	writePageOutputKeyFields(hasher, "assets_count="+strconv.Itoa(len(assetKeys)))
	for _, key := range assetKeys {
		writePageOutputKeyFields(hasher, "asset_key="+key)
		entry := snapshot.Assets[key]
		writeSVGAssetEntryFields(hasher, &entry)
	}

	directoryKeys := slices.Sorted(maps.Keys(snapshot.DynamicDirectories))
	writePageOutputKeyFields(hasher, "dirs_count="+strconv.Itoa(len(directoryKeys)))
	for _, key := range directoryKeys {
		directory := snapshot.DynamicDirectories[key]
		writePageOutputKeyFields(hasher,
			"dir_key="+key,
			"dir_prefix="+directory.DirectoryPrefix,
			"helper_name="+directory.HelperName,
			"dir_digest="+directory.DirectoryDigest,
			"dir_truncated="+strconv.FormatBool(directory.Truncated),
			"entries_count="+strconv.Itoa(len(directory.Entries)),
		)
		for index := range directory.Entries {
			writeSVGAssetEntryFields(hasher, &directory.Entries[index])
		}
	}

	digests := map[string]string{
		svgSnapshotDigestKey: "sha256:" + hex.EncodeToString(hasher.Sum(nil)),
	}
	if snapshot.Truncated {
		digests[svgTruncatedDigestKey] = "true"
	}
	return digests
}

// writeSVGAssetEntryFields writes all fields of an SVGAssetEntry into hasher with length
// prefixes for deterministic snapshot digests.
//
// Takes hasher (hash.Hash) which receives length-prefixed cache key fields.
// Takes entry (*midend_dto.SVGAssetEntry) which describes the current entry.
func writeSVGAssetEntryFields(hasher hash.Hash, entry *midend_dto.SVGAssetEntry) {
	writePageOutputKeyFields(hasher,
		entry.AssetID,
		entry.RelativePath,
		entry.EscapedID,
		entry.Digest,
		entry.OpenTagAttrs,
		entry.SymbolMarkup,
		entry.DefsMarkup,
		entry.ViewBox,
		entry.Width,
		entry.Height,
		strconv.FormatBool(entry.Valid),
	)
}

// collectTemplateSVGReferences collects static <piko:svg src="..."> paths, dynamic
// <piko:svg :src="..."> leading directory prefixes, and whether any variable :src lacks a
// leading directory prefix and requires a whole-project SVG lookup table.
//
// Takes template (*ast_domain.TemplateAST) which is walked with bounded recursion depth.
//
// Returns staticPaths ([]string) which lists literal SVG sources.
// Returns dynamicDirectories ([]string) which lists known directory prefixes for dynamic
// sources.
// Returns needsProjectCatalogue (bool) which reports whether a source lacks a known
// prefix.
func collectTemplateSVGReferences(template *ast_domain.TemplateAST) (staticPaths []string, dynamicDirectories []string, needsProjectCatalogue bool) {
	if template == nil || len(template.RootNodes) == 0 {
		return nil, nil, false
	}
	walkNodesForSVGReferences(template.RootNodes, 0, &staticPaths, &dynamicDirectories, &needsProjectCatalogue)
	return staticPaths, dynamicDirectories, needsProjectCatalogue
}

// walkNodesForSVGReferences traverses nodes up to ast_domain.MaxCloneDepth, collecting
// static SVG source paths, dynamic directory prefixes and project-catalogue needs.
//
// Takes nodes ([]*ast_domain.TemplateNode) which contains the template nodes to visit.
// Takes depth (int) which tracks the current recursion depth.
// Takes staticPaths (*[]string) which collects static SVG paths.
// Takes dynamicDirectories (*[]string) which collects dynamic directory prefixes.
// Takes needsProjectCatalogue (*bool) which records whether a source needs a project-wide
// lookup.
func walkNodesForSVGReferences(
	nodes []*ast_domain.TemplateNode,
	depth int,
	staticPaths *[]string,
	dynamicDirectories *[]string,
	needsProjectCatalogue *bool,
) {
	if depth > ast_domain.MaxCloneDepth {
		return
	}
	for _, node := range nodes {
		if node == nil {
			continue
		}
		if node.NodeType == ast_domain.NodeElement && node.TagName == ast_domain.TagPikoSVG {
			recordNodeSVGReference(node, staticPaths, dynamicDirectories, needsProjectCatalogue)
		}
		if len(node.Children) > 0 {
			walkNodesForSVGReferences(node.Children, depth+1, staticPaths, dynamicDirectories, needsProjectCatalogue)
		}
	}
}

// recordNodeSVGReference inspects one <piko:svg> node's static src or dynamic :src
// binding.
//
// Takes node (*ast_domain.TemplateNode) which contains the SVG source binding to inspect.
// Takes staticPaths (*[]string) which collects static SVG paths.
// Takes dynamicDirectories (*[]string) which collects dynamic directory prefixes.
// Takes needsProjectCatalogue (*bool) which records whether a source needs a project-wide
// lookup.
func recordNodeSVGReference(
	node *ast_domain.TemplateNode,
	staticPaths *[]string,
	dynamicDirectories *[]string,
	needsProjectCatalogue *bool,
) {
	if recordDynamicSVGReference(node, staticPaths, dynamicDirectories, needsProjectCatalogue) {
		return
	}
	recordStaticSVGReference(node, staticPaths)
}

// recordDynamicSVGReference records a dynamic :src binding on node when present.
//
// Takes node (*ast_domain.TemplateNode) which contains the SVG source binding to inspect.
// Takes staticPaths (*[]string) which collects static SVG paths.
// Takes dynamicDirectories (*[]string) which collects dynamic directory prefixes.
// Takes needsProjectCatalogue (*bool) which records whether a source needs a project-wide
// lookup.
//
// Returns bool which reports whether the node had a dynamic source.
func recordDynamicSVGReference(
	node *ast_domain.TemplateNode,
	staticPaths *[]string,
	dynamicDirectories *[]string,
	needsProjectCatalogue *bool,
) bool {
	for _, binding := range node.DynamicAttributes() {
		if binding.Name != svgSrcAttrName {
			continue
		}
		if literal, ok := binding.Expression.(*ast_domain.StringLiteral); ok {
			appendTrimmedSVGPath(staticPaths, literal.Value)
			return true
		}
		if prefix, ok := extractLeadingSVGDirectoryPrefix(binding.Expression); ok {
			*dynamicDirectories = append(*dynamicDirectories, prefix)
			return true
		}
		*needsProjectCatalogue = true
		return true
	}
	return false
}

// recordStaticSVGReference records a static src attribute on node when present.
//
// Takes node (*ast_domain.TemplateNode) which contains the SVG source binding to inspect.
// Takes staticPaths (*[]string) which collects static SVG paths.
func recordStaticSVGReference(node *ast_domain.TemplateNode, staticPaths *[]string) {
	for _, attr := range node.Attributes {
		if attr.Name == svgSrcAttrName {
			appendTrimmedSVGPath(staticPaths, attr.Value)
			return
		}
	}
}

// appendTrimmedSVGPath appends trimmed rawPath when non-empty.
//
// Takes target (*[]string) which receives the trimmed path.
// Takes rawPath (string) which supplies the original path.
func appendTrimmedSVGPath(target *[]string, rawPath string) {
	if trimmed := strings.TrimSpace(rawPath); trimmed != "" {
		*target = append(*target, trimmed)
	}
}

// extractLeadingSVGDirectoryPrefix extracts the leading slash-terminated directory prefix
// from a dynamic :src expression (template literal, string literal, or '+'
// concatenation).
//
// Takes expr (ast_domain.Expression) which supplies the expression to process.
//
// Returns string which holds the slash-terminated literal prefix.
// Returns bool which reports whether a prefix was found.
func extractLeadingSVGDirectoryPrefix(expr ast_domain.Expression) (string, bool) {
	leading, ok := leadingSVGStringSegment(expr, 0)
	if !ok || leading == "" {
		return "", false
	}
	before, _, found := strings.CutLast(leading, "/")
	if !found {
		return "", false
	}
	return before + "/", true
}

// leadingSVGStringSegment returns the leading static string literal of expr, bounded by
// ast_domain.MaxCloneDepth.
//
// Takes expr (ast_domain.Expression) which supplies the expression to process.
// Takes depth (int) which tracks the current recursion depth.
//
// Returns string which holds the leading literal text.
// Returns bool which reports whether a literal segment was found.
func leadingSVGStringSegment(expr ast_domain.Expression, depth int) (string, bool) {
	if expr == nil || depth > ast_domain.MaxCloneDepth {
		return "", false
	}
	switch typed := expr.(type) {
	case *ast_domain.StringLiteral:
		return typed.Value, true
	case *ast_domain.TemplateLiteral:
		if len(typed.Parts) > 0 && typed.Parts[0].IsLiteral {
			return typed.Parts[0].Literal, true
		}
		return "", false
	case *ast_domain.BinaryExpression:
		if typed.Operator != "+" {
			return "", false
		}
		return leadingSVGStringSegment(typed.Left, depth+1)
	default:
		return "", false
	}
}

// newSVGLimitWarnings creates an empty record of reported SVG catalogue limits.
//
// Returns *svgLimitWarnings which has reported nothing yet.
func newSVGLimitWarnings() *svgLimitWarnings {
	return &svgLimitWarnings{
		reported: boundedmemo.New(boundedmemo.WithMaxEntries[error, struct{}](svgLimitWarningsMaxEntries)),
		mu:       sync.Mutex{},
	}
}

// svgCatalogueLimitKey returns the limit sentinel err wraps, or errSVGCatalogueOtherLimit
// when it wraps none of them.
//
// Takes err (error) which is the limit error.
//
// Returns error which is the sentinel used as the record key.
func svgCatalogueLimitKey(err error) error {
	for _, sentinel := range svgCatalogueLimitSentinels {
		if errors.Is(err, sentinel) {
			return sentinel
		}
	}
	return errSVGCatalogueOtherLimit
}
