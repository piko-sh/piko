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

package passes

import (
	"cmp"
	"slices"

	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/midend/midend_domain/analysis"
	"piko.sh/piko/internal/midend/midend_dto"
	"piko.sh/piko/internal/typefacts"
)

var (
	// classObjectFold configures the shared fold walker for p-class objects.
	classObjectFold = objectFold{
		slot:      analysis.DynamicClassExpression,
		form:      classPartsOf,
		passID:    midend_dto.PassFoldClassObjects,
		attribute: analysis.AttributeNameClass,
		directive: ast_domain.DirectiveClass,
	}
)

// CountFoldClassObjects bounds slab copies allocated by FoldClassObjects under root.
//
// Takes bounds (*SlabBounds) which accumulates copy bounds.
// Takes root (*ast_domain.TemplateNode) which is a root of the template.
//
// Returns error when template nesting exceeds ast_domain.MaxCloneDepth.
func CountFoldClassObjects(bounds *SlabBounds, root *ast_domain.TemplateNode) error {
	_, err := countFoldRecursive(bounds, root, classObjectFold, 0)
	return err
}

// FoldClassObjects turns boolean p-class object literals over a static class into sorted
// midend_dto.ClassParts expressions.
//
// Takes template (*ast_domain.TemplateAST) which owns a private root slice.
// Takes alloc (NodeAllocator) which supplies copy-on-write storage.
// Takes remarks (*midend_dto.RemarkSink) which collects optional remarks.
//
// Returns PassOutcome which summarises folded nodes.
// Returns error when template nesting exceeds ast_domain.MaxCloneDepth.
func FoldClassObjects(
	template *ast_domain.TemplateAST,
	alloc NodeAllocator,
	remarks *midend_dto.RemarkSink,
) (PassOutcome, error) {
	return runFold(template, alloc, classObjectFold, remarks)
}

// classPartsOf combines static and a map[string]bool ObjectLiteral into a sorted
// ClassParts expression.
//
// Takes static (string) which is the raw static class, or empty.
// Takes dynamic (ast_domain.Expression) which is the dynamic class expression.
//
// Returns ast_domain.Expression which holds *midend_dto.ClassParts, or nil.
// Returns bool which is always false because every bool object folds.
func classPartsOf(static string, dynamic ast_domain.Expression) (ast_domain.Expression, bool) {
	object, ok := boolClassObject(dynamic)
	if !ok {
		return nil, false
	}
	parts := make([]midend_dto.ClassPart, 0, len(object.Pairs))
	for className, condition := range object.Pairs {
		parts = append(parts, midend_dto.ClassPart{
			Condition: condition,
			Class:     className,
		})
	}
	slices.SortFunc(parts, func(left, right midend_dto.ClassPart) int {
		return cmp.Compare(left.Class, right.Class)
	})
	return &midend_dto.ClassParts{
		GoAnnotations: object.GoAnnotations,
		Static:        static,
		Parts:         parts,
		Location:      object.RelativeLocation,
		SourceLength:  object.SourceLength,
	}, false
}

// boolClassObject returns expression as an ObjectLiteral when the annotator resolved it
// to map[string]bool.
//
// Takes expression (ast_domain.Expression) which is the dynamic class expression.
//
// Returns *ast_domain.ObjectLiteral which is the eligible class object, or nil otherwise.
// Returns bool which reports whether the object has boolean values eligible for folding.
func boolClassObject(expression ast_domain.Expression) (*ast_domain.ObjectLiteral, bool) {
	object, ok := expression.(*ast_domain.ObjectLiteral)
	if !ok || object.GoAnnotations == nil {
		return nil, false
	}
	valueType, isStringMap := analysis.ObjectMapValueTypeName(object.GoAnnotations.ResolvedType)
	if !isStringMap || typefacts.BasicKind(valueType) != typefacts.KindBool {
		return nil, false
	}
	return object, true
}
