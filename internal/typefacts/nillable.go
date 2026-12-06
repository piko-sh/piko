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

package typefacts

import (
	goast "go/ast"
	"strings"
)

const (
	// unsafePackagePath is the import path of package unsafe.
	unsafePackagePath = "unsafe"

	// unsafePointerName is the name of unsafe.Pointer within its package.
	unsafePointerName = "Pointer"
)

var (
	// nillableUnderlyingPrefixes identifies pointers, slices, maps, functions, channels and
	// interfaces by their underlying type prefixes.
	nillableUnderlyingPrefixes = []string{"*", "[]", "map[", "func(", "chan ", "chan<-", "<-chan", "interface{", "interface {"}
)

// IsNillable reports whether a value of the type can be nil.
//
// Pointers, unsafe.Pointer, slices, maps, functions, channels and interfaces can be nil.
// Arrays with a length cannot. A named type can be nil when its underlying type can.
//
// Takes ref (TypeRef) which describes the type.
//
// Returns bool which is true when the type can be nil, and false when it cannot or the
// expression is missing.
func IsNillable(ref TypeRef) bool {
	switch expression := ref.Expression.(type) {
	case nil:
		return false
	case *goast.StarExpr, *goast.MapType, *goast.FuncType, *goast.ChanType, *goast.InterfaceType:
		return true
	case *goast.ArrayType:
		return expression.Len == nil
	case *goast.Ident:
		if kind, ok := basicKinds[expression.Name]; ok {
			return kind == KindInterface
		}
	case *goast.SelectorExpr:
		if isUnsafePointer(expression, ref.CanonicalPackagePath) {
			return true
		}
	}
	return isNillableUnderlying(ref.Underlying)
}

// isUnsafePointer reports whether a selector names unsafe.Pointer, under any alias when
// the canonical package path is known.
//
// Takes selector (*goast.SelectorExpr) which is the type expression.
// Takes canonicalPackagePath (string) which is the declaring package's import path, or
// empty when unknown.
//
// Returns bool which is true for unsafe.Pointer.
func isUnsafePointer(selector *goast.SelectorExpr, canonicalPackagePath string) bool {
	if selector.Sel == nil || selector.Sel.Name != unsafePointerName {
		return false
	}
	if canonicalPackagePath != "" {
		return canonicalPackagePath == unsafePackagePath
	}
	qualifier, ok := selector.X.(*goast.Ident)
	return ok && qualifier.Name == unsafePackagePath
}

// isNillableUnderlying reports whether an underlying type string names a type that can be
// nil.
//
// Takes underlying (string) which is the underlying type string of a named type.
//
// Returns bool which is true for pointer, slice, map, function, channel and interface
// underlying types.
func isNillableUnderlying(underlying string) bool {
	if underlying == "" {
		return false
	}
	if BasicKind(underlying) == KindInterface || underlying == unsafePackagePath+"."+unsafePointerName {
		return true
	}
	for _, prefix := range nillableUnderlyingPrefixes {
		if strings.HasPrefix(underlying, prefix) {
			return true
		}
	}
	return false
}
