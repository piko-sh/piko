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

package streamir

import (
	"fmt"
	"html"
	"path"
	"strings"

	"piko.sh/piko/internal/assetpath"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/midend/midend_domain/analysis"
	"piko.sh/piko/internal/midend/midend_dto"
	"piko.sh/piko/internal/svgasset"
	"piko.sh/piko/internal/typefacts"
	"piko.sh/safeconv"
)

const (
	// svgAttrSrc is the source attribute name on <piko:svg>.
	svgAttrSrc = "src"

	// svgAttrClass is the CSS class attribute name merged on <piko:svg>.
	svgAttrClass = "class"

	// svgParentSegment identifies parent directory traversal segments rejected during SVG
	// path normalisation.
	svgParentSegment = ".."

	// initialDynamicAttrOpsCap pre-sizes decomposed ops for one dynamic attribute.
	initialDynamicAttrOpsCap = 4
)

// lowerPikoSVG lowers a <piko:svg> element using the build-time SVGCatalogue when
// available, falling back cleanly to OpTreeHole with a remark when the catalogue is
// disabled, the asset is missing or invalid, or dynamic prefix lookup misses.
//
// Takes node (*ast_domain.TemplateNode) which is the <piko:svg> element.
// Takes scopeID (string) which is the parent's child context scope chain.
//
// Returns error which reports op or static text cap overflow.
func (state *lowerState) lowerPikoSVG(node *ast_domain.TemplateNode, scopeID string) error {
	if state.input.SVGCatalogue == nil {
		return state.emitTreeHole(node, "svg-catalogue-disabled", "piko:svg fell back to tree hole because SVG catalogue is disabled")
	}

	plan := state.planFor(node, scopeID)
	if hasPartialPropsSlot(plan) || node.GetDirective(ast_domain.DirectiveScaffold) != nil {
		return state.emitTreeHole(node, "svg-unsupported-attrs", "piko:svg carries runtime partial_props or scaffold directive")
	}

	if srcBinding := findDynamicSrcSlot(plan); srcBinding != nil {
		return state.lowerDynamicPikoSVG(node, plan, srcBinding)
	}
	return state.lowerStaticPikoSVG(node, plan)
}

// lowerStaticPikoSVG lowers a <piko:svg src="..."> element whose source path is known at
// build time.
//
// Takes node (*ast_domain.TemplateNode) which is the <piko:svg> element.
// Takes plan (*midend_dto.AttributePlan) which lists all planned attributes.
//
// Returns error which reports op or static text cap overflow.
func (state *lowerState) lowerStaticPikoSVG(node *ast_domain.TemplateNode, plan *midend_dto.AttributePlan) error {
	escapedSrc, hasSrc := findStaticAttributeValue(plan, svgAttrSrc)
	rawSrc := html.UnescapeString(escapedSrc)
	if !hasSrc || strings.TrimSpace(rawSrc) == "" {
		return state.emitTreeHole(node, "svg-missing-src", "piko:svg is missing a static src attribute")
	}

	lookupResult := lookupStaticSVG(state.input.SVGCatalogue, rawSrc)
	if !lookupResult.Found {
		detail := ""
		if state.input.Remarks.Enabled() {
			detail = fmt.Sprintf("static SVG %q was not found in catalogue", rawSrc)
		}
		return state.emitTreeHole(node, "svg-not-in-catalogue", detail)
	}
	entry := lookupResult.Entry
	if !entry.Valid {
		detail := ""
		if state.input.Remarks.Enabled() {
			detail = fmt.Sprintf("static SVG %q failed build-time parsing", rawSrc)
		}
		return state.emitTreeHole(node, "svg-invalid-entry", detail)
	}

	rootAttrs := svgasset.ParseRootAttributes(entry.OpenTagAttrs)
	escapedID := resolveSVGEscapedID(entry)

	if plan.IsFullyStatic() {
		userAttrs := staticPlanToSVGAttrs(plan, nil)
		mergedAttrs := svgasset.FormatMergedSVGAttributes(rootAttrs, userAttrs)
		if err := state.registerStaticSVGSymbol(entry, escapedID); err != nil {
			return err
		}
		if state.input.Remarks.Enabled() {
			state.recordRemark(midend_dto.RemarkApplied, node, "svg-static-inlined", fmt.Sprintf("inlined static <piko:svg src=%q>", rawSrc))
		}
		return state.emitLiteral(svgasset.FormatUseMarkupEscaped(escapedID, mergedAttrs))
	}

	return state.lowerStaticPikoSVGWithDynamicAttrs(node, plan, entry, rootAttrs, escapedID, rawSrc)
}

// lowerStaticPikoSVGWithDynamicAttrs lowers a static-src <piko:svg> that also carries
// dynamic attributes (such as dynamic p-key, style or aria-* bindings), splitting the
// open tag around the dynamic attribute ops.
//
// Takes node (*ast_domain.TemplateNode) which is the <piko:svg> element.
// Takes plan (*midend_dto.AttributePlan) which lists static and dynamic slots.
// Takes entry (midend_dto.SVGAssetEntry) which is the catalogued SVG entry.
// Takes rootAttrs ([]svgasset.Attr) which are the parsed root <svg> attributes.
// Takes escapedID (string) which is the HTML-escaped symbol identifier.
// Takes rawSrc (string) which is the template's src attribute for remarks.
//
// Returns error which reports op or static text cap overflow.
func (state *lowerState) lowerStaticPikoSVGWithDynamicAttrs(
	node *ast_domain.TemplateNode,
	plan *midend_dto.AttributePlan,
	entry midend_dto.SVGAssetEntry,
	rootAttrs []svgasset.Attr,
	escapedID string,
	rawSrc string,
) error {
	dynamicNames := collectRenderTimeSlotNames(plan, "")
	hasDynamicClass := hasDynamicClassSlot(plan)
	if hasDynamicClass && svgAttrsContainName(rootAttrs, svgAttrClass) {
		return state.emitTreeHole(node, "svg-root-class-dynamic-merge", "piko:svg combines root SVG class with dynamic class expression")
	}

	filteredRoot := filterRootSVGAttrs(rootAttrs, dynamicNames)
	userStatic := staticPlanToSVGAttrs(plan, dynamicNames)
	mergedStatic := svgasset.FormatMergedSVGAttributes(filteredRoot, userStatic)

	if err := state.registerStaticSVGSymbol(entry, escapedID); err != nil {
		return err
	}
	if state.input.Remarks.Enabled() {
		state.recordRemark(midend_dto.RemarkApplied, node, "svg-static-inlined-dynamic-attrs", fmt.Sprintf("inlined static <piko:svg src=%q> with dynamic attributes", rawSrc))
	}

	if err := state.emitLiteral("<svg"); err != nil {
		return err
	}
	if hasDynamicClass {
		if err := state.emitClassDynamicOp(node); err != nil {
			return err
		}
	}
	if err := state.emitLiteral(mergedStatic); err != nil {
		return err
	}
	if err := state.emitRuntimeBoolAttrs(node, plan, isReservedSVGAttrName); err != nil {
		return err
	}
	if err := state.emitWriterSlots(node, plan, isReservedSVGAttrName, true); err != nil {
		return err
	}
	return state.emitLiteral(`><use href="#` + escapedID + `"></use></svg>`)
}

// lowerDynamicPikoSVG lowers a <piko:svg :src="..."> element when its expression matches
// a catalogued directory prefix or the project-wide LookupSVG_project catalogue in
// SVGCatalogue.DynamicDirectories.
//
// Takes node (*ast_domain.TemplateNode) which is the <piko:svg> element.
// Takes plan (*midend_dto.AttributePlan) which lists all planned attributes.
// Takes srcBinding (*ast_domain.DynamicAttribute) which is the dynamic :src binding.
//
// Returns error which reports op or static text cap overflow.
func (state *lowerState) lowerDynamicPikoSVG(
	node *ast_domain.TemplateNode,
	plan *midend_dto.AttributePlan,
	srcBinding *ast_domain.DynamicAttribute,
) error {
	if literal, ok := srcBinding.Expression.(*ast_domain.StringLiteral); ok {
		if lookup := lookupStaticSVG(state.input.SVGCatalogue, literal.Value); lookup.Found && lookup.Entry.Valid {
			return state.lowerDynamicLiteralAsStaticSVG(node, plan, lookup.Entry, literal.Value)
		}
	}

	annotation := resolveDynamicAttrAnnotation(srcBinding)
	if !isKnownStringSVGSource(srcBinding.Expression, annotation, 0) {
		return state.emitTreeHole(node, "svg-dynamic-non-string-src", "dynamic piko:svg :src expression is not statically typed as string")
	}

	directoryEntry, fallbackCode, fallbackDetail := resolveDynamicSVGDirectoryForExpr(state.input.SVGCatalogue, srcBinding.Expression, state.input.Remarks.Enabled())
	if fallbackCode != "" {
		return state.emitTreeHole(node, fallbackCode, fallbackDetail)
	}

	dynamicNames := collectRenderTimeSlotNames(plan, svgAttrSrc)
	userStatic := staticPlanToSVGAttrs(plan, dynamicNames)
	if code, detail := validateDynamicSVGAttrs(directoryEntry.Entries, plan, dynamicNames, userStatic); code != "" {
		return state.emitTreeHole(node, code, detail)
	}

	extraClassAttr, extraStaticAttrs, fallbackStaticAttrs := splitDynamicSVGStaticAttrs(userStatic)
	dynamicAttrs, err := state.lowerDynamicSVGAttrs(node, plan)
	if err != nil {
		return err
	}

	metaIndex := safeconv.IntToUint32(len(state.dynamicSVGRefs))
	state.dynamicSVGRefs = append(state.dynamicSVGRefs, midend_dto.StreamDynamicSVGRef{
		SrcExpr:          srcBinding.Expression,
		FallbackNode:     node,
		DirectoryPrefix:  directoryEntry.DirectoryPrefix,
		HelperName:       directoryEntry.HelperName,
		ExtraClassAttr:   extraClassAttr,
		ExtraStaticAttrs: extraStaticAttrs,
		StaticAttrs:      fallbackStaticAttrs,
		DynamicAttrs:     dynamicAttrs,
		HasDynamicAttrs:  len(dynamicAttrs) > 0,
	})
	if state.input.Remarks.Enabled() {
		state.recordRemark(midend_dto.RemarkApplied, node, "svg-dynamic-lowered", fmt.Sprintf("lowered dynamic <piko:svg :src> via %s", directoryEntry.HelperName))
	}

	_, err = state.appendOp(midend_dto.StreamOp{
		Expr:           srcBinding.Expression,
		ExprAnnotation: annotation,
		Node:           node,
		Name:           directoryEntry.HelperName,
		TextOffset:     0,
		TextLength:     0,
		MetaIndex:      metaIndex,
		MatchIndex:     0,
		Kind:           midend_dto.OpDynamicSVGCall,
		Format:         0,
		LetKind:        0,
		Flags:          0,
	})
	return err
}

// lowerDynamicSVGAttrs lowers all non-conflicting render-time attribute slots on a
// dynamic <piko:svg :src="..."> element into StreamDynamicSVGAttr entries.
//
// Takes node (*ast_domain.TemplateNode) which identifies the source template node.
// Takes plan (*midend_dto.AttributePlan) which holds the element's attribute slots.
//
// Returns []midend_dto.StreamDynamicSVGAttr which contains the lowered attributes.
// Returns error which reports an attribute lowering failure.
func (state *lowerState) lowerDynamicSVGAttrs(
	node *ast_domain.TemplateNode,
	plan *midend_dto.AttributePlan,
) ([]midend_dto.StreamDynamicSVGAttr, error) {
	if plan == nil || (plan.RuntimeCount == 0 && plan.WriterCount == 0) {
		return nil, nil
	}
	attrs := make([]midend_dto.StreamDynamicSVGAttr, 0, plan.RuntimeCount+plan.WriterCount)
	attrs = appendDynamicSVGBoolAttrs(attrs, plan)
	attrs, err := state.appendDynamicSVGWriterAttrs(attrs, node, plan)
	if err != nil {
		return nil, err
	}
	if len(attrs) == 0 {
		return nil, nil
	}
	return attrs, nil
}

// appendDynamicSVGWriterAttrs appends lowered dynamic p-key and binding writer attributes
// onto attrs in plan slot order.
//
// Takes attrs ([]midend_dto.StreamDynamicSVGAttr) which holds the attributes collected so
// far.
// Takes node (*ast_domain.TemplateNode) which identifies the source template node.
// Takes plan (*midend_dto.AttributePlan) which holds the element's attribute slots.
//
// Returns []midend_dto.StreamDynamicSVGAttr which includes the lowered writer attributes.
// Returns error which reports an attribute lowering failure.
func (state *lowerState) appendDynamicSVGWriterAttrs(
	attrs []midend_dto.StreamDynamicSVGAttr,
	node *ast_domain.TemplateNode,
	plan *midend_dto.AttributePlan,
) ([]midend_dto.StreamDynamicSVGAttr, error) {
	for index := range plan.Slots {
		slot := &plan.Slots[index]
		if slot.Kind != midend_dto.AttributeSlotWriter || isReservedSVGAttrName(slot.Name) {
			continue
		}
		attr, ok, err := state.lowerDynamicSVGWriterSlot(node, slot)
		if err != nil {
			return nil, err
		}
		if ok {
			attrs = append(attrs, attr)
		}
	}
	return attrs, nil
}

// lowerDynamicSVGWriterSlot lowers one dynamic writer slot (p-key or binding) on a
// dynamic <piko:svg :src="..."> element.
//
// Takes node (*ast_domain.TemplateNode) which identifies the source template node.
// Takes slot (*midend_dto.AttributeSlot) which describes the attribute writer.
//
// Returns midend_dto.StreamDynamicSVGAttr which describes the lowered attribute.
// Returns bool which reports whether the slot produced an attribute.
// Returns error which reports a lowering failure.
func (state *lowerState) lowerDynamicSVGWriterSlot(
	node *ast_domain.TemplateNode,
	slot *midend_dto.AttributeSlot,
) (midend_dto.StreamDynamicSVGAttr, bool, error) {
	var (
		attrName   string
		expr       ast_domain.Expression
		annotation *ast_domain.GoGeneratorAnnotation
		isKey      bool
	)
	switch slot.Source {
	case midend_dto.AttributeSourceKey:
		if slot.Key == nil {
			return midend_dto.StreamDynamicSVGAttr{}, false, nil
		}
		attrName = analysis.AttributeNameKey
		expr = slot.Key
		isKey = true
	case midend_dto.AttributeSourceBinding:
		if slot.Binding == nil || slot.Binding.Expression == nil {
			return midend_dto.StreamDynamicSVGAttr{}, false, nil
		}
		attrName = slot.Binding.Name
		expr = slot.Binding.Expression
		annotation = slot.Binding.GoAnnotations
	default:
		return midend_dto.StreamDynamicSVGAttr{}, false, nil
	}

	valueOps, valueText, err := state.lowerDecomposedAttrValue(node, expr, annotation, isKey)
	if err != nil {
		return midend_dto.StreamDynamicSVGAttr{}, false, err
	}
	return midend_dto.StreamDynamicSVGAttr{
		BoolExpr:       nil,
		BoolAnnotation: nil,
		Name:           attrName,
		ValueText:      valueText,
		ValueOps:       valueOps,
		IsBool:         false,
	}, true, nil
}

// lowerDecomposedAttrValue decomposes an attribute value expression into coalesced
// OpLiteral and OpWriteExpr instructions backed by a local StaticText string.
//
// Takes node (*ast_domain.TemplateNode) which identifies the source template node.
// Takes expr (ast_domain.Expression) which is the expression to examine.
// Takes annotation (*ast_domain.GoGeneratorAnnotation) which carries the expression's Go
// type and code generation metadata.
// Takes isKey (bool) which selects key formatting.
//
// Returns []midend_dto.StreamOp which contains the value instructions.
// Returns string which holds their static text pool.
// Returns error which reports a lowering failure.
func (state *lowerState) lowerDecomposedAttrValue(
	node *ast_domain.TemplateNode,
	expr ast_domain.Expression,
	annotation *ast_domain.GoGeneratorAnnotation,
	isKey bool,
) ([]midend_dto.StreamOp, string, error) {
	scratch := &lowerState{
		planner:                  nil,
		plans:                    nil,
		invocationsByKey:         nil,
		placement:                analysis.PartialPlacementSummary{GuardedKeys: nil, LoopDependentKeys: nil},
		staticSVGSeen:            nil,
		unconditionalSVGSeen:     nil,
		rawOps:                   make([]midend_dto.StreamOp, 0, initialDynamicAttrOpsCap),
		forMetas:                 nil,
		partialCalls:             nil,
		attrMetas:                nil,
		staticSVGSymbols:         nil,
		dynamicSVGRefs:           nil,
		rawText:                  strings.Builder{},
		input:                    LowerInput{},
		maxOps:                   state.maxOps,
		leadingUnconditionalSVGs: 0,
		conditionalDepth:         0,
		sawConditionalBranch:     false,
		hasCustomTags:            false,
	}
	if err := scratch.emitDecomposedExpr(node, expr, annotation, isKey, 0); err != nil {
		return nil, "", err
	}
	subProgram := &midend_dto.StreamProgram{
		StaticText:       "",
		Ops:              scratch.rawOps,
		ForMetas:         nil,
		PartialCalls:     nil,
		AttrMetas:        nil,
		StaticSVGSymbols: nil,
		DynamicSVGRefs:   nil,
		BufferHint:       midend_dto.StreamBufferHint{StaticRootBytes: 0, MaxEstimatedBytes: 0},
		HoleCount:        0,
		Capabilities:     0,
	}
	if err := coalesceProgram(subProgram, scratch.rawText.String()); err != nil {
		return nil, "", err
	}
	return subProgram.Ops, subProgram.StaticText, nil
}

// lowerDynamicLiteralAsStaticSVG handles the degenerate case where :src is a constant
// string literal present in SVGCatalogue.Assets.
//
// Takes node (*ast_domain.TemplateNode) which is the <piko:svg> element.
// Takes plan (*midend_dto.AttributePlan) which lists all planned attributes.
// Takes entry (midend_dto.SVGAssetEntry) which is the matched catalogue entry.
// Takes rawSrc (string) which is the literal source path.
//
// Returns error which reports op or static text cap overflow.
func (state *lowerState) lowerDynamicLiteralAsStaticSVG(
	node *ast_domain.TemplateNode,
	plan *midend_dto.AttributePlan,
	entry midend_dto.SVGAssetEntry,
	rawSrc string,
) error {
	rootAttrs := svgasset.ParseRootAttributes(entry.OpenTagAttrs)
	escapedID := resolveSVGEscapedID(entry)
	nonSrcDynamic := collectRenderTimeSlotNames(plan, svgAttrSrc)
	if len(nonSrcDynamic) == 0 {
		userAttrs := staticPlanToSVGAttrs(plan, nil)
		mergedAttrs := svgasset.FormatMergedSVGAttributes(rootAttrs, userAttrs)
		if err := state.registerStaticSVGSymbol(entry, escapedID); err != nil {
			return err
		}
		if state.input.Remarks.Enabled() {
			state.recordRemark(midend_dto.RemarkApplied, node, "svg-static-inlined", fmt.Sprintf("inlined constant <piko:svg :src=%q>", rawSrc))
		}
		return state.emitLiteral(svgasset.FormatUseMarkupEscaped(escapedID, mergedAttrs))
	}
	return state.lowerStaticPikoSVGWithDynamicAttrs(node, plan, entry, rootAttrs, escapedID, rawSrc)
}

// registerStaticSVGSymbol appends entry to state.staticSVGSymbols once per distinct
// AssetID and schedules sprite registration in exact render order.
//
// Symbols first encountered before any conditional or loop branch are batched into a
// single OpRegisterSVGSymbols at program entry. Symbols first encountered inside or after
// a branch emit an inline single-symbol OpRegisterSVGSymbols so untaken branches never
// register unused symbols and sprite sheet order matches runtime rendering.
//
// Takes entry (midend_dto.SVGAssetEntry) which supplies AssetID, SymbolMarkup and
// DefsMarkup.
// Takes escapedID (string) which is the HTML-escaped symbol identifier.
//
// Returns error when emitting an inline registration op exceeds the op cap.
func (state *lowerState) registerStaticSVGSymbol(entry midend_dto.SVGAssetEntry, escapedID string) error {
	if state.staticSVGSeen == nil {
		state.staticSVGSeen = make(map[string]uint32)
	}
	if state.unconditionalSVGSeen == nil {
		state.unconditionalSVGSeen = make(map[string]struct{})
	}
	if _, alreadyUnconditional := state.unconditionalSVGSeen[entry.AssetID]; alreadyUnconditional {
		return nil
	}

	symbolIndex, exists := state.staticSVGSeen[entry.AssetID]
	if !exists {
		symbolIndex = safeconv.IntToUint32(len(state.staticSVGSymbols))
		state.staticSVGSeen[entry.AssetID] = symbolIndex
		state.staticSVGSymbols = append(state.staticSVGSymbols, midend_dto.StreamStaticSVGSymbol{
			AssetID:      entry.AssetID,
			EscapedID:    escapedID,
			SymbolMarkup: entry.SymbolMarkup,
			DefsMarkup:   entry.DefsMarkup,
		})
		if state.conditionalDepth == 0 && !state.sawConditionalBranch {
			state.unconditionalSVGSeen[entry.AssetID] = struct{}{}
			state.leadingUnconditionalSVGs++
			return nil
		}
	}

	_, err := state.appendOp(midend_dto.StreamOp{
		Expr:           nil,
		ExprAnnotation: nil,
		Node:           nil,
		Name:           "",
		TextOffset:     0,
		TextLength:     0,
		MetaIndex:      symbolIndex,
		MatchIndex:     symbolIndex + 1,
		Kind:           midend_dto.OpRegisterSVGSymbols,
		Format:         0,
		LetKind:        0,
		Flags:          0,
	})
	return err
}

// dynamicDirOverlapsUserAttrs reports whether any catalogued entry in entries defines a
// root <svg> attribute with the same name as a non-reserved user attribute in userAttrs.
//
// Takes entries ([]midend_dto.SVGAssetEntry) which are the catalogued entries.
// Takes userAttrs ([]svgasset.Attr) which are the element's static user attrs.
//
// Returns bool which is true when runtime attribute merging is required.
func dynamicDirOverlapsUserAttrs(entries []midend_dto.SVGAssetEntry, userAttrs []svgasset.Attr) bool {
	if len(entries) == 0 || len(userAttrs) == 0 {
		return false
	}
	userNames := make(map[string]bool, len(userAttrs))
	for _, attr := range userAttrs {
		if isReservedSVGAttrName(attr.Name) {
			continue
		}
		userNames[attr.Name] = true
	}
	if len(userNames) == 0 {
		return false
	}
	for index := range entries {
		rootAttrs := svgasset.ParseRootAttributes(entries[index].OpenTagAttrs)
		for _, rootAttr := range rootAttrs {
			if userNames[rootAttr.Name] {
				return true
			}
		}
	}
	return false
}

// resolveSVGEscapedID returns entry.EscapedID or escapes entry.AssetID when EscapedID was
// left empty.
//
// Takes entry (midend_dto.SVGAssetEntry) which holds asset identifiers.
//
// Returns string which holds the HTML-escaped symbol identifier.
func resolveSVGEscapedID(entry midend_dto.SVGAssetEntry) string {
	if entry.EscapedID != "" {
		return entry.EscapedID
	}
	return svgasset.FormatEscapedArtefactID(entry.AssetID)
}

// isReservedSVGAttrName reports whether name is reserved by <piko:svg> and omitted from
// rendered <svg> attributes.
//
// Takes name (string) which is the attribute name to check.
//
// Returns bool which is true for src and piko:svg.
func isReservedSVGAttrName(name string) bool {
	return name == svgAttrSrc || name == ast_domain.TagPikoSVG
}

// lookupStaticSVG looks up rawSrc directly in catalogue, falling back to a
// slash-normalised relative form when needed.
//
// Takes catalogue (*midend_dto.SVGCatalogueSnapshot) which holds static SVG assets.
// Takes rawSrc (string) which is the template's src attribute value.
//
// Returns midend_dto.SVGLookupResult which reports whether a matching asset exists.
func lookupStaticSVG(catalogue *midend_dto.SVGCatalogueSnapshot, rawSrc string) midend_dto.SVGLookupResult {
	if result := catalogue.Lookup(rawSrc); result.Found {
		return result
	}
	normalised := normaliseSVGLookupPath(rawSrc)
	if normalised != "" && normalised != rawSrc {
		return catalogue.Lookup(normalised)
	}
	return midend_dto.SVGLookupResult{Entry: midend_dto.SVGAssetEntry{}, Found: false}
}

// lookupDynamicSVGDirectory matches prefix against catalogue.DynamicDirectories, checking
// an exact match first and then the longest matching parent directory prefix.
//
// Takes catalogue (*midend_dto.SVGCatalogueSnapshot) which holds DynamicDirectories.
// Takes prefix (string) which is the extracted directory prefix ending in "/".
//
// Returns midend_dto.SVGDynamicDirectoryEntry which identifies the matching directory.
// Returns bool which reports whether a directory matched.
func lookupDynamicSVGDirectory(catalogue *midend_dto.SVGCatalogueSnapshot, prefix string) (midend_dto.SVGDynamicDirectoryEntry, bool) {
	if catalogue == nil || len(catalogue.DynamicDirectories) == 0 {
		return midend_dto.SVGDynamicDirectoryEntry{}, false
	}
	if entry, ok := catalogue.LookupDynamicDirectory(prefix); ok {
		return entry, true
	}
	normalised := normaliseSVGDirectoryPrefix(prefix)
	if normalised != "" && normalised != prefix {
		if entry, ok := catalogue.LookupDynamicDirectory(normalised); ok {
			return entry, true
		}
	}
	candidate := normalised
	if candidate == "" {
		candidate = prefix
	}
	return longestDynamicDirectoryMatch(catalogue.DynamicDirectories, candidate)
}

// longestDynamicDirectoryMatch returns the DynamicDirectories entry whose key is the
// longest prefix of candidate, breaking equal-length ties lexicographically.
//
// Takes directories (map[string]midend_dto.SVGDynamicDirectoryEntry) which maps prefixes.
// Takes candidate (string) which is the normalised directory prefix to match.
//
// Returns midend_dto.SVGDynamicDirectoryEntry which identifies the matching directory.
// Returns bool which reports whether a directory matched.
func longestDynamicDirectoryMatch(
	directories map[string]midend_dto.SVGDynamicDirectoryEntry,
	candidate string,
) (midend_dto.SVGDynamicDirectoryEntry, bool) {
	var best midend_dto.SVGDynamicDirectoryEntry
	bestKey := ""
	for key, entry := range directories {
		if key == "" || !strings.HasPrefix(candidate, key) {
			continue
		}
		if len(key) > len(bestKey) || (len(key) == len(bestKey) && key < bestKey) {
			best = entry
			bestKey = key
		}
	}
	if bestKey == "" {
		return midend_dto.SVGDynamicDirectoryEntry{}, false
	}
	return best, true
}

// extractDynamicSVGPrefix extracts the leading slash-terminated directory prefix from a
// template literal or string concatenation expression.
//
// Takes expr (ast_domain.Expression) which is the dynamic :src expression.
//
// Returns string which contains the slash-terminated directory prefix.
// Returns bool which reports whether the source has a static directory prefix.
func extractDynamicSVGPrefix(expr ast_domain.Expression) (string, bool) {
	leading, ok := leadingStaticString(expr, 0)
	if !ok || leading == "" {
		return "", false
	}
	directory, _, found := strings.CutLast(leading, "/")
	if !found {
		return "", false
	}
	return directory + "/", true
}

// leadingStaticString returns the leading constant string prefix of a template literal,
// string literal or left-nested '+' concatenation expression.
//
// Takes expr (ast_domain.Expression) which is the expression to inspect.
// Takes depth (int) which bounds recursion against ast_domain.MaxCloneDepth.
//
// Returns string which holds the leading static text.
// Returns bool which reports whether the expression starts with static text.
func leadingStaticString(expr ast_domain.Expression, depth int) (string, bool) {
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
		return leadingStaticString(typed.Left, depth+1)
	default:
		return "", false
	}
}

// normaliseSVGLookupPath cleans a relative SVG asset path while keeping any leading "@/"
// module alias intact.
//
// Takes rawPath (string) which is the raw static SVG path.
//
// Returns string which is the cleaned path, or empty when invalid.
func normaliseSVGLookupPath(rawPath string) string {
	trimmed := strings.TrimSpace(rawPath)
	if trimmed == "" {
		return ""
	}
	if remainder, hasAlias := strings.CutPrefix(trimmed, assetpath.ModuleAliasPrefix); hasAlias {
		cleaned := path.Clean(remainder)
		if cleaned == "." || strings.HasPrefix(cleaned, svgParentSegment) {
			return ""
		}
		return assetpath.ModuleAliasPrefix + cleaned
	}
	cleaned := path.Clean(trimmed)
	if cleaned == "." || strings.HasPrefix(cleaned, svgParentSegment) {
		return ""
	}
	return cleaned
}

// normaliseSVGDirectoryPrefix cleans a directory prefix while keeping a trailing "/" and
// any leading "@/" module alias intact.
//
// Takes rawDirectory (string) which is the extracted directory prefix.
//
// Returns string which is the normalised directory prefix, or empty when invalid.
func normaliseSVGDirectoryPrefix(rawDirectory string) string {
	trimmed := strings.TrimSpace(rawDirectory)
	if trimmed == "" {
		return ""
	}
	if remainder, hasAlias := strings.CutPrefix(trimmed, assetpath.ModuleAliasPrefix); hasAlias {
		body := strings.TrimSuffix(remainder, "/")
		if body == "" {
			return assetpath.ModuleAliasPrefix
		}
		cleaned := path.Clean(body)
		if cleaned == "." {
			return assetpath.ModuleAliasPrefix
		}
		if strings.HasPrefix(cleaned, svgParentSegment) {
			return ""
		}
		return assetpath.ModuleAliasPrefix + cleaned + "/"
	}
	body := strings.TrimSuffix(trimmed, "/")
	if body == "" {
		return ""
	}
	cleaned := path.Clean(body)
	if cleaned == "." || strings.HasPrefix(cleaned, svgParentSegment) {
		return ""
	}
	return cleaned + "/"
}

// findDynamicSrcSlot locates a dynamic :src binding slot in plan, if present.
//
// Takes plan (*midend_dto.AttributePlan) which lists all planned slots.
//
// Returns *ast_domain.DynamicAttribute which is nil when no dynamic src binding exists.
func findDynamicSrcSlot(plan *midend_dto.AttributePlan) *ast_domain.DynamicAttribute {
	if plan == nil {
		return nil
	}
	for index := range plan.Slots {
		slot := &plan.Slots[index]
		if slot.Source == midend_dto.AttributeSourceBinding && slot.Binding != nil && slot.Name == svgAttrSrc {
			return slot.Binding
		}
	}
	return nil
}

// findStaticAttributeValue returns the value of the first static slot named name in plan.
//
// Takes plan (*midend_dto.AttributePlan) which lists all planned slots.
// Takes name (string) which is the attribute name to search for.
//
// Returns string which holds the attribute value.
// Returns bool which reports whether the attribute exists.
func findStaticAttributeValue(plan *midend_dto.AttributePlan, name string) (string, bool) {
	if plan == nil {
		return "", false
	}
	for index := range plan.Slots {
		slot := &plan.Slots[index]
		if slot.Kind == midend_dto.AttributeSlotStatic && slot.Name == name {
			return slot.Value, true
		}
	}
	return "", false
}

// staticPlanToSVGAttrs converts static plan slots into svgasset.Attr values, skipping any
// names in exclude.
//
// Static slot values are already HTML-escaped by the attribute planner, while
// svgasset.Attr values are decoded and escaped once when svgasset formats them, so each
// value is decoded here. Decoding inverts ast_domain.EscapeStaticHTML exactly, so the
// formatted output escapes each character once.
//
// Takes plan (*midend_dto.AttributePlan) which lists all planned slots.
// Takes exclude (map[string]bool) which lists attribute names to omit, or nil.
//
// Returns []svgasset.Attr which holds static user attributes in canonical order.
func staticPlanToSVGAttrs(plan *midend_dto.AttributePlan, exclude map[string]bool) []svgasset.Attr {
	if plan == nil || plan.StaticCount == 0 {
		return nil
	}
	attrs := make([]svgasset.Attr, 0, plan.StaticCount)
	for index := range plan.Slots {
		slot := &plan.Slots[index]
		if slot.Kind != midend_dto.AttributeSlotStatic || exclude[slot.Name] {
			continue
		}
		attrs = append(attrs, svgasset.Attr{Name: slot.Name, Value: html.UnescapeString(slot.Value)})
	}
	return attrs
}

// collectRenderTimeSlotNames returns the set of non-static slot names in plan, optionally
// ignoring ignoreName.
//
// Takes plan (*midend_dto.AttributePlan) which lists all planned slots.
// Takes ignoreName (string) which is excluded from the returned map when non-empty.
//
// Returns map[string]bool which holds render-time slot names.
func collectRenderTimeSlotNames(plan *midend_dto.AttributePlan, ignoreName string) map[string]bool {
	if plan == nil || (plan.RuntimeCount == 0 && plan.WriterCount == 0) {
		return nil
	}
	names := make(map[string]bool, plan.RuntimeCount+plan.WriterCount)
	for index := range plan.Slots {
		slot := &plan.Slots[index]
		if slot.Kind == midend_dto.AttributeSlotStatic {
			continue
		}
		if ignoreName != "" && slot.Name == ignoreName {
			continue
		}
		names[slot.Name] = true
	}
	return names
}

// hasDynamicClassSlot reports whether plan contains a dynamic class writer slot.
//
// Takes plan (*midend_dto.AttributePlan) which lists all planned slots.
//
// Returns bool which is true when AttributeSourceClass is present.
func hasDynamicClassSlot(plan *midend_dto.AttributePlan) bool {
	if plan == nil {
		return false
	}
	for index := range plan.Slots {
		if plan.Slots[index].Source == midend_dto.AttributeSourceClass {
			return true
		}
	}
	return false
}

// svgAttrsContainName reports whether attrs contains an entry named name.
//
// Takes attrs ([]svgasset.Attr) which is the attribute slice to scan.
// Takes name (string) which is the attribute name to match.
//
// Returns bool which is true when name is present.
func svgAttrsContainName(attrs []svgasset.Attr, name string) bool {
	for _, attr := range attrs {
		if attr.Name == name {
			return true
		}
	}
	return false
}

// filterRootSVGAttrs returns rootAttrs omitting any attribute overridden by a dynamic
// slot name.
//
// Takes rootAttrs ([]svgasset.Attr) which are the parsed root SVG attributes.
// Takes dynamicNames (map[string]bool) which names attributes written at runtime.
//
// Returns []svgasset.Attr which contains only non-overridden root attributes.
func filterRootSVGAttrs(rootAttrs []svgasset.Attr, dynamicNames map[string]bool) []svgasset.Attr {
	if len(rootAttrs) == 0 || len(dynamicNames) == 0 {
		return rootAttrs
	}
	filtered := make([]svgasset.Attr, 0, len(rootAttrs))
	for _, attr := range rootAttrs {
		if dynamicNames[attr.Name] {
			continue
		}
		filtered = append(filtered, attr)
	}
	return filtered
}

// hasUnsupportedDynamicSVGSlot checks whether the SVG needs fallback attribute rendering.
//
// Takes plan (*midend_dto.AttributePlan) which holds the element's attribute slots.
//
// Returns bool which reports whether plan carries any non-static, non-src attribute slot
// that cannot be lowered inline on OpDynamicSVGCall (dynamic class, dynamic style, events
// or partial props).
func hasUnsupportedDynamicSVGSlot(plan *midend_dto.AttributePlan) bool {
	if plan == nil {
		return false
	}
	for index := range plan.Slots {
		slot := &plan.Slots[index]
		if slot.Kind == midend_dto.AttributeSlotStatic || isReservedSVGAttrName(slot.Name) {
			continue
		}
		switch slot.Source {
		case midend_dto.AttributeSourceKey, midend_dto.AttributeSourceBinding:
		default:
			return true
		}
	}
	return false
}

// dynamicDirOverlapsNames checks directory assets for conflicting attributes.
//
// Takes entries ([]midend_dto.SVGAssetEntry) which lists the directory's SVG assets.
// Takes names (map[string]bool) which lists the names to look up.
//
// Returns bool which reports whether any catalogued entry in entries defines a root <svg>
// attribute matching any name in names.
func dynamicDirOverlapsNames(entries []midend_dto.SVGAssetEntry, names map[string]bool) bool {
	if len(entries) == 0 || len(names) == 0 {
		return false
	}
	for index := range entries {
		rootAttrs := svgasset.ParseRootAttributes(entries[index].OpenTagAttrs)
		for _, rootAttr := range rootAttrs {
			if names[rootAttr.Name] {
				return true
			}
		}
	}
	return false
}

// splitDynamicSVGStaticAttrs separates static user attributes on a dynamic <piko:svg
// :src="..."> into a canonical formatted class attribute (emitted ahead of root <svg>
// attributes), formatted non-class static attributes, and raw AttributeEntry values for
// arena-free SVGHole fallback on lookup miss.
//
// The fallback attributes feed a runtime tree node, whose static attribute values are
// written verbatim, so they are re-escaped here; the formatted strings are escaped by
// svgasset.
//
// Takes userStatic ([]svgasset.Attr) which contains the static attributes supplied by the
// template.
//
// Returns extraClassAttr (string) which contains the extra CSS classes.
// Returns extraStaticAttrs (string) which contains the other formatted attributes.
// Returns fallbackAttrs ([]midend_dto.AttributeEntry) which holds attributes for fallback
// rendering.
func splitDynamicSVGStaticAttrs(userStatic []svgasset.Attr) (
	extraClassAttr string,
	extraStaticAttrs string,
	fallbackAttrs []midend_dto.AttributeEntry,
) {
	if len(userStatic) == 0 {
		return "", "", nil
	}
	var classAttrs []svgasset.Attr
	var nonClassAttrs []svgasset.Attr
	fallbackAttrs = make([]midend_dto.AttributeEntry, 0, len(userStatic))
	for _, attr := range userStatic {
		if isReservedSVGAttrName(attr.Name) {
			continue
		}
		fallbackAttrs = append(fallbackAttrs, midend_dto.AttributeEntry{
			Name:  attr.Name,
			Value: ast_domain.EscapeStaticHTML(attr.Value),
		})
		if attr.Name == svgAttrClass {
			classAttrs = append(classAttrs, attr)
		} else {
			nonClassAttrs = append(nonClassAttrs, attr)
		}
	}
	if len(classAttrs) > 0 {
		extraClassAttr = svgasset.FormatMergedSVGAttributes(nil, classAttrs)
	}
	if len(nonClassAttrs) > 0 {
		extraStaticAttrs = svgasset.FormatMergedSVGAttributes(nil, nonClassAttrs)
	}
	if len(fallbackAttrs) == 0 {
		fallbackAttrs = nil
	}
	return extraClassAttr, extraStaticAttrs, fallbackAttrs
}

// resolveDynamicAttrAnnotation returns binding.GoAnnotations or falls back to its
// expression annotation.
//
// Takes binding (*ast_domain.DynamicAttribute) which describes the dynamic attribute.
//
// Returns *ast_domain.GoGeneratorAnnotation which holds the binding or expression
// annotation, or nil if neither exists.
func resolveDynamicAttrAnnotation(binding *ast_domain.DynamicAttribute) *ast_domain.GoGeneratorAnnotation {
	if binding.GoAnnotations != nil {
		return binding.GoAnnotations
	}
	return analysis.AnnotationFromExpression(binding.Expression)
}

// resolveDynamicSVGDirectoryForExpr selects the matching dynamic directory entry or
// LookupSVG_project entry for expr, returning fallback reason details on miss.
//
// Takes catalogue (*midend_dto.SVGCatalogueSnapshot) which holds the available SVG assets
// and directory helpers.
// Takes expr (ast_domain.Expression) which is the expression to examine.
// Takes wantDetail (bool) which controls formatting of fallback remark details.
//
// Returns entry (midend_dto.SVGDynamicDirectoryEntry) which identifies the selected
// helper.
// Returns fallbackCode (string) which identifies the fallback, or is empty on success.
// Returns fallbackDetail (string) which explains the fallback.
func resolveDynamicSVGDirectoryForExpr(
	catalogue *midend_dto.SVGCatalogueSnapshot,
	expr ast_domain.Expression,
	wantDetail bool,
) (entry midend_dto.SVGDynamicDirectoryEntry, fallbackCode string, fallbackDetail string) {
	if directoryPrefix, hasPrefix := extractDynamicSVGPrefix(expr); hasPrefix {
		matched, found := lookupDynamicSVGDirectory(catalogue, directoryPrefix)
		if !found || matched.HelperName == "" {
			detail := ""
			if wantDetail {
				detail = fmt.Sprintf("dynamic SVG directory prefix %q is not catalogued", directoryPrefix)
			}
			return midend_dto.SVGDynamicDirectoryEntry{}, "svg-dynamic-prefix-miss", detail
		}
		return matched, "", ""
	}
	matched, found := catalogue.LookupDynamicDirectory(midend_dto.SVGProjectDirectoryPrefix)
	if !found || matched.HelperName == "" {
		return midend_dto.SVGDynamicDirectoryEntry{}, "svg-dynamic-unrecognised-prefix", "dynamic piko:svg :src has no leading directory prefix"
	}
	return matched, "", ""
}

// validateDynamicSVGAttrs checks that dynamic and static user attributes on a dynamic
// <piko:svg :src="..."> do not use unsupported slots or conflict with root <svg>
// attributes in entries.
//
// Takes entries ([]midend_dto.SVGAssetEntry) which lists the directory's SVG assets.
// Takes plan (*midend_dto.AttributePlan) which holds the element's attribute slots.
// Takes dynamicNames (map[string]bool) which records attribute names supplied at render
// time.
// Takes userStatic ([]svgasset.Attr) which contains the static attributes supplied by the
// template.
//
// Returns fallbackCode (string) which identifies the fallback, or is empty on success.
// Returns fallbackDetail (string) which explains the fallback.
func validateDynamicSVGAttrs(
	entries []midend_dto.SVGAssetEntry,
	plan *midend_dto.AttributePlan,
	dynamicNames map[string]bool,
	userStatic []svgasset.Attr,
) (fallbackCode string, fallbackDetail string) {
	if hasUnsupportedDynamicSVGSlot(plan) {
		return "svg-dynamic-with-unsupported-attrs", "dynamic piko:svg :src carries dynamic class, style or event attributes"
	}
	if dynamicDirOverlapsNames(entries, dynamicNames) {
		return "svg-dynamic-attr-merge-conflict", "dynamic piko:svg :src overrides a root SVG attribute dynamically"
	}
	if dynamicDirOverlapsUserAttrs(entries, userStatic) {
		return "svg-dynamic-attr-merge-conflict", "dynamic piko:svg :src merges static attributes with matching root SVG attributes"
	}
	return "", ""
}

// appendDynamicSVGBoolAttrs appends runtime boolean attribute slots from plan onto attrs,
// skipping reserved <piko:svg> attributes.
//
// Takes attrs ([]midend_dto.StreamDynamicSVGAttr) which holds the attributes collected so
// far.
// Takes plan (*midend_dto.AttributePlan) which holds the element's attribute slots.
//
// Returns []midend_dto.StreamDynamicSVGAttr which includes the plan's runtime boolean
// attributes.
func appendDynamicSVGBoolAttrs(
	attrs []midend_dto.StreamDynamicSVGAttr,
	plan *midend_dto.AttributePlan,
) []midend_dto.StreamDynamicSVGAttr {
	for index := range plan.Slots {
		slot := &plan.Slots[index]
		if slot.Kind != midend_dto.AttributeSlotRuntime || slot.Source != midend_dto.AttributeSourceBinding || slot.Binding == nil {
			continue
		}
		if isReservedSVGAttrName(slot.Name) {
			continue
		}
		attrs = append(attrs, midend_dto.StreamDynamicSVGAttr{
			BoolExpr:       slot.Binding.Expression,
			BoolAnnotation: resolveDynamicAttrAnnotation(slot.Binding),
			Name:           slot.Binding.Name,
			ValueText:      "",
			ValueOps:       nil,
			IsBool:         true,
		})
	}
	return attrs
}

// isKnownStringSVGSource checks whether a dynamic SVG source has string type.
//
// Takes expr (ast_domain.Expression) which is the expression to examine.
// Takes annotation (*ast_domain.GoGeneratorAnnotation) which carries the expression's Go
// type and code generation metadata.
// Takes depth (int) which tracks the current nesting depth.
//
// Returns bool which reports whether expr is proven to evaluate to a Go string at compile
// time, failing closed on untyped or non-string expressions.
func isKnownStringSVGSource(
	expr ast_domain.Expression,
	annotation *ast_domain.GoGeneratorAnnotation,
	depth int,
) bool {
	if expr == nil || depth > ast_domain.MaxCloneDepth {
		return false
	}
	if resolvedBasicKind(expr, annotation) == typefacts.KindString {
		return true
	}
	switch typed := expr.(type) {
	case *ast_domain.TemplateLiteral:
		return true
	case *ast_domain.BinaryExpression:
		return typed.Operator == "+" &&
			isKnownStringSVGSource(typed.Left, nil, depth+1) &&
			isKnownStringSVGSource(typed.Right, nil, depth+1)
	default:
		return false
	}
}
