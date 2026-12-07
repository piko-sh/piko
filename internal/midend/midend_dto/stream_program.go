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

package midend_dto

import (
	"errors"
	"strings"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
)

// StreamCapabilities is a bitmask summarising the runtime services a StreamProgram
// requires during request execution.
type StreamCapabilities uint16

const (
	// CapNeedsArena reports that the stream program contains at least one hole or island
	// requiring a render arena.
	CapNeedsArena StreamCapabilities = 1 << iota

	// CapBodyCanFail reports that a partial Render call runs inside the stream body and may
	// return an error or partial failure.
	CapBodyCanFail

	// CapNeedsCSRF reports that the stream body emits CSRF attributes.
	CapNeedsCSRF

	// CapUsesSVGSprite reports that the stream body registers SVG sprite symbols.
	CapUsesSVGSprite

	// CapHasComments reports that the stream body emits HTML comments gated on
	// StripHTMLComments.
	CapHasComments

	// CapHasCustomTags reports that the stream body emits custom or dynamic element tags.
	CapHasCustomTags
)

// StreamOpKind identifies the instruction kind of one StreamOp.
type StreamOpKind uint8

const (
	// OpLiteral writes a coalesced static HTML slice from StaticText.
	OpLiteral StreamOpKind = iota

	// OpWriteExpr evaluates and formats an expression directly into the output byte buffer.
	OpWriteExpr

	// OpBoolAttr writes a boolean HTML attribute when its expression is truthy.
	OpBoolAttr

	// OpClassDynamic writes a merged or folded class attribute at render time.
	OpClassDynamic

	// OpStyleDynamic writes a merged, folded or p-show style attribute at render time.
	OpStyleDynamic

	// OpEventAttrDynamic writes a dynamic p-on or p-event attribute payload.
	OpEventAttrDynamic

	// OpComment writes an HTML comment when StripHTMLComments is false.
	OpComment

	// OpLet introduces a hoisted local binding such as a loop iterable.
	OpLet

	// OpIfBegin opens a conditional branch.
	OpIfBegin

	// OpElseIf opens a chained else-if branch.
	OpElseIf

	// OpElse opens the fallback else branch.
	OpElse

	// OpIfEnd closes a conditional chain.
	OpIfEnd

	// OpForBegin opens a loop body.
	OpForBegin

	// OpForEnd closes a loop body.
	OpForEnd

	// OpPartialCall invokes a child partial's Render and body emission.
	OpPartialCall

	// OpRegisterSVGSymbols registers build-time static SVG sprite symbols.
	OpRegisterSVGSymbols

	// OpDynamicSVGCall invokes a shared generated dynamic SVG lookup helper.
	OpDynamicSVGCall

	// OpLocaleHref writes a locale-resolved href attribute for <piko:a>.
	//
	// Contract:
	//   - Static href: Expr is nil, TextOffset/TextLength point to the raw (HTML-unescaped)
	//     href span in StaticText (TextLength > 0), and Name holds the explicit
	//     lang/data-locale override (or empty for the request locale).
	//   - Dynamic href: Expr is non-nil (with ExprAnnotation and Format), TextOffset and
	//     TextLength are 0, and Name holds the explicit lang/data-locale override (or empty
	//     for the request locale).
	OpLocaleHref

	// OpCSRFAttrs writes request-time CSRF attributes onto an element open tag.
	OpCSRFAttrs

	// OpContentSlot renders a runtime <piko:content> slot.
	OpContentSlot

	// OpTreeHole delegates an unlowerable subtree to the runtime tree hole resolver.
	OpTreeHole

	// streamOpKindCount is the number of defined StreamOpKind values.
	streamOpKindCount
)

// StreamExprFormat selects the formatting and escaping helper used by OpWriteExpr.
type StreamExprFormat uint8

const (
	// ExprFormatEscapedString HTML-escapes a string expression.
	ExprFormatEscapedString StreamExprFormat = iota

	// ExprFormatRawString writes a string expression without HTML escaping.
	ExprFormatRawString

	// ExprFormatInt64 formats a signed integer directly into bytes.
	ExprFormatInt64

	// ExprFormatUint64 formats an unsigned integer directly into bytes.
	ExprFormatUint64

	// ExprFormatFloat64 formats a floating-point value into bytes.
	ExprFormatFloat64

	// ExprFormatBool formats a boolean value into bytes.
	ExprFormatBool

	// ExprFormatAny formats an arbitrary value and HTML-escapes the result.
	ExprFormatAny

	// ExprFormatFNVString hashes a string key expression using FNV-1a.
	ExprFormatFNVString

	// ExprFormatFNVInt64 hashes a signed integer key expression using FNV-1a.
	ExprFormatFNVInt64

	// ExprFormatFNVUint64 hashes an unsigned integer key expression using FNV-1a.
	ExprFormatFNVUint64

	// ExprFormatFNVFloat64 hashes a float key expression using FNV-1a.
	ExprFormatFNVFloat64

	// ExprFormatFNVAny hashes an arbitrary key expression using FNV-1a.
	ExprFormatFNVAny

	// ExprFormatRawBytes appends a pre-formatted []byte slice directly into the output
	// buffer without escaping or re-formatting.
	ExprFormatRawBytes
)

// StreamLetKind selects how an OpLet instruction computes and binds its local variable.
type StreamLetKind uint8

const (
	// LetKindExpr binds name := expr directly.
	LetKindExpr StreamLetKind = iota

	// LetKindFormatInt64 formats a signed integer into a stack byte buffer.
	LetKindFormatInt64

	// LetKindFormatUint64 formats an unsigned integer into a stack byte buffer.
	LetKindFormatUint64

	// LetKindFormatEscaped HTML-escapes a string or byte slice into a stack byte buffer.
	LetKindFormatEscaped

	// LetKindFormatFNVInt64 hashes a signed integer into a stack byte buffer.
	LetKindFormatFNVInt64

	// LetKindFormatFNVString hashes a string into a stack byte buffer.
	LetKindFormatFNVString
)

const (
	// StreamOpFlagIfNonEmpty marks an OpIfBegin whose condition tests that the collection
	// expression in Expr is non-empty (len(expr) > 0).
	StreamOpFlagIfNonEmpty uint8 = 1 << iota

	// StreamOpFlagIfIntRange qualifies StreamOpFlagIfNonEmpty to emit expr > 0 for integer
	// range loops instead of len(expr) > 0.
	StreamOpFlagIfIntRange
)

var (
	// ErrNilStreamProgram reports a nil StreamProgram passed to a stage that verifies or
	// emits it.
	ErrNilStreamProgram = errors.New("stream program is nil")

	// ErrStreamOpLimitExceeded reports a StreamProgram whose instruction count exceeds the
	// configured upper bound, during lowering or verification.
	ErrStreamOpLimitExceeded = errors.New("stream program exceeds maximum instruction limit")

	// ErrUnbalancedControlFlow reports unmatched OpIfBegin/OpIfEnd or OpForBegin/OpForEnd
	// instructions in a StreamProgram.
	ErrUnbalancedControlFlow = errors.New("stream program has unbalanced control flow")

	// streamOpKindNames maps each StreamOpKind to its canonical kebab-case name.
	streamOpKindNames = [streamOpKindCount]string{
		OpLiteral:            "literal",
		OpWriteExpr:          "write-expr",
		OpBoolAttr:           "bool-attr",
		OpClassDynamic:       "class-dynamic",
		OpStyleDynamic:       "style-dynamic",
		OpEventAttrDynamic:   "event-attr-dynamic",
		OpComment:            "comment",
		OpLet:                "let",
		OpIfBegin:            "if-begin",
		OpElseIf:             "else-if",
		OpElse:               "else",
		OpIfEnd:              "if-end",
		OpForBegin:           "for-begin",
		OpForEnd:             "for-end",
		OpPartialCall:        "partial-call",
		OpRegisterSVGSymbols: "register-svg-symbols",
		OpDynamicSVGCall:     "dynamic-svg-call",
		OpLocaleHref:         "locale-href",
		OpCSRFAttrs:          "csrf-attrs",
		OpContentSlot:        "content-slot",
		OpTreeHole:           "tree-hole",
	}
)

// StreamBufferHint carries compile-time byte sizing hints for pre-growing the output
// slice.
type StreamBufferHint struct {
	// StaticRootBytes is the sum of unconditional top-level static literal bytes in the
	// stream program.
	StaticRootBytes int

	// MaxEstimatedBytes is the bounded initial buffer reservation cap.
	MaxEstimatedBytes int
}

// StreamForMeta holds side metadata for one OpForBegin instruction.
type StreamForMeta struct {
	// Iterable is the collection or range expression iterated by the loop.
	Iterable ast_domain.Expression

	// IterableAnnotation holds Go type annotations for Iterable, or nil.
	IterableAnnotation *ast_domain.GoGeneratorAnnotation

	// ItemVar is the loop item variable name, or empty when unused.
	ItemVar string

	// IndexVar is the loop index or key variable name, or empty when unused.
	IndexVar string

	// StaticBodyBytes is the total unconditional static literal bytes inside one loop
	// iteration, used for slices.Grow pre-sizing.
	StaticBodyBytes int

	// IsIntRange reports whether Iterable ranges over an integer count.
	IsIntRange bool

	// IsMap reports whether Iterable ranges over a Go map.
	IsMap bool

	// HasIndex reports whether the template binds an explicit index variable.
	HasIndex bool
}

// StreamPartialCallMeta holds side metadata for one OpPartialCall instruction.
type StreamPartialCallMeta struct {
	// Invocation is the annotator's partial invocation record.
	Invocation *annotator_dto.PartialInvocation

	// Component is the invoked virtual component.
	Component *annotator_dto.VirtualComponent

	// InvocationKey uniquely identifies this invocation within the caller.
	InvocationKey string

	// IsDefaultRender reports that the callee uses the injected no-op Render.
	IsDefaultRender bool

	// ReturnsEmptyMeta reports that the callee always returns empty metadata.
	ReturnsEmptyMeta bool

	// ReturnsNilError reports that the callee always returns a nil error.
	ReturnsNilError bool

	// RunsInBody reports that Render runs at the call site rather than ahead of the body.
	RunsInBody bool
}

// StreamAttrMeta holds side metadata for dynamic class, style and event attribute
// instructions.
type StreamAttrMeta struct {
	// ShowExpr is the p-show condition expression for OpStyleDynamic, or nil.
	ShowExpr ast_domain.Expression

	// ClassParts holds folded class parts for OpClassDynamic, or nil.
	ClassParts *ClassParts

	// StyleDeclarations holds folded declarations for OpStyleDynamic, or nil.
	StyleDeclarations *StyleDeclarations

	// EventDirective holds the directive for OpEventAttrDynamic, or nil.
	EventDirective *ast_domain.Directive

	// Name is the HTML attribute name.
	Name string

	// StaticValue is the raw static class or style value merged with the dynamic expression.
	StaticValue string

	// Prefix is static markup emitted before the attribute value when present.
	Prefix string

	// Suffix is static markup emitted after the attribute value when present.
	Suffix string
}

// StreamStaticSVGSymbol holds one deduplicated static SVG sprite symbol registered by a
// StreamProgram.
type StreamStaticSVGSymbol struct {
	// AssetID is the canonical project asset identifier.
	AssetID string

	// EscapedID is the HTML-escaped symbol identifier referenced by <use>.
	EscapedID string

	// SymbolMarkup is the complete pre-built <symbol>...</symbol> markup.
	SymbolMarkup string

	// DefsMarkup holds any extracted <defs> children hoisted out of the SVG, or empty.
	DefsMarkup string
}

// StreamDynamicSVGAttr holds one non-conflicting dynamic attribute lowered onto an
// OpDynamicSVGCall element (such as dynamic p-key, aria-*, data-* or boolean attributes).
type StreamDynamicSVGAttr struct {
	// BoolExpr holds the condition expression when IsBool is true.
	BoolExpr ast_domain.Expression

	// BoolAnnotation holds Go type annotations for BoolExpr when IsBool is true.
	BoolAnnotation *ast_domain.GoGeneratorAnnotation

	// Name is the HTML attribute name.
	Name string

	// ValueText backs TextOffset/TextLength spans in ValueOps.
	ValueText string

	// ValueOps holds pre-lowered OpLiteral and OpWriteExpr instructions writing the
	// attribute value bytes (without quotes) when IsBool is false.
	ValueOps []StreamOp

	// IsBool reports whether this attribute is a conditional boolean attribute.
	IsBool bool
}

// StreamDynamicSVGRef holds side metadata for one OpDynamicSVGCall instruction.
type StreamDynamicSVGRef struct {
	// SrcExpr is the dynamic :src expression evaluated at request time.
	SrcExpr ast_domain.Expression

	// FallbackNode is the template node passed to the runtime SvgHole on a lookup miss.
	FallbackNode *ast_domain.TemplateNode

	// DirectoryPrefix is the normalised directory prefix used to choose the shared lookup
	// helper. Empty selects the project-wide LookupSVG_project helper.
	DirectoryPrefix string

	// HelperName is the Go identifier of the generated lookup helper.
	HelperName string

	// ExtraClassAttr holds an already-formatted static class attribute emitted ahead of root
	// <svg> attributes to preserve canonical MergeSVGAttributes order.
	ExtraClassAttr string

	// ExtraStaticAttrs holds already-formatted non-class static attributes merged onto the
	// emitted <svg> open tag.
	ExtraStaticAttrs string

	// StaticAttrs holds unformatted static user attributes (excluding src and piko:svg)
	// passed to the arena-free SVGHole fallback on a lookup miss.
	StaticAttrs []AttributeEntry

	// DynamicAttrs holds non-conflicting dynamic attributes emitted inside the lookup hit
	// branch and forwarded to the arena-free SVGHole fallback on miss.
	DynamicAttrs []StreamDynamicSVGAttr

	// HasDynamicAttrs reports whether dynamic attributes follow the open tag.
	HasDynamicAttrs bool
}

// StreamOp is one compact instruction inside a flat StreamProgram.
type StreamOp struct {
	// Expr is the expression evaluated by this instruction, when applicable.
	Expr ast_domain.Expression

	// ExprAnnotation holds Go type annotations for Expr, or nil.
	ExprAnnotation *ast_domain.GoGeneratorAnnotation

	// Node references the originating template node for holes, slots or source attribution.
	Node *ast_domain.TemplateNode

	// Name holds an attribute, binding or comment identifier when needed.
	Name string

	// TextOffset is the byte start offset into StreamProgram.StaticText.
	TextOffset uint32

	// TextLength is the byte length into StreamProgram.StaticText.
	TextLength uint32

	// MetaIndex indexes into ForMetas, PartialCalls, AttrMetas or DynamicSVGRefs according
	// to Kind.
	MetaIndex uint32

	// MatchIndex links matching block boundaries such as OpIfBegin/OpIfEnd and
	// OpForBegin/OpForEnd.
	MatchIndex uint32

	// Kind identifies the stream operation.
	Kind StreamOpKind

	// Format selects expression formatting for OpWriteExpr.
	Format StreamExprFormat

	// LetKind selects binding semantics for OpLet.
	LetKind StreamLetKind

	// Flags holds compact per-op boolean flags.
	Flags uint8
}

// StreamProgram is the flat, linear IR produced by lower-stream-ir and consumed
// mechanically by the Go stream code emitter.
type StreamProgram struct {
	// StaticText stores all coalesced static HTML slices contiguously.
	StaticText string

	// Ops holds the flat sequence of stream instructions in execution order.
	Ops []StreamOp

	// ForMetas holds side metadata indexed by OpForBegin.MetaIndex.
	ForMetas []StreamForMeta

	// PartialCalls holds side metadata indexed by OpPartialCall.MetaIndex.
	PartialCalls []StreamPartialCallMeta

	// AttrMetas holds side metadata indexed by OpClassDynamic, OpStyleDynamic and
	// OpEventAttrDynamic MetaIndex fields.
	AttrMetas []StreamAttrMeta

	// StaticSVGSymbols holds deduplicated static SVG sprite symbols emitted as a
	// package-level read-only array.
	StaticSVGSymbols []StreamStaticSVGSymbol

	// DynamicSVGRefs holds side metadata indexed by OpDynamicSVGCall.MetaIndex.
	DynamicSVGRefs []StreamDynamicSVGRef

	// BufferHint holds static root and cap sizing hints for output buffer growth.
	BufferHint StreamBufferHint

	// HoleCount counts OpTreeHole and runtime island operations in Ops.
	HoleCount int

	// Capabilities summarises the runtime services required by Ops.
	Capabilities StreamCapabilities
}

// LiteralText returns the static HTML slice referenced by op, or empty when the span is
// empty or out of bounds.
//
// Takes op (StreamOp) which selects a span in StaticText.
//
// Returns string which holds the static literal bytes.
func (program *StreamProgram) LiteralText(op StreamOp) string {
	if program == nil || op.TextLength == 0 {
		return ""
	}
	start := uint64(op.TextOffset)
	end := start + uint64(op.TextLength)
	if end > uint64(len(program.StaticText)) {
		return ""
	}
	return program.StaticText[start:end]
}

// HasCapability reports whether the stream program requires the given runtime capability.
//
// Takes capability (StreamCapabilities) which is the capability flag to check.
//
// Returns bool which is true when every bit of capability is set.
func (program *StreamProgram) HasCapability(capability StreamCapabilities) bool {
	return program != nil && program.Capabilities.Has(capability)
}

// IsPureStream reports whether the program has no runtime tree holes and needs no render
// arena.
//
// Returns bool which is true when HoleCount is zero and CapNeedsArena is unset.
func (program *StreamProgram) IsPureStream() bool {
	return program != nil && program.HoleCount == 0 && !program.Capabilities.Has(CapNeedsArena)
}

// Has reports whether every bit of target is set in capabilities.
//
// Takes target (StreamCapabilities) which is the flag mask to test.
//
// Returns bool which is true when target is non-zero and all its bits are set.
func (capabilities StreamCapabilities) Has(target StreamCapabilities) bool {
	return target != 0 && capabilities&target == target
}

// With returns capabilities with target bits added.
//
// Takes target (StreamCapabilities) which is the flag mask to enable.
//
// Returns StreamCapabilities which has the combined flags.
func (capabilities StreamCapabilities) With(target StreamCapabilities) StreamCapabilities {
	return capabilities | target
}

// String lists enabled capabilities joined with "|", or "none" when empty.
//
// Returns string which describes the capability mask.
func (capabilities StreamCapabilities) String() string {
	flags := [...]struct {
		name string
		flag StreamCapabilities
	}{
		{name: "needs-arena", flag: CapNeedsArena},
		{name: "body-can-fail", flag: CapBodyCanFail},
		{name: "needs-csrf", flag: CapNeedsCSRF},
		{name: "uses-svg-sprite", flag: CapUsesSVGSprite},
		{name: "has-comments", flag: CapHasComments},
		{name: "has-custom-tags", flag: CapHasCustomTags},
	}
	names := make([]string, 0, len(flags))
	for _, entry := range flags {
		if capabilities.Has(entry.flag) {
			names = append(names, entry.name)
		}
	}
	if len(names) == 0 {
		return "none"
	}
	return strings.Join(names, "|")
}

// String returns the canonical name of the stream operation kind.
//
// Returns string which names the op, or "unknown" for an out-of-range value.
func (kind StreamOpKind) String() string {
	if kind >= streamOpKindCount {
		return "unknown"
	}
	return streamOpKindNames[kind]
}

// String returns the canonical name of the expression format.
//
// Returns string which names the format, or "unknown" for an out-of-range value.
func (format StreamExprFormat) String() string {
	switch format {
	case ExprFormatEscapedString:
		return "escaped-string"
	case ExprFormatRawString:
		return "raw-string"
	case ExprFormatInt64:
		return "int64"
	case ExprFormatUint64:
		return "uint64"
	case ExprFormatFloat64:
		return "float64"
	case ExprFormatBool:
		return "bool"
	case ExprFormatAny:
		return "any"
	case ExprFormatFNVString:
		return "fnv-string"
	case ExprFormatFNVInt64:
		return "fnv-int64"
	case ExprFormatFNVUint64:
		return "fnv-uint64"
	case ExprFormatFNVFloat64:
		return "fnv-float64"
	case ExprFormatFNVAny:
		return "fnv-any"
	case ExprFormatRawBytes:
		return "raw-bytes"
	default:
		return "unknown"
	}
}

// String returns the canonical name of the stream let binding kind.
//
// Returns string which names the let kind, or "unknown" for an out-of-range value.
func (kind StreamLetKind) String() string {
	switch kind {
	case LetKindExpr:
		return "expr"
	case LetKindFormatInt64:
		return "format-int64"
	case LetKindFormatUint64:
		return "format-uint64"
	case LetKindFormatEscaped:
		return "format-escaped"
	case LetKindFormatFNVInt64:
		return "format-fnv-int64"
	case LetKindFormatFNVString:
		return "format-fnv-string"
	default:
		return "unknown"
	}
}
