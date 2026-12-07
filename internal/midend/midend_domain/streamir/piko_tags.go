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
	"context"
	"html"
	"strings"

	"piko.sh/piko/internal/assetpath"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/midend/midend_domain/analysis"
	"piko.sh/piko/internal/midend/midend_dto"
)

const (
	// attrNameHref is the HTML href attribute name on <piko:a>.
	attrNameHref = "href"

	// attrNameLang is the language override attribute name on <piko:a>.
	attrNameLang = "lang"

	// attrNameDataLocale is the explicit locale override attribute on <piko:a>.
	attrNameDataLocale = "data-locale"

	// attrNameSrc is the source attribute name on <piko:img>.
	attrNameSrc = "src"
)

// lowerPikoA lowers a <piko:a> element directly to <a ...>...</a>, emitting OpLocaleHref
// only when i18n is enabled and the href requires runtime locale rewriting, matching
// render_domain.renderPikoA byte-for-byte.
//
// Takes node (*ast_domain.TemplateNode) which is the <piko:a> element.
// Takes scopeID (string) which is the parent's child context scope chain.
// Takes depth (int) which is the current recursion depth.
//
// Returns error which reports cancellation, depth overflow or instruction cap overflow.
func (state *lowerState) lowerPikoA(
	ctx context.Context,
	node *ast_domain.TemplateNode,
	scopeID string,
	depth int,
) error {
	plan, code, detail := state.validatePikoA(node, scopeID)
	if code != "" {
		return state.emitTreeHole(node, code, detail)
	}
	if err := state.emitModelDirective(node); err != nil {
		return err
	}
	if err := state.emitPikoAOpenTag(node, plan); err != nil {
		return err
	}
	childScope := state.planner.ChildContextScopeID(node, plan.ScopeID)
	if err := state.lowerElementContent(ctx, node, childScope, depth); err != nil {
		return err
	}
	return state.emitLiteral("</a>")
}

// validatePikoA checks whether a <piko:a> element can be lowered directly and returns its
// AttributePlan or a tree-hole fallback reason.
//
// Takes node (*ast_domain.TemplateNode) which is the <piko:a> element.
// Takes scopeID (string) which is the parent's child context scope chain.
//
// Returns plan (*midend_dto.AttributePlan) which holds the attribute plan.
// Returns code (string) which identifies the fallback, or is empty on success.
// Returns detail (string) which explains the fallback.
func (state *lowerState) validatePikoA(
	node *ast_domain.TemplateNode,
	scopeID string,
) (plan *midend_dto.AttributePlan, code string, detail string) {
	if reasonCode, reasonDetail := standardElementHoleReason(node, state.input.Remarks.Enabled()); reasonCode != "" {
		return nil, reasonCode, reasonDetail
	}
	plan = state.planFor(node, scopeID)
	if hasPartialPropsSlot(plan) {
		return nil, "piko-a-partial-props", "piko:a carries runtime partial_props"
	}
	if state.input.I18nEnabled && findDynamicBindingSlot(plan, attrNameDataLocale) != nil {
		return nil, "piko-a-dynamic-locale", "piko:a combines i18n with dynamic data-locale override"
	}
	return plan, "", ""
}

// emitPikoAOpenTag emits `<a`, user static attributes, href, ` piko:a=""`, directives and
// `>` in render_domain.renderPikoA's exact order.
//
// Takes node (*ast_domain.TemplateNode) which is the <piko:a> element.
// Takes plan (*midend_dto.AttributePlan) which lists all planned slots.
//
// Returns error which reports op or static text cap overflow.
func (state *lowerState) emitPikoAOpenTag(node *ast_domain.TemplateNode, plan *midend_dto.AttributePlan) error {
	if err := state.emitLiteral("<a"); err != nil {
		return err
	}
	if err := state.emitFilteredStaticAttrs(plan, isSkippedPikoAStaticAttr); err != nil {
		return err
	}
	if err := state.emitPikoAHref(node, plan); err != nil {
		return err
	}
	if err := state.emitLiteral(` piko:a=""`); err != nil {
		return err
	}
	if err := state.emitRuntimeBoolAttrs(node, plan, isSkippedPikoAStaticAttr); err != nil {
		return err
	}
	if err := state.emitCSRFAttrOp(node); err != nil {
		return err
	}
	if err := state.emitWriterSlots(node, plan, isHrefAttrName, false); err != nil {
		return err
	}
	return state.emitLiteral(">")
}

// emitPikoAHref emits the static, dynamic or locale-rewritten href attribute of a
// <piko:a> element.
//
// Takes node (*ast_domain.TemplateNode) which is the <piko:a> element.
// Takes plan (*midend_dto.AttributePlan) which lists all planned slots.
//
// Returns error which reports op or static text cap overflow.
func (state *lowerState) emitPikoAHref(node *ast_domain.TemplateNode, plan *midend_dto.AttributePlan) error {
	hrefBinding := findDynamicBindingSlot(plan, attrNameHref)
	staticHref, langOverride, hasLang := extractLinkPlanAttrs(plan)
	skipLocaleRewrite := !state.input.I18nEnabled || (hasLang && langOverride == "")

	if hrefBinding == nil {
		if skipLocaleRewrite || ast_domain.ShouldSkipHrefLocaleTransform(staticHref) {
			return state.emitLiteral(` href="` + staticHref + `"`)
		}
		return state.emitStaticLocaleHref(node, staticHref, langOverride)
	}
	if skipLocaleRewrite {
		return state.emitDynamicAttributeValue(node, attrNameHref, hrefBinding.Expression, hrefBinding.GoAnnotations, false)
	}
	return state.emitDynamicLocaleHref(node, hrefBinding, langOverride)
}

// emitStaticLocaleHref appends an OpLocaleHref for a static local href path. Static
// attributes from PassMaterialiseStaticAttributes are HTML-escaped, so staticHref and
// langOverride are unescaped before storing in StaticText/Name.
//
// Takes node (*ast_domain.TemplateNode) which is the <piko:a> element.
// Takes staticHref (string) which is the static local href path.
// Takes langOverride (string) which holds the explicit locale override, or empty when
// using the request locale.
//
// Returns error which reports op or static text cap overflow.
func (state *lowerState) emitStaticLocaleHref(node *ast_domain.TemplateNode, staticHref, langOverride string) error {
	rawHref := html.UnescapeString(staticHref)
	offset, length, err := state.appendTextSpan(rawHref)
	if err != nil {
		return err
	}
	_, err = state.appendOp(midend_dto.StreamOp{
		Expr:           nil,
		ExprAnnotation: nil,
		Node:           node,
		Name:           html.UnescapeString(langOverride),
		TextOffset:     offset,
		TextLength:     length,
		MetaIndex:      0,
		MatchIndex:     0,
		Kind:           midend_dto.OpLocaleHref,
		Format:         0,
		LetKind:        0,
		Flags:          0,
	})
	return err
}

// emitDynamicLocaleHref appends an OpLocaleHref for a dynamic :href expression.
//
// Takes node (*ast_domain.TemplateNode) which is the <piko:a> element.
// Takes binding (*ast_domain.DynamicAttribute) which holds the :href binding.
// Takes langOverride (string) which holds the explicit locale override, or empty when
// using the request locale.
//
// Returns error which wraps midend_dto.ErrStreamOpLimitExceeded at the instruction limit.
func (state *lowerState) emitDynamicLocaleHref(
	node *ast_domain.TemplateNode,
	binding *ast_domain.DynamicAttribute,
	langOverride string,
) error {
	annotation := binding.GoAnnotations
	if annotation == nil {
		annotation = analysis.AnnotationFromExpression(binding.Expression)
	}
	_, err := state.appendOp(midend_dto.StreamOp{
		Expr:           binding.Expression,
		ExprAnnotation: annotation,
		Node:           node,
		Name:           html.UnescapeString(langOverride),
		TextOffset:     0,
		TextLength:     0,
		MetaIndex:      0,
		MatchIndex:     0,
		Kind:           midend_dto.OpLocaleHref,
		Format:         exprFormatForValue(binding.Expression, annotation),
		LetKind:        0,
		Flags:          0,
	})
	return err
}

// lowerPikoImg lowers a plain static <piko:img src="..."> element directly to <img
// src="..." ... />, keeping responsive, CMS media, dynamic-src or missing src images on
// OpTreeHole for 100% byte parity with render_domain.renderPikoImg.
//
// Takes node (*ast_domain.TemplateNode) which is the <piko:img> element.
// Takes scopeID (string) which is the parent's child context scope chain.
//
// Returns error which reports op or static text cap overflow.
func (state *lowerState) lowerPikoImg(node *ast_domain.TemplateNode, scopeID string) error {
	plan, staticSrc, code, detail := state.validateStaticPikoImg(node, scopeID)
	if code != "" {
		return state.emitTreeHole(node, code, detail)
	}

	transformedSrc := string(assetpath.AppendTransformed(nil, staticSrc, assetpath.DefaultServePath))
	if err := state.emitLiteral(`<img src="` + transformedSrc + `"`); err != nil {
		return err
	}
	if err := state.emitFilteredStaticAttrs(plan, isSkippedPikoImgAttr); err != nil {
		return err
	}
	if err := state.emitRuntimeBoolAttrs(node, plan, isSkippedPikoImgAttr); err != nil {
		return err
	}
	if err := state.emitCSRFAttrOp(node); err != nil {
		return err
	}
	if err := state.emitWriterSlots(node, plan, isSrcAttrName, false); err != nil {
		return err
	}

	state.recordRemark(midend_dto.RemarkApplied, node, "piko-img-static-lowered", "lowered plain static <piko:img> to <img>")
	return state.emitLiteral(" />")
}

// validateStaticPikoImg checks whether a <piko:img> is a plain static image with no
// responsive, CMS or dynamic-src pipeline requirements.
//
// Takes node (*ast_domain.TemplateNode) which is the <piko:img> element.
// Takes scopeID (string) which is the parent's child context scope chain.
//
// Returns plan (*midend_dto.AttributePlan) which holds the attribute plan.
// Returns staticSrc (string) which contains the static image source.
// Returns code (string) which identifies the fallback, or is empty on success.
// Returns detail (string) which explains the fallback.
func (state *lowerState) validateStaticPikoImg(
	node *ast_domain.TemplateNode,
	scopeID string,
) (plan *midend_dto.AttributePlan, staticSrc string, code string, detail string) {
	if node.TextContentWriter != nil || node.GetDirective(ast_domain.DirectiveScaffold) != nil {
		return nil, "", "piko-img-runtime-directive", "piko:img carries runtime writer or scaffold directive"
	}
	plan = state.planFor(node, scopeID)
	if hasPartialPropsSlot(plan) {
		return nil, "", "piko-img-partial-props", "piko:img carries runtime partial_props"
	}
	if node.GoAnnotations != nil && len(node.GoAnnotations.Srcset) > 0 {
		return nil, "", "piko-img-responsive", "piko:img carries responsive srcset metadata"
	}
	if findDynamicBindingSlot(plan, attrNameSrc) != nil {
		return nil, "", "piko-img-dynamic-src", "piko:img uses dynamic :src which may carry CMS media"
	}
	if hasPikoImgPipelineAttribute(plan) {
		return nil, "", "piko-img-pipeline-attr", "piko:img carries responsive or CMS image transform attributes"
	}
	staticSrc, hasSrc := findStaticAttributeValue(plan, attrNameSrc)
	if !hasSrc || staticSrc == "" {
		return nil, "", "piko-img-missing-src", "piko:img is missing a static src attribute"
	}
	return plan, staticSrc, "", ""
}

// emitFilteredStaticAttrs writes all static slots from plan except those for which skip
// returns true.
//
// Takes plan (*midend_dto.AttributePlan) which lists all planned slots.
// Takes skip (func(string) bool) which filters excluded attribute names.
//
// Returns error which reports op or static text cap overflow.
func (state *lowerState) emitFilteredStaticAttrs(plan *midend_dto.AttributePlan, skip func(string) bool) error {
	var staticBuf strings.Builder
	for index := range plan.Slots {
		slot := &plan.Slots[index]
		if slot.Kind != midend_dto.AttributeSlotStatic || skip(slot.Name) {
			continue
		}
		appendFormattedStaticAttr(&staticBuf, slot.Name, slot.Value)
	}
	return state.emitLiteral(staticBuf.String())
}

// isSkippedPikoAStaticAttr reports whether name is handled separately by <piko:a>
// rendering.
//
// Takes name (string) which is the attribute name.
//
// Returns bool which is true for href, lang and piko:a.
func isSkippedPikoAStaticAttr(name string) bool {
	return name == attrNameHref || name == attrNameLang || name == ast_domain.TagPikoA
}

// isHrefAttrName reports whether name is "href".
//
// Takes name (string) which is the attribute name.
//
// Returns bool which is true when name equals "href".
func isHrefAttrName(name string) bool {
	return name == attrNameHref
}

// isSrcAttrName reports whether name is "src".
//
// Takes name (string) which is the attribute name.
//
// Returns bool which is true when name equals "src".
func isSrcAttrName(name string) bool {
	return name == attrNameSrc
}

// isSkippedPikoImgAttr reports whether name is omitted from static <piko:img>
// pass-through attributes.
//
// Takes name (string) which is the attribute name.
//
// Returns bool which is true for src and reserved image pipeline attributes.
func isSkippedPikoImgAttr(name string) bool {
	return name == attrNameSrc || isPikoImgSpecialAttr(name)
}

// extractLinkPlanAttrs reads static href, lang and data-locale attributes from a <piko:a>
// attribute plan, giving data-locale priority over lang to match
// render_domain.extractLinkAttrs.
//
// Takes plan (*midend_dto.AttributePlan) which lists the link's static slots.
//
// Returns href (string) which contains the static link destination.
// Returns langOverride (string) which contains the locale override.
// Returns hasLang (bool) which reports whether a locale override was supplied.
func extractLinkPlanAttrs(plan *midend_dto.AttributePlan) (href string, langOverride string, hasLang bool) {
	if plan == nil {
		return "", "", false
	}
	explicitLocale := false
	for index := range plan.Slots {
		slot := &plan.Slots[index]
		if slot.Kind != midend_dto.AttributeSlotStatic {
			continue
		}
		switch slot.Name {
		case attrNameHref:
			href = slot.Value
		case attrNameLang:
			if !explicitLocale {
				langOverride = slot.Value
				hasLang = true
			}
		case attrNameDataLocale:
			langOverride = slot.Value
			hasLang = true
			explicitLocale = true
		}
	}
	return href, langOverride, hasLang
}

// findDynamicBindingSlot locates a non-static binding slot named name in plan.
//
// Takes plan (*midend_dto.AttributePlan) which lists all planned slots.
// Takes name (string) which is the binding attribute name.
//
// Returns *ast_domain.DynamicAttribute which is nil when absent.
func findDynamicBindingSlot(plan *midend_dto.AttributePlan, name string) *ast_domain.DynamicAttribute {
	if plan == nil {
		return nil
	}
	for index := range plan.Slots {
		slot := &plan.Slots[index]
		if slot.Source == midend_dto.AttributeSourceBinding && slot.Binding != nil && slot.Name == name {
			return slot.Binding
		}
	}
	return nil
}

// hasPikoImgPipelineAttribute reports whether plan contains any responsive, profile or
// CMS media attribute that requires runtime image transformation.
//
// Takes plan (*midend_dto.AttributePlan) which lists all planned slots.
//
// Returns bool which is true when any image pipeline attribute is present.
func hasPikoImgPipelineAttribute(plan *midend_dto.AttributePlan) bool {
	if plan == nil {
		return false
	}
	for index := range plan.Slots {
		if isPikoImgSpecialAttr(plan.Slots[index].Name) {
			return true
		}
	}
	return false
}

// isPikoImgSpecialAttr reports whether name is a reserved <piko:img> image pipeline
// attribute, matching render_domain.isPikoImgSpecialAttr.
//
// Takes name (string) which is the attribute name to check.
//
// Returns bool which is true for responsive, profile or CMS image attributes.
func isPikoImgSpecialAttr(name string) bool {
	switch name {
	case "profile", "densities", "sizes", "formats", "widths", "variant", "cms-media":
		return true
	default:
		return false
	}
}
