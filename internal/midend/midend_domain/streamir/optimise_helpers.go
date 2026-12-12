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
	"fmt"

	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/midend/midend_dto"
)

const (
	// ctxCheckIntervalMask selects instruction indices divisible by 1024.
	ctxCheckIntervalMask = 1023
)

// recordPassRemark records an applied optimisation when remarks are enabled.
//
// Takes remarks (*midend_dto.RemarkSink) which receives the diagnostic when enabled.
// Takes pass (midend_dto.PassID) which identifies the optimisation.
// Takes node (*ast_domain.TemplateNode) which identifies the source template node.
// Takes code (string) which identifies the diagnostic.
// Takes detail (string) which explains the diagnostic.
func recordPassRemark(
	remarks *midend_dto.RemarkSink,
	pass midend_dto.PassID,
	node *ast_domain.TemplateNode,
	code string,
	detail string,
) {
	if !remarks.Enabled() {
		return
	}
	sourcePath := ""
	line := 0
	column := 0
	if node != nil {
		line = int(node.Location.Line)
		column = int(node.Location.Column)
		if node.GoAnnotations != nil && node.GoAnnotations.OriginalSourcePath != nil {
			sourcePath = *node.GoAnnotations.OriginalSourcePath
		}
	}
	remarks.Add(midend_dto.Remark{
		Pass:       pass,
		Code:       code,
		SourcePath: sourcePath,
		Detail:     detail,
		Line:       line,
		Column:     column,
		Kind:       midend_dto.RemarkApplied,
	})
}

// checkStreamContext reports cancellation of the running optimisation.
//
// Takes stage (string) which names the running optimisation stage.
//
// Returns error which wraps the cancellation cause when cancelled.
func checkStreamContext(ctx context.Context, stage string) error {
	if ctx == nil {
		return nil
	}
	if cause := context.Cause(ctx); cause != nil {
		return fmt.Errorf("%s cancelled: %w", stage, cause)
	}
	return nil
}

// checkStreamContextAt checks for cancellation at indices divisible by 1024.
//
// Takes index (int) which is the current loop iteration index.
// Takes stage (string) which names the running optimisation stage.
//
// Returns error which wraps the cancellation cause when cancelled.
func checkStreamContextAt(ctx context.Context, index int, stage string) error {
	if index&ctxCheckIntervalMask != 0 {
		return nil
	}
	return checkStreamContext(ctx, stage)
}

// rewriteMatchedBlocks rewrites every matched block opened by targetKind in
// ops[start:end] copy-on-write, returning ops[start:end] without allocation when no block
// changes.
//
// Takes ops ([]midend_dto.StreamOp) which holds the full program instructions.
// Takes start (int) which is the inclusive range start index.
// Takes end (int) which is the exclusive range end index.
// Takes targetKind (midend_dto.StreamOpKind) which selects the block opener.
// Takes stage (string) which names the optimisation stage for cancellation.
// Takes rewrite (func(ctx context.Context, beginIndex, endIndex int)
// ([]midend_dto.StreamOp, bool, error)) which rewrites a block including its opening and
// closing instructions.
//
// Returns []midend_dto.StreamOp which contains the rewritten range.
// Returns bool which reports whether any block changed.
// Returns error which reports cancellation or rewrite failure.
func rewriteMatchedBlocks(
	ctx context.Context,
	ops []midend_dto.StreamOp,
	start int,
	end int,
	targetKind midend_dto.StreamOpKind,
	stage string,
	rewrite func(ctx context.Context, beginIndex, endIndex int) ([]midend_dto.StreamOp, bool, error),
) ([]midend_dto.StreamOp, bool, error) {
	var out []midend_dto.StreamOp
	for cursor := start; cursor < end; {
		if err := checkStreamContextAt(ctx, cursor, stage); err != nil {
			return nil, false, err
		}
		op := ops[cursor]
		endIndex := int(op.MatchIndex)
		if op.Kind != targetKind || endIndex <= cursor || endIndex >= end {
			out = appendIfAllocated(out, op)
			cursor++
			continue
		}
		rewritten, changed, err := rewrite(ctx, cursor, endIndex)
		if err != nil {
			return nil, false, err
		}
		if changed {
			out = copyOnWriteStart(out, ops, start, cursor, end)
			out = append(out, rewritten...)
		} else if out != nil {
			out = append(out, ops[cursor:endIndex+1]...)
		}
		cursor = endIndex + 1
	}
	if out == nil {
		return ops[start:end], false, nil
	}
	return out, true, nil
}

// appendIfAllocated appends op to out only when out has already been allocated.
//
// Takes out ([]midend_dto.StreamOp) which is nil until the first change.
// Takes op (midend_dto.StreamOp) which is the unchanged instruction.
//
// Returns []midend_dto.StreamOp which holds the updated output slice.
func appendIfAllocated(out []midend_dto.StreamOp, op midend_dto.StreamOp) []midend_dto.StreamOp {
	if out == nil {
		return nil
	}
	return append(out, op)
}

// copyOnWriteStart preserves an existing output slice or copies ops[start:cursor] into a
// new slice with capacity end-start.
//
// Takes out ([]midend_dto.StreamOp) which holds rewritten instructions so far.
// Takes ops ([]midend_dto.StreamOp) which holds the original instructions.
// Takes start (int) which is the enclosing range start index.
// Takes cursor (int) which is the first modified index.
// Takes end (int) which is the enclosing range exclusive end index.
//
// Returns []midend_dto.StreamOp which is ready to receive rewritten ops.
func copyOnWriteStart(
	out []midend_dto.StreamOp,
	ops []midend_dto.StreamOp,
	start int,
	cursor int,
	end int,
) []midend_dto.StreamOp {
	if out != nil {
		return out
	}
	fresh := make([]midend_dto.StreamOp, 0, end-start)
	return append(fresh, ops[start:cursor]...)
}
