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

package inspector_domain

import (
	"go/ast"

	"piko.sh/piko/internal/inspector/inspector_dto"
)

// typeWalker provides a base for recursive AST walkers that track state.
type typeWalker struct {
	// querier provides type information lookups for the current package.
	querier *TypeQuerier
}

// extractGenericTypeArguments gets the type arguments from a generic type AST node (for
// example, Box[T] or Map[K, V]).
//
// Takes expression (ast.Expr) which is the expression to get type arguments from.
//
// Returns []ast.Expr which holds the type arguments, or nil if the expression is not a
// generic type.
func extractGenericTypeArguments(expression ast.Expr) []ast.Expr {
	currentExpr := expression
	if star, ok := currentExpr.(*ast.StarExpr); ok {
		currentExpr = star.X
	}

	switch t := currentExpr.(type) {
	case *ast.IndexExpr:
		return []ast.Expr{t.Index}
	case *ast.IndexListExpr:
		return t.Indices
	default:
		return nil
	}
}

// findDirectMethodForValue finds a method in the value receiver method set. It skips
// methods that only have a pointer receiver.
//
// Takes namedType (*inspector_dto.Type) which contains the methods to search.
// Takes searcher (*methodSearcher) which specifies the method name to find.
//
// Returns *inspector_dto.FunctionSignature which is the matching method signature, or nil
// if not found.
// Returns *inspector_dto.Method which is the matching method, or nil if not found.
func findDirectMethodForValue(namedType *inspector_dto.Type, searcher *methodSearcher) (*inspector_dto.FunctionSignature, *inspector_dto.Method) {
	for _, method := range namedType.Methods {
		if method.Name != searcher.exportedMethodName {
			continue
		}

		if method.IsPointerReceiver {
			continue
		}

		return &method.Signature, method
	}

	return nil, nil
}

// findDirectMethodForPointer finds a method in the full method set, which includes both
// value and pointer receivers.
//
// Takes namedType (*inspector_dto.Type) which holds the methods to search.
// Takes searcher (*methodSearcher) which gives the method name to find.
//
// Returns *inspector_dto.FunctionSignature which is the matching method's signature, or
// nil if not found.
// Returns *inspector_dto.Method which is the matching method, or nil if not found.
func findDirectMethodForPointer(namedType *inspector_dto.Type, searcher *methodSearcher) (*inspector_dto.FunctionSignature, *inspector_dto.Method) {
	for _, method := range namedType.Methods {
		if method.Name == searcher.exportedMethodName {
			return &method.Signature, method
		}
	}
	return nil, nil
}
