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

package i18n_domain

import (
	"context"
	"slices"
	"sync"
	"time"

	"piko.sh/piko/internal/ast/ast_domain"
)

const (
	// defaultDateTimeStyle is the default style for formatting time.Time values.
	defaultDateTimeStyle = DateTimeStyleMedium

	// maxLinkedMessageDepth is the maximum recursion depth for linked message resolution.
	// This prevents infinite recursion from circular references.
	maxLinkedMessageDepth = 10

	// defaultBuildScopeStrBufCapacity is the default buffer capacity for scope building.
	defaultBuildScopeStrBufCapacity = 64
)

// varLookup defines a way to look up variables by name.
type varLookup interface {
	// LookupVar looks up a variable by name and writes its value to the buffer.
	//
	// Takes name (string) which is the variable name to look up.
	// Takes buffer (*StrBuf) which receives the variable value if found.
	//
	// Returns bool which is true if the variable was found.
	LookupVar(name string, buffer *StrBuf) bool
}

// scopeProvider defines a type that can give its scope map directly. Types that have both
// varLookup and scopeProvider can skip the string conversion by giving the scope straight
// away.
type scopeProvider interface {
	// GetScope returns the current scope as a map of names to values.
	//
	// Returns map[string]any which holds the variable bindings in scope.
	GetScope() map[string]any
}

// renderContext holds the data needed when rendering i18n templates.
type renderContext struct {
	// scope holds variables used when working out expression values.
	scope map[string]any

	// buffer stores the output while building the rendered result.
	buffer *StrBuf

	// count specifies the number of items to display; nil means no limit.
	count *int

	// locale is the locale code for formatting dates and times.
	locale string

	// depth tracks how deep the recursion is when resolving linked messages.
	depth int
}

var (
	// expressionCache caches parsed expressions for templates.
	expressionCache sync.Map

	// emptyScope is a reusable empty scope map to avoid allocation when no variables are
	// present. This is safe because the map is never written to when empty.
	emptyScope = make(map[string]any)
)

// ClearExpressionCache resets the i18n expression cache to an empty state. This is
// intended for test isolation between iterations.
func ClearExpressionCache() {
	expressionCache.Clear()
}

// Render formats a translation using the supplied variables and plural count. Missing
// parsed expressions are resolved on a copy of the entry's parts.
//
// Takes entry (*Entry) which is the translation entry to render.
// Takes vars (map[string]any) which provides variable values for template substitution.
// Takes count (*int) which picks the plural form when not nil.
// Takes locale (string) which sets the locale for plural rules.
// Takes buffer (*StrBuf) which is a reusable buffer for faster rendering.
//
// Returns string which is the rendered translation, or empty if entry is nil.
func Render(ctx context.Context, entry *Entry, vars map[string]any, count *int, locale string, buffer *StrBuf) string {
	if entry == nil {
		return ""
	}

	buffer.Reset()

	scope := vars
	if count != nil {
		if scope == nil {
			scope = make(map[string]any)
		}
		scope["count"] = *count
	}

	return renderTemplate(parsedParts(ctx, selectEntryParts(entry, count, locale)), &renderContext{
		scope:  scope,
		locale: locale,
		count:  count,
		buffer: buffer,
		depth:  0,
	}, nil)
}

// getOrParseExpression returns a cached expression or parses and caches it.
//
// Takes source (string) which contains the expression text to parse.
//
// Returns ast_domain.Expression which is the parsed expression, or nil if parsing failed.
func getOrParseExpression(ctx context.Context, source string) ast_domain.Expression {
	if cached, ok := expressionCache.Load(source); ok {
		if expression, assertOk := cached.(ast_domain.Expression); assertOk {
			return expression
		}
	}

	parser := ast_domain.NewExpressionParser(ctx, source, "i18n")
	expression, diagnostics := parser.ParseExpression(ctx)
	parser.Release()

	if !ast_domain.HasErrors(diagnostics) && expression != nil {
		expressionCache.Store(source, expression)
	}

	return expression
}

// renderTemplate renders parsed template parts and returns an empty string for empty
// parts or a nil buffer.
//
// Takes parts ([]TemplatePart) which contains the parsed template parts to render.
// Takes state (*renderContext) which provides the rendering context including the output
// buffer and variable values.
// Takes writeLinked (func(part *TemplatePart)) which renders linked messages or disables
// linking when nil.
//
// Returns string which is the rendered template output.
func renderTemplate(parts []TemplatePart, state *renderContext, writeLinked func(part *TemplatePart)) string {
	if len(parts) == 0 || state.buffer == nil {
		return ""
	}

	state.buffer.Reset()

	for i := range parts {
		part := &parts[i]
		switch part.Kind {
		case PartLiteral:
			state.buffer.WriteString(part.Literal)

		case PartExpression:
			renderExpressionPart(part, state)

		case PartLinkedMessage:
			renderLinkedMessagePart(part, state, writeLinked)
		}
	}

	return state.buffer.String()
}

// renderExpressionPart writes an expression's result, or its source text when no parsed
// expression or result is available.
//
// Takes part (*TemplatePart) which contains the expression to render.
// Takes state (*renderContext) which provides the output buffer and locale.
func renderExpressionPart(part *TemplatePart, state *renderContext) {
	if part.Expression == nil {
		writeExpressionSource(part, state)
		return
	}

	result := ast_domain.EvaluateExpression(part.Expression, state.scope)
	if result == nil {
		writeExpressionSource(part, state)
		return
	}

	switch v := result.(type) {
	case DateTime:
		state.buffer.WriteString(v.Format(state.locale))
	case time.Time:
		state.buffer.WriteString(FormatDateTime(v, state.locale, defaultDateTimeStyle, false, false))
	default:
		state.buffer.WriteAny(result)
	}
}

// writeExpressionSource writes a part's expression as its ${source} text, for an
// expression that has no parsed form or evaluates to nothing.
//
// Takes part (*TemplatePart) which holds the expression source.
// Takes state (*renderContext) which provides the output buffer.
func writeExpressionSource(part *TemplatePart, state *renderContext) {
	state.buffer.WriteString("${")
	state.buffer.WriteString(part.ExprSource)
	_ = state.buffer.WriteByte('}')
}

// renderLinkedMessagePart renders a @linked.message part by passing it to writeLinked.
//
// When the depth limit is reached or writeLinked is nil, the original key is written with
// an @ prefix.
//
// Takes part (*TemplatePart) which contains the linked message key to resolve.
// Takes state (*renderContext) which provides the buffer and depth.
// Takes writeLinked (func(part *TemplatePart)) which writes the linked message, or nil.
func renderLinkedMessagePart(part *TemplatePart, state *renderContext, writeLinked func(part *TemplatePart)) {
	if state.depth >= maxLinkedMessageDepth || writeLinked == nil {
		writeLinkedKey(part, state)
		return
	}
	writeLinked(part)
}

// writeLinkedKey writes a linked message part as its @key text, for a link that is not
// followed or cannot be found.
//
// Takes part (*TemplatePart) which holds the linked message key.
// Takes state (*renderContext) which provides the output buffer.
func writeLinkedKey(part *TemplatePart, state *renderContext) {
	_ = state.buffer.WriteByte('@')
	state.buffer.WriteString(part.LinkedKey)
}

// renderWithVars renders a translation entry using a varLookup for variable resolution.
// This is the primary render function used by Translation.String().
//
// Takes entry (*Entry) which is the translation entry to render.
// Takes vars (varLookup) which provides variable resolution for template placeholders.
// Takes count (*int) which specifies the count for plural form selection, or nil if not
// applicable.
// Takes locale (string) which determines the plural form rules to apply.
// Takes buffer (*StrBuf) which is a reusable buffer for building the output.
//
// Returns string which is the rendered translation with variables substituted.
func renderWithVars(entry *Entry, vars varLookup, count *int, locale string, buffer *StrBuf) string {
	if entry == nil {
		return ""
	}

	buffer.Reset()

	parts := selectEntryParts(entry, count, locale)

	var scope map[string]any
	if sp, ok := vars.(scopeProvider); ok {
		scope = sp.GetScope()
	} else {
		scope = buildScopeFromVars(vars, parts)
	}

	if count != nil {
		if scope == nil {
			scope = make(map[string]any, 1)
		}
		scope["count"] = *count
	} else if scope == nil {
		scope = emptyScope
	}

	state := &renderContext{
		scope:  scope,
		locale: locale,
		count:  count,
		buffer: buffer,
		depth:  0,
	}

	return renderTemplate(parts, state, nil)
}

// buildScopeFromVars extracts variable values from a lookup function into a scope map.
//
// Takes vars (varLookup) which provides the function to look up variable values.
// Takes parts ([]TemplatePart) which contains the template parts to scan for variable
// names.
//
// Returns map[string]any which contains the variable names and their values.
func buildScopeFromVars(vars varLookup, parts []TemplatePart) map[string]any {
	scope := make(map[string]any)
	if vars == nil {
		return scope
	}

	tmpBuf := NewStrBuf(defaultBuildScopeStrBufCapacity)
	for _, part := range parts {
		if part.Kind == PartExpression {
			name := part.ExprSource
			tmpBuf.Reset()
			if vars.LookupVar(name, tmpBuf) {
				scope[name] = tmpBuf.String()
			}
		}
	}
	return scope
}

// selectEntryParts picks the plural form for count when the entry has plural forms,
// otherwise the entry's own template parts. Entries that were not parsed when loaded are
// parsed here.
//
// Takes entry (*Entry) which is the translation entry to render.
// Takes count (*int) which picks the plural form when not nil.
// Takes locale (string) which sets the plural rules.
//
// Returns []TemplatePart which holds the parts to render.
func selectEntryParts(entry *Entry, count *int, locale string) []TemplatePart {
	var parts []TemplatePart
	if entry.HasPlurals && count != nil {
		if len(entry.PluralFormsParts) > 0 {
			index := selectPluralFormIndex(*count, locale, len(entry.PluralFormsParts))
			parts = entry.PluralFormsParts[index]
		} else if len(entry.PluralForms) > 0 {
			parts = renderTimeParts(SelectPluralForm(*count, locale, entry.PluralForms))
		}
	}
	if len(parts) > 0 {
		return parts
	}
	if len(entry.Parts) > 0 {
		return entry.Parts
	}
	return renderTimeParts(entry.Template)
}

// renderTimeParts parses a template at render time for an entry that was not parsed when
// it was loaded. Parse problems are reported where translations are loaded, so a template
// that fails here renders verbatim instead of logging on the render path.
//
// Takes template (string) which is the template to parse.
//
// Returns []TemplatePart which holds the parsed parts, or the template as one literal
// part when it cannot be parsed.
func renderTimeParts(template string) []TemplatePart {
	parts, messages := ParseTemplate(template)
	if len(messages) > 0 {
		return []TemplatePart{newLiteralPart(template)}
	}
	return parts
}

// parsedParts parses missing expressions in a copy of the parts.
//
// Takes parts ([]TemplatePart) which holds the parts to render.
//
// Returns []TemplatePart which is parts itself when every expression is parsed, or a
// parsed copy.
func parsedParts(ctx context.Context, parts []TemplatePart) []TemplatePart {
	for i := range parts {
		if parts[i].Kind == PartExpression && parts[i].Expression == nil {
			parsed := slices.Clone(parts)
			preparseExpressions(ctx, parsed)
			return parsed
		}
	}
	return parts
}
