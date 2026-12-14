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

package ast_adapters

import (
	"bytes"
	"context"
	"fmt"
	goast "go/ast"

	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/ast/ast_schema/template_ast_pwk"
	"piko.sh/piko/internal/pwkvalue"
)

// templateDomainBuilder decodes a verified frame into a template tree.
//
// Strings and byte slices borrow the frame's storage. Shared annotations and invocations
// retain their identity. Each use of an expression gets a separate copy because
// annotation mutates expressions in place. To bound expansion, decoding rejects trees
// with more expression visits than records in the frame.
type templateDomainBuilder struct {
	// annotations maps each decoded annotation record to its domain value.
	annotations map[uint32]*ast_domain.GoGeneratorAnnotation

	// invocations maps each decoded partial invocation record to its domain value.
	invocations map[uint32]*ast_domain.PartialInvocationInfo

	// typeExpressions caches parsed Go type expressions by their text for one decode.
	typeExpressions map[string]goast.Expr

	// expressionBudget counts the remaining expression visits, initially one per record.
	expressionBudget int

	// skipRanges omits source positions unused by the renderer.
	skipRanges bool
}

// buildTemplate converts the template fields of a frame's root.
//
// A missing SourcePath becomes a pointer to an empty string so callers can dereference
// it. A non-positive expiry and empty metadata decode to nil.
//
// Takes root (*template_ast_pwk.TemplateASTView) which is the verified root.
//
// Returns *ast_domain.TemplateAST which is the template.
// Returns error when a node breaks a domain rule or ctx is cancelled.
func (b *templateDomainBuilder) buildTemplate(ctx context.Context, root *template_ast_pwk.TemplateASTView) (*ast_domain.TemplateAST, error) {
	sourcePath, _ := root.SourcePathPinned()
	template := &ast_domain.TemplateAST{
		SourcePath:        new(sourcePath),
		Tidied:            root.Tidied(),
		SourceSize:        root.SourceSize(),
		DirectBody:        nil,
		Metadata:          nil,
		ExpiresAtUnixNano: nil,
		RootNodes:         nil,
		Diagnostics:       nil,
	}
	if expiresAt := root.ExpiresAtUnixNano(); expiresAt > 0 {
		template.ExpiresAtUnixNano = new(expiresAt)
	}
	if metadata := root.Metadata(); len(metadata) > 0 {
		template.Metadata = bytes.Clone(metadata)
	}
	var err error
	if template.RootNodes, err = b.buildRootNodes(ctx, root); err != nil {
		return nil, fmt.Errorf("unpacking template AST root nodes: %w", err)
	}
	ast_domain.AssignIfElseChainIDs(template.RootNodes)
	if template.Diagnostics, err = buildDomainDiagnostics(root.DiagnosticsLen(), root.DiagnosticsAt); err != nil {
		return nil, fmt.Errorf("unpacking template AST diagnostics: %w", err)
	}
	return template, nil
}

// buildRootNodes converts the root nodes of a template, checking ctx between them.
//
// Takes root (*template_ast_pwk.TemplateASTView) which is the verified root.
//
// Returns []*ast_domain.TemplateNode which holds the nodes, or nil.
// Returns error when a node breaks a domain rule or ctx is cancelled.
func (b *templateDomainBuilder) buildRootNodes(ctx context.Context, root *template_ast_pwk.TemplateASTView) ([]*ast_domain.TemplateNode, error) {
	count := root.RootNodesLen()
	if count == 0 {
		return nil, nil
	}
	nodes := make([]*ast_domain.TemplateNode, count)
	for index := range count {
		if ctx.Err() != nil {
			return nil, fmt.Errorf("decoding root node %d: %w", index, context.Cause(ctx))
		}
		node, err := b.buildNode(root.RootNodesAt(index))
		if err != nil {
			return nil, fmt.Errorf("failed to unpack root node at index %d: %w", index, err)
		}
		nodes[index] = node
	}
	return nodes, nil
}

// buildInvocationList converts the partial invocations of an annotated template.
//
// Takes root (*template_ast_pwk.TemplateASTView) which is the verified root.
//
// Returns []*ast_domain.PartialInvocationInfo which holds the invocations, or nil.
// Returns error when an invocation cannot be converted.
func (b *templateDomainBuilder) buildInvocationList(root *template_ast_pwk.TemplateASTView) ([]*ast_domain.PartialInvocationInfo, error) {
	count := root.InvocationsLen()
	if count == 0 {
		return nil, nil
	}
	invocations := make([]*ast_domain.PartialInvocationInfo, count)
	for index := range count {
		invocation, err := b.buildInvocation(root.InvocationsAt(index))
		if err != nil {
			return nil, fmt.Errorf("unpacking invocation %d: %w", index, err)
		}
		invocations[index] = invocation
	}
	return invocations, nil
}

// relativeLocation converts a text part location unless ranges are skipped.
//
// Expression locations are kept even when ranges are skipped, because rendering reports
// them in errors.
//
// Takes location (template_ast_pwk.LocationView) which is the location.
//
// Returns ast_domain.Location which is its domain value, or the zero location when ranges
// are skipped.
func (b *templateDomainBuilder) relativeLocation(location template_ast_pwk.LocationView) ast_domain.Location {
	if b.skipRanges {
		return ast_domain.Location{}
	}
	return buildDomainLocation(location)
}

// buildNodes converts a list of template nodes.
//
// Takes count (int) which is the number of nodes.
// Takes nodeAt (func(int) template_ast_pwk.TemplateNodeView) which reads one.
//
// Returns []*ast_domain.TemplateNode which holds the nodes, or nil.
// Returns error when a node breaks a domain rule.
func (b *templateDomainBuilder) buildNodes(count int, nodeAt func(int) template_ast_pwk.TemplateNodeView) ([]*ast_domain.TemplateNode, error) {
	if count == 0 {
		return nil, nil
	}
	nodes := make([]*ast_domain.TemplateNode, count)
	for index := range count {
		node, err := b.buildNode(nodeAt(index))
		if err != nil {
			return nil, fmt.Errorf("failed to unpack pointer item at index %d: %w", index, err)
		}
		nodes[index] = node
	}
	return nodes, nil
}

// buildNode decodes a node and its subtree.
//
// At most one of TextContent, rich text and TextContentWriter may be set.
//
// Takes view (template_ast_pwk.TemplateNodeView) which is the node.
//
// Returns *ast_domain.TemplateNode which is its domain value.
// Returns error when the node or a descendant breaks a domain rule.
func (b *templateDomainBuilder) buildNode(view template_ast_pwk.TemplateNodeView) (*ast_domain.TemplateNode, error) {
	node := &ast_domain.TemplateNode{
		NodeType:           ast_domain.NodeType(view.NodeType()),
		TagName:            view.TagNamePinned(),
		TextContent:        view.TextContentPinned(),
		InnerHTML:          view.InnerHTMLPinned(),
		IsContentEditable:  view.IsContentEditable(),
		PreserveWhitespace: view.PreserveWhitespace(),
		PreferredFormat:    ast_domain.FormatHint(view.PreferredFormat()),
		Attributes:         b.buildAttributes(view),
		Key:                nil,
		GoAnnotations:      nil,
		RuntimeAnnotations: nil,
		TextContentWriter:  nil,
		PrerenderedHTML:    nil,
		Children:           nil,
		AttributeWriters:   nil,
		ClosingTagRange:    ast_domain.Range{},
		OpeningTagRange:    ast_domain.Range{},
		NodeRange:          ast_domain.Range{},
		Location:           ast_domain.Location{},
		IsPooled:           false,
		IsHoisted:          false,
	}
	if prerendered := view.PrerenderedHTML(); len(prerendered) > 0 {
		node.PrerenderedHTML = prerendered
	}
	if !b.skipRanges {
		node.Location = buildDomainLocation(view.Location())
		node.NodeRange = buildDomainRange(view.NodeRange())
		node.OpeningTagRange = buildDomainRange(view.OpeningTagRange())
		node.ClosingTagRange = buildDomainRange(view.ClosingTagRange())
	}
	if err := b.buildNodeContent(view, node); err != nil {
		return nil, fmt.Errorf("unpacking template node vectors: %w", err)
	}
	if directives, present := view.Directives(); present {
		if err := b.buildNodeDirectives(directives, node); err != nil {
			return nil, fmt.Errorf("unpacking template node directives: %w", err)
		}
	}
	if err := b.buildNodeAnnotations(view, node); err != nil {
		return nil, fmt.Errorf("unpacking template node annotations: %w", err)
	}
	if err := checkSingleTextCarrier(node); err != nil {
		return nil, fmt.Errorf("checking text carrier invariant: %w", err)
	}
	return node, nil
}

// buildAttributes converts the static HTML attributes of a node.
//
// Takes view (template_ast_pwk.TemplateNodeView) which is the node.
//
// Returns []ast_domain.HTMLAttribute which holds the attributes, or nil.
func (b *templateDomainBuilder) buildAttributes(view template_ast_pwk.TemplateNodeView) []ast_domain.HTMLAttribute {
	count := view.AttributesLen()
	if count == 0 {
		return nil
	}
	attributes := make([]ast_domain.HTMLAttribute, count)
	for index := range count {
		attributeView := view.AttributesAt(index)
		attribute := ast_domain.HTMLAttribute{
			Name:           attributeView.NamePinned(),
			Value:          attributeView.ValuePinned(),
			Location:       ast_domain.Location{},
			NameLocation:   ast_domain.Location{},
			AttributeRange: ast_domain.Range{},
		}
		if !b.skipRanges {
			attribute.Location = buildDomainLocation(attributeView.Location())
			attribute.NameLocation = buildDomainLocation(attributeView.NameLocation())
			attribute.AttributeRange = buildDomainRange(attributeView.AttributeRange())
		}
		attributes[index] = attribute
	}
	return attributes
}

// buildNodeContent converts the rich text, bound attributes, diagnostics, children and
// attribute writers of a node.
//
// Takes view (template_ast_pwk.TemplateNodeView) which is the node.
// Takes node (*ast_domain.TemplateNode) which receives the values.
//
// Returns error when a nested value cannot be converted.
func (b *templateDomainBuilder) buildNodeContent(view template_ast_pwk.TemplateNodeView, node *ast_domain.TemplateNode) error {
	richText, err := b.buildTextParts(view)
	if err != nil {
		return fmt.Errorf("unpacking RichText: %w", err)
	}
	node.SetRichText(richText)
	dynamicAttributes, err := b.buildDynamicAttributes(view)
	if err != nil {
		return fmt.Errorf("unpacking DynamicAttributes: %w", err)
	}
	node.SetDynamicAttributes(dynamicAttributes)
	diagnostics, err := buildDomainDiagnostics(view.DiagnosticsLen(), view.DiagnosticsAt)
	if err != nil {
		return fmt.Errorf("unpacking Diagnostics: %w", err)
	}
	node.SetDiagnostics(diagnostics)
	if node.Children, err = b.buildNodes(view.ChildrenLen(), view.ChildrenAt); err != nil {
		return fmt.Errorf("unpacking Children: %w", err)
	}
	if count := view.AttributeWritersLen(); count > 0 {
		node.AttributeWriters = make([]*ast_domain.DirectWriter, count)
		for index := range count {
			if node.AttributeWriters[index], err = buildDomainWriter(view.AttributeWritersAt(index)); err != nil {
				return fmt.Errorf("unpacking AttributeWriters: %w", err)
			}
		}
	}
	return nil
}

// buildNodeAnnotations converts the key, annotations and text content writer of a node.
//
// Takes view (template_ast_pwk.TemplateNodeView) which is the node.
// Takes node (*ast_domain.TemplateNode) which receives the values.
//
// Returns error when a nested value cannot be converted.
func (b *templateDomainBuilder) buildNodeAnnotations(view template_ast_pwk.TemplateNodeView, node *ast_domain.TemplateNode) error {
	var err error
	if node.Key, err = b.buildOptionalExpression(view.Key()); err != nil {
		return fmt.Errorf("unpacking Key: %w", err)
	}
	if node.GoAnnotations, err = b.buildOptionalAnnotation(view.GoAnnotations()); err != nil {
		return fmt.Errorf("unpacking GoAnnotations: %w", err)
	}
	if runtimeAnnotation, present := view.RuntimeAnnotations(); present {
		node.RuntimeAnnotations = &ast_domain.RuntimeAnnotation{NeedsCSRF: runtimeAnnotation.NeedsCSRF()}
	}
	if writer, present := view.TextContentWriter(); present {
		if node.TextContentWriter, err = buildDomainWriter(writer); err != nil {
			return fmt.Errorf("unpacking TextContentWriter: %w", err)
		}
	}
	return nil
}

// buildTextParts converts the rich text parts of a node.
//
// Takes view (template_ast_pwk.TemplateNodeView) which is the node.
//
// Returns []ast_domain.TextPart which holds the parts, or nil.
// Returns error when an expression or annotation cannot be converted.
func (b *templateDomainBuilder) buildTextParts(view template_ast_pwk.TemplateNodeView) ([]ast_domain.TextPart, error) {
	count := view.RichTextLen()
	if count == 0 {
		return nil, nil
	}
	parts := make([]ast_domain.TextPart, count)
	for index := range count {
		partView := view.RichTextAt(index)
		part := ast_domain.TextPart{
			IsLiteral:     partView.IsLiteral(),
			Literal:       partView.LiteralPinned(),
			RawExpression: partView.RawExpressionPinned(),
			Location:      b.relativeLocation(partView.Location()),
			Expression:    nil,
			GoAnnotations: nil,
		}
		var err error
		if part.Expression, err = b.buildOptionalExpression(partView.Expression()); err != nil {
			return nil, err
		}
		if part.GoAnnotations, err = b.buildOptionalAnnotation(partView.GoAnnotations()); err != nil {
			return nil, err
		}
		parts[index] = part
	}
	return parts, nil
}

// buildDynamicAttributes converts the bound attributes of a node.
//
// Takes view (template_ast_pwk.TemplateNodeView) which is the node.
//
// Returns []ast_domain.DynamicAttribute which holds the attributes, or nil.
// Returns error when an expression or annotation cannot be converted.
func (b *templateDomainBuilder) buildDynamicAttributes(view template_ast_pwk.TemplateNodeView) ([]ast_domain.DynamicAttribute, error) {
	count := view.DynamicAttributesLen()
	if count == 0 {
		return nil, nil
	}
	attributes := make([]ast_domain.DynamicAttribute, count)
	for index := range count {
		attributeView := view.DynamicAttributesAt(index)
		attribute := ast_domain.DynamicAttribute{
			Name:           attributeView.NamePinned(),
			RawExpression:  attributeView.RawExpressionPinned(),
			Expression:     nil,
			GoAnnotations:  nil,
			Location:       ast_domain.Location{},
			NameLocation:   ast_domain.Location{},
			AttributeRange: ast_domain.Range{},
		}
		if !b.skipRanges {
			attribute.Location = buildDomainLocation(attributeView.Location())
			attribute.NameLocation = buildDomainLocation(attributeView.NameLocation())
			attribute.AttributeRange = buildDomainRange(attributeView.AttributeRange())
		}
		var err error
		if attribute.Expression, err = b.buildOptionalExpression(attributeView.Expression()); err != nil {
			return nil, err
		}
		if attribute.GoAnnotations, err = b.buildOptionalAnnotation(attributeView.GoAnnotations()); err != nil {
			return nil, err
		}
		attributes[index] = attribute
	}
	return attributes, nil
}

// buildNodeDirectives converts every directive of a node.
//
// Slots are set in the order of directiveSlots, which fixes the order of the node's slot
// list.
//
// Takes view (template_ast_pwk.NodeDirectivesView) which holds the directives.
// Takes node (*ast_domain.TemplateNode) which receives them.
//
// Returns error when a directive cannot be converted.
func (b *templateDomainBuilder) buildNodeDirectives(view template_ast_pwk.NodeDirectivesView, node *ast_domain.TemplateNode) error {
	for _, slot := range directiveSlots {
		directiveView, present := directiveSlotView(view, slot.kind)
		if !present {
			continue
		}
		directive, err := b.buildDirective(directiveView)
		if err != nil {
			return fmt.Errorf("unpacking %s: %w", slot.name, err)
		}
		node.SetDirective(slot.kind, directive)
	}
	all, err := b.buildDirectiveList(view.AllLen(), view.AllAt)
	if err != nil {
		return fmt.Errorf("unpacking Directives: %w", err)
	}
	node.SetDirectives(all)
	onEvents, err := b.buildEventMap(view.OnEventsLen(), func(index int) (string, int, func(int) template_ast_pwk.DirectiveView) {
		entry := view.OnEventsAt(index)
		return entry.EventNamePinned(), entry.HandlersLen(), entry.HandlersAt
	})
	if err != nil {
		return fmt.Errorf("unpacking OnEvents: %w", err)
	}
	node.SetOnEvents(onEvents)
	customEvents, err := b.buildEventMap(view.CustomEventsLen(), func(index int) (string, int, func(int) template_ast_pwk.DirectiveView) {
		entry := view.CustomEventsAt(index)
		return entry.EventNamePinned(), entry.HandlersLen(), entry.HandlersAt
	})
	if err != nil {
		return fmt.Errorf("unpacking CustomEvents: %w", err)
	}
	node.SetCustomEvents(customEvents)
	binds, err := b.buildBindMap(view.BindsLen(), view.BindsAt)
	if err != nil {
		return fmt.Errorf("unpacking Binds: %w", err)
	}
	node.SetBinds(binds)
	timeline, err := b.buildBindMap(view.TimelineDirectivesLen(), view.TimelineDirectivesAt)
	if err != nil {
		return fmt.Errorf("unpacking TimelineDirectives: %w", err)
	}
	node.SetTimelineDirectives(timeline)
	return nil
}

// buildEventMap converts OnEvents or CustomEvents entries into a handler map.
//
// Takes count (int) which is the number of entries.
// Takes entryAt (func(int) (string, int, func(int) template_ast_pwk.DirectiveView)) which
// reads the event name, handler count and handler accessor of one entry.
//
// Returns map[string][]ast_domain.Directive which maps events to handlers, or nil.
// Returns error when a handler cannot be converted.
func (b *templateDomainBuilder) buildEventMap(
	count int,
	entryAt func(int) (string, int, func(int) template_ast_pwk.DirectiveView),
) (map[string][]ast_domain.Directive, error) {
	if count == 0 {
		return nil, nil
	}
	events := make(map[string][]ast_domain.Directive, count)
	for index := range count {
		eventName, handlerCount, handlerAt := entryAt(index)
		handlers, err := b.buildDirectiveList(handlerCount, handlerAt)
		if err != nil {
			return nil, fmt.Errorf("event %q: %w", eventName, err)
		}
		events[eventName] = handlers
	}
	return events, nil
}

// buildBindMap converts bind or timeline entries into a directive map.
//
// Takes count (int) which is the number of entries.
// Takes entryAt (func(int) template_ast_pwk.BindEntryView) which reads one.
//
// Returns map[string]*ast_domain.Directive which maps attribute names to directives, or
// nil.
// Returns error when a directive cannot be converted.
func (b *templateDomainBuilder) buildBindMap(count int, entryAt func(int) template_ast_pwk.BindEntryView) (map[string]*ast_domain.Directive, error) {
	if count == 0 {
		return nil, nil
	}
	binds := make(map[string]*ast_domain.Directive, count)
	for index := range count {
		entry := entryAt(index)
		var directive *ast_domain.Directive
		if directiveView, present := entry.Directive(); present {
			var err error
			if directive, err = b.buildDirective(directiveView); err != nil {
				return nil, fmt.Errorf("attribute %q: %w", entry.AttributeNamePinned(), err)
			}
		}
		binds[entry.AttributeNamePinned()] = directive
	}
	return binds, nil
}

// buildDirectiveList converts a list of directives into values.
//
// Takes count (int) which is the number of directives.
// Takes directiveAt (func(int) template_ast_pwk.DirectiveView) which reads one.
//
// Returns []ast_domain.Directive which holds the directives, or nil.
// Returns error when a directive cannot be converted.
func (b *templateDomainBuilder) buildDirectiveList(count int, directiveAt func(int) template_ast_pwk.DirectiveView) ([]ast_domain.Directive, error) {
	if count == 0 {
		return nil, nil
	}
	directives := make([]ast_domain.Directive, count)
	for index := range count {
		directive, err := b.buildDirective(directiveAt(index))
		if err != nil {
			return nil, err
		}
		directives[index] = *directive
	}
	return directives, nil
}

// buildDirective decodes a directive using the shared numeric order of directive types.
//
// Takes view (template_ast_pwk.DirectiveView) which is the directive.
//
// Returns *ast_domain.Directive which is its domain value.
// Returns error when an expression or annotation cannot be converted.
func (b *templateDomainBuilder) buildDirective(view template_ast_pwk.DirectiveView) (*ast_domain.Directive, error) {
	directive := &ast_domain.Directive{
		Type:           ast_domain.DirectiveType(view.Type()),
		Arg:            view.ArgumentPinned(),
		Modifier:       view.ModifierPinned(),
		RawExpression:  view.RawExpressionPinned(),
		IsStaticEvent:  view.IsStaticEvent(),
		ChainID:        view.ChainID(),
		Expression:     nil,
		ChainKey:       nil,
		GoAnnotations:  nil,
		EventModifiers: nil,
		AttributeRange: ast_domain.Range{},
		Location:       ast_domain.Location{},
		NameLocation:   ast_domain.Location{},
	}
	if count := view.EventModifiersLen(); count > 0 {
		directive.EventModifiers = make([]string, count)
		for index := range count {
			directive.EventModifiers[index] = view.EventModifiersPinnedAt(index)
		}
	}
	if !b.skipRanges {
		directive.Location = buildDomainLocation(view.Location())
		directive.NameLocation = buildDomainLocation(view.NameLocation())
		directive.AttributeRange = buildDomainRange(view.AttributeRange())
	}
	var err error
	if directive.Expression, err = b.buildOptionalExpression(view.Expression()); err != nil {
		return nil, err
	}
	if directive.ChainKey, err = b.buildOptionalExpression(view.ChainKey()); err != nil {
		return nil, err
	}
	if directive.GoAnnotations, err = b.buildOptionalAnnotation(view.GoAnnotations()); err != nil {
		return nil, err
	}
	return directive, nil
}

// newTemplateDomainBuilder creates a builder for one verified frame.
//
// Takes root (*template_ast_pwk.TemplateASTView) which is the verified root.
// Takes skipRanges (bool) which omits positions unused by the renderer.
//
// Returns templateDomainBuilder which may decode at most one expression per expression
// record in the frame.
func newTemplateDomainBuilder(root *template_ast_pwk.TemplateASTView, skipRanges bool) templateDomainBuilder {
	return templateDomainBuilder{
		annotations:      nil,
		invocations:      nil,
		typeExpressions:  nil,
		expressionBudget: root.ExpressionNodeCount(),
		skipRanges:       skipRanges,
	}
}

// buildDomainLocation converts a source location.
//
// Takes location (template_ast_pwk.LocationView) which is the location.
//
// Returns ast_domain.Location which is its domain value.
func buildDomainLocation(location template_ast_pwk.LocationView) ast_domain.Location {
	return ast_domain.Location{Line: location.Line(), Column: location.Column()}
}

// buildDomainRange converts a source range.
//
// Takes sourceRange (template_ast_pwk.RangeView) which is the range.
//
// Returns ast_domain.Range which is its domain value.
func buildDomainRange(sourceRange template_ast_pwk.RangeView) ast_domain.Range {
	return ast_domain.Range{Start: buildDomainLocation(sourceRange.Start()), End: buildDomainLocation(sourceRange.End())}
}

// buildDomainDiagnostics converts a list of diagnostics.
//
// Takes count (int) which is the number of diagnostics.
// Takes diagnosticAt (func(int) template_ast_pwk.DiagnosticView) which reads one.
//
// Returns []*ast_domain.Diagnostic which holds the diagnostics, or nil.
// Returns error when Data is not a valid dynamic value map.
func buildDomainDiagnostics(count int, diagnosticAt func(int) template_ast_pwk.DiagnosticView) ([]*ast_domain.Diagnostic, error) {
	if count == 0 {
		return nil, nil
	}
	diagnostics := make([]*ast_domain.Diagnostic, count)
	for index := range count {
		diagnostic, err := buildDomainDiagnostic(diagnosticAt(index))
		if err != nil {
			return nil, err
		}
		diagnostics[index] = diagnostic
	}
	return diagnostics, nil
}

// buildDomainDiagnostic converts one diagnostic, decoding its Data from a dynamic value
// frame.
//
// Takes view (template_ast_pwk.DiagnosticView) which is the diagnostic.
//
// Returns *ast_domain.Diagnostic which is its domain value.
// Returns error when Data is not a valid dynamic value map.
func buildDomainDiagnostic(view template_ast_pwk.DiagnosticView) (*ast_domain.Diagnostic, error) {
	diagnostic := &ast_domain.Diagnostic{
		Message:      view.MessagePinned(),
		Severity:     ast_domain.Severity(view.Severity()),
		Expression:   view.ExpressionPinned(),
		SourcePath:   view.SourcePathPinned(),
		Code:         view.CodePinned(),
		SourceLength: int(view.SourceLength()),
		Location:     buildDomainLocation(view.Location()),
		Data:         nil,
		RelatedInfo:  nil,
	}
	if count := view.RelatedInformationLen(); count > 0 {
		diagnostic.RelatedInfo = make([]ast_domain.DiagnosticRelatedInfo, count)
		for index := range count {
			related := view.RelatedInformationAt(index)
			diagnostic.RelatedInfo[index] = ast_domain.DiagnosticRelatedInfo{Message: related.MessagePinned(), Location: buildDomainLocation(related.Location())}
		}
	}
	if data, found := view.Data(); found {
		values, err := pwkvalue.ToMap(data)
		if err != nil {
			return nil, fmt.Errorf("%w: diagnostic data: %w", errCorruptAST, err)
		}
		diagnostic.Data = values
	}
	return diagnostic, nil
}

// buildDomainWriter decodes a direct writer and returns it to the pool on failure.
//
// Takes view (template_ast_pwk.DirectWriterView) which is the writer.
//
// Returns *ast_domain.DirectWriter which is the writer, or nil when it has no parts.
// Returns error which wraps errCorruptAST when a part has a type that cannot be stored.
func buildDomainWriter(view template_ast_pwk.DirectWriterView) (*ast_domain.DirectWriter, error) {
	count := view.PartsLen()
	if count == 0 {
		return nil, nil
	}
	writer := ast_domain.GetDirectWriter()
	writer.SetName(view.NamePinned())
	for index := range count {
		if !appendDomainWriterPart(writer, view.PartsAt(index)) {
			ast_domain.PutDirectWriter(writer)
			return nil, fmt.Errorf("%w: unknown writer part type %d in %q", errCorruptAST, view.PartsAt(index).Type(), view.NamePinned())
		}
	}
	return writer, nil
}

// appendDomainWriterPart appends one encoded part to a writer.
//
// Takes writer (*ast_domain.DirectWriter) which receives the part.
// Takes part (template_ast_pwk.WriterPartView) which is the part.
//
// Returns bool which is false when the part type is one that cannot be stored.
func appendDomainWriterPart(writer *ast_domain.DirectWriter, part template_ast_pwk.WriterPartView) bool {
	switch ast_domain.WriterPartType(part.Type()) {
	case ast_domain.WriterPartString:
		writer.AppendString(part.StringValuePinned())
	case ast_domain.WriterPartEscapeString:
		writer.AppendEscapeString(part.StringValuePinned())
	case ast_domain.WriterPartFNVString:
		writer.AppendFNVString(part.StringValuePinned())
	case ast_domain.WriterPartInt:
		writer.AppendInt(part.IntegerValue())
	case ast_domain.WriterPartUint:
		writer.AppendUint(part.UnsignedIntegerValue())
	case ast_domain.WriterPartFloat:
		writer.AppendFloat(part.FloatValue())
	case ast_domain.WriterPartFNVFloat:
		writer.AppendFNVFloat(part.FloatValue())
	case ast_domain.WriterPartBool:
		writer.AppendBool(part.BooleanValue())
	case ast_domain.WriterPartBytes:
		writer.AppendBytes(part.Raw())
	case ast_domain.WriterPartEscapeBytes:
		writer.AppendEscapeBytes(part.Raw())
	default:
		return false
	}
	return true
}

// directiveSlotView reads a single-instance directive slot of NodeDirectives.
//
// Takes view (template_ast_pwk.NodeDirectivesView) which holds the slots.
// Takes kind (ast_domain.DirectiveType) which is the kind of one of directiveSlots.
//
// Returns template_ast_pwk.DirectiveView which is the directive.
// Returns bool which is false when the slot is empty or the kind has no slot.
func directiveSlotView(view template_ast_pwk.NodeDirectivesView, kind ast_domain.DirectiveType) (template_ast_pwk.DirectiveView, bool) {
	switch kind {
	case ast_domain.DirectiveIf:
		return view.DirectiveIf()
	case ast_domain.DirectiveElseIf:
		return view.DirectiveElseIf()
	case ast_domain.DirectiveElse:
		return view.DirectiveElse()
	case ast_domain.DirectiveFor:
		return view.DirectiveFor()
	case ast_domain.DirectiveShow:
		return view.DirectiveShow()
	case ast_domain.DirectiveKey:
		return view.DirectiveKey()
	case ast_domain.DirectiveMemo:
		return view.DirectiveMemo()
	case ast_domain.DirectiveContext:
		return view.DirectiveContext()
	case ast_domain.DirectiveModel:
		return view.DirectiveModel()
	case ast_domain.DirectiveRef:
		return view.DirectiveReference()
	case ast_domain.DirectiveSlot:
		return view.DirectiveSlot()
	case ast_domain.DirectiveClass:
		return view.DirectiveClass()
	case ast_domain.DirectiveStyle:
		return view.DirectiveStyle()
	case ast_domain.DirectiveText:
		return view.DirectiveText()
	case ast_domain.DirectiveHTML:
		return view.DirectiveHTML()
	case ast_domain.DirectiveScaffold:
		return view.DirectiveScaffold()
	default:
		return template_ast_pwk.DirectiveView{}, false
	}
}
