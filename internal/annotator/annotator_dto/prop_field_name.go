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
	"strings"
)

// ExportedPropFieldName converts a template prop name to its Go field name.
//
// The conversion drops underscores and hyphens. It capitalises a lowercase ASCII letter
// at the start or directly after a separator.
//
// Takes propName (string) which is the prop name as written in the template.
//
// Returns string which is the exported Go field name.
func ExportedPropFieldName(propName string) string {
	var builder strings.Builder
	upperNext := true
	for _, char := range propName {
		if char == '_' || char == '-' {
			upperNext = true
			continue
		}
		if upperNext && char >= 'a' && char <= 'z' {
			_, _ = builder.WriteRune(char - ('a' - 'A'))
			upperNext = false
			continue
		}
		_, _ = builder.WriteRune(char)
		upperNext = false
	}
	return builder.String()
}
