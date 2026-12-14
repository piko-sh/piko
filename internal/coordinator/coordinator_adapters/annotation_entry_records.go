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
	"fmt"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/coordinator/coordinator_domain"
	"piko.sh/piko/internal/coordinator/coordinator_schema/annotation_entry_pwk"
	"piko.sh/piko/internal/pagecontract/pagecontract_dto"
	"piko.sh/piko/internal/pwkframe"
	"piko.sh/piko/internal/sfcparser"
	"piko.sh/safeconv"
)

// factsRecord converts the facts of an entry, everything except its tree, diagnostics and
// invocations, to a frame record.
//
// Takes entry (*coordinator_domain.PersistedAnnotationEntry) which holds a result.
//
// Returns *annotation_entry_pwk.AnnotationEntry which holds the facts.
// Returns error when a pure value expression or asset dependency is missing, wrapping
// errAnnotationEntryInvalid.
func factsRecord(entry *coordinator_domain.PersistedAnnotationEntry) (*annotation_entry_pwk.AnnotationEntry, error) {
	result := entry.Result
	dependencies, err := assetDependencyRecords(result.AssetDependencies)
	if err != nil {
		return nil, err
	}
	summary, err := pureRenderSummaryRecord(entry.PureRenderSummary)
	if err != nil {
		return nil, err
	}
	return &annotation_entry_pwk.AnnotationEntry{
		ClientScriptFacts: &annotation_entry_pwk.ClientScriptFacts{
			SourcePathHasClientScript: result.ClientScriptFacts.SourcePathHasClientScript,
			HasClientScript:           result.ClientScriptFacts.HasClientScript,
		},
		ModalFacts:            modalFactsRecord(result.ModalFacts),
		SrcsetVariants:        stringListMap(result.SrcsetVariants),
		StyleDigests:          entry.StyleDigests,
		AssetIdentities:       entry.AssetIdentities,
		PureRenderSummary:     summary,
		RenderPurity:          renderPurityRecord(&entry.RenderPurity),
		StyleBlock:            result.StyleBlock,
		ClientScript:          result.ClientScript,
		ShortScopeID:          entry.ShortScopeID,
		ClosureFingerprint:    entry.ClosureFingerprint,
		CustomTags:            result.CustomTags,
		AssetReferences:       assetReferenceRecords(result.AssetRefs),
		AssetDependencies:     dependencies,
		SitemapImageURLs:      result.SitemapImageURLs,
		ImportedStylePaths:    result.ImportedStylePaths,
		CheckedAssets:         assetCheckRecords(result.CheckedAssets),
		EntryPointStyleBlocks: styleBlockRecords(result.EntryPointStyleBlocks),
		StyledScopeIDs:        result.ScopedCSSSummary.StyledScopeIDs,
		SelectorFilters:       selectorFilterRecords(result.ScopedCSSSummary.SelectorFilters),
		BuildIdentity:         "",
		Key:                   "",
		Invocations:           nil,
		Diagnostics:           nil,
		Template:              nil,
		HasInvocations:        false,
		UsesCaptcha:           result.UsesCaptcha,
		SitemapNoindex:        result.SitemapNoindex,
		ClientRuntimeActive:   entry.ClientRuntimeActive,
	}, nil
}

// factsFromView restores the facts of a verified entry frame. The result has no tree,
// diagnostics or invocations and is marked TreeReleased.
//
// Takes view (*annotation_entry_pwk.AnnotationEntryView) which reads the frame.
//
// Returns *coordinator_domain.PersistedAnnotationEntry which holds the facts.
// Returns error when the facts break their sort or size rules, wrapping
// errAnnotationEntryInvalid.
func factsFromView(view *annotation_entry_pwk.AnnotationEntryView) (*coordinator_domain.PersistedAnnotationEntry, error) {
	renderPurity := renderPurityFromView(view.RenderPurity())
	if err := validateSortedUniqueNonEmptyStrings(renderPurity.SafeStringFields, "safe string fields"); err != nil {
		return nil, err
	}
	summary := pureRenderSummaryFromView(view)
	if err := validatePersistedPureRenderSummary(summary); err != nil {
		return nil, err
	}
	clientScriptFacts := view.ClientScriptFacts()
	return &coordinator_domain.PersistedAnnotationEntry{
		Result: &annotator_dto.AnnotationResult{
			EditorScopes:          nil,
			EntryPointStyleBlocks: styleBlocksFromView(view),
			AnnotatedAST:          nil,
			ModalFacts:            modalFactsFromView(view),
			SrcsetVariants:        srcsetVariantsFromView(view),
			Identity:              0,
			VirtualModule:         nil,
			StyleBlock:            view.StyleBlock(),
			ClientScript:          view.ClientScript(),
			ClientScriptFacts: annotator_dto.ClientScriptFacts{
				SourcePathHasClientScript: readMap(clientScriptFacts.SourcePathHasClientScriptLen(),
					clientScriptFacts.SourcePathHasClientScriptKeyAt, clientScriptFacts.SourcePathHasClientScriptValueAt),
				HasClientScript: clientScriptFacts.HasClientScript(),
			},
			AssetRefs:          assetReferencesFromView(view),
			CustomTags:         pwkframe.ReadStrings(view.CustomTagsLen(), view.CustomTagsAt),
			UniqueInvocations:  nil,
			AssetDependencies:  assetDependenciesFromView(view),
			SitemapImageURLs:   pwkframe.ReadStrings(view.SitemapImageURLsLen(), view.SitemapImageURLsAt),
			ImportedStylePaths: pwkframe.ReadStrings(view.ImportedStylePathsLen(), view.ImportedStylePathsAt),
			CheckedAssets:      assetChecksFromView(view),
			ScopedCSSSummary: annotator_dto.NewScopedCSSSummaryWithFilters(
				pwkframe.ReadStrings(view.StyledScopeIDsLen(), view.StyledScopeIDsAt),
				selectorFiltersFromView(view),
			),
			UsesCaptcha:    view.UsesCaptcha(),
			SitemapNoindex: view.SitemapNoindex(),
			TreeReleased:   true,
		},
		StyleDigests:        readMap(view.StyleDigestsLen(), view.StyleDigestsKeyAt, view.StyleDigestsValueAt),
		AssetIdentities:     readMap(view.AssetIdentitiesLen(), view.AssetIdentitiesKeyAt, view.AssetIdentitiesValueAt),
		ShortScopeID:        view.ShortScopeID(),
		ClosureFingerprint:  view.ClosureFingerprint(),
		Diagnostics:         nil,
		PureRenderSummary:   summary,
		RenderPurity:        renderPurity,
		ClientRuntimeActive: view.ClientRuntimeActive(),
	}, nil
}

// modalFactsRecord converts modal facts to a record.
//
// Takes facts (*annotator_dto.PageModalFacts) which may be nil.
//
// Returns *annotation_entry_pwk.PageModalFacts which is nil when facts is nil.
func modalFactsRecord(facts *annotator_dto.PageModalFacts) *annotation_entry_pwk.PageModalFacts {
	if facts == nil {
		return nil
	}
	selectors := make([]annotation_entry_pwk.ModalSelectorUse, len(facts.Selectors))
	for index := range facts.Selectors {
		selector := &facts.Selectors[index]
		selectors[index] = annotation_entry_pwk.ModalSelectorUse{
			SourcePath: selector.SourcePath,
			Value:      selector.Value,
			Location:   locationRecord(selector.Location),
		}
	}
	return &annotation_entry_pwk.PageModalFacts{
		Modals:          facts.Modals,
		Selectors:       selectors,
		HasDynamicModal: facts.HasDynamicModal,
	}
}

// modalFactsFromView restores the modal facts of an entry.
//
// Takes view (*annotation_entry_pwk.AnnotationEntryView) which reads the frame.
//
// Returns *annotator_dto.PageModalFacts which is nil when the entry has none.
func modalFactsFromView(view *annotation_entry_pwk.AnnotationEntryView) *annotator_dto.PageModalFacts {
	facts, ok := view.ModalFacts()
	if !ok {
		return nil
	}
	var selectors []annotator_dto.ModalSelectorUse
	if count := facts.SelectorsLen(); count > 0 {
		selectors = make([]annotator_dto.ModalSelectorUse, count)
		for index := range count {
			selector := facts.SelectorsAt(index)
			selectors[index] = annotator_dto.ModalSelectorUse{
				SourcePath: selector.SourcePath(),
				Value:      selector.Value(),
				Location:   locationFromRecord(selector.Location().Decode()),
			}
		}
	}
	return &annotator_dto.PageModalFacts{
		Modals:          pwkframe.ReadStrings(facts.ModalsLen(), facts.ModalsAt),
		Selectors:       selectors,
		HasDynamicModal: facts.HasDynamicModal(),
	}
}

// stringListMap converts a map of string slices to a map of string lists.
//
// Takes values (map[string][]string) which may be nil.
//
// Returns map[string]annotation_entry_pwk.StringList which is nil when values is empty.
func stringListMap(values map[string][]string) map[string]annotation_entry_pwk.StringList {
	if len(values) == 0 {
		return nil
	}
	lists := make(map[string]annotation_entry_pwk.StringList, len(values))
	for key, list := range values {
		lists[key] = annotation_entry_pwk.StringList{Values: list}
	}
	return lists
}

// srcsetVariantsFromView restores the srcset variants of an entry.
//
// Takes view (*annotation_entry_pwk.AnnotationEntryView) which reads the frame.
//
// Returns map[string][]string which is nil when the entry has none.
func srcsetVariantsFromView(view *annotation_entry_pwk.AnnotationEntryView) map[string][]string {
	count := view.SrcsetVariantsLen()
	if count == 0 {
		return nil
	}
	variants := make(map[string][]string, count)
	for index := range count {
		list := view.SrcsetVariantsValueAt(index)
		variants[view.SrcsetVariantsKeyAt(index)] = pwkframe.ReadStrings(list.ValuesLen(), list.ValuesAt)
	}
	return variants
}

// assetReferenceRecords converts asset references to records.
//
// Takes references ([]pagecontract_dto.AssetRef) which may be nil.
//
// Returns []annotation_entry_pwk.AssetReference which is nil when references is empty.
func assetReferenceRecords(references []pagecontract_dto.AssetRef) []annotation_entry_pwk.AssetReference {
	if len(references) == 0 {
		return nil
	}
	records := make([]annotation_entry_pwk.AssetReference, len(references))
	for index, reference := range references {
		records[index] = annotation_entry_pwk.AssetReference{Kind: reference.Kind, Path: reference.Path}
	}
	return records
}

// assetReferencesFromView restores the asset references of an entry.
//
// Takes view (*annotation_entry_pwk.AnnotationEntryView) which reads the frame.
//
// Returns []pagecontract_dto.AssetRef which is nil when the entry has none.
func assetReferencesFromView(view *annotation_entry_pwk.AnnotationEntryView) []pagecontract_dto.AssetRef {
	count := view.AssetReferencesLen()
	if count == 0 {
		return nil
	}
	references := make([]pagecontract_dto.AssetRef, count)
	for index := range count {
		reference := view.AssetReferencesAt(index)
		references[index] = pagecontract_dto.AssetRef{Kind: reference.Kind(), Path: reference.Path()}
	}
	return references
}

// assetDependencyRecords converts static asset dependencies to records.
//
// Takes dependencies ([]*annotator_dto.StaticAssetDependency) which may be nil.
//
// Returns []annotation_entry_pwk.StaticAssetDependency which is nil when dependencies is
// empty.
// Returns error when a dependency is nil, wrapping errAnnotationEntryInvalid.
func assetDependencyRecords(dependencies []*annotator_dto.StaticAssetDependency) ([]annotation_entry_pwk.StaticAssetDependency, error) {
	if len(dependencies) == 0 {
		return nil, nil
	}
	records := make([]annotation_entry_pwk.StaticAssetDependency, len(dependencies))
	for index, dependency := range dependencies {
		if dependency == nil {
			return nil, fmt.Errorf("asset dependency %d is nil: %w", index, errAnnotationEntryInvalid)
		}
		records[index] = annotation_entry_pwk.StaticAssetDependency{
			TransformationParameters: dependency.TransformationParams,
			SourcePath:               dependency.SourcePath,
			AssetType:                dependency.AssetType,
			OriginComponentPath:      dependency.OriginComponentPath,
			Location:                 locationRecord(dependency.Location),
			IncludeInSitemap:         dependency.IncludeInSitemap,
		}
	}
	return records, nil
}

// assetDependenciesFromView restores the static asset dependencies of an entry.
//
// Takes view (*annotation_entry_pwk.AnnotationEntryView) which reads the frame.
//
// Returns []*annotator_dto.StaticAssetDependency which is nil when the entry has none.
func assetDependenciesFromView(view *annotation_entry_pwk.AnnotationEntryView) []*annotator_dto.StaticAssetDependency {
	count := view.AssetDependenciesLen()
	if count == 0 {
		return nil
	}
	dependencies := make([]*annotator_dto.StaticAssetDependency, count)
	for index := range count {
		dependency := view.AssetDependenciesAt(index)
		dependencies[index] = &annotator_dto.StaticAssetDependency{
			SourcePath: dependency.SourcePath(),
			AssetType:  dependency.AssetType(),
			TransformationParams: readMap(dependency.TransformationParametersLen(),
				dependency.TransformationParametersKeyAt, dependency.TransformationParametersValueAt),
			OriginComponentPath: dependency.OriginComponentPath(),
			Location:            locationFromRecord(dependency.Location().Decode()),
			IncludeInSitemap:    dependency.IncludeInSitemap(),
		}
	}
	return dependencies
}

// assetCheckRecords converts asset checks to records.
//
// Takes checks ([]annotator_dto.AssetCheck) which may be nil.
//
// Returns []annotation_entry_pwk.AssetCheck which is nil when checks is empty.
func assetCheckRecords(checks []annotator_dto.AssetCheck) []annotation_entry_pwk.AssetCheck {
	if len(checks) == 0 {
		return nil
	}
	records := make([]annotation_entry_pwk.AssetCheck, len(checks))
	for index, check := range checks {
		records[index] = annotation_entry_pwk.AssetCheck{Path: check.Path, State: uint8(check.State)}
	}
	return records
}

// assetChecksFromView restores the asset checks of an entry.
//
// Takes view (*annotation_entry_pwk.AnnotationEntryView) which reads the frame.
//
// Returns []annotator_dto.AssetCheck which is nil when the entry has none.
func assetChecksFromView(view *annotation_entry_pwk.AnnotationEntryView) []annotator_dto.AssetCheck {
	count := view.CheckedAssetsLen()
	if count == 0 {
		return nil
	}
	checks := make([]annotator_dto.AssetCheck, count)
	for index := range count {
		check := view.CheckedAssetsAt(index)
		checks[index] = annotator_dto.AssetCheck{Path: check.Path(), State: annotator_dto.AssetCheckState(check.State())}
	}
	return checks
}

// styleBlockRecords converts entry point style blocks to records.
//
// Takes styles ([]sfcparser.Style) which may be nil.
//
// Returns []annotation_entry_pwk.StyleBlock which is nil when styles is empty.
func styleBlockRecords(styles []sfcparser.Style) []annotation_entry_pwk.StyleBlock {
	if len(styles) == 0 {
		return nil
	}
	records := make([]annotation_entry_pwk.StyleBlock, len(styles))
	for index := range styles {
		style := &styles[index]
		records[index] = annotation_entry_pwk.StyleBlock{
			Attributes:      style.Attributes,
			Content:         style.Content,
			Location:        sourceLocationRecord(style.Location),
			ContentLocation: sourceLocationRecord(style.ContentLocation),
		}
	}
	return records
}

// styleBlocksFromView restores the entry point style blocks of an entry.
//
// Takes view (*annotation_entry_pwk.AnnotationEntryView) which reads the frame.
//
// Returns []sfcparser.Style which is nil when the entry has none.
func styleBlocksFromView(view *annotation_entry_pwk.AnnotationEntryView) []sfcparser.Style {
	count := view.EntryPointStyleBlocksLen()
	if count == 0 {
		return nil
	}
	styles := make([]sfcparser.Style, count)
	for index := range count {
		style := view.EntryPointStyleBlocksAt(index)
		styles[index] = sfcparser.Style{
			Attributes:      readMap(style.AttributesLen(), style.AttributesKeyAt, style.AttributesValueAt),
			Content:         style.Content(),
			Location:        sourceLocationFromRecord(style.Location().Decode()),
			ContentLocation: sourceLocationFromRecord(style.ContentLocation().Decode()),
		}
	}
	return styles
}

// selectorFilterRecords converts scoped CSS selector filters to records.
//
// Takes filters ([]annotator_dto.ScopeSelectorFilter) which may be nil.
//
// Returns []annotation_entry_pwk.ScopeSelectorFilter which is nil when filters is empty.
func selectorFilterRecords(filters []annotator_dto.ScopeSelectorFilter) []annotation_entry_pwk.ScopeSelectorFilter {
	if len(filters) == 0 {
		return nil
	}
	records := make([]annotation_entry_pwk.ScopeSelectorFilter, len(filters))
	for index := range filters {
		filter := &filters[index]
		records[index] = annotation_entry_pwk.ScopeSelectorFilter{
			ScopeID:        filter.ScopeID,
			Tags:           filter.Tags,
			Classes:        filter.Classes,
			IDs:            filter.IDs,
			AttributeNames: filter.AttrNames,
			MatchAll:       filter.MatchAll,
		}
	}
	return records
}

// selectorFiltersFromView restores the scoped CSS selector filters of an entry.
//
// Takes view (*annotation_entry_pwk.AnnotationEntryView) which reads the frame.
//
// Returns []annotator_dto.ScopeSelectorFilter which is nil when the entry has none.
func selectorFiltersFromView(view *annotation_entry_pwk.AnnotationEntryView) []annotator_dto.ScopeSelectorFilter {
	count := view.SelectorFiltersLen()
	if count == 0 {
		return nil
	}
	filters := make([]annotator_dto.ScopeSelectorFilter, count)
	for index := range count {
		filter := view.SelectorFiltersAt(index)
		filters[index] = annotator_dto.ScopeSelectorFilter{
			ScopeID:   filter.ScopeID(),
			Tags:      pwkframe.ReadStrings(filter.TagsLen(), filter.TagsAt),
			Classes:   pwkframe.ReadStrings(filter.ClassesLen(), filter.ClassesAt),
			IDs:       pwkframe.ReadStrings(filter.IDsLen(), filter.IDsAt),
			AttrNames: pwkframe.ReadStrings(filter.AttributeNamesLen(), filter.AttributeNamesAt),
			MatchAll:  filter.MatchAll(),
		}
	}
	return filters
}

// renderPurityRecord converts Render purity facts to a record.
//
// Takes facts (*annotator_dto.RenderPurityFacts) which are the facts.
//
// Returns *annotation_entry_pwk.RenderPurityFacts which is the record.
func renderPurityRecord(facts *annotator_dto.RenderPurityFacts) *annotation_entry_pwk.RenderPurityFacts {
	return &annotation_entry_pwk.RenderPurityFacts{
		SafeStringFields: facts.SafeStringFields,
		IsDefaultRender:  facts.IsDefaultRender,
		ReturnsEmptyMeta: facts.ReturnsEmptyMeta,
		ReturnsNilError:  facts.ReturnsNilError,
		IsSideEffectFree: facts.IsSideEffectFree,
	}
}

// renderPurityFromView restores Render purity facts.
//
// Takes view (annotation_entry_pwk.RenderPurityFactsView) which reads the facts.
//
// Returns annotator_dto.RenderPurityFacts which are the facts.
func renderPurityFromView(view annotation_entry_pwk.RenderPurityFactsView) annotator_dto.RenderPurityFacts {
	return annotator_dto.RenderPurityFacts{
		SafeStringFields: pwkframe.ReadStrings(view.SafeStringFieldsLen(), view.SafeStringFieldsAt),
		IsDefaultRender:  view.IsDefaultRender(),
		ReturnsEmptyMeta: view.ReturnsEmptyMeta(),
		ReturnsNilError:  view.ReturnsNilError(),
		IsSideEffectFree: view.IsSideEffectFree(),
	}
}

// pureRenderSummaryRecord converts a pure Render summary to a record.
//
// Takes summary (*annotator_dto.PureRenderSummary) which may be nil.
//
// Returns *annotation_entry_pwk.PureRenderSummary which is nil when summary is nil.
// Returns error when a field has no expression, wrapping errAnnotationEntryInvalid.
func pureRenderSummaryRecord(summary *annotator_dto.PureRenderSummary) (*annotation_entry_pwk.PureRenderSummary, error) {
	if summary == nil {
		return nil, nil
	}
	fields := make([]annotation_entry_pwk.PureRenderField, len(summary.Fields))
	for index := range summary.Fields {
		field := &summary.Fields[index]
		if field.Expr == nil {
			return nil, fmt.Errorf("pure render field %q has no expression: %w", field.Name, errAnnotationEntryInvalid)
		}
		fields[index] = annotation_entry_pwk.PureRenderField{Name: field.Name, Expression: pureValueRecord(field.Expr)}
	}
	return &annotation_entry_pwk.PureRenderSummary{Fields: fields}, nil
}

// pureValueRecord converts a pure value expression tree to records.
//
// The annotator bounds these trees, so the recursion stays shallow.
//
// Takes expression (*annotator_dto.PureValueExpr) which may be nil.
//
// Returns *annotation_entry_pwk.PureValueExpression which is nil when expression is nil.
func pureValueRecord(expression *annotator_dto.PureValueExpr) *annotation_entry_pwk.PureValueExpression {
	if expression == nil {
		return nil
	}
	return &annotation_entry_pwk.PureValueExpression{
		Left:          pureValueRecord(expression.Left),
		Right:         pureValueRecord(expression.Right),
		Condition:     pureValueRecord(expression.Cond),
		Then:          pureValueRecord(expression.Then),
		Else:          pureValueRecord(expression.Else),
		StringValue:   expression.StringVal,
		Operator:      expression.Op,
		PropertyField: expression.PropField,
		IntValue:      expression.IntVal,
		Kind:          uint8(expression.Kind),
		BoolValue:     expression.BoolVal,
	}
}

// pureRenderSummaryFromView restores the pure Render summary of an entry.
//
// The frame's depth limit bounds the expression trees before they are read.
//
// Takes view (*annotation_entry_pwk.AnnotationEntryView) which reads the frame.
//
// Returns *annotator_dto.PureRenderSummary which is nil when the entry has none.
func pureRenderSummaryFromView(view *annotation_entry_pwk.AnnotationEntryView) *annotator_dto.PureRenderSummary {
	summary, ok := view.PureRenderSummary()
	if !ok {
		return nil
	}
	fields := make([]annotator_dto.PureRenderField, summary.FieldsLen())
	for index := range fields {
		field := summary.FieldsAt(index)
		fields[index] = annotator_dto.PureRenderField{Name: field.Name(), Expr: pureValueFromView(field.Expression())}
	}
	return &annotator_dto.PureRenderSummary{Fields: fields}
}

// pureValueFromView restores a pure value expression tree.
//
// Takes view (annotation_entry_pwk.PureValueExpressionView) which reads one node.
//
// Returns *annotator_dto.PureValueExpr which is the node and its children.
func pureValueFromView(view annotation_entry_pwk.PureValueExpressionView) *annotator_dto.PureValueExpr {
	return &annotator_dto.PureValueExpr{
		Left:      optionalPureValue(view.Left()),
		Right:     optionalPureValue(view.Right()),
		Cond:      optionalPureValue(view.Condition()),
		Then:      optionalPureValue(view.Then()),
		Else:      optionalPureValue(view.Else()),
		StringVal: view.StringValue(),
		Op:        view.Operator(),
		PropField: view.PropertyField(),
		IntVal:    view.IntValue(),
		Kind:      annotator_dto.PureExprKind(view.Kind()),
		BoolVal:   view.BoolValue(),
	}
}

// optionalPureValue restores an optional child expression.
//
// Takes view (annotation_entry_pwk.PureValueExpressionView) which reads the child.
// Takes present (bool) which is false when there is no child.
//
// Returns *annotator_dto.PureValueExpr which is nil when there is no child.
func optionalPureValue(view annotation_entry_pwk.PureValueExpressionView, present bool) *annotator_dto.PureValueExpr {
	if !present {
		return nil
	}
	return pureValueFromView(view)
}

// locationRecord converts a template location to a record.
//
// Takes location (ast_domain.Location) which is the location.
//
// Returns annotation_entry_pwk.Location which is the record.
func locationRecord(location ast_domain.Location) annotation_entry_pwk.Location {
	return annotation_entry_pwk.Location{Line: location.Line, Column: location.Column}
}

// locationFromRecord restores a template location.
//
// Takes record (annotation_entry_pwk.Location) which is the record.
//
// Returns ast_domain.Location which is the location.
func locationFromRecord(record annotation_entry_pwk.Location) ast_domain.Location {
	return ast_domain.Location{Line: record.Line, Column: record.Column}
}

// sourceLocationRecord converts a component source location to a record.
//
// Takes location (sfcparser.Location) which is the location.
//
// Returns annotation_entry_pwk.SourceLocation which is the record.
func sourceLocationRecord(location sfcparser.Location) annotation_entry_pwk.SourceLocation {
	return annotation_entry_pwk.SourceLocation{Line: int64(location.Line), Column: int64(location.Column)}
}

// sourceLocationFromRecord restores a component source location.
//
// Takes location (annotation_entry_pwk.SourceLocation) which is the record.
//
// Returns sfcparser.Location which is the location.
func sourceLocationFromRecord(location annotation_entry_pwk.SourceLocation) sfcparser.Location {
	return sfcparser.Location{Line: safeconv.Int64ToInt(location.Line), Column: safeconv.Int64ToInt(location.Column)}
}

// readMap copies count entries of a map from a view.
//
// Takes count (int) which is the number of entries.
// Takes keyAt (func(int) string) which returns one key.
// Takes valueAt (func(int) V) which returns one value.
//
// Returns map[string]V which is nil when count is zero.
func readMap[V any](count int, keyAt func(int) string, valueAt func(int) V) map[string]V {
	if count == 0 {
		return nil
	}
	values := make(map[string]V, count)
	for index := range count {
		values[keyAt(index)] = valueAt(index)
	}
	return values
}
