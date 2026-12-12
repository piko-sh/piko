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

package driven_code_emitter_go_literal

import (
	"bytes"
	"go/printer"
	"go/token"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/ast/ast_domain"
)

func TestEmit_ValueOrWithSharedPredeclaredType(t *testing.T) {
	t.Parallel()

	typedOr := func(leftType, rightType, resultType string) string {
		binExpr := createMockBinaryExpr(ast_domain.OpOr, leftType, rightType)
		binExpr.GoAnnotations.ResolvedType.TypeExpression = cachedIdent(resultType)
		if identifier, ok := binExpr.Left.(*ast_domain.Identifier); ok && identifier.GoAnnotations != nil {
			identifier.GoAnnotations.ResolvedType.PackageAlias = "pages_main_594861c5"
		}
		mockEmitter := &emitter{config: EmitterConfig{}, ctx: NewEmitterContext()}
		result, _, diagnostics := newBinaryOpEmitter(mockEmitter, &mockExpressionEmitter{}).emit(binExpr)
		require.Empty(t, diagnostics)
		var out bytes.Buffer
		require.NoError(t, printer.Fprint(&out, token.NewFileSet(), result))
		return out.String()
	}

	stringOr := typedOr("string", "string", "string")
	assert.Contains(t, stringOr, "func() string {")
	assert.Contains(t, stringOr, "pikoruntime.EvaluateStringTruthiness(value)", "a string keeps EvaluateTruthiness's rule for \"0\" and \"false\"")
	assert.NotContains(t, stringOr, "any(")

	for _, numeric := range []string{"int", "int64", "uint8", "float64"} {
		numericOr := typedOr(numeric, numeric, numeric)
		assert.Contains(t, numericOr, "func() "+numeric+" {")
		assert.Contains(t, numericOr, "value != 0")
		assert.NotContains(t, numericOr, "EvaluateTruthiness")
	}

	for name, types := range map[string][3]string{
		"mixed operand types":    {"int", "int64", "int64"},
		"result type differs":    {"string", "string", "any"},
		"non-predeclared type":   {"Status", "Status", "Status"},
		"bool result of strings": {"string", "string", "bool"},
	} {
		boxed := typedOr(types[0], types[1], types[2])
		assert.Contains(t, boxed, "any(mockValue)", "%s keeps the boxed form", name)
	}
}
