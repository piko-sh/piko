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

package coordinator_adapters

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"

	"github.com/cespare/xxhash/v2"
	"piko.sh/json"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_adapters"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/coordinator/coordinator_domain"
	"piko.sh/piko/internal/pagecontract/pagecontract_dto"
	"piko.sh/piko/internal/sfcparser"
	"piko.sh/safeconv"
)

const (
	// annotationEntryMagic starts every persisted annotation entry.
	annotationEntryMagic = "PKANNENT"

	// annotationEntryFormatVersion identifies compatible persisted entries.
	annotationEntryFormatVersion uint32 = 6

	// annotationEntryVersionSize is the size of the version that follows the magic.
	annotationEntryVersionSize = 4

	// annotationEntryChecksumSize is the size of the checksum that ends an entry.
	annotationEntryChecksumSize = 8

	// annotationEntrySectionCount is the number of length-prefixed sections in one entry.
	annotationEntrySectionCount = 5

	// maxAnnotationEntryIdentityLength bounds the recorded build identity.
	maxAnnotationEntryIdentityLength = 4096

	// maxAnnotationEntryKeyLength bounds the recorded key.
	maxAnnotationEntryKeyLength = 128

	// maxPersistedPureSummaryNodes bounds the total PureValueExpr nodes allowed in a
	// deserialised PureRenderSummary, matching the annotator's maxPureSummaryNodes cap.
	maxPersistedPureSummaryNodes = 64

	// maxPersistedPureSummaryDepth bounds recursion depth when validating a deserialised
	// PureRenderSummary tree.
	maxPersistedPureSummaryDepth = 64
)

var (
	// errAnnotationEntryInvalid reports a persisted entry that is truncated, corrupt, of
	// another version, written by another build, stored under another key or beyond its
	// bounds. Such an entry is ignored, never trusted.
	errAnnotationEntryInvalid = errors.New("invalid persisted annotation entry")
)

// persistedAnnotationFacts holds the parts of an annotation result that are not AST
// values, encoded as JSON.
type persistedAnnotationFacts struct {
	// ClientScriptFacts is the result's ClientScriptFacts.
	ClientScriptFacts annotator_dto.ClientScriptFacts `json:"clientScriptFacts"`

	// ModalFacts is the result's ModalFacts.
	ModalFacts *annotator_dto.PageModalFacts `json:"modalFacts"`

	// SrcsetVariants is the result's SrcsetVariants.
	SrcsetVariants map[string][]string `json:"srcsetVariants"`

	// StyleDigests maps imported stylesheets to the content hashes the entry was built from.
	StyleDigests map[string]string `json:"styleDigests"`

	// AssetIdentities maps the static asset files the annotation checked to the identities
	// they had then.
	AssetIdentities map[string]string `json:"assetIdentities"`

	// StyleBlock is the result's StyleBlock.
	StyleBlock string `json:"styleBlock"`

	// ClientScript is the result's ClientScript.
	ClientScript string `json:"clientScript"`

	// ShortScopeID is the entry component's deterministic short scope token.
	ShortScopeID string `json:"shortScopeID,omitempty"`

	// ClosureFingerprint digests the short scope tokens of the entry's import closure.
	ClosureFingerprint string `json:"closureFingerprint,omitempty"`

	// CustomTags is the result's CustomTags.
	CustomTags []string `json:"customTags"`

	// AssetRefs is the result's AssetRefs.
	AssetRefs []pagecontract_dto.AssetRef `json:"assetRefs"`

	// AssetDependencies is the result's AssetDependencies.
	AssetDependencies []*annotator_dto.StaticAssetDependency `json:"assetDependencies"`

	// SitemapImageURLs is the result's SitemapImageURLs.
	SitemapImageURLs []string `json:"sitemapImageURLs"`

	// ImportedStylePaths is the result's ImportedStylePaths.
	ImportedStylePaths []string `json:"importedStylePaths"`

	// CheckedAssets is the result's CheckedAssets.
	CheckedAssets []annotator_dto.AssetCheck `json:"checkedAssets"`

	// EntryPointStyleBlocks is the result's EntryPointStyleBlocks.
	EntryPointStyleBlocks []sfcparser.Style `json:"entryPointStyleBlocks"`

	// Invocations holds, in order, the parts of each unique invocation that the annotated
	// template's invocation table does not, or nil when the result had none.
	Invocations []persistedInvocation `json:"invocations"`

	// ScopedCSSSummary records which component scopes received scoped CSS rules.
	ScopedCSSSummary annotator_dto.ScopedCSSSummary `json:"scopedCSSSummary"`

	// PureRenderSummary holds a bounded syntactic pure-value expression summary of the
	// component's side-effect-free Render Response fields, or nil when unavailable.
	PureRenderSummary *annotator_dto.PureRenderSummary `json:"pureRenderSummary,omitempty"`

	// RenderPurity holds strictly syntactic purity facts for the component's Render
	// function.
	RenderPurity annotator_dto.RenderPurityFacts `json:"renderPurity"`

	// UsesCaptcha is the result's UsesCaptcha.
	UsesCaptcha bool `json:"usesCaptcha"`

	// SitemapNoindex is the result's SitemapNoindex.
	SitemapNoindex bool `json:"sitemapNoindex"`

	// ClientRuntimeActive reports whether the project activated the client runtime when this
	// entry was annotated.
	ClientRuntimeActive bool `json:"clientRuntimeActive,omitempty"`
}

// persistedInvocation holds the fields of a partial invocation that only the annotator
// records.
type persistedInvocation struct {
	// PartialHashedName is the invocation's PartialHashedName.
	PartialHashedName string `json:"partialHashedName"`

	// InvokerHashedName is the invocation's InvokerHashedName.
	InvokerHashedName string `json:"invokerHashedName"`

	// DependsOn is the invocation's DependsOn.
	DependsOn []string `json:"dependsOn"`
}

// annotationEntrySections are the validated sections of a persisted entry.
type annotationEntrySections struct {
	// facts is the JSON facts section.
	facts []byte

	// diagnostics is the annotated-template encoding holding only the diagnostics.
	diagnostics []byte

	// template is the annotated template with its invocations.
	template []byte
}

// entryReader reads the sections of an entry body.
type entryReader struct {
	// data is the entry body without its checksum.
	data []byte

	// offset is the next byte to read.
	offset int
}

// bytes reads a length-prefixed section no longer than limit. The section shares data.
//
// Takes limit (int) which bounds the length.
//
// Returns []byte which is the section.
// Returns error which wraps errAnnotationEntryInvalid when it is malformed or too long.
func (r *entryReader) bytes(limit int) ([]byte, error) {
	length, read := binary.Uvarint(r.data[r.offset:])
	if read <= 0 {
		return nil, fmt.Errorf("malformed length: %w", errAnnotationEntryInvalid)
	}
	if length > safeconv.IntToUint64(limit) {
		return nil, fmt.Errorf("section of %d bytes over the limit %d: %w", length, limit, errAnnotationEntryInvalid)
	}
	r.offset += read
	if length > safeconv.IntToUint64(len(r.data)-r.offset) {
		return nil, fmt.Errorf("truncated section: %w", errAnnotationEntryInvalid)
	}
	end := r.offset + safeconv.Uint64ToInt(length)
	section := r.data[r.offset:end]
	r.offset = end
	return section, nil
}

// encodeAnnotationEntry serialises an entry with its key and the build identity that
// wrote it, ending with a checksum of everything before it.
//
// Takes buildIdentity (string) which identifies the running piko build.
// Takes key (string) which is the entry-result key.
// Takes entry (*coordinator_domain.PersistedAnnotationEntry) which is read, never
// written.
//
// Returns []byte which is the encoded entry.
// Returns error when the entry cannot be encoded completely.
func encodeAnnotationEntry(buildIdentity, key string, entry *coordinator_domain.PersistedAnnotationEntry) ([]byte, error) {
	if entry == nil || entry.Result == nil || entry.Result.AnnotatedAST == nil || entry.Result.EditorScopes != nil {
		return nil, fmt.Errorf("an entry needs an annotated template and no editor scopes: %w", errAnnotationEntryInvalid)
	}
	result := entry.Result
	invocationInfos, invocationFacts, err := splitInvocations(result.UniqueInvocations)
	if err != nil {
		return nil, err
	}
	facts, err := marshalAnnotationFacts(entry, invocationFacts)
	if err != nil {
		return nil, fmt.Errorf("encoding annotation facts: %w", err)
	}
	diagnostics, err := ast_adapters.EncodeAnnotatedTemplate(ast_adapters.AnnotatedTemplate{
		AST:         &ast_domain.TemplateAST{},
		Diagnostics: entry.Diagnostics,
		Invocations: nil,
	})
	if err != nil {
		return nil, fmt.Errorf("encoding the diagnostics: %w", err)
	}
	template, err := ast_adapters.EncodeAnnotatedTemplate(ast_adapters.AnnotatedTemplate{
		AST:         result.AnnotatedAST,
		Diagnostics: nil,
		Invocations: invocationInfos,
	})
	if err != nil {
		return nil, fmt.Errorf("encoding the annotated template: %w", err)
	}
	encoded := make([]byte, 0, len(annotationEntryMagic)+annotationEntryVersionSize+len(buildIdentity)+len(key)+
		len(facts)+len(diagnostics)+len(template)+annotationEntryChecksumSize+annotationEntrySectionCount*binary.MaxVarintLen64)
	encoded = append(encoded, annotationEntryMagic...)
	encoded = binary.LittleEndian.AppendUint32(encoded, annotationEntryFormatVersion)
	encoded = appendEntryBytes(encoded, []byte(buildIdentity))
	encoded = appendEntryBytes(encoded, []byte(key))
	encoded = appendEntryBytes(encoded, facts)
	encoded = appendEntryBytes(encoded, diagnostics)
	encoded = appendEntryBytes(encoded, template)
	return binary.LittleEndian.AppendUint64(encoded, xxhash.Sum64(encoded)), nil
}

// marshalAnnotationFacts serialises the non-AST fields of a persisted annotation entry to
// JSON.
//
// Takes entry (*coordinator_domain.PersistedAnnotationEntry) which holds the annotation
// result and seam facts.
// Takes invocationFacts ([]persistedInvocation) which holds the annotator-only invocation
// metadata.
//
// Returns []byte which is the JSON-encoded facts section.
// Returns error when marshalling fails.
func marshalAnnotationFacts(
	entry *coordinator_domain.PersistedAnnotationEntry,
	invocationFacts []persistedInvocation,
) ([]byte, error) {
	result := entry.Result
	return json.ConfigStd.Marshal(persistedAnnotationFacts{
		ClientScriptFacts:     result.ClientScriptFacts,
		ModalFacts:            result.ModalFacts,
		SrcsetVariants:        result.SrcsetVariants,
		StyleDigests:          entry.StyleDigests,
		AssetIdentities:       entry.AssetIdentities,
		StyleBlock:            result.StyleBlock,
		ClientScript:          result.ClientScript,
		ShortScopeID:          entry.ShortScopeID,
		ClosureFingerprint:    entry.ClosureFingerprint,
		CustomTags:            result.CustomTags,
		AssetRefs:             result.AssetRefs,
		AssetDependencies:     result.AssetDependencies,
		SitemapImageURLs:      result.SitemapImageURLs,
		ImportedStylePaths:    result.ImportedStylePaths,
		CheckedAssets:         result.CheckedAssets,
		EntryPointStyleBlocks: result.EntryPointStyleBlocks,
		Invocations:           invocationFacts,
		ScopedCSSSummary:      result.ScopedCSSSummary,
		PureRenderSummary:     entry.PureRenderSummary,
		RenderPurity:          entry.RenderPurity,
		UsesCaptcha:           result.UsesCaptcha,
		SitemapNoindex:        result.SitemapNoindex,
		ClientRuntimeActive:   entry.ClientRuntimeActive,
	})
}

// decodeAnnotationEntry parses and validates a persisted entry, decoding its annotated
// template.
//
// Takes data ([]byte) which is the persisted entry. The returned AST shares it.
// Takes buildIdentity (string) which identifies the running piko build.
// Takes key (string) which is the key the entry was looked up under.
//
// Returns *coordinator_domain.PersistedAnnotationEntry which is the entry.
// Returns error when any check fails, wrapping errAnnotationEntryInvalid.
func decodeAnnotationEntry(ctx context.Context, data []byte, buildIdentity, key string) (*coordinator_domain.PersistedAnnotationEntry, error) {
	sections, err := readAnnotationEntrySections(data, buildIdentity, key)
	if err != nil {
		return nil, err
	}
	facts, err := unmarshalAnnotationFacts(sections.facts)
	if err != nil {
		return nil, err
	}
	entry, err := assembleAnnotationFacts(ctx, &facts, sections.diagnostics)
	if err != nil {
		return nil, err
	}
	annotated, err := ast_adapters.DecodeAnnotatedTemplate(ctx, sections.template)
	if err != nil {
		return nil, fmt.Errorf("annotated template: %w: %w", errAnnotationEntryInvalid, err)
	}
	if annotated.AST == nil {
		return nil, fmt.Errorf("no annotated template: %w", errAnnotationEntryInvalid)
	}
	entry.Result.UniqueInvocations, err = joinInvocations(annotated.Invocations, facts.Invocations)
	if err != nil {
		return nil, err
	}
	entry.Result.AnnotatedAST = annotated.AST
	entry.Result.TreeReleased = false
	return entry, nil
}

// decodeAnnotationEntryFacts validates an entry and restores its facts and diagnostics
// without decoding its tree or invocations. The result is marked TreeReleased.
//
// Takes data ([]byte) which is the persisted entry.
// Takes buildIdentity (string) which identifies the running piko build.
// Takes key (string) which is the key the entry was looked up under.
//
// Returns *coordinator_domain.PersistedAnnotationEntry which is the entry without its
// tree.
// Returns error when any check fails, wrapping errAnnotationEntryInvalid.
func decodeAnnotationEntryFacts(ctx context.Context, data []byte, buildIdentity, key string) (*coordinator_domain.PersistedAnnotationEntry, error) {
	sections, err := readAnnotationEntrySections(data, buildIdentity, key)
	if err != nil {
		return nil, err
	}
	facts, err := unmarshalAnnotationFacts(sections.facts)
	if err != nil {
		return nil, err
	}
	return assembleAnnotationFacts(ctx, &facts, sections.diagnostics)
}

// readAnnotationEntrySections checks an entry's magic, version, checksum, build identity
// and key, and returns its sections.
//
// Takes data ([]byte) which is the persisted entry.
// Takes buildIdentity (string) which identifies the running piko build.
// Takes key (string) which is the key the entry was looked up under.
//
// Returns annotationEntrySections which share data.
// Returns error when a check fails, wrapping errAnnotationEntryInvalid.
func readAnnotationEntrySections(data []byte, buildIdentity, key string) (annotationEntrySections, error) {
	headerSize := len(annotationEntryMagic) + annotationEntryVersionSize
	if len(data) < headerSize+annotationEntryChecksumSize || string(data[:len(annotationEntryMagic)]) != annotationEntryMagic {
		return annotationEntrySections{}, fmt.Errorf("missing header: %w", errAnnotationEntryInvalid)
	}
	if version := binary.LittleEndian.Uint32(data[len(annotationEntryMagic):headerSize]); version != annotationEntryFormatVersion {
		return annotationEntrySections{}, fmt.Errorf("version %d, want %d: %w", version, annotationEntryFormatVersion, errAnnotationEntryInvalid)
	}
	body := data[:len(data)-annotationEntryChecksumSize]
	if xxhash.Sum64(body) != binary.LittleEndian.Uint64(data[len(body):]) {
		return annotationEntrySections{}, fmt.Errorf("checksum mismatch: %w", errAnnotationEntryInvalid)
	}
	reader := entryReader{data: body, offset: headerSize}
	identity, err := reader.bytes(maxAnnotationEntryIdentityLength)
	if err != nil {
		return annotationEntrySections{}, err
	}
	if string(identity) != buildIdentity {
		return annotationEntrySections{}, fmt.Errorf("written by another piko build: %w", errAnnotationEntryInvalid)
	}
	storedKey, err := reader.bytes(maxAnnotationEntryKeyLength)
	if err != nil {
		return annotationEntrySections{}, err
	}
	if string(storedKey) != key {
		return annotationEntrySections{}, fmt.Errorf("stored under another key: %w", errAnnotationEntryInvalid)
	}
	var sections annotationEntrySections
	for _, section := range []*[]byte{&sections.facts, &sections.diagnostics, &sections.template} {
		if *section, err = reader.bytes(len(body)); err != nil {
			return annotationEntrySections{}, err
		}
	}
	if reader.offset != len(body) {
		return annotationEntrySections{}, fmt.Errorf("%d trailing bytes: %w", len(body)-reader.offset, errAnnotationEntryInvalid)
	}
	return sections, nil
}

// assembleAnnotationFacts builds an entry from its facts and diagnostics. The result has
// no tree and no invocations and is marked TreeReleased.
//
// Takes decodedFacts (*persistedAnnotationFacts) which are the entry's facts.
// Takes diagnosticsSection ([]byte) which is the diagnostics section.
//
// Returns *coordinator_domain.PersistedAnnotationEntry which is the entry.
// Returns error when the diagnostics are malformed, wrapping errAnnotationEntryInvalid.
func assembleAnnotationFacts(
	ctx context.Context,
	decodedFacts *persistedAnnotationFacts,
	diagnosticsSection []byte,
) (*coordinator_domain.PersistedAnnotationEntry, error) {
	diagnostics, err := ast_adapters.DecodeAnnotatedTemplate(ctx, diagnosticsSection)
	if err != nil {
		return nil, fmt.Errorf("diagnostics: %w: %w", errAnnotationEntryInvalid, err)
	}
	return &coordinator_domain.PersistedAnnotationEntry{
		Result: &annotator_dto.AnnotationResult{
			EditorScopes:          nil,
			EntryPointStyleBlocks: decodedFacts.EntryPointStyleBlocks,
			AnnotatedAST:          nil,
			ModalFacts:            decodedFacts.ModalFacts,
			SrcsetVariants:        decodedFacts.SrcsetVariants,
			Identity:              0,
			VirtualModule:         nil,
			StyleBlock:            decodedFacts.StyleBlock,
			ClientScript:          decodedFacts.ClientScript,
			ClientScriptFacts:     decodedFacts.ClientScriptFacts,
			AssetRefs:             decodedFacts.AssetRefs,
			CustomTags:            decodedFacts.CustomTags,
			UniqueInvocations:     nil,
			AssetDependencies:     decodedFacts.AssetDependencies,
			SitemapImageURLs:      decodedFacts.SitemapImageURLs,
			ImportedStylePaths:    decodedFacts.ImportedStylePaths,
			CheckedAssets:         decodedFacts.CheckedAssets,
			ScopedCSSSummary:      decodedFacts.ScopedCSSSummary,
			UsesCaptcha:           decodedFacts.UsesCaptcha,
			SitemapNoindex:        decodedFacts.SitemapNoindex,
			TreeReleased:          true,
		},
		StyleDigests:        decodedFacts.StyleDigests,
		AssetIdentities:     decodedFacts.AssetIdentities,
		ShortScopeID:        decodedFacts.ShortScopeID,
		ClosureFingerprint:  decodedFacts.ClosureFingerprint,
		Diagnostics:         diagnostics.Diagnostics,
		PureRenderSummary:   decodedFacts.PureRenderSummary,
		RenderPurity:        decodedFacts.RenderPurity,
		ClientRuntimeActive: decodedFacts.ClientRuntimeActive,
	}, nil
}

// unmarshalAnnotationFacts decodes and validates an entry's JSON facts section.
//
// Takes section ([]byte) which is the facts section.
//
// Returns persistedAnnotationFacts which are the validated facts.
// Returns error when the section is malformed or violates sorted/size invariants,
// wrapping errAnnotationEntryInvalid.
func unmarshalAnnotationFacts(section []byte) (persistedAnnotationFacts, error) {
	var decodedFacts persistedAnnotationFacts
	if err := json.ConfigStd.Unmarshal(section, &decodedFacts); err != nil {
		return persistedAnnotationFacts{}, fmt.Errorf("facts: %w: %w", errAnnotationEntryInvalid, err)
	}
	decodedFacts.ScopedCSSSummary = annotator_dto.NewScopedCSSSummaryWithFilters(
		decodedFacts.ScopedCSSSummary.StyledScopeIDs,
		decodedFacts.ScopedCSSSummary.SelectorFilters,
	)
	if err := validateSortedUniqueNonEmptyStrings(decodedFacts.RenderPurity.SafeStringFields, "safe string fields"); err != nil {
		return persistedAnnotationFacts{}, err
	}
	if err := validatePersistedPureRenderSummary(decodedFacts.PureRenderSummary); err != nil {
		return persistedAnnotationFacts{}, err
	}
	return decodedFacts, nil
}

// validateSortedUniqueNonEmptyStrings verifies that values are non-empty and strictly
// increasing in lexicographical order.
//
// Takes values ([]string) which is the slice to validate.
// Takes label (string) which describes the field in error messages.
//
// Returns error wrapping errAnnotationEntryInvalid when any entry is empty or out of
// strictly increasing order.
func validateSortedUniqueNonEmptyStrings(values []string, label string) error {
	for index, value := range values {
		if value == "" {
			return fmt.Errorf("empty entry in %s: %w", label, errAnnotationEntryInvalid)
		}
		if index > 0 && value <= values[index-1] {
			return fmt.Errorf("unsorted or duplicate %s: %w", label, errAnnotationEntryInvalid)
		}
	}
	return nil
}

// validatePersistedPureRenderSummary validates that a deserialised PureRenderSummary has
// bounded, non-empty, strictly increasing field names and valid, bounded expression
// trees.
//
// Takes summary (*annotator_dto.PureRenderSummary) which may be nil.
//
// Returns error wrapping errAnnotationEntryInvalid when invariants are violated.
func validatePersistedPureRenderSummary(summary *annotator_dto.PureRenderSummary) error {
	if summary == nil {
		return nil
	}
	if len(summary.Fields) == 0 || len(summary.Fields) > maxPersistedPureSummaryNodes {
		return fmt.Errorf("pure render summary field count %d out of bounds: %w", len(summary.Fields), errAnnotationEntryInvalid)
	}
	remainingNodes := maxPersistedPureSummaryNodes
	var previousName string
	for index := range summary.Fields {
		field := &summary.Fields[index]
		if field.Name == "" {
			return fmt.Errorf("empty pure render summary field name: %w", errAnnotationEntryInvalid)
		}
		if index > 0 && field.Name <= previousName {
			return fmt.Errorf("unsorted or duplicate pure render summary fields: %w", errAnnotationEntryInvalid)
		}
		previousName = field.Name
		if err := validatePureValueExpr(field.Expr, 0, &remainingNodes); err != nil {
			return err
		}
	}
	return nil
}

// validatePureValueExpr enforces structural validity, operator allowlists, node-count
// caps, and depth caps on a deserialised PureValueExpr.
//
// Takes expr (*annotator_dto.PureValueExpr) which must not be nil.
// Takes depth (int) which tracks recursion depth.
// Takes remainingNodes (*int) which tracks the shared remaining node budget.
//
// Returns error wrapping errAnnotationEntryInvalid when expr is nil, malformed, or
// exceeds a cap.
func validatePureValueExpr(expr *annotator_dto.PureValueExpr, depth int, remainingNodes *int) error {
	if expr == nil {
		return fmt.Errorf("nil pure value expression: %w", errAnnotationEntryInvalid)
	}
	if depth > maxPersistedPureSummaryDepth {
		return fmt.Errorf("pure render summary exceeds max depth %d: %w", maxPersistedPureSummaryDepth, errAnnotationEntryInvalid)
	}
	if *remainingNodes <= 0 {
		return fmt.Errorf("pure render summary exceeds max nodes %d: %w", maxPersistedPureSummaryNodes, errAnnotationEntryInvalid)
	}
	*remainingNodes--
	switch expr.Kind {
	case annotator_dto.PureExprStringLit, annotator_dto.PureExprIntLit, annotator_dto.PureExprBoolLit:
		return validatePureLeafChildren(expr)
	case annotator_dto.PureExprPropField:
		if expr.PropField == "" {
			return fmt.Errorf("empty prop field in pure value expression: %w", errAnnotationEntryInvalid)
		}
		return validatePureLeafChildren(expr)
	case annotator_dto.PureExprUnary:
		return validatePureUnaryExpr(expr, depth, remainingNodes)
	case annotator_dto.PureExprBinary:
		return validatePureBinaryExpr(expr, depth, remainingNodes)
	case annotator_dto.PureExprIf:
		return validatePureIfExpr(expr, depth, remainingNodes)
	default:
		return fmt.Errorf("unknown pure value expression kind %d: %w", expr.Kind, errAnnotationEntryInvalid)
	}
}

// validatePureLeafChildren rejects unexpected child pointers or operators on leaf nodes.
//
// Takes expr (*annotator_dto.PureValueExpr) which is a leaf expression node.
//
// Returns error wrapping errAnnotationEntryInvalid when a leaf carries child pointers or
// an operator.
func validatePureLeafChildren(expr *annotator_dto.PureValueExpr) error {
	if expr.Left != nil || expr.Right != nil || expr.Cond != nil || expr.Then != nil || expr.Else != nil || expr.Op != "" {
		return fmt.Errorf("unexpected child or operator on leaf pure value expression: %w", errAnnotationEntryInvalid)
	}
	return nil
}

// validatePureUnaryExpr validates a PureExprUnary node's operator and operand.
//
// Takes expr (*annotator_dto.PureValueExpr) which is the unary expression node.
// Takes depth (int) which is the current recursion depth.
// Takes remainingNodes (*int) which tracks the remaining node budget.
//
// Returns error wrapping errAnnotationEntryInvalid when invalid.
func validatePureUnaryExpr(expr *annotator_dto.PureValueExpr, depth int, remainingNodes *int) error {
	if expr.Op != "!" && expr.Op != "-" {
		return fmt.Errorf("unsupported unary operator %q in pure value expression: %w", expr.Op, errAnnotationEntryInvalid)
	}
	if expr.Right != nil || expr.Cond != nil || expr.Then != nil || expr.Else != nil {
		return fmt.Errorf("unexpected child on unary pure value expression: %w", errAnnotationEntryInvalid)
	}
	return validatePureValueExpr(expr.Left, depth+1, remainingNodes)
}

// validatePureBinaryExpr validates a PureExprBinary node's operator and operands.
//
// Takes expr (*annotator_dto.PureValueExpr) which is the binary expression node.
// Takes depth (int) which is the current recursion depth.
// Takes remainingNodes (*int) which tracks the remaining node budget.
//
// Returns error wrapping errAnnotationEntryInvalid when invalid.
func validatePureBinaryExpr(expr *annotator_dto.PureValueExpr, depth int, remainingNodes *int) error {
	switch expr.Op {
	case "==", "!=", "<", "<=", ">", ">=", "&&", "||", "+":
	default:
		return fmt.Errorf("unsupported binary operator %q in pure value expression: %w", expr.Op, errAnnotationEntryInvalid)
	}
	if expr.Cond != nil || expr.Then != nil || expr.Else != nil {
		return fmt.Errorf("unexpected child on binary pure value expression: %w", errAnnotationEntryInvalid)
	}
	if err := validatePureValueExpr(expr.Left, depth+1, remainingNodes); err != nil {
		return err
	}
	return validatePureValueExpr(expr.Right, depth+1, remainingNodes)
}

// validatePureIfExpr validates a PureExprIf node's condition and both branches.
//
// Takes expr (*annotator_dto.PureValueExpr) which is the conditional expression node.
// Takes depth (int) which is the current recursion depth.
// Takes remainingNodes (*int) which tracks the remaining node budget.
//
// Returns error wrapping errAnnotationEntryInvalid when invalid.
func validatePureIfExpr(expr *annotator_dto.PureValueExpr, depth int, remainingNodes *int) error {
	if expr.Left != nil || expr.Right != nil || expr.Op != "" {
		return fmt.Errorf("unexpected child or operator on if pure value expression: %w", errAnnotationEntryInvalid)
	}
	if err := validatePureValueExpr(expr.Cond, depth+1, remainingNodes); err != nil {
		return err
	}
	if err := validatePureValueExpr(expr.Then, depth+1, remainingNodes); err != nil {
		return err
	}
	return validatePureValueExpr(expr.Else, depth+1, remainingNodes)
}

// splitInvocations divides each unique invocation into the part the annotated template
// format holds and the part only the annotator records.
//
// Takes invocations ([]*annotator_dto.PartialInvocation) which are the result's unique
// invocations.
//
// Returns []*ast_domain.PartialInvocationInfo which holds the template-format parts.
// Returns []persistedInvocation which holds the rest, nil when invocations is nil.
// Returns error when an invocation is nil.
func splitInvocations(invocations []*annotator_dto.PartialInvocation) ([]*ast_domain.PartialInvocationInfo, []persistedInvocation, error) {
	if invocations == nil {
		return nil, nil, nil
	}
	infos := make([]*ast_domain.PartialInvocationInfo, 0, len(invocations))
	facts := make([]persistedInvocation, 0, len(invocations))
	for index, invocation := range invocations {
		if invocation == nil {
			return nil, nil, fmt.Errorf("invocation %d is nil: %w", index, errAnnotationEntryInvalid)
		}
		infos = append(infos, &ast_domain.PartialInvocationInfo{
			RequestOverrides:     invocation.RequestOverrides,
			PassedProps:          invocation.PassedProps,
			InvocationKey:        invocation.InvocationKey,
			PartialAlias:         invocation.PartialAlias,
			PartialPackageName:   "",
			InvokerPackageAlias:  "",
			InvokerInvocationKey: invocation.InvokerInvocationKey,
			Location:             invocation.Location,
		})
		facts = append(facts, persistedInvocation{
			PartialHashedName: invocation.PartialHashedName,
			InvokerHashedName: invocation.InvokerHashedName,
			DependsOn:         invocation.DependsOn,
		})
	}
	return infos, facts, nil
}

// joinInvocations rebuilds the unique invocations from their two persisted parts.
//
// Takes infos ([]*ast_domain.PartialInvocationInfo) which are the template-format parts.
// Takes facts ([]persistedInvocation) which are the annotator-only parts, nil when the
// result had no invocations.
//
// Returns []*annotator_dto.PartialInvocation which holds the invocations in order.
// Returns error which wraps errAnnotationEntryInvalid when the parts do not pair up.
func joinInvocations(infos []*ast_domain.PartialInvocationInfo, facts []persistedInvocation) ([]*annotator_dto.PartialInvocation, error) {
	if len(infos) != len(facts) {
		return nil, fmt.Errorf("%d invocations versus %d invocation facts: %w", len(infos), len(facts), errAnnotationEntryInvalid)
	}
	if facts == nil {
		return nil, nil
	}
	invocations := make([]*annotator_dto.PartialInvocation, 0, len(facts))
	for index, info := range infos {
		if info == nil {
			return nil, fmt.Errorf("invocation %d is missing: %w", index, errAnnotationEntryInvalid)
		}
		invocations = append(invocations, &annotator_dto.PartialInvocation{
			InvocationKey:        info.InvocationKey,
			PartialAlias:         info.PartialAlias,
			PartialHashedName:    facts[index].PartialHashedName,
			PassedProps:          info.PassedProps,
			RequestOverrides:     info.RequestOverrides,
			InvokerHashedName:    facts[index].InvokerHashedName,
			InvokerInvocationKey: info.InvokerInvocationKey,
			DependsOn:            facts[index].DependsOn,
			Location:             info.Location,
		})
	}
	return invocations, nil
}

// appendEntryBytes appends a length-prefixed byte section.
//
// Takes encoded ([]byte) which receives the section.
// Takes section ([]byte) which is the section.
//
// Returns []byte which is the extended encoding.
func appendEntryBytes(encoded, section []byte) []byte {
	encoded = binary.AppendUvarint(encoded, safeconv.IntToUint64(len(section)))
	return append(encoded, section...)
}
