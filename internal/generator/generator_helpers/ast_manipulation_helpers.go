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
	"strconv"

	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/wdk/maths"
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
// It handles common Go types such as strings, numbers, and booleans in a fast way. For
// other types, it uses the Stringer interface if available, or falls back to fmt.Sprintf.
//
// Takes value (any) which is the value to convert.
//
// Returns string which is the string form of the value, or an empty string if value is
// nil.
func ValueToString(value any) string {
	if value == nil {
		return ""
	}
	switch v := value.(type) {
	case string:
		return v
	case []byte:
		return string(v)
	case bool:
		return strconv.FormatBool(v)
	case int:
		return strconv.Itoa(v)
	case int8, int16, int32, int64:
		return signedIntToString(value)
	case uint:
		return strconv.FormatUint(uint64(v), baseDecimal)
	case uint8, uint16, uint32, uint64:
		return unsignedIntToString(value)
	case float32:
		return strconv.FormatFloat(float64(v), 'f', -1, 32)
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	case maths.Decimal, *maths.Decimal, maths.BigInt, *maths.BigInt, maths.Money, *maths.Money:
		return mathsTypeToString(value)
	}

	if stringer, ok := value.(fmt.Stringer); ok {
		return stringer.String()
	}

	return fmt.Sprintf("%v", value)
}

// PointerValueToString converts a pointer value to its string representation.
//
// It safely dereferences common pointer types and returns an empty string for nil. This
// is used by the template engine for rendering optional/nullable fields.
//
// Takes value (any) which is the pointer value to convert.
//
// Returns string which is the dereferenced value as a string, or an empty string if value
// is nil.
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
		return fmt.Sprintf("%v", value)
	}
}

// signedIntToString converts a signed integer value to its string form.
//
// Takes value (any) which is an int8, int16, int32, or int64 value.
//
// Returns string which is the decimal string representation.
func signedIntToString(value any) string {
	switch v := value.(type) {
	case int8:
		return strconv.FormatInt(int64(v), baseDecimal)
	case int16:
		return strconv.FormatInt(int64(v), baseDecimal)
	case int32:
		return strconv.FormatInt(int64(v), baseDecimal)
	case int64:
		return strconv.FormatInt(v, baseDecimal)
	default:
		return ""
	}
}

// unsignedIntToString converts an unsigned integer value to its string form.
//
// Takes value (any) which is a uint8, uint16, uint32, or uint64 value.
//
// Returns string which is the decimal string representation.
func unsignedIntToString(value any) string {
	switch v := value.(type) {
	case uint8:
		return strconv.FormatUint(uint64(v), baseDecimal)
	case uint16:
		return strconv.FormatUint(uint64(v), baseDecimal)
	case uint32:
		return strconv.FormatUint(uint64(v), baseDecimal)
	case uint64:
		return strconv.FormatUint(v, baseDecimal)
	default:
		return ""
	}
}

// mathsTypeToString converts a maths.Decimal, maths.BigInt, or maths.Money value (or
// pointer) to its string form.
//
// Takes value (any) which is a maths type value or pointer.
//
// Returns string which is the formatted string, or empty for nil pointers.
func mathsTypeToString(value any) string {
	switch v := value.(type) {
	case maths.Decimal:
		return v.MustString()
	case *maths.Decimal:
		if v == nil {
			return ""
		}
		return v.MustString()
	case maths.BigInt:
		return v.MustString()
	case *maths.BigInt:
		if v == nil {
			return ""
		}
		return v.MustString()
	case maths.Money:
		return v.MustString()
	case *maths.Money:
		if v == nil {
			return ""
		}
		return v.MustString()
	default:
		return ""
	}
}
