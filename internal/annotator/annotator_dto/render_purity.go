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
	"slices"
)

// RenderPurityFacts records strictly syntactic purity properties of a component's Go
// Render function.
type RenderPurityFacts struct {
	// SafeStringFields lists sorted Response struct field names syntactically proven to only
	// hold strings containing zero HTML metacharacters (& < > " ').
	SafeStringFields []string `json:"safeStringFields,omitempty"`

	// IsDefaultRender is true only when the component had no user-authored Render function
	// and received the framework-injected no-op default Render.
	IsDefaultRender bool `json:"isDefaultRender,omitempty"`

	// ReturnsEmptyMeta is true only when IsDefaultRender is true or every return statement
	// in Render returns a zero-valued metadata literal with no named return mutation or
	// defer modifying return values.
	ReturnsEmptyMeta bool `json:"returnsEmptyMeta,omitempty"`

	// ReturnsNilError is true only when IsDefaultRender is true or every return statement's
	// error expression is the unshadowed predeclared nil identifier with no defer in the
	// function body and no named error return assignment.
	ReturnsNilError bool `json:"returnsNilError,omitempty"`

	// IsSideEffectFree is true when Render never references the request parameter r, never
	// mutates package or global state, has no defer, go, chan, or I/O, and only invokes pure
	// local helpers or known-pure stdlib conversions.
	IsSideEffectFree bool `json:"isSideEffectFree,omitempty"`
}

// IsSafeStringField reports whether fieldName is syntactically proven to hold only
// HTML-safe strings containing zero HTML metacharacters.
//
// Takes fieldName (string) which is the Response struct field name to check.
//
// Returns bool which is true when fieldName is listed in SafeStringFields.
func (r RenderPurityFacts) IsSafeStringField(fieldName string) bool {
	if fieldName == "" || len(r.SafeStringFields) == 0 {
		return false
	}
	_, found := slices.BinarySearch(r.SafeStringFields, fieldName)
	return found
}
