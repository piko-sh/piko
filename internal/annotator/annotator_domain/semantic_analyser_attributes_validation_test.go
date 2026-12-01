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
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	"piko.sh/goastutil"
	"piko.sh/piko/internal/ast/ast_domain"
)

func TestBindingTypeChecksMatchTheRenderedType(t *testing.T) {
	t.Parallel()

	typeStrings := []string{
		"string", "int", "[]string", "[]models.Class", "[4]string", "map[string]bool", "map[string]any",
		"map[int]string", "*string", "models.Classes", "(string)", "...string", "any", "func() string",
	}
	for _, typeString := range typeStrings {
		for _, alias := range []string{"", "models"} {
			info := &ast_domain.ResolvedTypeInfo{TypeExpression: goastutil.TypeStringToAST(typeString), PackageAlias: alias}
			rendered := goastutil.ASTToTypeString(info.TypeExpression, alias)
			wantClass := rendered == "string" || strings.HasPrefix(rendered, "[]") || strings.HasPrefix(rendered, "map[string]")
			wantStyle := rendered == "string" || strings.HasPrefix(rendered, "map[string]")

			assert.Equal(t, wantClass, isClassBindingType(info), "class %s alias %q", typeString, alias)
			assert.Equal(t, wantStyle, isStyleBindingType(info), "style %s alias %q", typeString, alias)
		}
	}
}
