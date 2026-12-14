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
	"fmt"
	"math"

	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/ast/ast_schema/template_ast_pwk"
	"piko.sh/piko/internal/pwkvalue"
	"piko.sh/safeconv"
)

// directiveSlot names one single-instance directive slot of a template node.
type directiveSlot struct {
	// name identifies the slot in error messages.
	name string

	// kind is the directive type the slot holds.
	kind ast_domain.DirectiveType
}

var (
	// directiveSlots fixes the order and diagnostic names of single-instance directive
	// slots.
	directiveSlots = [...]directiveSlot{
		{kind: ast_domain.DirectiveIf, name: "DirIf"},
		{kind: ast_domain.DirectiveElseIf, name: "DirElseIf"},
		{kind: ast_domain.DirectiveElse, name: "DirElse"},
		{kind: ast_domain.DirectiveFor, name: "DirFor"},
		{kind: ast_domain.DirectiveShow, name: "DirShow"},
		{kind: ast_domain.DirectiveKey, name: "DirKey"},
		{kind: ast_domain.DirectiveMemo, name: "DirMemo"},
		{kind: ast_domain.DirectiveContext, name: "DirContext"},
		{kind: ast_domain.DirectiveModel, name: "DirModel"},
		{kind: ast_domain.DirectiveRef, name: "DirRef"},
		{kind: ast_domain.DirectiveSlot, name: "DirSlot"},
		{kind: ast_domain.DirectiveClass, name: "DirClass"},
		{kind: ast_domain.DirectiveStyle, name: "DirStyle"},
		{kind: ast_domain.DirectiveText, name: "DirText"},
		{kind: ast_domain.DirectiveHTML, name: "DirHTML"},
		{kind: ast_domain.DirectiveScaffold, name: "DirScaffold"},
	}

	// unaryOperators maps each schema UnaryOperator, by value, to its domain operator.
	unaryOperators = [...]ast_domain.UnaryOp{
		template_ast_pwk.UnaryOperatorNOT:        ast_domain.OpNot,
		template_ast_pwk.UnaryOperatorNEGATE:     ast_domain.OpNeg,
		template_ast_pwk.UnaryOperatorADDRESS_OF: ast_domain.OpAddrOf,
		template_ast_pwk.UnaryOperatorTRUTHY:     ast_domain.OpTruthy,
	}

	// binaryOperators maps each schema BinaryOperator, by value, to its domain operator.
	binaryOperators = [...]ast_domain.BinaryOp{
		template_ast_pwk.BinaryOperatorEQUAL:            ast_domain.OpEq,
		template_ast_pwk.BinaryOperatorNOTEQUAL:         ast_domain.OpNe,
		template_ast_pwk.BinaryOperatorLOOSEEQUAL:       ast_domain.OpLooseEq,
		template_ast_pwk.BinaryOperatorLOOSENOTEQUAL:    ast_domain.OpLooseNe,
		template_ast_pwk.BinaryOperatorGREATER:          ast_domain.OpGt,
		template_ast_pwk.BinaryOperatorLESS:             ast_domain.OpLt,
		template_ast_pwk.BinaryOperatorGREATER_OR_EQUAL: ast_domain.OpGe,
		template_ast_pwk.BinaryOperatorLESS_OR_EQUAL:    ast_domain.OpLe,
		template_ast_pwk.BinaryOperatorAND:              ast_domain.OpAnd,
		template_ast_pwk.BinaryOperatorOR:               ast_domain.OpOr,
		template_ast_pwk.BinaryOperatorPLUS:             ast_domain.OpPlus,
		template_ast_pwk.BinaryOperatorMINUS:            ast_domain.OpMinus,
		template_ast_pwk.BinaryOperatorMULTIPLY:         ast_domain.OpMul,
		template_ast_pwk.BinaryOperatorDIVIDE:           ast_domain.OpDiv,
		template_ast_pwk.BinaryOperatorMODULO:           ast_domain.OpMod,
		template_ast_pwk.BinaryOperatorCOALESCE:         ast_domain.OpCoalesce,
	}
)

// templateValueBuilder builds a Periwinkle value tree for one template frame.
//
// Each builder requires exclusive use. Its values remain valid until the arena encodes or
// resets. Shared annotations and partial invocations retain their identity, while each
// use of an expression gets its own copy.
type templateValueBuilder struct {
	// annotations maps each converted domain annotation to its value.
	annotations map[*ast_domain.GoGeneratorAnnotation]*template_ast_pwk.GoGeneratorAnnotation

	// invocations maps each converted partial invocation to its value.
	invocations map[*ast_domain.PartialInvocationInfo]*template_ast_pwk.PartialInvocationInformation

	// arena hands out the records, pointers and slices of the value tree and encodes it.
	arena template_ast_pwk.TemplateASTBuilder

	// rejectNonPersisted rejects annotation fields that encoding would otherwise discard.
	rejectNonPersisted bool
}

// release drops references to the template while retaining reusable buffers.
func (b *templateValueBuilder) release() {
	clear(b.annotations)
	clear(b.invocations)
	b.rejectNonPersisted = false
}

// buildTemplateValue builds a frame root from a template and optional annotation results.
//
// A nil template encodes as an empty template.
//
// Takes template (*ast_domain.TemplateAST) which is the template to convert, or nil.
// Takes annotationDiagnostics ([]*ast_domain.Diagnostic) which are the diagnostics of an
// annotated template, or nil.
// Takes invocations ([]*ast_domain.PartialInvocationInfo) which are the partial
// invocations of an annotated template, or nil.
//
// Returns *template_ast_pwk.TemplateAST which is the root value, held by the arena.
// Returns error when the template is not a tree or holds a value the format cannot store.
func (b *templateValueBuilder) buildTemplateValue(
	template *ast_domain.TemplateAST,
	annotationDiagnostics []*ast_domain.Diagnostic,
	invocations []*ast_domain.PartialInvocationInfo,
) (*template_ast_pwk.TemplateAST, error) {
	if template == nil {
		template = &ast_domain.TemplateAST{}
	}
	if err := template.RequireTree(); err != nil {
		return nil, fmt.Errorf("serialising template AST: %w", err)
	}
	root := b.arena.NewTemplateAST()
	*root = template_ast_pwk.TemplateAST{
		SourcePath:            template.SourcePath,
		Tidied:                template.Tidied,
		SourceSize:            template.SourceSize,
		Metadata:              template.Metadata,
		RootNodes:             nil,
		Diagnostics:           nil,
		AnnotationDiagnostics: nil,
		Invocations:           nil,
		ExpiresAtUnixNano:     0,
	}
	if template.ExpiresAtUnixNano != nil {
		root.ExpiresAtUnixNano = *template.ExpiresAtUnixNano
	}
	var err error
	if root.RootNodes, err = b.buildNodes(template.RootNodes); err != nil {
		return nil, fmt.Errorf("building template AST root nodes: %w", err)
	}
	if root.Diagnostics, err = b.buildDiagnostics(template.Diagnostics); err != nil {
		return nil, fmt.Errorf("building template AST diagnostics: %w", err)
	}
	if root.AnnotationDiagnostics, err = b.buildDiagnostics(annotationDiagnostics); err != nil {
		return nil, fmt.Errorf("building the diagnostics: %w", err)
	}
	if root.Invocations, err = b.buildInvocationList(invocations); err != nil {
		return nil, fmt.Errorf("building the invocations: %w", err)
	}
	return root, nil
}

// buildInvocationList converts the partial invocations of an annotated template, skipping
// nil entries.
//
// Takes invocations ([]*ast_domain.PartialInvocationInfo) which are the invocations.
//
// Returns []*template_ast_pwk.PartialInvocationInformation which holds the values, or nil.
// Returns error when an invocation cannot be converted.
func (b *templateValueBuilder) buildInvocationList(invocations []*ast_domain.PartialInvocationInfo) ([]*template_ast_pwk.PartialInvocationInformation, error) {
	if len(invocations) == 0 {
		return nil, nil
	}
	values := b.arena.MakePartialInvocationInformationPointers(len(invocations))
	count := 0
	for _, invocation := range invocations {
		if invocation == nil {
			continue
		}
		value, err := b.buildInvocation(invocation)
		if err != nil {
			return nil, err
		}
		values[count] = value
		count++
	}
	return values[:count:count], nil
}

// buildDiagnostics converts diagnostics, skipping nil entries.
//
// Takes diagnostics ([]*ast_domain.Diagnostic) which are the diagnostics.
//
// Returns []template_ast_pwk.Diagnostic which holds the values, or nil.
// Returns error when a Data value cannot be stored as a dynamic value.
func (b *templateValueBuilder) buildDiagnostics(diagnostics []*ast_domain.Diagnostic) ([]template_ast_pwk.Diagnostic, error) {
	if len(diagnostics) == 0 {
		return nil, nil
	}
	values := b.arena.MakeDiagnostics(len(diagnostics))
	count := 0
	for _, diagnostic := range diagnostics {
		if diagnostic == nil {
			continue
		}
		if err := b.buildDiagnostic(&values[count], diagnostic); err != nil {
			return nil, err
		}
		count++
	}
	return values[:count:count], nil
}

// buildDiagnostic copies a diagnostic into value and converts its Data to a dynamic
// value.
//
// Takes value (*template_ast_pwk.Diagnostic) which receives the diagnostic.
// Takes diagnostic (*ast_domain.Diagnostic) which is the diagnostic.
//
// Returns error when a Data value cannot be stored as a dynamic value.
func (b *templateValueBuilder) buildDiagnostic(value *template_ast_pwk.Diagnostic, diagnostic *ast_domain.Diagnostic) error {
	*value = template_ast_pwk.Diagnostic{
		Message:            diagnostic.Message,
		Severity:           template_ast_pwk.Severity(safeconv.IntToUint8(int(diagnostic.Severity))),
		Location:           buildLocation(diagnostic.Location),
		Expression:         diagnostic.Expression,
		SourcePath:         diagnostic.SourcePath,
		Code:               diagnostic.Code,
		SourceLength:       safeconv.IntToInt32(diagnostic.SourceLength),
		RelatedInformation: nil,
		Data:               nil,
	}
	if len(diagnostic.RelatedInfo) > 0 {
		value.RelatedInformation = b.arena.MakeDiagnosticRelatedInformations(len(diagnostic.RelatedInfo))
		for index, related := range diagnostic.RelatedInfo {
			value.RelatedInformation[index] = template_ast_pwk.DiagnosticRelatedInformation{Message: related.Message, Location: buildLocation(related.Location)}
		}
	}
	if len(diagnostic.Data) > 0 {
		data, err := pwkvalue.FromMap(diagnostic.Data)
		if err != nil {
			return fmt.Errorf("encoding diagnostic data: %w", err)
		}
		value.Data = data
	}
	return nil
}

// buildNodes converts a list of template nodes, skipping nil entries.
//
// Takes nodes ([]*ast_domain.TemplateNode) which are the nodes.
//
// Returns []template_ast_pwk.TemplateNode which holds the values, or nil.
// Returns error when a node cannot be converted.
func (b *templateValueBuilder) buildNodes(nodes []*ast_domain.TemplateNode) ([]template_ast_pwk.TemplateNode, error) {
	if len(nodes) == 0 {
		return nil, nil
	}
	values := b.arena.MakeTemplateNodes(len(nodes))
	count := 0
	for _, node := range nodes {
		if node == nil {
			continue
		}
		if err := b.buildNode(&values[count], node); err != nil {
			return nil, err
		}
		count++
	}
	return values[:count:count], nil
}

// buildNode converts one template node and its subtree into value.
//
// Takes value (*template_ast_pwk.TemplateNode) which receives the node.
// Takes node (*ast_domain.TemplateNode) which is the node.
//
// Returns error when a nested value cannot be converted.
func (b *templateValueBuilder) buildNode(value *template_ast_pwk.TemplateNode, node *ast_domain.TemplateNode) error {
	*value = template_ast_pwk.TemplateNode{
		NodeType:           template_ast_pwk.NodeType(safeconv.IntToUint8(int(node.NodeType))),
		TagName:            node.TagName,
		Location:           buildLocation(node.Location),
		TextContent:        node.TextContent,
		InnerHTML:          node.InnerHTML,
		IsContentEditable:  node.IsContentEditable,
		NodeRange:          buildRange(node.NodeRange),
		OpeningTagRange:    buildRange(node.OpeningTagRange),
		ClosingTagRange:    buildRange(node.ClosingTagRange),
		Attributes:         b.buildAttributes(node.Attributes),
		PreferredFormat:    template_ast_pwk.FormatHint(node.PreferredFormat),
		PrerenderedHTML:    node.PrerenderedHTML,
		PreserveWhitespace: node.PreserveWhitespace,
		Directives:         nil,
		Key:                nil,
		GoAnnotations:      nil,
		RuntimeAnnotations: nil,
		TextContentWriter:  nil,
		RichText:           nil,
		DynamicAttributes:  nil,
		Diagnostics:        nil,
		Children:           nil,
		AttributeWriters:   nil,
	}
	if node.RuntimeAnnotations != nil {
		value.RuntimeAnnotations = b.arena.NewRuntimeAnnotation()
		value.RuntimeAnnotations.NeedsCSRF = node.RuntimeAnnotations.NeedsCSRF
	}
	var err error
	if value.RichText, err = b.buildTextParts(node.RichText()); err != nil {
		return fmt.Errorf("building RichText: %w", err)
	}
	if value.DynamicAttributes, err = b.buildDynamicAttributes(node.DynamicAttributes()); err != nil {
		return fmt.Errorf("building DynamicAttributes: %w", err)
	}
	if value.Diagnostics, err = b.buildDiagnostics(node.Diagnostics()); err != nil {
		return fmt.Errorf("building Diagnostics: %w", err)
	}
	if value.Children, err = b.buildNodes(node.Children); err != nil {
		return err
	}
	if value.Directives, err = b.buildNodeDirectives(node); err != nil {
		return err
	}
	if value.Key, err = b.buildExpression(node.Key); err != nil {
		return fmt.Errorf("building Key: %w", err)
	}
	if value.GoAnnotations, err = b.buildAnnotation(node.GoAnnotations); err != nil {
		return fmt.Errorf("building GoAnnotations: %w", err)
	}
	if value.TextContentWriter, err = b.buildWriter(node.TextContentWriter); err != nil {
		return err
	}
	if value.AttributeWriters, err = b.buildWriterList(node.AttributeWriters); err != nil {
		return err
	}
	return nil
}

// buildAttributes converts static HTML attributes.
//
// Takes attributes ([]ast_domain.HTMLAttribute) which are the attributes.
//
// Returns []template_ast_pwk.HTMLAttribute which holds the values, or nil.
func (b *templateValueBuilder) buildAttributes(attributes []ast_domain.HTMLAttribute) []template_ast_pwk.HTMLAttribute {
	if len(attributes) == 0 {
		return nil
	}
	values := b.arena.MakeHTMLAttributes(len(attributes))
	for index := range attributes {
		attribute := &attributes[index]
		values[index] = template_ast_pwk.HTMLAttribute{
			Name:           attribute.Name,
			Value:          attribute.Value,
			Location:       buildLocation(attribute.Location),
			NameLocation:   buildLocation(attribute.NameLocation),
			AttributeRange: buildRange(attribute.AttributeRange),
		}
	}
	return values
}

// buildTextParts converts the rich text parts of a text node.
//
// Takes parts ([]ast_domain.TextPart) which are the parts.
//
// Returns []template_ast_pwk.TextPart which holds the values, or nil.
// Returns error when an expression or annotation cannot be converted.
func (b *templateValueBuilder) buildTextParts(parts []ast_domain.TextPart) ([]template_ast_pwk.TextPart, error) {
	if len(parts) == 0 {
		return nil, nil
	}
	values := b.arena.MakeTextParts(len(parts))
	for index := range parts {
		part := &parts[index]
		value := &values[index]
		*value = template_ast_pwk.TextPart{
			IsLiteral:     part.IsLiteral,
			Literal:       part.Literal,
			RawExpression: part.RawExpression,
			Location:      buildLocation(part.Location),
			Expression:    nil,
			GoAnnotations: nil,
		}
		var err error
		if value.Expression, err = b.buildExpression(part.Expression); err != nil {
			return nil, err
		}
		if value.GoAnnotations, err = b.buildAnnotation(part.GoAnnotations); err != nil {
			return nil, err
		}
	}
	return values, nil
}

// buildDynamicAttributes converts bound attributes.
//
// Takes attributes ([]ast_domain.DynamicAttribute) which are the attributes.
//
// Returns []template_ast_pwk.DynamicAttribute which holds the values, or nil.
// Returns error when an expression or annotation cannot be converted.
func (b *templateValueBuilder) buildDynamicAttributes(attributes []ast_domain.DynamicAttribute) ([]template_ast_pwk.DynamicAttribute, error) {
	if len(attributes) == 0 {
		return nil, nil
	}
	values := b.arena.MakeDynamicAttributes(len(attributes))
	for index := range attributes {
		attribute := &attributes[index]
		value := &values[index]
		*value = template_ast_pwk.DynamicAttribute{
			Name:           attribute.Name,
			RawExpression:  attribute.RawExpression,
			Location:       buildLocation(attribute.Location),
			NameLocation:   buildLocation(attribute.NameLocation),
			AttributeRange: buildRange(attribute.AttributeRange),
			Expression:     nil,
			GoAnnotations:  nil,
		}
		var err error
		if value.Expression, err = b.buildExpression(attribute.Expression); err != nil {
			return nil, err
		}
		if value.GoAnnotations, err = b.buildAnnotation(attribute.GoAnnotations); err != nil {
			return nil, err
		}
	}
	return values, nil
}

// buildWriterList encodes a node's attribute writers.
//
// Nil and empty writers decode to nil at their original positions.
//
// Takes writers ([]*ast_domain.DirectWriter) which are the writers.
//
// Returns []template_ast_pwk.DirectWriter which holds the values, or nil.
// Returns error when a writer holds a part that cannot be stored.
func (b *templateValueBuilder) buildWriterList(writers []*ast_domain.DirectWriter) ([]template_ast_pwk.DirectWriter, error) {
	if len(writers) == 0 {
		return nil, nil
	}
	values := b.arena.MakeDirectWriters(len(writers))
	for index, writer := range writers {
		if writer == nil || writer.Len() == 0 {
			continue
		}
		if err := b.buildWriterParts(&values[index], writer); err != nil {
			return nil, err
		}
	}
	return values, nil
}

// buildWriter converts a direct writer.
//
// Takes writer (*ast_domain.DirectWriter) which is the writer, or nil.
//
// Returns *template_ast_pwk.DirectWriter which is its value, or nil when the writer is
// nil or empty.
// Returns error which wraps errUnserialisableWriterPart when a part holds an arbitrary
// value.
func (b *templateValueBuilder) buildWriter(writer *ast_domain.DirectWriter) (*template_ast_pwk.DirectWriter, error) {
	if writer == nil || writer.Len() == 0 {
		return nil, nil
	}
	value := b.arena.NewDirectWriter()
	if err := b.buildWriterParts(value, writer); err != nil {
		return nil, err
	}
	return value, nil
}

// buildWriterParts encodes the name and parts of a non-empty direct writer.
//
// Nil parts are skipped. Arbitrary Go values cannot be stored.
//
// Takes value (*template_ast_pwk.DirectWriter) which receives the writer.
// Takes writer (*ast_domain.DirectWriter) which is the writer.
//
// Returns error which wraps errUnserialisableWriterPart when a part holds an arbitrary
// value.
func (b *templateValueBuilder) buildWriterParts(value *template_ast_pwk.DirectWriter, writer *ast_domain.DirectWriter) error {
	parts := b.arena.MakeWriterParts(writer.Len())
	count := 0
	for index := range writer.Len() {
		part := writer.Part(index)
		if part == nil {
			continue
		}
		partValue := &parts[count]
		*partValue = template_ast_pwk.WriterPart{
			Type:                 template_ast_pwk.WriterPartType(part.Type),
			BooleanValue:         part.BoolValue,
			StringValue:          "",
			Raw:                  nil,
			IntegerValue:         0,
			UnsignedIntegerValue: 0,
			FloatValue:           0,
		}
		switch part.Type {
		case ast_domain.WriterPartString, ast_domain.WriterPartEscapeString, ast_domain.WriterPartFNVString:
			partValue.StringValue = part.StringValue
		case ast_domain.WriterPartBytes, ast_domain.WriterPartEscapeBytes:
			partValue.Raw = part.BytesValue
		case ast_domain.WriterPartAny, ast_domain.WriterPartFNVAny:
			return fmt.Errorf("encoding writer %q part %d of type %d: %w", writer.Name, index, part.Type, errUnserialisableWriterPart)
		case ast_domain.WriterPartInt:
			partValue.IntegerValue = safeconv.Uint64ToInt64Reinterpret(part.NumValue)
		case ast_domain.WriterPartUint:
			partValue.UnsignedIntegerValue = part.NumValue
		case ast_domain.WriterPartFloat, ast_domain.WriterPartFNVFloat:
			partValue.FloatValue = math.Float64frombits(part.NumValue)
		case ast_domain.WriterPartBool:
		default:
			return fmt.Errorf("encoding writer %q part %d of type %d: %w", writer.Name, index, part.Type, errUnknownWriterPartType)
		}
		count++
	}
	*value = template_ast_pwk.DirectWriter{Name: writer.Name, Parts: parts[:count:count]}
	return nil
}

// buildNodeDirectives encodes a node's directives in deterministic order.
//
// Takes node (*ast_domain.TemplateNode) which is the node.
//
// Returns *template_ast_pwk.NodeDirectives which holds the directives, or nil when the
// node has none.
// Returns error when a directive cannot be converted.
func (b *templateValueBuilder) buildNodeDirectives(node *ast_domain.TemplateNode) (*template_ast_pwk.NodeDirectives, error) {
	var directives template_ast_pwk.NodeDirectives
	present := false
	for _, slot := range directiveSlots {
		directive := node.GetDirective(slot.kind)
		if directive == nil {
			continue
		}
		field := directiveSlotField(&directives, slot.kind)
		if field == nil {
			return nil, fmt.Errorf("%s has no slot field", slot.name)
		}
		value := b.arena.NewDirective()
		if err := b.buildDirective(value, directive); err != nil {
			return nil, fmt.Errorf("building %s: %w", slot.name, err)
		}
		*field = value
		present = true
	}
	var err error
	if directives.All, err = b.buildDirectiveList(node.Directives()); err != nil {
		return nil, fmt.Errorf("building Directives: %w", err)
	}
	if directives.OnEvents, err = buildEventEntries(b, node.OnEvents(), b.arena.MakeOnEventEntries, newOnEventEntry); err != nil {
		return nil, fmt.Errorf("building OnEvents: %w", err)
	}
	if directives.CustomEvents, err = buildEventEntries(b, node.CustomEvents(), b.arena.MakeCustomEventEntries, newCustomEventEntry); err != nil {
		return nil, fmt.Errorf("building CustomEvents: %w", err)
	}
	if directives.Binds, err = b.buildBindEntries(node.Binds()); err != nil {
		return nil, fmt.Errorf("building Binds: %w", err)
	}
	if directives.TimelineDirectives, err = b.buildBindEntries(node.TimelineDirectives()); err != nil {
		return nil, fmt.Errorf("building TimelineDirectives: %w", err)
	}
	if !present && directives.All == nil && directives.OnEvents == nil && directives.CustomEvents == nil &&
		directives.Binds == nil && directives.TimelineDirectives == nil {
		return nil, nil
	}
	value := b.arena.NewNodeDirectives()
	*value = directives
	return value, nil
}

// buildBindEntries converts a bind or timeline map into entries.
//
// The encoder sorts the entries by attribute name.
//
// Takes binds (map[string]*ast_domain.Directive) which maps attribute names to
// directives.
//
// Returns []template_ast_pwk.BindEntry which holds the entries, or nil for an empty map.
// Returns error when a directive cannot be converted.
func (b *templateValueBuilder) buildBindEntries(binds map[string]*ast_domain.Directive) ([]template_ast_pwk.BindEntry, error) {
	if len(binds) == 0 {
		return nil, nil
	}
	entries := b.arena.MakeBindEntries(len(binds))
	index := 0
	for attributeName, directive := range binds {
		entry := &entries[index]
		index++
		entry.AttributeName = attributeName
		if directive == nil {
			continue
		}
		value := b.arena.NewDirective()
		if err := b.buildDirective(value, directive); err != nil {
			return nil, fmt.Errorf("attribute %q: %w", attributeName, err)
		}
		entry.Directive = value
	}
	return entries, nil
}

// buildDirectiveList converts a list of directives.
//
// Takes directives ([]ast_domain.Directive) which are the directives.
//
// Returns []template_ast_pwk.Directive which holds the values, or nil.
// Returns error when a directive cannot be converted.
func (b *templateValueBuilder) buildDirectiveList(directives []ast_domain.Directive) ([]template_ast_pwk.Directive, error) {
	if len(directives) == 0 {
		return nil, nil
	}
	values := b.arena.MakeDirectives(len(directives))
	for index := range directives {
		if err := b.buildDirective(&values[index], &directives[index]); err != nil {
			return nil, err
		}
	}
	return values, nil
}

// buildDirective encodes a directive using the shared numeric order of directive types.
//
// Takes value (*template_ast_pwk.Directive) which receives the directive.
// Takes directive (*ast_domain.Directive) which is the directive.
//
// Returns error when an expression or annotation cannot be converted.
func (b *templateValueBuilder) buildDirective(value *template_ast_pwk.Directive, directive *ast_domain.Directive) error {
	*value = template_ast_pwk.Directive{
		Type:           template_ast_pwk.DirectiveType(safeconv.IntToUint16(int(directive.Type))),
		Argument:       directive.Arg,
		Modifier:       directive.Modifier,
		RawExpression:  directive.RawExpression,
		Location:       buildLocation(directive.Location),
		NameLocation:   buildLocation(directive.NameLocation),
		AttributeRange: buildRange(directive.AttributeRange),
		EventModifiers: directive.EventModifiers,
		IsStaticEvent:  directive.IsStaticEvent,
		ChainID:        directive.ChainID,
		Expression:     nil,
		ChainKey:       nil,
		GoAnnotations:  nil,
	}
	var err error
	if value.Expression, err = b.buildExpression(directive.Expression); err != nil {
		return err
	}
	if value.ChainKey, err = b.buildExpression(directive.ChainKey); err != nil {
		return err
	}
	if value.GoAnnotations, err = b.buildAnnotation(directive.GoAnnotations); err != nil {
		return err
	}
	return nil
}

// buildLocation converts a source location.
//
// Takes location (ast_domain.Location) which is the location.
//
// Returns template_ast_pwk.Location which is its value.
func buildLocation(location ast_domain.Location) template_ast_pwk.Location {
	return template_ast_pwk.Location{Line: location.Line, Column: location.Column}
}

// buildRange converts a source range.
//
// Takes sourceRange (ast_domain.Range) which is the range.
//
// Returns template_ast_pwk.Range which is its value.
func buildRange(sourceRange ast_domain.Range) template_ast_pwk.Range {
	return template_ast_pwk.Range{Start: buildLocation(sourceRange.Start), End: buildLocation(sourceRange.End)}
}

// directiveSlotField returns the NodeDirectives field that holds a single-instance
// directive slot.
//
// Takes directives (*template_ast_pwk.NodeDirectives) which holds the slots.
// Takes kind (ast_domain.DirectiveType) which is the kind of one of directiveSlots.
//
// Returns **template_ast_pwk.Directive which addresses the field, or nil for a kind
// without a slot.
func directiveSlotField(directives *template_ast_pwk.NodeDirectives, kind ast_domain.DirectiveType) **template_ast_pwk.Directive {
	switch kind {
	case ast_domain.DirectiveIf:
		return &directives.DirectiveIf
	case ast_domain.DirectiveElseIf:
		return &directives.DirectiveElseIf
	case ast_domain.DirectiveElse:
		return &directives.DirectiveElse
	case ast_domain.DirectiveFor:
		return &directives.DirectiveFor
	case ast_domain.DirectiveShow:
		return &directives.DirectiveShow
	case ast_domain.DirectiveKey:
		return &directives.DirectiveKey
	case ast_domain.DirectiveMemo:
		return &directives.DirectiveMemo
	case ast_domain.DirectiveContext:
		return &directives.DirectiveContext
	case ast_domain.DirectiveModel:
		return &directives.DirectiveModel
	case ast_domain.DirectiveRef:
		return &directives.DirectiveReference
	case ast_domain.DirectiveSlot:
		return &directives.DirectiveSlot
	case ast_domain.DirectiveClass:
		return &directives.DirectiveClass
	case ast_domain.DirectiveStyle:
		return &directives.DirectiveStyle
	case ast_domain.DirectiveText:
		return &directives.DirectiveText
	case ast_domain.DirectiveHTML:
		return &directives.DirectiveHTML
	case ast_domain.DirectiveScaffold:
		return &directives.DirectiveScaffold
	default:
		return nil
	}
}

// newOnEventEntry builds an OnEvents entry.
//
// Takes eventName (string) which is the event.
// Takes handlers ([]template_ast_pwk.Directive) which are its handlers.
//
// Returns template_ast_pwk.OnEventEntry which is the entry.
func newOnEventEntry(eventName string, handlers []template_ast_pwk.Directive) template_ast_pwk.OnEventEntry {
	return template_ast_pwk.OnEventEntry{EventName: eventName, Handlers: handlers}
}

// newCustomEventEntry builds a CustomEvents entry.
//
// Takes eventName (string) which is the event.
// Takes handlers ([]template_ast_pwk.Directive) which are its handlers.
//
// Returns template_ast_pwk.CustomEventEntry which is the entry.
func newCustomEventEntry(eventName string, handlers []template_ast_pwk.Directive) template_ast_pwk.CustomEventEntry {
	return template_ast_pwk.CustomEventEntry{EventName: eventName, Handlers: handlers}
}

// buildEventEntries converts an event handler map into entries.
//
// The encoder sorts the entries by event name.
//
// Takes builder (*templateValueBuilder) which converts the handlers.
// Takes events (map[string][]ast_domain.Directive) which maps events to handlers.
// Takes makeEntries (func(int) []Entry) which takes the entry slice from the arena.
// Takes newEntry (func(string, []template_ast_pwk.Directive) Entry) which builds one
// entry.
//
// Returns []Entry which holds the entries, or nil for an empty map.
// Returns error when a handler cannot be converted.
func buildEventEntries[Entry any](
	builder *templateValueBuilder,
	events map[string][]ast_domain.Directive,
	makeEntries func(int) []Entry,
	newEntry func(string, []template_ast_pwk.Directive) Entry,
) ([]Entry, error) {
	if len(events) == 0 {
		return nil, nil
	}
	entries := makeEntries(len(events))
	index := 0
	for eventName, directives := range events {
		handlers, err := builder.buildDirectiveList(directives)
		if err != nil {
			return nil, fmt.Errorf("event %q: %w", eventName, err)
		}
		entries[index] = newEntry(eventName, handlers)
		index++
	}
	return entries, nil
}
