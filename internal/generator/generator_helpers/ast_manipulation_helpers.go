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

package generator_helpers

import (
	"fmt"
	"reflect"
	"strconv"

	"piko.sh/piko/internal/ast/ast_domain"
)

const (

	// baseDecimal is the base value for decimal number formatting.
	baseDecimal = 10
)

var (
	// RequestDataFieldMap maps snake_case field names used in templates to their
	// corresponding Go method names on RequestData, so that template expressions like
	// `r.path_params` are converted to `r.PathParams()` in generated code.
	RequestDataFieldMap = map[string]string{
		"context":      "Context",
		"method":       "Method",
		"host":         "Host",
		"path_params":  "PathParams",
		"query_params": "QueryParams",
		"form_data":    "FormData",
	}
)

// GetContentAST extracts the content AST from collection data.
//
// Called at runtime by generated code when rendering <piko:content /> tags in collection
// page templates. The content AST contains the parsed markdown body that should be
// rendered as children of the content tag's parent element.
//
// When collectionData is nil or not a map[string]any, returns nil.
//
// Takes collectionData (any) which is the collection data from request data, expected to
// be a map[string]any containing a "contentAST" key.
//
// Returns *ast_domain.TemplateAST which is the content AST if found and valid, or nil
// otherwise.
//
// Architecture note: CollectionData is populated by BuildAST via GetStaticCollectionItem.
// The AST is deserialised on-demand from embedded FlatBuffer bytes with zero-copy access
// to the binary data.
func GetContentAST(collectionData any) *ast_domain.TemplateAST {
	if collectionData == nil {
		return nil
	}

	dataMap, ok := collectionData.(map[string]any)
	if !ok {
		return nil
	}

	contentASTRaw, exists := dataMap["contentAST"]
	if !exists {
		return nil
	}

	contentAST, ok := contentASTRaw.(*ast_domain.TemplateAST)
	if !ok || contentAST == nil {
		return nil
	}

	return contentAST
}

// ValueToString converts a value to its string form.
//
// It delegates to ast_domain.FormatValueText, the single value-to-text owner shared with
// the HTML target's runtime formatter, so the tree and HTML targets render the same text
// for the same value.
//
// Takes value (any) which is the value to convert.
//
// Returns string which is empty for nil and for every nil pointer.
func ValueToString(value any) string {
	return ast_domain.FormatValueText(value)
}

// PointerValueToString converts a pointer value to its string representation.
//
// Pointers to string, int, int64, bool and float64 render as their underlying values.
// Other pointer types retain an & prefix for each non-nil pointer.
//
// Takes value (any) which is the pointer value to convert.
//
// Returns string which is empty for nil and nil pointers of the five types above. Other
// nil pointers render as <nil>.
func PointerValueToString(value any) string {
	if value == nil {
		return ""
	}
	switch v := value.(type) {
	case *string:
		if v == nil {
			return ""
		}
		return *v
	case *int:
		if v == nil {
			return ""
		}
		return strconv.Itoa(*v)
	case *int64:
		if v == nil {
			return ""
		}
		return strconv.FormatInt(*v, 10)
	case *bool:
		if v == nil {
			return ""
		}
		return strconv.FormatBool(*v)
	case *float64:
		if v == nil {
			return ""
		}
		return strconv.FormatFloat(*v, 'f', -1, 64)
	default:
		if ast_domain.TypeHasPointer(reflect.TypeOf(value)) {
			return ast_domain.FormatDereferenced(value)
		}
		return fmt.Sprintf("%v", value)
	}
}
