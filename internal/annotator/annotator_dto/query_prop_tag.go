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

package annotator_dto

import (
	goast "go/ast"
	"reflect"
	"strings"
)

const (
	// QueryPropTagKey names the struct tag that binds a Props field to a URL query
	// parameter.
	QueryPropTagKey = "query"
)

// QueryPropTag reads the query binding of a Props struct field.
//
// Only named fields with a non-empty query tag bind a parameter.
//
// Takes field (*goast.Field) which is the field to inspect, or nil.
//
// Returns reflect.StructTag which holds all tags on a named field, or is empty.
// Returns string which is the query parameter name, or empty without a binding.
// Returns bool which reports whether the field binds a query parameter.
func QueryPropTag(field *goast.Field) (reflect.StructTag, string, bool) {
	if field == nil || len(field.Names) == 0 || field.Tag == nil {
		return "", "", false
	}
	tag := reflect.StructTag(strings.Trim(field.Tag.Value, "`"))
	queryParam, hasQuery := tag.Lookup(QueryPropTagKey)
	if !hasQuery || queryParam == "" {
		return tag, "", false
	}
	return tag, queryParam, true
}
