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

package ast_domain

import (
	"cmp"
	"context"
	"crypto/sha256"
	"fmt"
	goast "go/ast"
	"go/token"
	"maps"
	"slices"
	"strings"

	"piko.sh/piko/internal/logger/logger_domain"
)

const (
	// dumpIndentUnit is the indent string for each nesting level when dumping.
	dumpIndentUnit = "  "

	// prerenderedDigestBytes sets the length of the SHA-256 prefix shown in a node dump.
	prerenderedDigestBytes = 4
)

// DumpAST returns a debugging dump wrapped in a block comment with embedded comment
// terminators escaped.
//
// Takes tree (*TemplateAST) which is the parsed template tree to format; it is not
// changed.
//
// Returns string which contains the formatted AST wrapped in comment markers.
func DumpAST(ctx context.Context, tree *TemplateAST) string {
	if tree == nil {
		return "/* AST is nil */\n"
	}
	var body strings.Builder
	for _, node := range tree.RootNodes {
		dumpNode(ctx, &body, node, 0)
	}
	return "/*\n--- BEGIN AST DUMP ---\n\n" + escapeCommentTerminators(body.String()) + "\n--- END AST DUMP ---\n*/"
}

// SortAttributesByName orders the static and dynamic attributes of every element in a
// tree by name, the order DumpAST lists them in, so output built from the tree does not
// depend on the order the author wrote them in.
//
// Takes tree (*TemplateAST) which is sorted in place; a nil tree is left alone.
func SortAttributesByName(tree *TemplateAST) {
	tree.Walk(func(node *TemplateNode) bool {
		if node.NodeType == NodeElement {
			slices.SortFunc(node.Attributes, compareAttributeNames)
			slices.SortFunc(node.DynamicAttributes(), compareDynamicAttributeNames)
		}
		return true
	})
}

// dumpNode writes a formatted view of a template node to the builder.
//
// Takes builder (*strings.Builder) which receives the output.
// Takes node (*TemplateNode) which is the node to format.
// Takes indent (int) which sets the indentation level.
func dumpNode(ctx context.Context, builder *strings.Builder, node *TemplateNode, indent int) {
	if node == nil {
		return
	}

	switch node.NodeType {
	case NodeElement:
		dumpElementNode(ctx, builder, node, indent)
	case NodeFragment:
		dumpFragmentNode(ctx, builder, node, indent)
	case NodeText:
		dumpTextNode(builder, node, indent)
	case NodeComment:
		dumpCommentNode(builder, node, indent)
	default:
		_, l := logger_domain.From(ctx, log)
		l.Warn(ctx, "Unknown node type in AST dump",
			logger_domain.Int("node_type", int(node.NodeType)),
			logger_domain.String("tag_name", node.TagName))
	}
}

// dumpElementNode writes an element node to the builder in XML-like format.
//
// Takes builder (*strings.Builder) which receives the formatted output.
// Takes node (*TemplateNode) which is the element to format.
// Takes indent (int) which sets the indentation level.
func dumpElementNode(ctx context.Context, builder *strings.Builder, node *TemplateNode, indent int) {
	prefix := strings.Repeat(dumpIndentUnit, indent)
	nodePackageAlias := getNodePackageAlias(node)

	_, _ = fmt.Fprintf(builder, "%s<%s", prefix, node.TagName)
	dumpAttributes(builder, node)
	dumpDynamicAttributes(builder, node, nodePackageAlias)
	dumpDirectives(builder, node, nodePackageAlias)
	dumpEvents(builder, node, nodePackageAlias)
	dumpAnnotations(builder, node)
	dumpHoisted(builder, node)

	if len(node.Children) == 0 {
		builder.WriteString(" />\n")
	} else {
		builder.WriteString(">\n")
		for _, child := range node.Children {
			dumpNode(ctx, builder, child, indent+1)
		}
		_, _ = fmt.Fprintf(builder, "%s</%s>\n", prefix, node.TagName)
	}
}

// dumpFragmentNode writes an XML-like view of a fragment node to the builder.
//
// Takes builder (*strings.Builder) which receives the formatted output.
// Takes node (*TemplateNode) which is the fragment node to format.
// Takes indent (int) which sets the indentation level.
func dumpFragmentNode(ctx context.Context, builder *strings.Builder, node *TemplateNode, indent int) {
	prefix := strings.Repeat(dumpIndentUnit, indent)
	_, _ = fmt.Fprintf(builder, "%s<Fragment", prefix)

	if node.GoAnnotations != nil {
		ann := node.GoAnnotations
		builder.WriteString(" [ANNOTATIONS:")
		if ann.OriginalPackageAlias != nil {
			_, _ = fmt.Fprintf(builder, " OriginPackage: %s", *ann.OriginalPackageAlias)
		}
		if ann.PartialInfo != nil {
			partialInfo := ann.PartialInfo
			_, _ = fmt.Fprintf(builder, " PARTIAL InvKey: %s Package: %s InvPackage: %s", partialInfo.InvocationKey, partialInfo.PartialPackageName, partialInfo.InvokerPackageAlias)
		}
		builder.WriteString("]")
	}
	dumpHoisted(builder, node)

	if len(node.Children) == 0 {
		builder.WriteString(" />\n")
	} else {
		builder.WriteString(">\n")
		for _, child := range node.Children {
			dumpNode(ctx, builder, child, indent+1)
		}
		_, _ = fmt.Fprintf(builder, "%s</Fragment>\n", prefix)
	}
}

// dumpTextNode writes a text node to the string builder in a readable format.
//
// Takes builder (*strings.Builder) which receives the formatted output.
// Takes node (*TemplateNode) which is the text node to format.
// Takes indent (int) which sets the indentation level.
func dumpTextNode(builder *strings.Builder, node *TemplateNode, indent int) {
	prefix := strings.Repeat(dumpIndentUnit, indent)

	if len(node.RichText()) > 0 {
		_, _ = fmt.Fprintf(builder, "%s<RichText>\n", prefix)
		for _, part := range node.RichText() {
			if part.IsLiteral {
				_, _ = fmt.Fprintf(builder, "%s  \"%s\"\n", prefix, escapeString(part.Literal))
			} else {
				_, _ = fmt.Fprintf(builder, "%s  {{ %s }}\n", prefix, part.Expression.String())
			}
		}
		_, _ = fmt.Fprintf(builder, "%s</RichText>\n", prefix)
		return
	}

	trimmed := strings.TrimSpace(node.TextContent)
	if trimmed != "" || node.IsHoisted || node.PrerenderedHTML != nil {
		_, _ = fmt.Fprintf(builder, "%s\"%s\"", prefix, escapeString(trimmed))
		dumpHoisted(builder, node)
		builder.WriteString("\n")
	}
}

// dumpCommentNode writes an HTML comment node to the string builder.
//
// Takes builder (*strings.Builder) which receives the formatted output.
// Takes node (*TemplateNode) which contains the comment text to write.
// Takes indent (int) which sets the indentation level.
func dumpCommentNode(builder *strings.Builder, node *TemplateNode, indent int) {
	prefix := strings.Repeat(dumpIndentUnit, indent)
	_, _ = fmt.Fprintf(builder, "%s<!-- %s -->", prefix, escapeString(node.TextContent))
	dumpHoisted(builder, node)
	builder.WriteString("\n")
}

// getNodePackageAlias returns the package alias from the node's annotations.
//
// Takes node (*TemplateNode) which is the template node to check.
//
// Returns string which is the package alias, or empty if none is set.
func getNodePackageAlias(node *TemplateNode) string {
	if node.GoAnnotations != nil && node.GoAnnotations.OriginalPackageAlias != nil {
		return *node.GoAnnotations.OriginalPackageAlias
	}
	return ""
}

// dumpAttributes writes the node's attributes to the string builder in sorted order by
// name, leaving the node's own attribute order unchanged.
//
// Takes builder (*strings.Builder) which receives the formatted attribute output.
// Takes node (*TemplateNode) which provides the attributes to write.
func dumpAttributes(builder *strings.Builder, node *TemplateNode) {
	attrs := slices.Clone(node.Attributes)
	slices.SortFunc(attrs, compareAttributeNames)
	for i := range attrs {
		_, _ = fmt.Fprintf(builder, " %s=\"%s\"", attrs[i].Name, escapeString(attrs[i].Value))
	}
}

// dumpDynamicAttributes writes the dynamic attributes of a template node to the string
// builder in sorted order, leaving the node's own attribute order unchanged.
//
// Takes builder (*strings.Builder) which receives the formatted output.
// Takes node (*TemplateNode) which provides the dynamic attributes to write.
// Takes nodePackageAlias (string) which is the package alias used to filter origin notes
// that match the owning package from the output.
func dumpDynamicAttributes(builder *strings.Builder, node *TemplateNode, nodePackageAlias string) {
	dynAttrs := slices.Clone(node.DynamicAttributes())
	slices.SortFunc(dynAttrs, compareDynamicAttributeNames)

	for i := range dynAttrs {
		attr := &dynAttrs[i]
		var details []string
		if attr.Expression != nil {
			details = append(details, fmt.Sprintf("P: %s", attr.Expression.String()))
		}

		if node.GoAnnotations != nil && node.GoAnnotations.DynamicAttributeOrigins != nil {
			if origin, ok := node.GoAnnotations.DynamicAttributeOrigins[attr.Name]; ok && origin != nodePackageAlias {
				details = append(details, fmt.Sprintf("OriginPackage: %s", origin))
			}
		}

		detailsString := ""
		if len(details) > 0 {
			detailsString = fmt.Sprintf(" {%s}", strings.Join(details, ", "))
		}

		_, _ = fmt.Fprintf(builder, " :%s=\"%s\"%s", attr.Name, escapeString(attr.RawExpression), detailsString)
	}
}

// dumpDirectives writes all directives from a template node to a string builder in a
// format that is easy to read.
//
// Takes builder (*strings.Builder) which receives the formatted output.
// Takes node (*TemplateNode) which holds the directives to write.
// Takes nodePackageAlias (string) which excludes directives with the owning package alias
// from the detailed output.
func dumpDirectives(builder *strings.Builder, node *TemplateNode, nodePackageAlias string) {
	dumpDirective := func(d *Directive, name string) {
		if d == nil {
			return
		}

		var details []string
		if d.Expression != nil {
			details = append(details, d.Expression.String())
		} else if d.RawExpression != "" {
			details = append(details, d.RawExpression)
		}

		if d.GoAnnotations != nil && d.GoAnnotations.OriginalPackageAlias != nil && *d.GoAnnotations.OriginalPackageAlias != nodePackageAlias {
			details = append(details, fmt.Sprintf("OriginPackage: %s", *d.GoAnnotations.OriginalPackageAlias))
		}

		detailsString := ""
		if len(details) > 0 {
			detailsString = fmt.Sprintf(": %s", strings.Join(details, ", "))
		}

		_, _ = fmt.Fprintf(builder, " [%s%s]", name, detailsString)
	}

	dumpDirective(node.GetDirective(DirectiveIf), "p-if")
	dumpDirective(node.GetDirective(DirectiveElseIf), "p-else-if")
	dumpDirective(node.GetDirective(DirectiveElse), "p-else")
	dumpDirective(node.GetDirective(DirectiveFor), "p-for")
	dumpDirective(node.GetDirective(DirectiveShow), "p-show")
	dumpDirective(node.GetDirective(DirectiveText), "p-text")
	dumpDirective(node.GetDirective(DirectiveHTML), "p-html")
	dumpDirective(node.GetDirective(DirectiveClass), "p-class")
	dumpDirective(node.GetDirective(DirectiveStyle), "p-style")
	dumpDirective(node.GetDirective(DirectiveModel), "p-model")
	dumpDirective(node.GetDirective(DirectiveRef), "p-ref")
	dumpDirective(node.GetDirective(DirectiveMemo), "p-memo")
	dumpDirective(node.GetDirective(DirectiveSlot), "p-slot")
	dumpDirective(node.GetDirective(DirectiveKey), "p-key")
	dumpDirective(node.GetDirective(DirectiveContext), "p-context")
	dumpDirective(node.GetDirective(DirectiveScaffold), "p-scaffold")

	for _, arg := range slices.Sorted(maps.Keys(node.TimelineDirectives())) {
		dumpDirective(node.TimelineDirectives()[arg], "p-timeline:"+arg)
	}
}

// dumpEvents writes event details to the string builder.
//
// When the node has no events, returns without writing anything.
//
// Takes builder (*strings.Builder) which receives the output.
// Takes node (*TemplateNode) which provides the events to write.
// Takes nodePackageAlias (string) which specifies the package alias for nodes.
func dumpEvents(builder *strings.Builder, node *TemplateNode, nodePackageAlias string) {
	if len(node.OnEvents()) == 0 && len(node.CustomEvents()) == 0 {
		return
	}

	builder.WriteString(" [Events:")
	eventKeys := collectEventKeys(node)

	for _, key := range eventKeys {
		prefix, event, _ := strings.Cut(key, ":")
		dirs := getDirectivesForEvent(node, prefix, event)
		writeEventDirectives(builder, dirs, prefix, event, nodePackageAlias)
	}
	builder.WriteString("]")
}

// collectEventKeys gathers all event keys from a node's event maps and sorts them.
//
// Takes node (*TemplateNode) which holds the OnEvents and CustomEvents maps.
//
// Returns []string which holds sorted keys with "on:" or "event:" prefixes.
func collectEventKeys(node *TemplateNode) []string {
	eventKeys := make([]string, 0, len(node.OnEvents())+len(node.CustomEvents()))
	for k := range node.OnEvents() {
		eventKeys = append(eventKeys, "on:"+k)
	}
	for k := range node.CustomEvents() {
		eventKeys = append(eventKeys, "event:"+k)
	}
	slices.Sort(eventKeys)
	return eventKeys
}

// getDirectivesForEvent returns the directives for a given event.
//
// Takes node (*TemplateNode) which holds the template's event handlers.
// Takes prefix (string) which specifies the event type ("on" for standard events, or
// other values for custom events).
// Takes event (string) which is the event name to look up.
//
// Returns []Directive which contains the matching directives for the event.
func getDirectivesForEvent(node *TemplateNode, prefix, event string) []Directive {
	if prefix == "on" {
		return node.OnEvents()[event]
	}
	return node.CustomEvents()[event]
}

// writeEventDirectives writes formatted directives to a string builder.
//
// Takes builder (*strings.Builder) which receives the formatted output.
// Takes dirs ([]Directive) which contains the directives to write.
// Takes prefix (string) which specifies the directive prefix.
// Takes event (string) which specifies the event name.
// Takes nodePackageAlias (string) which provides the package alias for nodes.
func writeEventDirectives(builder *strings.Builder, dirs []Directive, prefix, event, nodePackageAlias string) {
	for i := range dirs {
		d := &dirs[i]
		detailsString := formatDirectiveDetails(d, nodePackageAlias)
		_, _ = fmt.Fprintf(builder, " p-%s:%s.%s=\"%s\"%s", prefix, event, d.Modifier, escapeString(d.RawExpression), detailsString)
	}
}

// formatDirectiveDetails builds a details string for a directive.
//
// Takes d (*Directive) which is the directive to format.
// Takes nodePackageAlias (string) which is the package alias for the current node.
//
// Returns string which contains the formatted details, or an empty string if there are no
// details to show.
func formatDirectiveDetails(d *Directive, nodePackageAlias string) string {
	var detailParts []string
	if d.Expression != nil {
		detailParts = append(detailParts, fmt.Sprintf("P: %s", d.Expression.String()))
	}
	if hasNonLocalPackageOrigin(d, nodePackageAlias) {
		detailParts = append(detailParts, fmt.Sprintf("OriginPackage: %s", *d.GoAnnotations.OriginalPackageAlias))
	}
	if len(detailParts) == 0 {
		return ""
	}
	return fmt.Sprintf(" {%s}", strings.Join(detailParts, ", "))
}

// hasNonLocalPackageOrigin checks whether a directive came from a different package.
//
// Takes d (*Directive) which is the directive to check.
// Takes nodePackageAlias (string) which is the local package alias to compare against.
//
// Returns bool which is true if the directive came from another package.
func hasNonLocalPackageOrigin(d *Directive, nodePackageAlias string) bool {
	return d.GoAnnotations != nil &&
		d.GoAnnotations.OriginalPackageAlias != nil &&
		*d.GoAnnotations.OriginalPackageAlias != nodePackageAlias
}

// dumpAnnotations writes Go annotations from a template node to a string builder in a
// format that is easy to read when debugging.
//
// Takes builder (*strings.Builder) which receives the formatted output.
// Takes node (*TemplateNode) which holds the annotations to write.
func dumpAnnotations(builder *strings.Builder, node *TemplateNode) {
	if node.GoAnnotations == nil {
		return
	}

	ann := node.GoAnnotations
	builder.WriteString(" [ANNOTATIONS:")

	if ann.OriginalPackageAlias != nil {
		_, _ = fmt.Fprintf(builder, " OriginPackage: %s", *ann.OriginalPackageAlias)
	}
	if ann.OriginalSourcePath != nil {
		_, _ = fmt.Fprintf(builder, " OriginPath: %s", *ann.OriginalSourcePath)
	}
	if ann.GeneratedSourcePath != nil {
		_, _ = fmt.Fprintf(builder, " GenPath: %s", *ann.GeneratedSourcePath)
	}
	if ann.PartialInfo != nil {
		partialInfo := ann.PartialInfo
		_, _ = fmt.Fprintf(builder, " PARTIAL InvKey: %s Package: %s InvPackage: %s", partialInfo.InvocationKey, partialInfo.PartialPackageName, partialInfo.InvokerPackageAlias)
	}
	if ann.ParentTypeName != nil {
		_, _ = fmt.Fprintf(builder, " ParentType: %s", *ann.ParentTypeName)
	}
	if ann.FieldTag != nil {
		_, _ = fmt.Fprintf(builder, " Tag: %s", *ann.FieldTag)
	}
	if ann.NeedsCSRF {
		builder.WriteString(" NeedsCSRF")
	}

	if ann.ResolvedType != nil {
		typeString := expressionToString(ann.ResolvedType.TypeExpression)
		_, _ = fmt.Fprintf(builder, " ResolvedType: %s (pkg: %s)", typeString, ann.ResolvedType.PackageAlias)
	}
	if ann.Symbol != nil {
		_, _ = fmt.Fprintf(builder, " Symbol: %s (definition @ L%d:C%d, gen @ L%d:C%d)",
			ann.Symbol.Name,
			ann.Symbol.ReferenceLocation.Line, ann.Symbol.ReferenceLocation.Column,
			ann.Symbol.DeclarationLocation.Line, ann.Symbol.DeclarationLocation.Column)
	}
	builder.WriteString("]")
}

// dumpHoisted writes the hoisting mark and, for prerendered HTML, its byte length and
// digest prefix.
//
// Takes builder (*strings.Builder) which receives the formatted output.
// Takes node (*TemplateNode) which is the node whose mark is written.
func dumpHoisted(builder *strings.Builder, node *TemplateNode) {
	if node.IsHoisted {
		builder.WriteString(" [HOISTED]")
	}
	if node.PrerenderedHTML != nil {
		digest := sha256.Sum256(node.PrerenderedHTML)
		_, _ = fmt.Fprintf(builder, " [PRERENDERED %d bytes sha256:%x]", len(node.PrerenderedHTML), digest[:prerenderedDigestBytes])
	}
}

// escapeString replaces newlines and double quotes with escape sequences.
//
// Takes s (string) which is the text to escape.
//
// Returns string which contains the escaped text with \n and \" sequences.
func escapeString(s string) string {
	s = strings.ReplaceAll(s, "\n", "\\n")
	s = strings.ReplaceAll(s, "\"", "\\\"")
	return s
}

// compareAttributeNames orders two static attributes by name.
//
// Takes a (HTMLAttribute) which is the first attribute.
// Takes b (HTMLAttribute) which is the second attribute.
//
// Returns int which is negative, zero or positive as a's name sorts before, with or after
// b's.
func compareAttributeNames(a, b HTMLAttribute) int {
	return cmp.Compare(a.Name, b.Name)
}

// compareDynamicAttributeNames orders two dynamic attributes by name.
//
// Takes a (DynamicAttribute) which is the first attribute.
// Takes b (DynamicAttribute) which is the second attribute.
//
// Returns int which is negative, zero or positive as a's name sorts before, with or after
// b's.
func compareDynamicAttributeNames(a, b DynamicAttribute) int {
	return cmp.Compare(a.Name, b.Name)
}

// escapeCommentTerminators rewrites every `*/` in text as `*\/`, so the text can sit
// inside a block comment without ending it.
//
// Takes text (string) which is the comment body to escape.
//
// Returns string which holds no `*/` sequence.
func escapeCommentTerminators(text string) string {
	return strings.ReplaceAll(text, "*/", `*\/`)
}

// expressionToString converts a Go expression to its string form.
//
// Takes expression (goast.Expr) which is the expression to convert.
//
// Returns string which is the printed form of the expression, or a placeholder if the
// expression is nil or cannot be printed.
func expressionToString(expression goast.Expr) string {
	if expression == nil {
		return "<nil>"
	}
	var buffer strings.Builder
	fset := token.NewFileSet()
	if err := goast.Fprint(&buffer, fset, expression, nil); err != nil {
		return fmt.Sprintf("<error: %v>", err)
	}
	return buffer.String()
}
