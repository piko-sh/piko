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

package annotator_domain

import (
	goast "go/ast"
	"go/token"
	"slices"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/typefacts"
)

const (
	// propsStructName is the conventional Go struct name holding component props.
	propsStructName = "Props"
)

// hasPrimitiveQueryProps checks Props for query fields declared with a parsable primitive
// type name.
//
// Takes file (*goast.File) which is the rewritten component script AST, possibly nil.
//
// Returns bool which reports whether Props has a matching field with a non-empty query
// tag.
func hasPrimitiveQueryProps(file *goast.File) bool {
	if file == nil {
		return false
	}
	for _, decl := range file.Decls {
		genDecl, ok := decl.(*goast.GenDecl)
		if !ok || genDecl.Tok != token.TYPE {
			continue
		}
		for _, spec := range genDecl.Specs {
			typeSpec, ok := spec.(*goast.TypeSpec)
			if !ok || typeSpec.Name == nil || typeSpec.Name.Name != propsStructName {
				continue
			}
			structType, ok := typeSpec.Type.(*goast.StructType)
			if !ok || structType.Fields == nil {
				continue
			}
			return slices.ContainsFunc(structType.Fields.List, fieldIsPrimitiveQueryProp)
		}
	}
	return false
}

// fieldIsPrimitiveQueryProp checks whether a named field binds a query parameter.
//
// Takes field (*goast.Field) which is the struct field to inspect.
//
// Returns bool which reports whether the field has a non-empty query tag and its type is
// a parsable primitive identifier.
func fieldIsPrimitiveQueryProp(field *goast.Field) bool {
	if _, _, isQueryProp := annotator_dto.QueryPropTag(field); !isQueryProp {
		return false
	}
	ident, ok := field.Type.(*goast.Ident)
	return ok && ident.Name != "" && typefacts.IsParsablePrimitive(ident.Name)
}
