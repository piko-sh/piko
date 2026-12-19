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
	"errors"
	"fmt"

	"piko.sh/periwinkle/wire"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_adapters"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/coordinator/coordinator_domain"
	"piko.sh/piko/internal/coordinator/coordinator_schema/annotation_entry_pwk"
	"piko.sh/piko/internal/framecompress"
	"piko.sh/piko/internal/pwkframe"
)

const (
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
	// another format, written by another build, stored under another key or beyond its
	// bounds. Such an entry is ignored, never trusted.
	errAnnotationEntryInvalid = errors.New("invalid persisted annotation entry")

	// annotationEntryEncodeOptions seal frames with a checksum. The encoder checks them
	// against the registered limits.
	annotationEntryEncodeOptions = wire.ApplyEncodeOptions(
		wire.WithChecksum(true),
		wire.WithInvalidUTF8(wire.UTF8Replace),
	)
)

// annotationEntryCodec turns annotation entries into compressed Periwinkle frames and
// back.
//
// Frames are checked against the limits registered by ConfigureFrameLimits. It is safe
// for concurrent use. Call close to release its compression codecs.
type annotationEntryCodec struct {
	// frames compresses frames for storage and reads compressed and plain frames.
	frames *framecompress.Codec
}

// newAnnotationEntryCodec creates a codec for entries within the registered limits.
//
// Takes compress (bool) which is false to store plain frames.
//
// Returns *annotationEntryCodec which is ready to use.
func newAnnotationEntryCodec(compress bool) *annotationEntryCodec {
	return &annotationEntryCodec{
		frames: framecompress.New(annotationEntryDefault.Limits(), framecompress.WithCompression(compress)),
	}
}

// encode serialises an entry with its key and the build identity that wrote it, ready for
// storage.
//
// Takes buildIdentity (string) which identifies the running piko build.
// Takes key (string) which is the entry-result key.
// Takes entry (*coordinator_domain.PersistedAnnotationEntry) which is read, never
// written.
//
// Returns []byte which is the stored form of the entry.
// Returns error when the entry cannot be encoded completely, wrapping
// errAnnotationEntryTooLarge when its frame exceeds the limits.
func (c *annotationEntryCodec) encode(buildIdentity, key string, entry *coordinator_domain.PersistedAnnotationEntry) ([]byte, error) {
	if entry == nil || entry.Result == nil || entry.Result.AnnotatedAST == nil || entry.Result.EditorScopes != nil {
		return nil, fmt.Errorf("an entry needs an annotated template and no editor scopes: %w", errAnnotationEntryInvalid)
	}
	if len(buildIdentity) > maxAnnotationEntryIdentityLength || len(key) > maxAnnotationEntryKeyLength {
		return nil, fmt.Errorf("build identity or key over its bound: %w", errAnnotationEntryInvalid)
	}
	record, err := buildAnnotationEntryRecord(buildIdentity, key, entry)
	if err != nil {
		return nil, err
	}
	annotationEntryDefault.Ensure()
	frame, err := annotation_entry_pwk.EncodeAnnotationEntryWithOptions(nil, record, annotationEntryEncodeOptions)
	if errors.Is(err, wire.ErrLimitExceeded) {
		return nil, fmt.Errorf("%w: %w", errAnnotationEntryTooLarge, err)
	}
	if err != nil {
		return nil, fmt.Errorf("encoding the entry frame: %w", err)
	}
	stored, err := c.frames.Encode(frame)
	if err != nil {
		return nil, fmt.Errorf("compressing the entry frame: %w", err)
	}
	return stored, nil
}

// decode parses and validates a stored entry, decoding its annotated template.
//
// Takes data ([]byte) which is the stored entry. The returned AST may share it.
// Takes buildIdentity (string) which identifies the running piko build.
// Takes key (string) which is the key the entry was looked up under.
//
// Returns *coordinator_domain.PersistedAnnotationEntry which is the entry.
// Returns error when any check fails, wrapping errAnnotationEntryInvalid.
func (c *annotationEntryCodec) decode(ctx context.Context, data []byte, buildIdentity, key string) (*coordinator_domain.PersistedAnnotationEntry, error) {
	view, err := c.open(data, buildIdentity, key)
	if err != nil {
		return nil, err
	}
	entry, err := assembleAnnotationFacts(ctx, &view)
	if err != nil {
		return nil, err
	}
	annotated, err := ast_adapters.DecodeAnnotatedTemplate(ctx, view.Template())
	if err != nil {
		return nil, fmt.Errorf("annotated template: %w: %w", errAnnotationEntryInvalid, err)
	}
	if annotated.AST == nil {
		return nil, fmt.Errorf("no annotated template: %w", errAnnotationEntryInvalid)
	}
	entry.Result.UniqueInvocations, err = joinInvocations(annotated.Invocations, &view)
	if err != nil {
		return nil, err
	}
	entry.Result.AnnotatedAST = annotated.AST
	entry.Result.TreeReleased = false
	return entry, nil
}

// decodeFacts validates a stored entry and restores its facts and diagnostics without
// decoding its tree or invocations. The result is marked TreeReleased.
//
// Takes data ([]byte) which is the stored entry.
// Takes buildIdentity (string) which identifies the running piko build.
// Takes key (string) which is the key the entry was looked up under.
//
// Returns *coordinator_domain.PersistedAnnotationEntry which is the entry without its
// tree.
// Returns error when any check fails, wrapping errAnnotationEntryInvalid.
func (c *annotationEntryCodec) decodeFacts(ctx context.Context, data []byte, buildIdentity, key string) (*coordinator_domain.PersistedAnnotationEntry, error) {
	view, err := c.open(data, buildIdentity, key)
	if err != nil {
		return nil, err
	}
	return assembleAnnotationFacts(ctx, &view)
}

// open decompresses and verifies a stored entry and checks its build identity and key.
//
// An entry that fails any check reads as a cache miss.
//
// Takes data ([]byte) which is the stored entry.
// Takes buildIdentity (string) which identifies the running piko build.
// Takes key (string) which is the key the entry was looked up under.
//
// Returns annotation_entry_pwk.AnnotationEntryView which reads the verified frame.
// Returns error when a check fails, wrapping errAnnotationEntryInvalid.
func (c *annotationEntryCodec) open(data []byte, buildIdentity, key string) (annotation_entry_pwk.AnnotationEntryView, error) {
	frame, err := c.frames.Decode(data)
	if err != nil {
		return annotation_entry_pwk.AnnotationEntryView{}, fmt.Errorf("frame: %w: %w", errAnnotationEntryInvalid, err)
	}
	annotationEntryDefault.Ensure()
	view, err := annotation_entry_pwk.OpenAnnotationEntry(frame, nil)
	if err != nil {
		return annotation_entry_pwk.AnnotationEntryView{}, fmt.Errorf("frame: %w: %w", errAnnotationEntryInvalid, err)
	}
	if string(view.BuildIdentityBytes()) != buildIdentity {
		return annotation_entry_pwk.AnnotationEntryView{}, fmt.Errorf("written by another piko build: %w", errAnnotationEntryInvalid)
	}
	if string(view.KeyBytes()) != key {
		return annotation_entry_pwk.AnnotationEntryView{}, fmt.Errorf("stored under another key: %w", errAnnotationEntryInvalid)
	}
	return view, nil
}

// close releases the compression codecs.
//
// Returns error when a codec fails to close.
func (c *annotationEntryCodec) close() error {
	return c.frames.Close()
}

// buildAnnotationEntryRecord converts an entry to its frame record, encoding its
// diagnostics as a diagnostics frame and its annotated template as an annotated-template
// frame.
//
// Takes buildIdentity (string) which identifies the running piko build.
// Takes key (string) which is the entry-result key.
// Takes entry (*coordinator_domain.PersistedAnnotationEntry) which holds a result with an
// annotated template.
//
// Returns *annotation_entry_pwk.AnnotationEntry which is the record.
// Returns error when part of the entry cannot be encoded.
func buildAnnotationEntryRecord(
	buildIdentity, key string,
	entry *coordinator_domain.PersistedAnnotationEntry,
) (*annotation_entry_pwk.AnnotationEntry, error) {
	result := entry.Result
	invocationInfos, invocationRecords, err := splitInvocations(result.UniqueInvocations)
	if err != nil {
		return nil, err
	}
	diagnostics, err := ast_adapters.EncodeDiagnostics(entry.Diagnostics)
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
	record, err := factsRecord(entry)
	if err != nil {
		return nil, err
	}
	record.BuildIdentity = buildIdentity
	record.Key = key
	record.Invocations = invocationRecords
	record.HasInvocations = result.UniqueInvocations != nil
	record.Diagnostics = diagnostics
	record.Template = template
	return record, nil
}

// assembleAnnotationFacts builds an entry from a verified frame's facts and diagnostics.
// The result has no tree and no invocations and is marked TreeReleased.
//
// Takes view (*annotation_entry_pwk.AnnotationEntryView) which reads the frame.
//
// Returns *coordinator_domain.PersistedAnnotationEntry which is the entry.
// Returns error when the facts or diagnostics are malformed, wrapping
// errAnnotationEntryInvalid.
func assembleAnnotationFacts(ctx context.Context, view *annotation_entry_pwk.AnnotationEntryView) (*coordinator_domain.PersistedAnnotationEntry, error) {
	entry, err := factsFromView(view)
	if err != nil {
		return nil, err
	}
	diagnostics, err := ast_adapters.DecodeDiagnostics(ctx, view.Diagnostics())
	if err != nil {
		return nil, fmt.Errorf("diagnostics: %w: %w", errAnnotationEntryInvalid, err)
	}
	entry.Diagnostics = diagnostics
	return entry, nil
}

// splitInvocations divides each unique invocation into the part the annotated template
// format holds and the part only the annotator records.
//
// Takes invocations ([]*annotator_dto.PartialInvocation) which are the result's unique
// invocations.
//
// Returns []*ast_domain.PartialInvocationInfo which holds the template-format parts.
// Returns []annotation_entry_pwk.Invocation which holds the rest.
// Returns error when an invocation is nil.
func splitInvocations(invocations []*annotator_dto.PartialInvocation) ([]*ast_domain.PartialInvocationInfo, []annotation_entry_pwk.Invocation, error) {
	if len(invocations) == 0 {
		return nil, nil, nil
	}
	infos := make([]*ast_domain.PartialInvocationInfo, 0, len(invocations))
	records := make([]annotation_entry_pwk.Invocation, 0, len(invocations))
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
		records = append(records, annotation_entry_pwk.Invocation{
			PartialHashedName: invocation.PartialHashedName,
			InvokerHashedName: invocation.InvokerHashedName,
			DependsOn:         invocation.DependsOn,
		})
	}
	return infos, records, nil
}

// joinInvocations rebuilds the unique invocations from their two persisted parts.
//
// Takes infos ([]*ast_domain.PartialInvocationInfo) which are the template-format parts.
// Takes view (*annotation_entry_pwk.AnnotationEntryView) which holds the annotator-only
// parts.
//
// Returns []*annotator_dto.PartialInvocation which holds the invocations in order, nil
// when the result recorded none.
// Returns error which wraps errAnnotationEntryInvalid when the parts do not pair up.
func joinInvocations(infos []*ast_domain.PartialInvocationInfo, view *annotation_entry_pwk.AnnotationEntryView) ([]*annotator_dto.PartialInvocation, error) {
	count := view.InvocationsLen()
	if len(infos) != count {
		return nil, fmt.Errorf("%d invocations versus %d invocation facts: %w", len(infos), count, errAnnotationEntryInvalid)
	}
	if !view.HasInvocations() {
		if count != 0 {
			return nil, fmt.Errorf("invocation facts without invocations: %w", errAnnotationEntryInvalid)
		}
		return nil, nil
	}
	invocations := make([]*annotator_dto.PartialInvocation, 0, count)
	for index, info := range infos {
		if info == nil {
			return nil, fmt.Errorf("invocation %d is missing: %w", index, errAnnotationEntryInvalid)
		}
		record := view.InvocationsAt(index)
		invocations = append(invocations, &annotator_dto.PartialInvocation{
			InvocationKey:        info.InvocationKey,
			PartialAlias:         info.PartialAlias,
			PartialHashedName:    record.PartialHashedName(),
			PassedProps:          info.PassedProps,
			RequestOverrides:     info.RequestOverrides,
			InvokerHashedName:    record.InvokerHashedName(),
			InvokerInvocationKey: info.InvokerInvocationKey,
			DependsOn:            pwkframe.ReadStrings(record.DependsOnLen(), record.DependsOnAt),
			Location:             info.Location,
		})
	}
	return invocations, nil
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
